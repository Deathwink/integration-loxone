package main

import (
	_ "embed"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
)

//go:embed energy.html
var energyPage []byte

// Reuse the driver's assigned HTTP port. Never route a dashboard request
// through the integration WebSocket or return any credentials to the page.
type dashboard struct {
	sync.RWMutex
	link  *session
	items Catalog
}

var localDashboard dashboard

func (d *dashboard) attach(link *session, items Catalog) {
	d.Lock()
	defer d.Unlock()
	d.link = link
	d.items = items
}
func (d *dashboard) detach(link *session) {
	d.Lock()
	defer d.Unlock()
	if d.link == link {
		d.link = nil
		d.items = nil
	}
}
func (d *dashboard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.Host)
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	if r.Method != "GET" || !net.ParseIP(peer).IsLoopback() || host != "127.0.0.1" || r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host {
		http.Error(w, "Forbidden", 403)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	path := strings.TrimPrefix(r.URL.Path, "/energy/")
	id := strings.TrimSuffix(strings.TrimSuffix(path, "/values"), "/history")
	if !validID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	if id == path {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(energyPage)
		return
	}
	d.RLock()
	link, e := d.link, d.items[id]
	d.RUnlock()
	if link == nil || e.Kind != "webview" || e.flow == nil {
		http.Error(w, "Offline", 503)
		return
	}
	if path == id+"/history" {
		d.history(w, r, link, e.flow)
		return
	}
	link.mu.RLock()
	values := e.flow.values(link)
	link.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(values)
}
