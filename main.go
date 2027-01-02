package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gorilla/websocket"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
)

//go:embed driver.json
var metadata json.RawMessage

type Message struct {
	Kind, Msg string
	ReqID     int `json:"req_id"`
	Code      int
	Supported []string `json:"-"`
	ID        int
	Data      struct {
		MediaID string `json:"media_id"`
		Paging  paging
		Setup   Setup    `json:"setup_data"`
		IDs     []string `json:"entity_ids"`
		ID      string   `json:"entity_id"`
		Cmd     string   `json:"cmd_id"`
		Params  M
		Filter  M
		Query   string
	} `json:"msg_data"`
}

func save(path string, c Config) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".setup-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(c.minimal())
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func serve(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/energy/") || strings.HasPrefix(r.URL.Path, "/panel/") {
		localDashboard.ServeHTTP(w, r)
		return
	}
	serveWithTimeout(w, r, 45*time.Second)
}

func serveWithTimeout(w http.ResponseWriter, r *http.Request, setupTimeout time.Duration) {
	if r.Header.Get("Origin") != "" {
		http.Error(w, "Forbidden", 403)
		return
	}
	ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	ws.SetReadLimit(1 << 20)
	in := make(chan Message, 16)
	go func() {
		defer cancel()
		for {
			var wire struct {
				Message
				Data json.RawMessage `json:"msg_data"`
			}
			if ws.ReadJSON(&wire) != nil {
				return
			}
			m := wire.Message
			if m.Kind == "resp" {
				if m.Msg == "supported_entity_types" && m.ReqID == 1 && m.Code == 200 {
					json.Unmarshal(wire.Data, &m.Supported)
				}
			} else if len(wire.Data) > 0 && json.Unmarshal(wire.Data, &m.Data) != nil {
				continue
			}
			select {
			case in <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	write := func(v M) {
		ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if ws.WriteJSON(v) != nil {
			cancel()
		}
	}
	resp := func(id int, msg string, code int, data any) {
		v := M{"kind": "resp", "req_id": id, "msg": msg, "code": code}
		if data != nil {
			v["msg_data"] = data
		}
		write(v)
	}
	event := func(msg string, data M) {
		cat := "DEVICE"
		if msg == "entity_change" {
			cat = "ENTITY"
		}
		write(M{"kind": "event", "cat": cat, "msg": msg, "msg_data": data})
	}
	resp(0, "authentication", 200, nil)
	write(M{"kind": "req", "id": 1, "msg": "get_supported_entity_types"})
	var supported []string
	dashboardURL := ""
	if addr, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok && (addr.IP.IsUnspecified() || addr.IP.String() == "127.0.0.1") {
		dashboardURL = fmt.Sprintf("http://127.0.0.1:%d/energy/", addr.Port)
	}
	path := filepath.Join(os.Getenv("UC_CONFIG_HOME"), "tablet.json")
	var config Config
	if b, err := os.ReadFile(path); err == nil {
		var saved Config
		if json.Unmarshal(b, &saved) == nil && saved.DeviceID != "" && saved.valid() {
			config = saved
		}
	}
	var catalog Catalog
	var link *session
	var dirty, disconnected <-chan struct{}
	var history <-chan historyRequest
	subs := map[string]bool{}
	cache := map[string]M{}
	active := true
	state := "DISCONNECTED"
	device := func(s string) { state = s; event("device_state", M{"state": s}) }
	closeLink := func() {
		if link != nil {
			localDashboard.detach(link)
			link.ws.Close()
		}
		link = nil
		dirty = nil
		history = nil
		disconnected = nil
		cache = map[string]M{}
	}
	defer closeLink()
	syncStates := func() {
		if link == nil {
			return
		}
		for id := range subs {
			e, ok := catalog.resolve(id)
			if !ok || e.Kind == "webview" && !slices.Contains(supported, "webview") {
				continue
			}
			if e.Kind == "media_player" {
				link.refreshAudio(ctx, e, time.Now())
			}
			v := M{"entity_id": id, "entity_type": e.Kind, "attributes": link.attributes(e)}
			if !reflect.DeepEqual(cache[id], v) {
				cache[id] = v
				event("entity_change", v)
			}
		}
	}
	var lastPower time.Time
	var interaction time.Time
	var retry time.Time
	reportPower := func() {
		lastPower = time.Now()
		key := config.CoreKey
		if key == "" {
			key = externalCoreKey()
		}
		if key == "" || link == nil {
			return
		}
		if cmd, err := battery(ctx, key); err == nil {
			link.report(ctx, cmd)
		} else {
			log.Print("Remote: battery status unavailable. Check the Core API key.")
		}
	}
	load := func(work context.Context) error {
		if !active || config.DeviceID == "" {
			return offline
		}
		closeLink()
		retry = time.Now().Add(time.Minute)
		interaction = time.Time{}
		device("CONNECTING")
		candidate := config
		current, err := candidate.login(work, 4)
		if err != nil {
			if errors.Is(err, authError) {
				retry = time.Now().Add(24 * time.Hour)
			}
			device("ERROR")
			return fmt.Errorf("Tablet login: %w", err)
		}
		ok := false
		defer func() {
			if !ok {
				current.ws.Close()
				device("ERROR")
			}
		}()
		candidate = candidate.minimal()
		if config != candidate {
			if save(path, candidate) != nil {
				return errors.New("Unable to persist the updated connection settings.")
			}
			config = candidate
		}
		data, err := current.request(work, "data/LoxAPP3.json")
		if err != nil {
			return fmt.Errorf("Reading the Miniserver structure: %w", err)
		}
		items, err := discover(data)
		if err != nil {
			return errors.New("Could not read the Miniserver structure.")
		}
		current.watchTexts(items)
		if _, err = current.call(work, "jdev/sps/enablebinstatusupdate"); err != nil {
			return fmt.Errorf("State updates: %w", err)
		}
		current.history = make(chan historyRequest)
		history = current.history
		link = current
		dirty = link.dirty
		disconnected = link.done
		addUpdates(items)
		catalog = items
		if slices.Contains(supported, "webview") {
			localDashboard.attach(link, catalog)
		}
		ok = true
		device("CONNECTED")
		syncStates()
		lastPower = time.Time{}
		return nil
	}
	type setupResult struct {
		config Config
		err    error
	}
	var setup chan setupResult
	var stopSetup context.CancelFunc
	var setupCtx context.Context
	var deadline <-chan struct{}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var heartbeat time.Time
	if config.DeviceID != "" {
		load(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case req := <-history:
			// Serialize statistics with commands and the Miniserver heartbeat.
			if req.link == link && req.ctx.Err() == nil {
				data, _ := link.request(ctx, req.command)
				req.reply <- data
			}
		case <-dirty:
			syncStates()
		case <-releases.changed:
			syncStates()
		case <-disconnected:
			closeLink()
			device("ERROR")
			retry = time.Now().Add(10 * time.Second)
		case <-deadline:
			stopSetup()
			setup = nil
			deadline = nil
			setupFailure(event, context.DeadlineExceeded)
		case now := <-ticker.C:
			if setup != nil {
				event("driver_setup_change", M{"event_type": "SETUP", "state": "SETUP"})
				continue
			}
			if active && state == "ERROR" && setup == nil && now.After(retry) {
				retry = now.Add(time.Minute)
				load(ctx)
			}
			if link == nil {
				continue
			}
			if subs[availableID] || subs[latestID] || subs[updatesID] {
				releases.start(false)
			}
			for id := range subs {
				if e := catalog[id]; e.Kind == "media_player" {
					link.refreshAudio(ctx, e, now)
				}
			}
			if !interaction.IsZero() && now.Sub(interaction) > 10*time.Second {
				link.report(ctx, "userinteraction/0")
				interaction = time.Time{}
			}
			if now.Sub(heartbeat) >= 30*time.Second {
				heartbeat = now
				link.ws.SetWriteDeadline(now.Add(3 * time.Second))
				if link.ws.WriteMessage(websocket.TextMessage, []byte("keepalive")) != nil {
					link.ws.Close()
				}
			}
			if lastPower.IsZero() {
				link.report(ctx, "versionInfos/"+version+"/Linux")
				lastPower = now
				reportPower()
			}
			if now.Sub(lastPower) >= time.Minute {
				reportPower()
			}
		case s := <-setup:
			deadline = nil
			setup = nil
			if s.err == nil {
				if save(path, s.config) != nil {
					s.err = errors.New("Could not save credentials locally. Generate a new pairing file.")
				} else {
					closeLink()
					catalog = nil
					config = s.config
					active = true
					s.err = load(setupCtx)
				}
			}
			if setupCtx.Err() == context.DeadlineExceeded && s.err != nil {
				s.err = context.DeadlineExceeded
			}
			stopSetup()
			if s.err != nil {
				setupFailure(event, s.err)
				continue
			}
			log.Print("Loxone setup OK")
			event("driver_setup_change", M{"event_type": "STOP", "state": "OK"})
		case m := <-in:
			if m.Kind == "resp" {
				if m.Supported != nil {
					supported = m.Supported
					if link != nil && slices.Contains(supported, "webview") {
						localDashboard.attach(link, catalog)
					}
				}
				continue
			}
			d := m.Data
			result := func(code int) { resp(m.ID, "result", code, nil) }
			if m.Kind == "event" {
				switch m.Msg {
				case "abort_driver_setup":
					deadline = nil
					if setup != nil {
						stopSetup()
						setup = nil
					}
				case "disconnect", "enter_standby":
					active = false
					if link != nil && !interaction.IsZero() {
						link.report(ctx, "userinteraction/0")
					}
					interaction = time.Time{}
					closeLink()
					device("DISCONNECTED")
				case "connect", "exit_standby":
					active = true
					if setup != nil {
						continue
					}
					if link == nil {
						load(ctx)
					} else {
						device(state)
					}
				}
				continue
			}
			if m.Kind != "req" {
				continue
			}
			switch m.Msg {
			case "get_driver_metadata":
				resp(m.ID, "driver_metadata", 200, metadata)
			case "get_driver_version":
				resp(m.ID, "driver_version", 200, M{"name": "Loxone", "version": M{"api": "0.21.2", "driver": version}})
			case "get_device_state":
				device(state)
			case "setup_driver":
				if setup != nil {
					result(409)
					continue
				}
				result(200)
				event("driver_setup_change", M{"event_type": "SETUP", "state": "SETUP"})
				log.Print("Loxone setup started")
				work, stop := context.WithTimeout(ctx, setupTimeout)
				setupCtx = work
				deadline = work.Done()
				stopSetup = stop
				setup = make(chan setupResult, 1)
				if d.Setup.Pairing == "" && config.DeviceID != "" {
					candidate := config
					candidate.CoreKey = strings.TrimSpace(d.Setup.CoreKey)
					candidate.AllowLegacyHTTP = d.Setup.LegacyHTTP == "true"
					candidate.RequireTLS = d.Setup.RequireTLS == "true"
					setup <- setupResult{candidate, nil}
					continue
				}
				go func(out chan setupResult, input Setup) {
					candidate, err := input.parse()
					if err == nil {
						candidate, err = candidate.pair(work)
						if err != nil {
							err = fmt.Errorf("Pairing: %w", err)
						}
					}
					out <- setupResult{candidate, err}
				}(setup, d.Setup)
			case "get_available_entities":
				if catalog == nil {
					result(503)
					continue
				}
				list := []Entity{}
				for _, e := range catalog {
					if len(supported) > 0 && !slices.Contains(supported, e.Kind) {
						continue
					}
					if e.Kind == "webview" {
						if !slices.Contains(supported, "webview") || dashboardURL == "" {
							continue
						}
						base := dashboardURL
						if e.panel != "" || e.ID == updatesID {
							base = strings.TrimSuffix(base, "energy/") + "panel/"
						}
						e.Options = M{"url": base + e.ID}
					}
					if t := d.Filter["entity_type"]; t == nil || t == "" || t == e.Kind {
						if link != nil {
							e.Attributes = link.attributes(e)
						} else {
							e.Attributes = M{"state": "UNAVAILABLE"}
						}
						list = append(list, e)
					}
				}
				sort.Slice(list, func(i, j int) bool {
					if list[i].Area != list[j].Area {
						if list[i].Area == "" {
							return false
						}
						if list[j].Area == "" {
							return true
						}
						return list[i].Area < list[j].Area
					}
					a, b := list[i], list[j]
					if a.Kind != b.Kind {
						return a.Kind < b.Kind
					}
					if a.Class != b.Class {
						return a.Class < b.Class
					}
					if a.Name["en"] != b.Name["en"] {
						return a.Name["en"] < b.Name["en"]
					}
					return a.ID < b.ID
				})
				data := M{"available_entities": list}
				if d.Filter != nil {
					data["filter"] = d.Filter
				}
				resp(m.ID, "available_entities", 200, data)
			case "subscribe_events", "unsubscribe_events":
				ids := d.IDs
				if len(ids) == 0 {
					for id := range catalog {
						ids = append(ids, id)
					}
				}
				for _, id := range ids {
					if m.Msg == "subscribe_events" {
						subs[id] = true
					} else {
						delete(subs, id)
						delete(cache, id)
					}
				}
				result(200)
				syncStates()
			case "get_entity_states":
				if catalog == nil {
					result(503)
					continue
				}
				states := []M{}
				for _, v := range cache {
					states = append(states, v)
				}
				resp(m.ID, "entity_states", 200, states)
				syncStates()
			case "search_media":
				e := catalog[d.ID]
				if link == nil {
					result(503)
					continue
				}
				if !slices.Contains(e.Features, "search_media") {
					result(404)
					continue
				}
				scope := d.MediaID
				if scope == "" || scope == "root" {
					scope = "spotify"
				}
				page, code := link.search(ctx, e, scope, d.Query, d.Paging)
				if code != 200 {
					result(code)
				} else {
					resp(m.ID, "media_search", 200, page)
				}
			case "browse_media":
				e := catalog[d.ID]
				if link == nil {
					result(503)
					continue
				}
				if !slices.Contains(e.Features, "browse_media") {
					result(404)
					continue
				}
				page, code := link.browse(ctx, e, d.MediaID, d.Paging)
				if code != 200 {
					result(code)
				} else {
					resp(m.ID, "media_browse", 200, page)
				}
			case "entity_command":
				e, ok := catalog.resolve(d.ID)
				if !ok {
					result(404)
					continue
				}
				if !active || link == nil {
					result(503)
					continue
				}
				if d.Cmd == "play_media" && slices.Contains(e.Features, "play_media") {
					code := link.playMedia(ctx, e, d.Params)
					result(code)
					if code == 200 {
						link.mu.Lock()
						delete(link.poll, e.ID)
						link.mu.Unlock()
						link.refreshAudio(ctx, e, time.Now())
						if interaction.IsZero() {
							link.report(ctx, "userinteraction/1")
						}
						interaction = time.Now()
					}
					continue
				}
				var cmds []string
				if e.Kind == "climate" {
					link.mu.RLock()
					cmds = link.climateCommands(e, d.Cmd, d.Params)
					link.mu.RUnlock()
				} else if cmd := link.command(e, d.Cmd, d.Params); cmd != "" {
					cmds = []string{cmd}
				}
				if len(cmds) == 0 {
					result(400)
					continue
				}
				var callErr error
				for _, cmd := range cmds {
					if _, callErr = link.call(ctx, "jdev/sps/io/"+e.uuid+"/"+cmd); callErr != nil {
						break
					}
				}
				if callErr != nil {
					result(503)
					continue
				}
				result(200)
				if interaction.IsZero() {
					link.report(ctx, "userinteraction/1")
				}
				interaction = time.Now()
			default:
				result(501)
			}
		}
	}
}
func setupFailure(event func(string, M), err error) {
	reason := "OTHER"
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		reason = "TIMEOUT"
		err = errors.New("Setup timed out. Check the connection to the Miniserver.")
	case errors.Is(err, authError):
		reason = "AUTHORIZATION_ERROR"
	case errors.Is(err, offline):
		reason = "CONNECTION_REFUSED"
	}
	log.Printf("Loxone setup %s: %s", reason, err)
	event("driver_setup_change", M{"event_type": "STOP", "state": "ERROR", "error": reason, "error_message": M{"en": err.Error()}})
}

func main() {
	releases.restore(os.Getenv("UC_CONFIG_HOME"))
	host := os.Getenv("UC_INTEGRATION_INTERFACE")
	if host == "" {
		host = "127.0.0.1"
	}
	port := os.Getenv("UC_INTEGRATION_HTTP_PORT")
	if port == "" {
		port = "10091"
	}
	server := http.Server{Addr: net.JoinHostPort(host, port), Handler: http.HandlerFunc(serve), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
