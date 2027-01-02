package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gorilla/websocket"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRemote(t *testing.T) {
	t.Run("modern", func(t *testing.T) { exerciseRemote(t, true) })
	t.Run("legacy", func(t *testing.T) { exerciseRemote(t, false) })
}
func exerciseRemote(t *testing.T, modern bool) {
	dir := t.TempDir()
	t.Setenv("UC_CONFIG_HOME", dir)
	called := make(chan string, 2)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	var pairCount, interactions, challenges atomic.Int32
	ms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/jdev/sys/getPublicKey" {
			fmt.Fprintf(w, `{"LL":{"Code":200,"value":"-----BEGIN CERTIFICATE-----%s-----END CERTIFICATE-----"}}`, base64.StdEncoding.EncodeToString(der))
			return
		}
		if r.URL.Path == "/jdev/cfg/api" {
			v := "16.0.0.0"
			if modern {
				v = "17.3.11.23"
			}
			fmt.Fprintf(w, `{"LL":{"Code":"200","value":"{'snr':'123','version':'%s','local':true}"}}`, v)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/jdev/sys/fenc/") {
			if !modern {
				t.Error("unexpected HTTP token request")
			}
			k := testSession(t, key, r.URL.Query().Get("sk"))
			cmd := k.command(t, strings.TrimPrefix(r.URL.Path, "/jdev/sys/fenc/"))
			if cmd == "jdev/sys/getkey2/remote" {
				challenges.Add(1)
				k.reply(w, `{"LL":{"Code":200,"value":{"key":"0011","salt":"abc","hashAlg":"SHA256"}}}`)
			} else {
				checkJWT(t, cmd, "?method=default")
				k.reply(w, `{"LL":{"Code":"200","value":{"token":"web-token"}}}`)
			}
			return
		}
		if r.URL.Path != "/ws/rfc6455" {
			http.NotFound(w, r)
			return
		}
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var sessionKey mockKey
		packet := func(kind byte, data []byte) {
			header := []byte{3, kind, 0, 0, 0, 0, 0, 0}
			binary.LittleEndian.PutUint32(header[4:], uint32(len(data)))
			conn.WriteMessage(websocket.BinaryMessage, header)
			if len(data) > 0 {
				typ := websocket.TextMessage
				if kind > 0 {
					typ = websocket.BinaryMessage
				}
				conn.WriteMessage(typ, data)
			}
		}
		for {
			_, b, err := conn.ReadMessage()
			if err != nil {
				return
			}
			cmd := string(b)
			reply := `{"LL":{"Code":"200","value":"ok"}}`
			switch {
			case strings.HasPrefix(cmd, "jdev/sys/keyexchange/"):
				sessionKey = testSession(t, key, strings.TrimPrefix(cmd, "jdev/sys/keyexchange/"))
			case strings.HasPrefix(cmd, "jdev/sys/enc/"):
				checkWSLogin(t, sessionKey, strings.TrimPrefix(cmd, "jdev/sys/enc/"), modern)
			case cmd == "jdev/sys/getkey2/tablet":
				reply = `{"LL":{"Code":200,"value":{"key":"0011","salt":"abc","hashAlg":"SHA256"}}}`
			case cmd == "jdev/sys/getkey2/remote":
				challenges.Add(1)
				reply = `{"LL":{"Code":200,"value":{"key":"0011","salt":"abc","hashAlg":"SHA256"}}}`
			case strings.HasPrefix(cmd, "jdev/sps/apppairing/replace/denied/"):
				reply = `{"LL":{"Code":"412","value":"secret-from-server"}}`
			case strings.HasPrefix(cmd, "jdev/sps/apppairing/replace/tab/"):
				pairCount.Add(1)
				var info M
				if json.Unmarshal([]byte(strings.TrimPrefix(cmd, "jdev/sps/apppairing/replace/tab/")), &info) != nil || info["platform"] != "Linux" || info["deviceId"] == nil {
					t.Error("wrong identity")
				}
				if modern {
					reply = fmt.Sprintf(`{"uuid":"tab","username":"tablet","password":"managed-password","name":"Remote Two","room":"r","inst":"","user":"other","deviceId":"%s","model":"Remote Two","deviceState":false}`, info["deviceId"])
				} else {
					reply = `{"LL":{"Code":200,"value":{"uuid":"tab","username":"tablet","token":"managed-token"}}}`
				}
			case cmd == "data/LoxAPP3.json":
				packet(1, []byte(`{"rooms":{"r":{"name":"Sala"}},"controls":{"player":{"name":"Music","type":"AudioZoneV2","states":{"volume":"vol","playState":"play","sourceList":"00000002-0000-0000-0000000000000000"}},"room":{"name":"Climate","type":"IRoomControllerV2","states":{"tempActual":"t","tempTarget":"target","operatingMode":"mode"}},"meter":{"name":"Solar","type":"Meter","statisticV2":{"groups":[{"id":1,"mode":12,"dataPoints":[{"output":"actual"}]}]}},"efm":{"name":"Energy","type":"EFM","details":{"nodes":[{"nodeType":"Production","ctrlUuid":"meter"}]},"states":{"Ppwr":"00000001-0000-0000-0000000000000000"}},"a":{"name":"Tenda","type":"Jalousie","room":"r","states":{"position":"00000001-0000-0000-0000000000000000"}},"b":{"name":"Hidden","type":"Switch","isSecured":true},"c":{"name":"Luce","type":"LightControllerV2","subControls":{"c/AI1":{"type":"Dimmer","name":"Led"}}}}}`))
				continue
			case cmd == "jdev/sps/enablebinstatusupdate":
				payload := make([]byte, 24)
				payload[0] = 1
				binary.LittleEndian.PutUint64(payload[16:], math.Float64bits(.3))
				packet(2, payload)
				favorites := []byte(`{"getroomfavs_result":[{"items":[{"name":"Radio","slot":4}]}]}`)
				text := make([]byte, 36+(len(favorites)+3)&^3)
				text[0] = 2
				binary.LittleEndian.PutUint32(text[32:], uint32(len(favorites)))
				copy(text[36:], favorites)
				packet(3, text)
			case cmd == "jdev/sps/getStatistic/meter/raw/1700000000/1700086399/all/1":
				history := make([]byte, 12)
				binary.LittleEndian.PutUint32(history, 1700000000)
				binary.LittleEndian.PutUint64(history[4:], math.Float64bits(1.25))
				packet(1, history)
				continue
			case cmd == "keepalive":
				packet(6, nil)
				continue
			case strings.HasPrefix(cmd, "jdev/sps/io/"):
				called <- "/" + cmd
			case cmd == statusPrefix+"userinteraction/1":
				interactions.Add(1)
			case strings.HasPrefix(cmd, statusPrefix):
				if strings.Contains(cmd, "brightness") {
					t.Error("unexpected display command")
				}
			default:
				t.Error("unexpected command")
				return
			}
			packet(0, []byte(reply))
		}
	}))
	defer ms.Close()
	server := httptest.NewServer(http.HandlerFunc(serve))
	defer server.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(4 * time.Second))
	read := func(msg string) M {
		t.Helper()
		var x M
		if err := ws.ReadJSON(&x); err != nil {
			t.Fatal(err)
		}
		if x["msg"] != msg {
			t.Fatalf("expected %s, got %v", msg, x)
		}
		return x
	}
	id := 0
	request := func(msg string, data M) {
		id++
		if err := ws.WriteJSON(M{"kind": "req", "msg": msg, "id": id, "msg_data": data}); err != nil {
			t.Fatal(err)
		}
	}
	read("authentication")
	read("get_supported_entity_types")
	if err := ws.WriteJSON(M{"kind": "resp", "req_id": 1, "msg": "supported_entity_types", "code": 200, "msg_data": []string{"light", "cover", "select", "sensor", "webview", "media_player", "climate"}}); err != nil {
		t.Fatal(err)
	}
	setup := func(pw string) M {
		request("setup_driver", M{"setup_data": M{"pairing": pw}})
		read("result")
		read("driver_setup_change")
		if pw != "bad" {
			read("device_state")
			read("device_state")
		}
		return read("driver_setup_change")["msg_data"].(M)
	}
	if setup(fmt.Sprintf(`{"localUrl":"%s","serialNr":"123","uuid":"tab","username":"remote","password":"one-time-secret","token":"temporary-token"}`, ms.URL))["state"] != "OK" {
		t.Fatal("setup failed")
	}
	if status := localDashboard.connection(); status["protocol"] != "WS" || status["tls"] != "Disabled" || status["firmware"] == "" {
		t.Fatal(status)
	}
	if setup("bad")["state"] != "ERROR" {
		t.Fatal("expected auth error")
	}
	request("setup_driver", M{"setup_data": M{"pairing": fmt.Sprintf(`{"localUrl":"%s","serialNr":"123","uuid":"denied","username":"remote","token":"temporary-token"}`, ms.URL)}})
	read("result")
	read("driver_setup_change")
	failure := read("driver_setup_change")["msg_data"].(M)
	detail := failure["error_message"].(M)["en"].(string)
	if failure["error"] != "AUTHORIZATION_ERROR" || !strings.Contains(detail, "tablet registration: 412") || strings.Contains(detail, "secret-from-server") {
		t.Fatal("wrong diagnostic")
	}
	expected := "managed-token"
	if modern {
		expected = "managed-password"
	}
	stored, _ := os.ReadFile(dir + "/tablet.json")
	if strings.Contains(string(stored), "web-token") || strings.Contains(string(stored), "one-time-secret") || !strings.Contains(string(stored), expected) {
		t.Fatal("persistence")
	}
	file, err := os.Stat(dir + "/tablet.json")
	if err != nil || file.Mode().Perm() != 0600 {
		t.Fatal("config permissions")
	}
	request("get_available_entities", nil)
	list := read("available_entities")["msg_data"].(M)["available_entities"].([]any)
	for _, item := range list {
		entry := item.(M)
		if entry["entity_type"] == "webview" {
			url := entry["options"].(M)["url"].(string)
			if entry["entity_id"] == updatesID {
				if url != server.URL+"/panel/"+updatesID {
					t.Fatal(url)
				}
				continue
			}
			if url != server.URL+"/energy/lox_efm_flow" {
				t.Fatal(url)
			}
			res, err := http.Get(url + "/values")
			if err != nil {
				t.Fatal(err)
			}
			var values map[string]float64
			err = json.NewDecoder(res.Body).Decode(&values)
			res.Body.Close()
			if err != nil || values["pv"] != 0.3 {
				t.Fatal(err, values)
			}
			res, err = http.Get(url + "/history?from=1700000000&until=1700086400&period=power")
			if err != nil {
				t.Fatal(err)
			}
			var series map[string][][]point
			err = json.NewDecoder(res.Body).Decode(&series)
			res.Body.Close()
			if err != nil || len(series["pv"]) != 1 || series["pv"][0][0].Value != 1.25 {
				t.Fatal(err, series)
			}
		}
		if entry["entity_type"] == "button" && entry["attributes"].(M)["state"] != "AVAILABLE" {
			t.Fatal("missing initial button state")
		}
		if entry["entity_type"] == "cover" && entry["attributes"].(M)["position"] != 70.0 {
			t.Fatal("missing initial position")
		}
	}
	if len(list) != 11 || list[0].(M)["area"] != "Loxone" {
		t.Fatal(list)
	}
	request("browse_media", M{"entity_id": "lox_player"})
	page := read("media_browse")["msg_data"].(M)
	idMedia := page["media"].(M)["items"].([]any)[0].(M)["media_id"]
	request("entity_command", M{"entity_id": "lox_player", "cmd_id": "play_media", "params": M{"media_id": idMedia, "media_type": "music"}})
	if read("result")["code"] != 200.0 || <-called != "/jdev/sps/io/player/playZoneFav/4/force" {
		t.Fatal("play favorite")
	}
	request("subscribe_events", M{"entity_ids": []string{"lox_a"}})
	read("result")
	if read("entity_change")["msg_data"].(M)["attributes"].(M)["position"] != 70.0 {
		t.Fatal("position")
	}
	request("entity_command", M{"entity_id": "lox_a", "cmd_id": "position", "params": M{"position": 80}})
	if read("result")["code"] != 200.0 || <-called != "/jdev/sps/io/a/manualPosition/20.0000" {
		t.Fatal("command")
	}
	request("entity_command", M{"entity_id": "lox_c_AI1_on", "cmd_id": "push"})
	if read("result")["code"] != 200.0 || <-called != "/jdev/sps/io/c/AI1/on" {
		t.Fatal("circuit")
	}
	request("entity_command", M{"entity_id": "lox_player", "cmd_id": "volume", "params": M{"volume": 21}})
	if read("result")["code"] != 200.0 || <-called != "/jdev/sps/io/player/volume/21/force" {
		t.Fatal("audio command")
	}
	request("entity_command", M{"entity_id": "lox_room_climate", "cmd_id": "hvac_mode", "params": M{"hvac_mode": "HEAT", "temperature": 21.5}})
	if read("result")["code"] != 200.0 || <-called != "/jdev/sps/io/room/setOperatingMode/1" || <-called != "/jdev/sps/io/room/setComfortModeTemp/21.5" {
		t.Fatal("climate commands")
	}
	ws.Close()
	again, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	ws = again
	ws.SetReadDeadline(time.Now().Add(4 * time.Second))
	read("authentication")
	read("get_supported_entity_types")
	if err := ws.WriteJSON(M{"kind": "resp", "req_id": 1, "msg": "supported_entity_types", "code": 200, "msg_data": []string{"light", "cover", "select", "sensor", "media_player", "climate"}}); err != nil {
		t.Fatal(err)
	}
	read("device_state")
	if read("device_state")["msg_data"].(M)["state"] != "CONNECTED" {
		t.Fatal("restore")
	}
	request("get_available_entities", M{"filter": M{"entity_type": "webview"}})
	if len(read("available_entities")["msg_data"].(M)["available_entities"].([]any)) != 0 {
		t.Fatal("webview on older firmware")
	}
	if interactions.Load() != 1 {
		t.Fatal("interaction missing")
	}
	if challenges.Load() != 1 {
		t.Fatal("expected one WEB password challenge, then managed token login")
	}
	if pairCount.Load() != 1 {
		t.Fatal("pairing replayed")
	}
	if err := ws.WriteJSON(M{"kind": "event", "msg": "enter_standby"}); err != nil {
		t.Fatal(err)
	}
	read("device_state")
	request("entity_command", M{"entity_id": "lox_c_AI1_on", "cmd_id": "push"})
	if read("result")["code"] != 503.0 {
		t.Fatal("command during standby")
	}
	if err := ws.WriteJSON(M{"kind": "event", "msg": "exit_standby"}); err != nil {
		t.Fatal(err)
	}
	read("device_state")
	if read("device_state")["msg_data"].(M)["state"] != "CONNECTED" || pairCount.Load() != 1 {
		t.Fatal("wake")
	}
	if setup("")["state"] != "OK" || pairCount.Load() != 1 {
		t.Fatal("local restore")
	}
}
func TestMapping(t *testing.T) {
	if _, err := value([]byte(`{"LL":{"Code":"410"}}`)); err == nil || !strings.Contains(err.Error(), "already been used") {
		t.Fatal("reused code")
	}
	if _, err := localDial(context.Background(), "tcp", "192.0.2.1:80"); err != offline {
		t.Fatal("non-local address")
	}

	e := Entity{Kind: "light", Features: []string{"on_off", "dim"}}
	if e.command("on", M{"brightness": 128.0}) != "50" || e.command("on", M{"brightness": 256.0}) != "" || e.command("pulse", nil) != "" {
		t.Fatal("dimmer")
	}
	if _, err := value([]byte(`{"LL":{"Code":403}}`)); !errors.Is(err, authError) {
		t.Fatal("embedded error accepted")
	}
	if _, err := (Setup{Pairing: `{"url":"http://localhost","user":"u","password":"p"}`}).parse(); err == nil {
		t.Fatal("classic mode accepted")
	}
}

