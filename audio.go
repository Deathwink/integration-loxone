package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only use endpoints linked to a visible zone in LoxAPP3. Never forward
// Miniserver credentials, cookies or arbitrary URLs from a browse request.
type audioServer struct {
	Host, LocalIP string
	Type          int
}
type audioZone struct{ base, player string }
type audioInfo struct {
	Title, Artist, Album, Station, CoverURL, Mode string
	Parent                                        struct{ CoverURL string }
}
type audioObject struct {
	ID, UniqueID                         json.RawMessage
	QueueID                              json.RawMessage `json:"unique_id"`
	Type                                 int
	Title, Name, Artist, Album, CoverURL string
}
type audioPage struct {
	TotalItems int
	Items      []audioObject
}

var audioID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,160}$`)

func objectID(raw json.RawMessage) string {
	var id string
	if json.Unmarshal(raw, &id) != nil {
		id = string(raw)
	}
	if !audioID.MatchString(id) {
		return ""
	}
	return id
}

func (e *Entity) configureAudio(v Control, servers map[string]audioServer) {
	var d struct {
		Server   string
		PlayerID json.RawMessage
	}
	json.Unmarshal(v.Details, &d)
	id := objectID(d.PlayerID)
	_, err := strconv.ParseUint(id, 10, 32)
	for key, server := range servers {
		if err != nil || d.Server == "" || roomKey(key) != roomKey(d.Server) {
			continue
		}
		host := strings.TrimSpace(server.Host)
		if host == "" {
			host = server.LocalIP
		}
		if !strings.Contains(host, "://") {
			host = "http://" + host
		}
		u, err := url.Parse(host)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") || strings.Trim(u.Path, "/") != "" {
			continue
		}
		port := u.Port()
		if port == "" {
			port = "7091"
		}
		name := u.Hostname()
		if ip := net.ParseIP(server.LocalIP); ip != nil && u.Scheme == "http" {
			name = ip.String()
		}
		if ip := net.ParseIP(name); ip != nil && !ip.IsPrivate() && !ip.IsLoopback() {
			continue
		}
		e.Features = append(e.Features, "search_media")
		e.zone = audioZone{u.Scheme + "://" + net.JoinHostPort(name, port), id}
		if !slices.Contains(e.Features, "media_album") {
			e.Features = append(e.Features, "media_album")
		}
		break
	}
	if e.zone.base != "" || e.refs["sourceList"] != "" {
		e.Features = append(e.Features, "browse_media", "play_media")
		e.Options = M{"stable_id_support": 0}
	}
}
func (z audioZone) get(ctx context.Context, path string) (map[string]json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", z.base+"/audio/"+path, nil)
	if err != nil {
		return nil, offline
	}
	res, err := localHTTP.Do(req)
	if err != nil {
		return nil, offline
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, offline
	}
	var data map[string]json.RawMessage
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&data) != nil || data == nil {
		return nil, protocol
	}
	for key := range data {
		if key == "error" || strings.HasSuffix(key, "_error") {
			return nil, protocol
		}
	}
	return data, nil
}
func firstAudio[T any](raw json.RawMessage) (T, bool) {
	var items []T
	if json.Unmarshal(raw, &items) == nil && len(items) > 0 {
		return items[0], true
	}
	var item T
	ok := len(raw) > 0 && raw[0] == '{' && json.Unmarshal(raw, &item) == nil
	return item, ok
}
func (z audioZone) cover(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || raw == "" || u.User != nil {
		return ""
	}
	if !u.IsAbs() && z.base != "" && u.Host == "" && u.Path != "" {
		base, _ := url.Parse(z.base + "/")
		u = base.ResolveReference(u)
	}
	if u.Hostname() != "" && (u.Scheme == "https" || u.Scheme == "http") {
		return u.String()
	}
	return ""
}

// Poll only subscribed zones, with at most one outstanding request per zone.
func (s *session) refreshAudio(ctx context.Context, e Entity, now time.Time) {
	if e.zone.base == "" {
		return
	}
	s.mu.Lock()
	if s.poll == nil {
		s.poll = map[string]time.Time{}
		s.tracks = map[string]audioInfo{}
	}
	if now.Before(s.poll[e.ID]) {
		s.mu.Unlock()
		return
	}
	s.poll[e.ID] = now.Add(10 * time.Second)
	s.mu.Unlock()
	go func() {
		data, err := e.zone.get(ctx, e.zone.player+"/status")
		info, ok := firstAudio[audioInfo](data["status_result"])
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil || !ok {
			s.poll[e.ID] = now.Add(time.Minute)
			delete(s.tracks, e.ID)
		} else {
			s.tracks[e.ID] = info
		}
		select {
		case s.dirty <- struct{}{}:
		default:
		}
	}()
}

type paging struct{ Page, Limit int }

func mediaItem(title, id string, folder bool) M {
	kind := "track"
	if folder {
		kind = "directory"
	}
	return M{"title": title, "media_id": id, "media_type": "music", "media_class": kind, "can_browse": folder, "can_play": !folder, "can_search": false}
}
func (s *session) browse(ctx context.Context, e Entity, id string, p paging) (M, int) {
	if p.Page == 0 {
		p.Page = 1
	}
	if p.Limit == 0 {
		p.Limit = 10
	}
	if p.Page < 1 || p.Page > 100000 || p.Limit < 1 || p.Limit > 100 {
		return nil, 400
	}
	offset := (p.Page - 1) * p.Limit
	if id == "" {
		id = "root"
	}
	title := "Music"
	items := []M{}
	count := -1
	s.mu.RLock()
	names, slots := s.favorites(e)
	s.mu.RUnlock()
	if id == "root" && e.zone.base != "" {
		items = []M{mediaItem("Favorites", "favorites", true), mediaItem("Queue", "queue", true), mediaItem("Music library", "folder:0", true)}
		accounts, _ := e.zone.accounts(ctx)
		for _, f := range accounts {
			key := fmt.Sprintf("service:%x", sha256.Sum256([]byte(e.ID+"\x00"+f.service+"\x00"+f.user)))
			s.mu.Lock()
			if s.folders == nil {
				s.folders = map[string]serviceFolder{}
			}
			s.folders[e.ID+"/"+key] = f
			s.mu.Unlock()
			row := mediaItem(f.title, key, true)
			row["can_search"] = f.service == "spotify"
			items = append(items, row)
		}
		radio := mediaItem("Radio", "radio", true)
		radio["can_search"] = true
		items = append(items, radio, mediaItem("Loxone Radio", "loxoneradio", true))
	} else if e.zone.base != "" && (id == "spotify" || id == "radio" || id == "loxoneradio" || id == "soundsuit" || strings.HasPrefix(id, "service:")) {
		return s.browseService(ctx, e, id, p)
	} else {
		var path, prefix, key string
		switch {
		case id == "favorites" || id == "root":
			title = "Favorites"
			if e.zone.base != "" {
				path = "cfg/getroomfavs/" + e.zone.player
				prefix = "favorite:"
				key = "getroomfavs_result"
			}
		case id == "queue":
			title = "Queue"
			path = e.zone.player + "/getqueue"
			prefix = "queue:"
			key = "getqueue_result"
		case strings.HasPrefix(id, "folder:") && audioID.MatchString(id[7:]):
			title = "Music library"
			path = "cfg/getmediafolder/" + id[7:]
			prefix = "track:"
			key = "getmediafolder_result"
		default:
			return nil, 400
		}
		if path != "" {
			if e.zone.base == "" {
				return nil, 404
			}
			data, err := e.zone.get(ctx, fmt.Sprintf("%s/%d/%d", path, offset, p.Limit))
			page, ok := firstAudio[audioPage](data[key])
			if err != nil || !ok {
				if title != "Favorites" || len(names) == 0 {
					return nil, 503
				}
			} else {
				count = page.TotalItems
				for _, item := range page.Items {
					name := item.Title
					if name == "" {
						name = item.Name
					}
					raw := item.ID
					if id == "queue" {
						raw = item.QueueID
						if len(raw) == 0 {
							raw = item.UniqueID
						}
					}
					code := objectID(raw)
					if code == "" || name == "" {
						continue
					}
					kind := prefix
					if prefix == "track:" && item.Type == 1 {
						kind = "folder:"
					}
					row := mediaItem(name, kind+code, kind == "folder:")
					if thumb := e.zone.cover(item.CoverURL); thumb != "" {
						row["thumbnail"] = thumb
					}
					if item.Artist != "" {
						row["artist"] = item.Artist
					}
					if item.Album != "" {
						row["album"] = item.Album
					}
					items = append(items, row)
					if len(items) >= p.Limit {
						break
					}
				}
				if len(items) > 0 {
					count = max(count, offset+len(items))
				}
			}
		}
		if title == "Favorites" && offset == 0 && len(items) == 0 && len(names) > 0 {
			count = -1
		}
		if count < 0 {
			for _, name := range names {
				items = append(items, mediaItem(name, fmt.Sprintf("slot:%d", slots[name]), false))
			}
		}
	}
	if count < 0 {
		count = len(items)
		items = items[min(offset, count):min(offset+p.Limit, count)]
	}
	root := mediaItem(title, id, true)
	root["items"] = items
	root["can_search"] = id == "root" && e.zone.base != ""
	return M{"media": root, "pagination": M{"page": p.Page, "limit": p.Limit, "count": count}}, 200
}
func (s *session) playMedia(ctx context.Context, e Entity, p M) int {
	id, _ := p["media_id"].(string)
	kind, code, ok := strings.Cut(id, ":")
	if !ok || !audioID.MatchString(code) || p["media_type"] != nil && p["media_type"] != "music" {
		return 400
	}
	if kind == "result" || kind == "service" {
		return s.playResult(ctx, e, id)
	}
	if kind == "slot" {
		s.mu.RLock()
		_, slots := s.favorites(e)
		s.mu.RUnlock()
		for name, n := range slots {
			if strconv.Itoa(n) == code {
				cmd := s.command(e, "select_source", M{"source": name})
				if cmd == "" {
					return 400
				}
				if _, err := s.call(ctx, "jdev/sps/io/"+e.uuid+"/"+cmd); err != nil {
					return 503
				}
				return 200
			}
		}
		return 404
	}
	action := map[string]string{"queue": "queue/play/", "favorite": "roomfav/play/", "track": "library/play/"}[kind]
	if action == "" || e.zone.base == "" {
		return 400
	}
	if _, err := e.zone.get(ctx, e.zone.player+"/"+action+code); err != nil {
		return 503
	}
	return 200
}
