package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed releases.html
var releasesPage []byte

const (
	installedID = "uc_loxone_installed"
	latestID    = "uc_loxone_latest"
	availableID = "uc_loxone_update"
	updatesID   = "uc_loxone_updates"
	releaseURL  = "https://api.github.com/repos/Deathwink/integration-loxone/releases/latest"
)

func addUpdates(c Catalog) {
	for id, name := range map[string]string{installedID: "Installed version", latestID: "Latest version", availableID: "Update available", updatesID: "Integration status"} {
		e := Entity{ID: id, Area: "Loxone", Name: map[string]string{"en": name}, Kind: "sensor", Class: "custom"}
		if id == updatesID {
			e.Kind = "webview"
			e.Class = ""
		}
		c[id] = e
	}
}

type releaseInfo struct {
	Latest  string
	Notes   string
	Checked time.Time
	Failed  bool
	Busy    bool
}
type releaseChecker struct {
	sync.Mutex
	info    releaseInfo
	path    string
	last    time.Time
	url     string
	changed chan struct{}
}

var releases = &releaseChecker{url: releaseURL, changed: make(chan struct{}, 1)}
var stable = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

func newer(v, current string) bool {
	var a, b [3]int
	if !stable.MatchString(v) || !stable.MatchString(current) {
		return false
	}
	fmt.Sscanf(v, "%d.%d.%d", &a[0], &a[1], &a[2])
	fmt.Sscanf(current, "%d.%d.%d", &b[0], &b[1], &b[2])
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func (c *releaseChecker) restore(dir string) {
	if dir == "" {
		return
	}
	c.path = filepath.Join(dir, "releases.json")
	data, err := os.ReadFile(c.path)
	var v releaseInfo
	if err == nil && json.Unmarshal(data, &v) == nil && stable.MatchString(v.Latest) && !v.Checked.After(time.Now()) {
		v.Busy = false
		if !newer(version, v.Latest) {
			c.info = v
		}
	}
}
func (c *releaseChecker) snapshot() releaseInfo {
	c.Lock()
	defer c.Unlock()
	return c.info
}

func (c *releaseChecker) attributes(id string) M {
	v := c.snapshot()
	value := v.Latest
	switch id {
	case installedID:
		value = version
	case availableID, latestID:
		if value == "" || v.Failed {
			return M{"state": "UNAVAILABLE"}
		}
		if id == availableID {
			if newer(value, version) {
				value = "Yes"
			} else {
				value = "No"
			}
		}
	default:
		return nil
	}
	return M{"state": "ON", "value": value}
}

// Never block the Miniserver event loop on DNS, TLS or GitHub.
func (c *releaseChecker) start(manual bool) {
	c.Lock()
	defer c.Unlock()
	delay := time.Hour
	if manual {
		delay = 10 * time.Second
	}
	if c.info.Busy || time.Since(c.last) < delay || !manual && !c.info.Failed && time.Since(c.info.Checked) < 24*time.Hour {
		return
	}
	c.last = time.Now()
	c.info.Busy = true
	go func() {
		v, err := fetchRelease(c.url)
		c.Lock()
		if err != nil {
			c.info.Failed = true
			c.info.Busy = false
		} else {
			c.info = v
		}
		result := c.info
		c.Unlock()
		if c.path != "" && err == nil {
			if data, err := json.Marshal(result); err == nil {
				if os.WriteFile(c.path+".tmp", data, 0600) == nil {
					os.Rename(c.path+".tmp", c.path)
				}
			}
		}
		select {
		case c.changed <- struct{}{}:
		default:
		}
	}()
}

func fetchRelease(url string) (releaseInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return releaseInfo{}, err
	}
	req.Header.Set("User-Agent", "Loxone-Remote/"+version)
	req.Header.Set("Accept", "application/vnd.github+json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return releaseInfo{}, err
	}
	defer res.Body.Close()
	var r struct {
		Tag               string `json:"tag_name"`
		Body              string
		Draft, Prerelease bool
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 512<<10)).Decode(&r) != nil || r.Draft || r.Prerelease {
		return releaseInfo{}, fmt.Errorf("invalid release response (%d)", res.StatusCode)
	}
	tag := strings.TrimPrefix(r.Tag, "v")
	if !stable.MatchString(tag) {
		return releaseInfo{}, fmt.Errorf("invalid release version")
	}
	return releaseInfo{Latest: tag, Notes: r.Body, Checked: time.Now()}, nil
}

func (c *releaseChecker) serve(w http.ResponseWriter, r *http.Request, d *dashboard) {
	if r.Method == "GET" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(releasesPage)
		return
	}
	var data struct{ Action string }
	if json.NewDecoder(io.LimitReader(r.Body, 128)).Decode(&data) != nil || (data.Action != "check" && data.Action != "status") {
		http.Error(w, "Invalid action", 400)
		return
	}
	c.start(data.Action == "check")
	v := c.snapshot()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(M{"connection": d.connection(), "installed": version, "available": newer(v.Latest, version), "release": v})
}
