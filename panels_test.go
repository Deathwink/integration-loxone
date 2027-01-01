package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMusicSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected credentials")
		}
		switch r.URL.EscapedPath() {
		case "/audio/cfg/getservices":
			fmt.Fprint(w, `{"getservices_result":[{"cmd":"spotify","id":"other"},{"cmd":"spotify","id":"zone@example.com","asdefault":[7]}]}`)
		case "/audio/cfg/search/spotify/zone%40example.com/track/AC%2FDC%20%26%20friends/10/10":
			fmt.Fprint(w, `{"search_result":[{"results":[{"where":"spotify","tag":"track","totalitems":11,"items":[{"name":"Song","audiopath":"spotify:track:abc"}]}]}]}`)
		case "/audio/cfg/search/radio/nouser/station/AC%2FDC%20%26%20friends/10/10":
			fmt.Fprint(w, `{"search_reply_result":[{"results":[{"where":"radio","items":[{"title":"Jazz","audiopath":"https://radio.example/live"}]}]}]}`)
		case "/audio/cfg/search/local/local/track/AC%2FDC%20%26%20friends/10/10":
			fmt.Fprint(w, `{"search_result":[{"results":[{"items":[{"name":"Song","id":9,"audiopath":"42"}]}]}]}`)
		case "/audio/7/serviceplay/spotify/zone%40example.com/spotify%3Atrack%3Aabc", "/audio/7/serviceplay/radio/nouser/https%3A%2F%2Fradio.example%2Flive", "/audio/7/library/play/42":
			fmt.Fprint(w, `{"serviceplay_result":"ok"}`)
		default:
			t.Error(r.URL.EscapedPath())
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	s := &session{}
	c, err := discover([]byte(fmt.Sprintf(`{"mediaServer":{"s":{"type":2,"host":"%s"}},"controls":{"z":{"name":"Room","type":"AudioZoneV2","details":{"server":"s","playerid":7}}}}`, srv.URL)))
	if err != nil || c["lox_z_search"].Kind != "" {
		t.Fatal(err, c)
	}
	e := c["lox_z"]
	ctx := context.Background()
	for _, scope := range []string{"spotify", "radio", "local"} {
		page, code := s.search(ctx, e, scope, "AC/DC & friends", paging{Page: 2})
		b, _ := json.Marshal(page)
		if code != 200 || strings.Contains(string(b), "zone@example") || len(page["media"].([]M)) != 1 {
			t.Fatal(code, string(b))
		}
		item := page["media"].([]M)[0]
		if s.playMedia(ctx, e, item) != 200 {
			t.Fatal(scope, item)
		}
		wrong := e
		wrong.ID = "other"
		if s.playMedia(ctx, wrong, item) != 404 {
			t.Fatal("cross-zone playback")
		}
	}
	if s.playMedia(ctx, e, M{"media_id": "result:unknown"}) != 404 {
		t.Fatal("forged playback")
	}
	if _, code := s.search(ctx, e, "spotify", "../status", paging{}); code != 400 {
		t.Fatal(code)
	}
}

func TestIntercomPanels(t *testing.T) {
	c, err := discover([]byte(`{"controls":{
 "a":{"type":"Intercom","name":"SIP","states":{"bell":"b","lastBellEvents":"ev"}},
 "v":{"type":"IntercomV2","name":"Entry","states":{"bell":"b","answers":"tts","muted":"m"}},
 "l":{"type":"Intercom","name":"Locked","isLocked":true,"states":{"bell":"b"}}}}`))
	if err != nil || len(c) != 6 {
		t.Fatal(err, c)
	}
	s := &session{states: map[string]float64{"b": 1, "m": 0}, history: make(chan historyRequest, 1)}
	s.watchTexts(c)
	if len(s.texts) != 2 {
		t.Fatal(s.texts)
	}
	s.texts["ev"] = "20270101010101|bad|20270101010202"
	s.texts["tts"] = `["Hello","One minute"]`
	if s.attributes(c["lox_a"])["value"] != "on" || s.command(c["lox_v_dismiss"], "push", nil) != "answer" {
		t.Fatal("bell controls")
	}
	v := c["lox_v_intercom"]
	state := s.bellState(v)
	if bellCommand(v, state, panelInput{Action: "reply", Index: 1, Label: "One minute"}) != "jdev/sps/io/v/playTts/1" || bellCommand(v, state, panelInput{Action: "reply", Index: 0, Label: "Wrong"}) != "" || bellCommand(v, state, panelInput{Action: "mute"}) != "jdev/sps/io/v/mute/1" {
		t.Fatal(state)
	}
	d := &dashboard{}
	d.attach(s, c)
	post := func(origin, body string) int {
		r := httptest.NewRequest("POST", "http://127.0.0.1:10091/panel/lox_a_intercom", strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:9876"
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Loxone", "1")
		w := httptest.NewRecorder()
		d.ServeHTTP(w, r)
		return w.Code
	}
	const home = "http://127.0.0.1:10091"
	if post("https://example.com", `{"action":"dismiss"}`) != 403 || post(home, `{"action":"unlock"}`) != 409 || post(home, `{"action":"image","id":"../x"}`) != 409 {
		t.Fatal("unauthorized action")
	}
	go func() {
		req := <-s.history
		if req.command != "camimage/a/20270101010202" {
			t.Error(req.command)
		}
		req.reply <- []byte{255, 216, 255}
	}()
	if post(home, `{"action":"image","id":"20270101010202"}`) != 200 {
		t.Fatal("snapshot")
	}
}
