package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestOneDecimal(t *testing.T) {
	c, err := discover([]byte(`{"controls":{
 "a":{"type":"InfoOnlyAnalog","name":"Temperature","details":{"format":"%.3f°C"},"states":{"value":"t"}},
 "b":{"type":"IRoomControllerV2","name":"Climate","states":{"tempActual":"t","tempTarget":"set"}}
 }}`))
	if err != nil {
		t.Fatal(err)
	}
	s := session{states: map[string]float64{"t": 21.768, "set": 22.049}}
	a := c["lox_a"]
	b := s.attributes(c["lox_b_climate"])
	if a.Options["decimals"] != 1 || s.attributes(a)["value"] != 21.8 || b["current_temperature"] != 21.8 || b["target_temperature"] != 22.0 {
		t.Fatal(a, b)
	}
	if oneDecimal(-1.26) != -1.3 {
		t.Fatal("negative temperature")
	}
}

func TestAudioResources(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected credentials")
		}
		switch r.URL.Path {
		case "/audio/cfg/getservices":
			fmt.Fprint(w, `{"getservices_result":[]}`)
		case "/audio/7/status":
			fmt.Fprint(w, `{"status_result":[{"title":"Arrival","artist":"Band","album":"Morning","coverurl":"/imgcache/art.jpg","mode":"play"}]}`)
		case "/audio/cfg/getroomfavs/7/0/10":
			fmt.Fprint(w, `{"getroomfavs_result":[{"totalitems":1,"items":[{"id":26,"name":"Radio"}]}]}`)
		case "/audio/7/getqueue/0/10":
			fmt.Fprint(w, `{"getqueue_result":[{"totalitems":1,"items":[{"unique_id":"abcd","title":"Arrival"}]}]}`)
		case "/audio/cfg/getmediafolder/0/0/10":
			fmt.Fprint(w, `{"getmediafolder_result":[{"totalitems":1,"items":[{"id":231,"type":1,"name":"Albums"}]}]}`)
		case "/audio/cfg/getmediafolder/231/0/10":
			fmt.Fprint(w, `{"getmediafolder_result":[{"totalitems":1,"items":[{"id":"4","type":2,"name":"Song"}]}]}`)
		case "/audio/7/library/play/4", "/audio/7/queue/play/abcd", "/audio/7/roomfav/play/26":
			fmt.Fprint(w, `{"play_result":"ok"}`)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	data := fmt.Sprintf(`{"mediaServer":{"server":{"type":2,"host":"%s"}},"controls":{"zone":{"name":"Room","type":"AudioZoneV2","details":{"server":"server","playerid":7}}}}`, server.URL)
	c, err := discover([]byte(data))
	e := c["lox_zone"]
	if err != nil || !slices.Contains(e.Features, "browse_media") {
		t.Fatal(err, e)
	}
	s := &session{dirty: make(chan struct{}, 1)}
	ctx := context.Background()
	s.refreshAudio(ctx, e, time.Now())
	select {
	case <-s.dirty:
	case <-time.After(4 * time.Second):
		t.Fatal("poll timeout")
	}
	attrs := s.attributes(e)
	if attrs["media_image_url"] != server.URL+"/imgcache/art.jpg" || attrs["media_title"] != "Arrival" || attrs["media_album"] != "Morning" || attrs["state"] != "PLAYING" {
		t.Fatal("missing cover metadata")
	}
	for key, want := range map[string]string{"root": "favorites", "queue": "queue:abcd", "favorites": "favorite:26", "folder:0": "folder:231", "folder:231": "track:4"} {
		page, code := s.browse(ctx, e, key, paging{})
		if code != 200 {
			t.Fatal(code)
		}
		items := page["media"].(M)["items"].([]M)
		if len(items) == 0 || items[0]["media_id"] != want {
			t.Fatal(items)
		}
		if items[0]["can_play"] == true && s.playMedia(ctx, e, items[0]) != 200 {
			t.Fatal(want)
		}
	}
	if s.playMedia(ctx, e, M{"media_id": "track:../play"}) != 400 {
		t.Fatal("invalid id")
	}
	if _, code := s.browse(ctx, e, "folder:../other", paging{}); code != 400 {
		t.Fatal(code)
	}
	server.Close()
	if _, code := s.browse(ctx, e, "queue", paging{}); code != 503 || s.command(e, "previous", nil) != "prev" {
		t.Fatal("offline fallback")
	}
}

func TestStatistics(t *testing.T) {
	c, err := discover([]byte(`{"controls":{
 "g":{"type":"Meter","name":"Grid","states":{"actual":"v"},"details":{"actualFormat":"%.0fW","totalFormat":"%.2fkWh"},"statisticV2":{"groups":[{"id":1,"mode":10,"dataPoints":[{"output":"actual"}]},{"id":"2","mode":11,"accumulated":true,"dataPoints":[{"output":"total"},{"output":"totalNeg"}]}]}},
 "m":{"type":"EFM","name":"Flow","details":{"nodes":[{"nodeType":"Grid","ctrlUuid":"g"}]}}
 }}`))
	if err != nil {
		t.Fatal(err)
	}
	e := c["lox_m_flow"]
	if len(e.flow.stats) != 2 {
		t.Fatal(e.flow)
	}
	s := &session{history: make(chan historyRequest)}
	var d dashboard
	d.attach(s, c)
	for _, period := range []string{"power", "day"} {
		req := httptest.NewRequest("GET", "http://127.0.0.1:10091/energy/lox_m_flow/history?period="+period+"&from=1700000000&until=1700086400", nil)
		req.RemoteAddr = "127.0.0.1:2222"
		w := httptest.NewRecorder()
		done := make(chan struct{})
		go func() { d.ServeHTTP(w, req); close(done) }()
		select {
		case query := <-s.history:
			data := make([]byte, 20)
			binary.LittleEndian.PutUint32(data, 1700000000)
			binary.LittleEndian.PutUint64(data[4:], math.Float64bits(250))
			binary.LittleEndian.PutUint64(data[12:], math.Float64bits(42))
			if period == "power" {
				if query.command != "jdev/sps/getStatistic/g/raw/1700000000/1700086399/all/1" {
					t.Fatal(query.command)
				}
				data = data[:12]
			} else if query.command != "jdev/sps/getStatistic/g/diff/1700000000/1700086399/hour/2" {
				t.Fatal(query.command)
			}
			query.reply <- data
		case <-time.After(time.Second):
			t.Fatal("no history request")
		}
		<-done
		var result map[string][][]point
		if json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result["grid"]) != 1 {
			t.Fatal(w.Body)
		}
		p := result["grid"][0][0]
		if period == "power" && p.Value != .25 || period == "day" && (p.Value != 250 || p.Negative != 42) {
			t.Fatal(p)
		}
	}
}
