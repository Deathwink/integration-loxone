package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNativeServices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/audio/cfg/getservices":
			fmt.Fprint(w, `{"getservices_result":[{"cmd":"spotify","name":"Spotify","user":"Youtube","provider":"youtube","id":"me"},{"cmd":"spotify","name":"Music","user":"Family","id":"family","asdefault":[7]},{"cmd":"soundsuit","id":"sound"}]}`)
		case "/audio/cfg/getservicefolder/loxoneradio/noUser/root/0/10":
			fmt.Fprint(w, `{"getservicefolder_result":[{"items":[]}]}`)
		case "/audio/cfg/getservicefolder/loxoneradio/noUser/start/0/10":
			fmt.Fprint(w, `{"getservicefolder_result":[{"items":[{"name":"Rock","type":2,"audiopath":"radioparadise:rock"}]}]}`)
		case "/audio/7/serviceplay/radio/nouser/radioparadise:rock":
			fmt.Fprint(w, `{"serviceplay_result":"ok"}`)
		case "/audio/cfg/getservicefolder/spotify/me/3/0/10":
			fmt.Fprint(w, `{"getservicefolder_result":[{"items":[{"name":"Mix","type":11,"id":"mix","audiopath":"youtube:playlist:mix"}]}]}`)
		case "/audio/cfg/getservicefolder/spotify/me/youtube:playlist:mix/0/10":
			fmt.Fprint(w, `{"getservicefolder_result":[{"items":[{"name":"Song","type":2,"audiopath":"youtube:track:abc"}]}]}`)
		case "/audio/cfg/getservicefolder/soundsuit/sound/moods/0/10":
			fmt.Fprint(w, `{"getservicefolder_result":[{"items":[{"name":"Mood","type":3,"audiopath":"soundsuit:1"}]}]}`)
		case "/audio/7/serviceplay/soundsuit/sound/soundsuit:1":
			fmt.Fprint(w, `{"serviceplay_result":"ok"}`)
		case "/audio/cfg/getradios":
			fmt.Fprint(w, `{"getradios_result":[{"cmd":"local","name":"TuneIn","root":"start"}]}`)
		case "/audio/cfg/getservicefolder/local/local/start/0/10":
			fmt.Fprint(w, `{"getservicefolder_result":[{"items":[]}]}`)
		case "/audio/cfg/getservicefolder/local/nouser/start/0/10":
			fmt.Fprint(w, `{"getservicefolder_result":[{"items":[{"name":"Jazz","type":2,"audiopath":"https://example.com/jazz"}]}]}`)
		case "/audio/7/serviceplay/radio/nouser/https://example.com/jazz", "/audio/7/serviceplay/spotify/me/youtube:track:abc/noshuffle", "/audio/7/serviceplay/spotify/me/youtube:playlist:mix/noshuffle":
			fmt.Fprint(w, `{"serviceplay_result":"ok"}`)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	s := &session{}
	e := Entity{ID: "room", zone: audioZone{server.URL, "7"}}
	for _, steps := range [][]string{{"Spotify - Youtube", "My playlists", "Mix", "Song"}, {"Radio", "TuneIn", "Jazz"}, {"Loxone Radio", "Rock"}, {"Soundsuit", "Stations", "Mood"}} {
		id := "root"
		for _, title := range steps {
			page, status := s.browse(context.Background(), e, id, paging{})
			if status != 200 {
				t.Fatal(id, status)
			}
			id = ""
			for _, row := range page["media"].(M)["items"].([]M) {
				if row["title"] != title {
					continue
				}
				id = row["media_id"].(string)
				if title == "Mix" || title == "Song" || title == "Jazz" || title == "Rock" || title == "Mood" {
					if row["can_play"] != true || s.playMedia(context.Background(), e, row) != 200 {
						t.Fatal(row)
					}
				}
			}
			if id == "" {
				t.Fatal(title, page)
			}
		}
	}
}

