package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

type searchRow struct {
	ID                                                       json.RawMessage
	AudioPath, Station, Title, Name, Artist, Album, CoverURL string
}
type searchGroup struct {
	Where, Tag string
	TotalItems int
	Items      []searchRow
}

func (s *session) search(ctx context.Context, e Entity, scope, q string, p paging) (M, int) {
	q = strings.TrimSpace(q)
	if p.Page == 0 {
		p.Page = 1
	}
	if p.Limit == 0 {
		p.Limit = 10
	}
	if e.zone.base == "" || p.Page < 1 || p.Page > 100 || p.Limit < 1 || p.Limit > 50 || q == "" || len(q) > 256 || strings.ContainsAny(q, "\r\n\x00") {
		return nil, 400
	}
	for _, part := range strings.Split(q, "/") {
		if part == ".." || part == "." {
			return nil, 400
		}
	}
	service, user, tag := "spotify", "", "track"
	if f, ok := s.folder(e.ID, scope); ok && f.node == "" && f.service == "spotify" {
		scope = "spotify"
		user = f.user
	}
	switch scope {
	case "radio":
		service, user, tag = "radio", "nouser", "station"
	case "local", "folder:0":
		service, user = "local", "local"
	case "spotify", "album", "playlist":
		if scope != "spotify" {
			tag = scope
		}
		if user == "" {
			account, status := e.zone.account(ctx, "spotify")
			user = account.user
			if status != 200 {
				return nil, status
			}
		}
	default:
		return nil, 400
	}
	start := (p.Page - 1) * p.Limit
	endpoint := service + "/" + encodeUser(user) + "/"
	data, err := e.zone.get(ctx, fmt.Sprintf("cfg/search/%s%s/%s/%d/%d", endpoint, tag, encodeUser(q), start, p.Limit))
	if err != nil {
		return nil, 503
	}
	raw := data["search_result"]
	if raw == nil {
		raw = data["search_reply_result"]
	}
	result, ok := firstAudio[struct{ Results []searchGroup }](raw)
	if !ok || result.Results == nil {
		return nil, 502
	}
	rows := []M{}
	count := 0
	commands := map[string]string{}
	for _, group := range result.Results {
		if group.Where != "" && group.Where != service || group.Tag != "" && group.Tag != tag {
			continue
		}
		count = group.TotalItems
		for _, item := range group.Items {
			if len(rows) >= p.Limit {
				break
			}
			title := item.Title
			if title == "" {
				title = item.Name
			}
			if title == "" {
				continue
			}
			path := item.AudioPath
			var action string
			switch service {
			case "local":
				id := path
				if id == "" {
					id = objectID(item.ID)
				}
				if id == "." || id == ".." || len(id) > 1024 || strings.ContainsAny(id, "\r\n") {
					continue
				}
				if id == "" || id == "null" {
					continue
				}
				action = "library/play/" + encodeUser(id)
			case "spotify":
				if path == "" && objectID(item.ID) != "" && objectID(item.ID) != "null" {
					path = "spotify:" + tag + ":" + objectID(item.ID)
				}
				if !validNode(path) {
					continue
				}
			case "radio":
				if path == "" {
					path = item.Station
				}
				if !radioPath(path) {
					continue
				}
			}
			if action == "" {
				if len(path) > 4096 || strings.ContainsAny(path, "\r\n") {
					continue
				}
				action = "serviceplay/" + endpoint + encodeUser(path)
			}
			var token [16]byte
			if _, err := rand.Read(token[:]); err != nil {
				return nil, 500
			}
			id := "result:" + hex.EncodeToString(token[:])
			commands[e.ID+"/"+id] = action
			row := mediaItem(title, id, false)
			if tag != "station" {
				row["media_class"] = tag
			}
			if item.Artist != "" {
				row["artist"] = item.Artist
			}
			if item.Album != "" {
				row["album"] = item.Album
			}
			if cover := e.zone.cover(item.CoverURL); cover != "" {
				row["thumbnail"] = cover
			}
			rows = append(rows, row)
		}
	}
	// Never interpret a caller-supplied media ID as an AudioServer command.
	s.mu.Lock()
	s.storeActions(commands)
	s.mu.Unlock()
	return M{"media": rows, "pagination": M{"page": p.Page, "limit": p.Limit, "count": max(count, start+len(rows))}}, 200
}

func (s *session) playResult(ctx context.Context, e Entity, id string) int {
	s.mu.RLock()
	action := s.results[e.ID+"/"+id]
	s.mu.RUnlock()
	if action == "" || e.zone.base == "" {
		return 404
	}
	data, err := e.zone.get(ctx, e.zone.player+"/"+action)
	if err != nil {
		return 503
	}
	if strings.HasPrefix(action, "serviceplay/") && data["serviceplay_result"] != nil && string(data["serviceplay_result"]) != `"ok"` {
		return 502
	}
	return 200
}

func radioPath(path string) bool {
	u, err := url.Parse(path)
	return err == nil && len(path) <= 4096 && u.User == nil && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "radioparadise" || u.Scheme == "loxoneradio" || u.Scheme == "radio" || u.Scheme == "tunein")
}

// Caller holds the session lock.
func (s *session) storeActions(commands map[string]string) {
	if s.results == nil || len(s.results)+len(commands) > 500 {
		s.results = make(map[string]string)
	}
	for key, cmd := range commands {
		s.results[key] = cmd
	}
}
