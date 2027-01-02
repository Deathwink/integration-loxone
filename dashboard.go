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
	origin := r.Header.Get("Origin")
	sameOrigin := origin == "http://"+r.Host
	panelPost := r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/panel/") && sameOrigin && r.Header.Get("X-Loxone") == "1"
	if !net.ParseIP(peer).IsLoopback() || host != "127.0.0.1" || origin != "" && !sameOrigin || r.Method != "GET" && !panelPost {
		http.Error(w, "Forbidden", 403)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src blob:; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Path == "/panel/"+updatesID {
		releases.serve(w, r, d)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/panel/") {
		d.panel(w, r)
		return
	}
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
	var payload any = values
	if r.URL.Query().Get("tree") == "1" {
		payload = M{"nodes": e.flow.liveTree(link, values), "values": values}
	}
	link.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(payload)
}
