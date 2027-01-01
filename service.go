package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

type serviceFolder struct{ service, user, node, title string }

func validNode(v string) bool {
	if v == "" || len(v) > 1024 || strings.ContainsAny(v, "\r\n\\\x00") {
		return false
	}
	for _, part := range strings.Split(v, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

func (s *session) browseService(ctx context.Context, e Entity, id string, p paging) (M, int) {
	start := (p.Page - 1) * p.Limit
	title := "Radio"
	items := []M{}
	total := 0
	folders := map[string]serviceFolder{}
	actions := map[string]string{}
	add := func(f serviceFolder, folder bool, action string) M {
		var token [16]byte
		rand.Read(token[:])
		key := hex.EncodeToString(token[:])
		if folder {
			key = "service:" + key
			folders[e.ID+"/"+key] = f
		} else {
			key = "result:" + key
		}
		row := mediaItem(f.title, key, folder)
		if action != "" {
			actions[e.ID+"/"+key] = action
			row["can_play"] = true
		}
		items = append(items, row)
		return row
	}
	f, ok := s.folder(e.ID, id)
	if id == "spotify" || id == "soundsuit" {
		var status int
		f, status = e.zone.account(ctx, id)
		if status != 200 {
			return nil, status
		}
		ok = true
	}
	account := ok && f.node == ""
	if account {
		// The iOS client builds this menu locally. The server expects the section ID.
		title = f.title
		sections := [][2]string{{"3", "My playlists"}, {"4", "Liked songs"}, {"5", "Albums"}, {"6", "Artists"}, {"7", "Podcasts"}, {"0", "Featured"}, {"1", "New releases"}, {"2", "Categories"}}
		if f.service == "soundsuit" {
			sections = [][2]string{{"moods", "Stations"}, {"schedules", "Schedules"}}
		}
		total = len(sections)
		for _, section := range sections[min(start, total):min(start+p.Limit, total)] {
			add(serviceFolder{f.service, f.user, section[0], section[1]}, true, "")
		}
	} else if id == "radio" {
		data, err := e.zone.get(ctx, "cfg/getradios")
		var providers []struct{ Name, Cmd, Root string }
		if err != nil || json.Unmarshal(data["getradios_result"], &providers) != nil {
			return nil, 503
		}
		total = len(providers)
		for _, v := range providers[min(start, total):min(start+p.Limit, total)] {
			if audioID.MatchString(v.Cmd) && validNode(v.Root) && v.Name != "" {
				// getradios uses the command as the service ID. Playback still uses nouser.
				add(serviceFolder{v.Cmd, v.Cmd, v.Root, displayText(v.Name)}, true, "")
			}
		}
	} else {
		if id == "loxoneradio" {
			f = serviceFolder{"loxoneradio", "noUser", "root", "Loxone Radio"}
		} else if !ok {
			return nil, 404
		}
		title = f.title
		radioDirectory := f.service != "spotify" && f.service != "soundsuit" && f.service != "loxoneradio"
		page, status := e.zone.loadServicePage(ctx, f, start, p.Limit)
		if radioDirectory && f.user == f.service && f.user != "nouser" && len(page.Items) == 0 && page.TotalItems == 0 {
			// Older servers accept the anonymous account only.
			legacy := f
			legacy.user = "nouser"
			if other, code := e.zone.loadServicePage(ctx, legacy, start, p.Limit); code == 200 && (len(other.Items) > 0 || status != 200) {
				f, page, status = legacy, other, code
			}
		}
		if id == "loxoneradio" && len(page.Items) == 0 && page.TotalItems == 0 {
			f.node = "start"
			page, status = e.zone.loadServicePage(ctx, f, start, p.Limit)
		}
		if status != 200 {
			return nil, status
		}
		total = max(page.TotalItems, start+len(page.Items))
		for _, v := range page.Items {
			if len(items) >= p.Limit {
				break
			}
			name := v.Title
			if name == "" {
				name = v.Name
			}
			if name == "" {
				continue
			}
			name = displayText(name)
			var node string
			if json.Unmarshal(v.ID, &node) != nil {
				node = objectID(v.ID)
			}
			folder := v.Type == 1 || v.Type == 7 || v.Type == 11 || v.Type == 12
			if folder && v.AudioPath != "" && (!radioDirectory || node == "" || node == "null") {
				node = v.AudioPath
			}
			if folder && (!validNode(node) || node == "null") {
				continue
			}
			audio := v.AudioPath
			action := ""
			if f.service == "spotify" {
				if validNode(audio) {
					action = "serviceplay/spotify/" + encodeUser(f.user) + "/" + encodeUser(audio) + "/noshuffle"
				}
			} else if f.service == "soundsuit" {
				if validNode(audio) {
					action = "serviceplay/soundsuit/" + encodeUser(f.user) + "/" + encodeUser(audio)
				}
			} else {
				if audio == "" {
					audio = v.StreamURL
				}
				if audio == "" {
					audio = v.Station
				}
				if radioPath(audio) || strings.HasPrefix(audio, "custom:station:") || (!folder && audio == v.AudioPath && validNode(audio)) {
					action = "serviceplay/radio/nouser/" + encodeUser(audio)
				}
			}
			if !folder && action == "" {
				continue
			}
			row := add(serviceFolder{f.service, f.user, node, name}, folder, action)
			if v.Artist != "" {
				row["artist"] = v.Artist
			}
			if v.Album != "" {
				row["album"] = v.Album
			}
			if cover := e.zone.cover(v.CoverURL); cover != "" {
				row["thumbnail"] = cover
			}
		}
	}
	// The app also identifies Loxone Radio stations among room favorites.
	// Retain a way to play saved stations if the station directory is empty.
	if id == "loxoneradio" && len(items) == 0 && total == 0 {
		data, err := e.zone.get(ctx, "cfg/getroomfavs/"+e.zone.player+"/0/100")
		if err == nil {
			favorites, _ := firstAudio[servicePage](data["getroomfavs_result"])
			for _, v := range favorites.Items {
				if !strings.HasPrefix(v.AudioPath, "loxoneradio") || !validNode(v.AudioPath) {
					continue
				}
				name := v.Name
				if name == "" {
					name = v.Title
				}
				if name == "" {
					continue
				}
				if total >= start && len(items) < p.Limit {
					row := add(serviceFolder{title: displayText(name)}, false, "serviceplay/radio/nouser/"+encodeUser(v.AudioPath))
					row["subtitle"] = "Saved station"
				}
				total++
			}
		}
	}
	s.mu.Lock()
	if s.folders == nil || len(s.folders)+len(folders) > 1000 {
		s.folders = map[string]serviceFolder{}
	}
	for k, v := range folders {
		s.folders[k] = v
	}
	s.storeActions(actions)
	s.mu.Unlock()
	root := mediaItem(title, id, true)
	root["items"] = items
	root["can_search"] = account && f.service == "spotify" || id == "radio"
	return M{"media": root, "pagination": M{"page": p.Page, "limit": p.Limit, "count": total}}, 200
}

type servicePage struct {
	TotalItems int
	Items      []struct {
		searchRow
		Type      int
		StreamURL string
	}
}

func (z audioZone) loadServicePage(ctx context.Context, f serviceFolder, start, limit int) (servicePage, int) {
	path := fmt.Sprintf("cfg/getservicefolder/%s/%s/%s/%d/%d", f.service, encodeUser(f.user), encodeUser(f.node), start, limit)
	data, err := z.get(ctx, path)
	if err != nil {
		return servicePage{}, 503
	}
	raw := data["getservicefolder_result"]
	page, ok := firstAudio[servicePage](raw)
	if !ok && string(raw) != "[]" {
		return servicePage{}, 502
	}
	return page, 200
}
