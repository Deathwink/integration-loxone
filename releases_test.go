package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestVersions(t *testing.T) {
	for _, tc := range []struct {
		latest, current string
		want            bool
	}{
		{"0.3.0", "0.2.19", true}, {"0.10.0", "0.9.9", true}, {"0.3.0", "0.3.0", false}, {"0.3.0", "1.0.0", false}, {"0.3.1-beta", "0.3.0", false},
	} {
		if newer(tc.latest, tc.current) != tc.want {
			t.Fatal(tc)
		}
	}
}
func TestReleaseChecks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected credentials")
		}
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `{"tag_name":"v9.1.0","body":"New controls"}`)
		case "/beta":
			fmt.Fprint(w, `{"tag_name":"v9.1.1","prerelease":true}`)
		case "/broken":
			fmt.Fprint(w, `{"tag_name":"next"}`)
		default:
			w.WriteHeader(403)
		}
	}))
	defer srv.Close()
	for _, path := range []string{"/beta", "/broken", "/error"} {
		if _, err := fetchRelease(srv.URL + path); err == nil {
			t.Fatal(path)
		}
	}
	dir := t.TempDir()
	c := &releaseChecker{url: srv.URL, changed: make(chan struct{}, 1)}
	c.restore(dir)
	if c.attributes(installedID)["value"] != version || c.attributes(latestID)["state"] != "UNAVAILABLE" {
		t.Fatal("initial values")
	}
	c.start(false)
	wait := func() {
		select {
		case <-c.changed:
		case <-time.After(3 * time.Second):
			t.Fatal("timeout")
		}
	}
	wait()
	if c.attributes(availableID)["value"] != "Yes" || c.attributes(latestID)["value"] != "9.1.0" {
		t.Fatal(c.snapshot())
	}
	cached := &releaseChecker{url: srv.URL + "/error", changed: c.changed}
	cached.restore(dir)
	cached.start(false)
	if !cached.last.IsZero() || cached.snapshot().Notes != "New controls" {
		t.Fatal("cache")
	}
	req := httptest.NewRequest("POST", "/panel/"+updatesID, strings.NewReader(`{"action":"check"}`))
	cached.serve(httptest.NewRecorder(), req, &dashboard{})
	wait()
	if !cached.snapshot().Failed || cached.snapshot().Latest != "9.1.0" || cached.attributes(availableID)["state"] != "UNAVAILABLE" {
		t.Fatal("offline")
	}
}
func TestUpdatePanel(t *testing.T) {
	for _, peer := range []string{"127.0.0.1:99", "192.0.2.1:99"} {
		r := httptest.NewRequest("GET", "http://127.0.0.1:10091/panel/"+updatesID, nil)
		r.RemoteAddr = peer
		w := httptest.NewRecorder()
		serve(w, r)
		if peer == "127.0.0.1:99" {
			if !strings.Contains(w.Body.String(), "Check for updates") {
				t.Fatal(w.Code)
			}
		} else if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
}
