package main

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

func displayText(raw string) string {
	if decoded, err := url.PathUnescape(raw); err == nil {
		raw = decoded
	}
	return strings.TrimSpace(raw)
}

// The protocol command is independent of the provider behind the account.
// Keep the server ID for commands and use only the display fields in the UI.
func (z audioZone) accounts(ctx context.Context) ([]serviceFolder, int) {
	data, err := z.get(ctx, "cfg/getservices")
	if err != nil {
		return nil, 503
	}
	var services []struct {
		Cmd, Name, User string
		ID              json.RawMessage
		AsDefault       []int
	}
	if json.Unmarshal(data["getservices_result"], &services) != nil {
		return nil, 502
	}
	var out []serviceFolder
	seen := map[string]bool{}
	for _, v := range services {
		cmd := strings.ToLower(strings.TrimSpace(v.Cmd))
		if cmd != "spotify" && cmd != "soundsuit" {
			continue
		}
		var id string
		if json.Unmarshal(v.ID, &id) != nil {
			id = objectID(v.ID)
		}
		if !validNode(id) || id == "null" || seen[cmd+"/"+id] {
			continue
		}
		seen[cmd+"/"+id] = true
		name, user := displayText(v.Name), displayText(v.User)
		if name == "" {
			name = strings.ToUpper(cmd[:1]) + cmd[1:]
		}
		if user != "" && !strings.Contains(user, "@") && !strings.Contains(strings.ToLower(name), strings.ToLower(user)) {
			if strings.Contains(strings.ToLower(user), strings.ToLower(name)) {
				name = user
			} else {
				name += " - " + user
			}
		}
		f := serviceFolder{cmd, id, "", name}
		preferred := false
		for _, player := range v.AsDefault {
			if strconv.Itoa(player) == z.player {
				preferred = true
			}
		}
		if preferred {
			out = append([]serviceFolder{f}, out...)
		} else {
			out = append(out, f)
		}
	}
	return out, 200
}

func (z audioZone) account(ctx context.Context, cmd string) (serviceFolder, int) {
	accounts, status := z.accounts(ctx)
	if status != 200 {
		return serviceFolder{}, status
	}
	for _, a := range accounts {
		if a.service == cmd {
			return a, 200
		}
	}
	return serviceFolder{}, 404
}
func (s *session) folder(zone, id string) (serviceFolder, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	f, ok := s.folders[zone+"/"+id]
	return f, ok
}