type batteryTransport struct{}

func (batteryTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("Authorization") != "Bearer remote-key" || r.URL.Hostname() != "127.0.0.1" {
		return nil, authError
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"capacity":72,"power_supply":true,"status":"FULL"}`))}, nil
}
func TestPower(t *testing.T) {
	old := localHTTP
	localHTTP = &http.Client{Transport: batteryTransport{}}
	defer func() { localHTTP = old }()
	v, err := battery(context.Background(), "remote-key")
	if err != nil || v != "powersupply/1/72" {
		t.Fatal(v, err)
	}
}

func TestSetupTimeoutAndRetry(t *testing.T) {
	t.Setenv("UC_CONFIG_HOME", t.TempDir())
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer stalled.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serveWithTimeout(w, r, 150*time.Millisecond) }))
	defer server.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	var auth M
	if err := ws.ReadJSON(&auth); err != nil {
		t.Fatal(err)
	}
	if err := ws.ReadJSON(&auth); err != nil || auth["msg"] != "get_supported_entity_types" {
		t.Fatal(err, auth)
	}
	for i, input := range []string{fmt.Sprintf(`{"localUrl":"%s","serialNr":"123","uuid":"tab","username":"remote","password":"one-time-secret"}`, stalled.URL), "bad"} {
		if err := ws.WriteJSON(M{"kind": "req", "msg": "setup_driver", "id": i + 1, "msg_data": M{"setup_data": M{"pairing": input}}}); err != nil {
			t.Fatal(err)
		}
		for _, msg := range []string{"result", "driver_setup_change", "driver_setup_change"} {
			var got M
			if err := ws.ReadJSON(&got); err != nil {
				t.Fatal(err)
			}
			if got["msg"] != msg {
				t.Fatal(got)
			}
			if msg == "result" {
				continue
			}
			data := got["msg_data"].(M)
			if data["event_type"] == "SETUP" {
				continue
			}
			if data["event_type"] != "STOP" || data["state"] != "ERROR" || got["cat"] != "DEVICE" || data["error"] != []string{"TIMEOUT", "OTHER"}[i] {
				t.Fatal(got)
			}
			if msg, ok := data["error_message"].(M)["en"].(string); !ok || msg == "" || strings.Contains(msg, "one-time-secret") {
				t.Fatal("invalid error_message")
			}
		}
	}
}

func TestPairingReply(t *testing.T) {
	c := Config{Credentials: Credentials{UUID: "tab"}, DeviceID: "dev"}
	device := []byte(`{"deviceId":"dev","model":"Remote Two"}`)
	raw := `{"username":"fixture","password":"test","uuid":"tab","deviceId":"dev"}`
	quoted, _ := json.Marshal(raw)
	for _, wire := range []string{raw, string(quoted), `{"LL":{"Code":"200","value":` + string(quoted) + `}}`, `{"LL":{"control":"dev/sps/apppairing/replace/tab/` + string(device) + `","value":` + raw + `,"Code":200}}`} {
		got, err := c.pairingReply([]byte(wire), device)
		if err != nil || got.Username != "fixture" || got.Password != "test" {
			t.Fatal("valid response rejected", err)
		}
	}
	for _, wire := range []string{strings.Replace(raw, "tab", "wrong", 1), strings.Replace(raw, `"dev"`, `"wrong"`, 1), `{"LL":{"Code":"401","value":` + raw + `}}`, `{"code":403,"username":"fixture","password":"test","uuid":"tab"}`, `{"uuid":"tab"}`, `{"LL":`} {
		if _, err := c.pairingReply([]byte(wire), device); err == nil {
			t.Fatal("accepted invalid response")
		}
	}
}

func TestMultiRoomCatalog(t *testing.T) {
	data := []byte(`{
 "rooms":{"R-1":{"name":"Soggiorno"},"r2":{"name":"Cucina"},"r3":{"name":"Camera"}},
 "controls":{
 "one":{"room":"r1","type":"Switch","name":"Lampada","states":{"active":"ACTIVE"}},
 "two":{"room":"r2","type":"LightControllerV2","name":"Luci","states":{"value":["v1","v2"]},
 "subControls":{
 "two/AI1":{"type":"Dimmer","name":"Tavolo"},
 "two/AI2":{"type":"Switch","name":"Esterno","room":"r3"},
 "two/AI3":{"type":"Switch","name":"Protetto","isSecured":true},
 "two/AI4":{"type":"Dimmer","name":"Guasto","room":[]}
 }},
 "three":{"type":"IRoomControllerV2","name":"Clima","room":"r3","states":{"tempActual":"TEMP"}},
 "four":{"type":"Group","room":"r2","subControls":{"five":{"name":"Sensore","type":"PresenceDetector","states":{"active":"s"}}}},
 "protected":{"type":"Group","isLocked":true,"subControls":{"six":{"name":"Nascosto","type":"Switch"}}}
 }}`)
	c, err := discover(data)
	if err != nil {
		t.Fatal(err)
	}
	for id, room := range map[string]string{"lox_one": "Soggiorno", "lox_two_AI1": "Cucina", "lox_two_AI2": "Camera", "lox_two": "Cucina", "lox_three": "Camera", "lox_five": "Cucina"} {
		e := c[id]
		if e.Area != room || e.Description["en"] != room || !strings.HasPrefix(e.Name["en"], room) {
			t.Errorf("wrong room for %s: %v", id, e)
		}
	}
	for _, id := range []string{"lox_two_AI3", "lox_two_AI4", "lox_six"} {
		if _, ok := c[id]; ok {
			t.Fatal("unexpected entity", id)
		}
	}
	live := &session{states: map[string]float64{"temp": 20.5, "active": 1, "s": 0}}
	if live.attributes(c["lox_three"])["value"] != 20.5 || live.attributes(c["lox_one"])["state"] != "ON" {
		t.Fatal("wrong state mapping")
	}
}