func TestLiveCamera(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="door"`)
			w.WriteHeader(401)
			return
		}
		if user, pass, ok := r.BasicAuth(); !ok || user != "camera" || pass != "test" {
			t.Error("wrong credentials")
		}
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
		fmt.Fprint(w, "--frame\r\nContent-Type: image/jpeg\r\n\r\n\xff\xd8\xff\xdaimag\xff\xd9\r\n--frame--\r\n")
	}))
	defer server.Close()
	block, _ := aes.NewCipher(make([]byte, 32))
	s := &session{cameraBlock: block, cameraIV: make([]byte, 16), cameraSalt: []byte("salt"), history: make(chan historyRequest)}
	go func() {
		req := <-s.history
		if !strings.HasPrefix(req.command, "jdev/sys/fenc/") {
			t.Error("unencrypted request")
		}
		buf := []byte(fmt.Sprintf(`{"LL":{"Code":200,"value":{"videoInfo":{"streamUrl":"%s","user":"camera","pass":"test"}}}}`, server.URL))
		buf = append(buf, make([]byte, 16-len(buf)%16)...)
		cipher.NewCBCEncrypter(block, s.cameraIV).CryptBlocks(buf, buf)
		req.reply <- []byte(base64.StdEncoding.EncodeToString(buf))
	}()
	w := httptest.NewRecorder()
	s.liveCamera(w, httptest.NewRequest("POST", "/panel/door", nil), Entity{uuid: "door"})
	data := w.Body.Bytes()
	if w.Code != 200 || len(data) != 14 || binary.BigEndian.Uint32(data) != 10 || string(data[4:]) != "\xff\xd8\xff\xdaimag\xff\xd9" {
		t.Fatal(w.Code, data)
	}
}

func TestDoorStationDigest(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 20, 20)), nil); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Digest ") {
			w.Header().Set("WWW-Authenticate", `Digest realm="Door", nonce="123456", algorithm=MD5, qop="auth"`)
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=--incorrect")
		fmt.Fprint(w, "--actual\nContent-Type: image/jpeg\n\n")
		w.Write(buf.Bytes())
	}))
	defer srv.Close()
	received := false
	cameraFrames(context.Background(), cameraInfo{srv.URL + "/live?size=small", "viewer", "test"}, func(frame []byte) error {
		received = bytes.Equal(frame, buf.Bytes())
		return nil
	})
	if !received {
		t.Fatal("missing digest camera frame")
	}
}

func TestServerServiceLabelsAndRadioRoot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/audio/cfg/getservices":
			fmt.Fprint(w, `{"getservices_result":[{"cmd":"spotify","id":"1","name":"Spotify%20-%20Youtube","user":"Youtube","provider":"youtube","configerror":true},{"cmd":"spotify","id":"2","name":"Cloud Music","user":"Office","asdefault":[7]}]}`)
		case "/audio/cfg/getservicefolder/loxoneradio/noUser/root/0/10":
			fmt.Fprint(w, `{"getservicefolder_result":[{"items":[{"name":"Rock","type":2,"audiopath":"loxoneradio:rock"}]}]}`)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	s := &session{}
	e := Entity{ID: "test", zone: audioZone{server.URL, "7"}}
	page, status := s.browse(context.Background(), e, "root", paging{})
	if status != 200 {
		t.Fatal(status)
	}
	rows := page["media"].(M)["items"].([]M)
	if len(rows) != 7 || rows[3]["title"] != "Cloud Music - Office" || rows[4]["title"] != "Spotify - Youtube" {
		t.Fatal(rows)
	}
	for i, user := range []string{"2", "1"} {
		id := rows[3+i]["media_id"].(string)
		if f, ok := s.folder(e.ID, id); !ok || f.user != user {
			t.Fatal(id, f)
		}
	}
	page, status = s.browse(context.Background(), e, "loxoneradio", paging{})
	if status != 200 || len(page["media"].(M)["items"].([]M)) != 1 {
		t.Fatal(status, page)
	}
}

func TestRadioSavedFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/audio/cfg/getroomfavs/7/0/100" {
			fmt.Fprint(w, `{"getroomfavs_result":[{"items":[{"name":"Normal","audiopath":"tunein:1"},{"name":"Lounge","audiopath":"loxoneradio:7"}]}]}`)
			return
		}
		fmt.Fprint(w, `{"getservicefolder_result":[]}`)
	}))
	defer server.Close()
	s := &session{}
	page, status := s.browse(context.Background(), Entity{ID: "test", zone: audioZone{server.URL, "7"}}, "loxoneradio", paging{})
	if status != 200 {
		t.Fatal(status)
	}
	rows := page["media"].(M)["items"].([]M)
	if len(rows) != 1 || rows[0]["title"] != "Lounge" || rows[0]["can_play"] != true {
		t.Fatal(rows)
	}
}

func TestTuneInDirectory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/audio/cfg/getradios":
			fmt.Fprint(w, `{"getradios_result":[{"cmd":"tunein","name":"TuneIn","root":"start"}]}`)
		case "/audio/cfg/getservicefolder/tunein/tunein/start/0/10":
			fmt.Fprint(w, `{"getservicefolder_result":[{"items":[{"name":"Local%20Radio","type":1,"id":"r101","audiopath":"other"}]}]}`)
		case "/audio/cfg/getservicefolder/tunein/tunein/r101/0/10":
			fmt.Fprint(w, `{"getservicefolder_result":[{"items":[{"name":"Jazz","type":2,"audiopath":"tunein:station:s42"}]}]}`)
		case "/audio/7/serviceplay/radio/nouser/tunein:station:s42":
			fmt.Fprint(w, `{"serviceplay_result":"ok"}`)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	s := &session{}
	e := Entity{ID: "room", zone: audioZone{srv.URL, "7"}}
	id := "radio"
	for _, title := range []string{"TuneIn", "Local Radio", "Jazz"} {
		page, status := s.browse(context.Background(), e, id, paging{})
		if status != 200 {
			t.Fatal(status)
		}
		rows := page["media"].(M)["items"].([]M)
		if len(rows) != 1 || rows[0]["title"] != title {
			t.Fatal(rows)
		}
		id = rows[0]["media_id"].(string)
		if title == "Jazz" && s.playMedia(context.Background(), e, rows[0]) != 200 {
			t.Fatal("play")
		}
	}
}
