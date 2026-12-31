package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Keep assignments from 0.2.6 callable without advertising duplicate buttons.
func (c Catalog) resolve(id string) (Entity, bool) {
	if e, ok := c[id]; ok {
		return e, true
	}
	if e, ok := c[id+"_climate"]; ok && e.Kind == "climate" {
		return Entity{Kind: "sensor", ID: id, pos: e.pos, Class: "temperature", unit: e.unit}, true
	}
	i := strings.LastIndexByte(id, '_')
	if i < 0 {
		return Entity{}, false
	}
	base, action := id[:i], id[i+1:]
	e, ok := c[base]
	if !ok {
		return Entity{}, false
	}
	switch {
	case e.Kind == "select":
		action = map[string]string{"next": "plus", "previous": "minus", "prev": "minus", "off": "changeTo/778"}[action]
	case e.Kind == "light" && circuitID.MatchString(e.uuid) && (action == "on" || action == "off"):
	default:
		return Entity{}, false
	}
	return Entity{Kind: "button", ID: id, uuid: e.uuid, action: action}, action != ""
}

type scenes struct {
	labels   []string
	commands map[string]string
	current  string
	fallback bool
}

func (e Entity) sceneList(texts map[string]string) scenes {
	var entries []json.RawMessage
	var active []uint64
	json.Unmarshal([]byte(texts[e.moods]), &entries)
	json.Unmarshal([]byte(texts[e.pos]), &active)
	s := scenes{commands: map[string]string{}}
	seen := map[uint64]bool{}
	add := func(name, cmd string) {
		for s.commands[name] != "" {
			name += " ·"
		}
		s.labels = append(s.labels, name)
		s.commands[name] = cmd
	}
	for _, raw := range entries {
		var m struct {
			ID   *uint64
			Name string
		}
		if json.Unmarshal(raw, &m) != nil || m.ID == nil || seen[*m.ID] {
			continue
		}
		label := strings.TrimSpace(m.Name)
		if label == "" {
			continue
		}
		id := *m.ID
		seen[id] = true
		if s.commands[label] != "" {
			label += fmt.Sprintf(" (%d)", id)
		}
		add(label, fmt.Sprintf("changeTo/%d", id))
	}
	if len(s.labels) == 0 {
		s.fallback = true
		add("Previous scene", "minus")
		add("Next scene", "plus")
	}
	if !seen[778] {
		add("Turn off", "changeTo/778")
	}
	if len(active) == 1 {
		cmd := fmt.Sprintf("changeTo/%d", active[0])
		for label, v := range s.commands {
			if cmd == v {
				s.current = label
			}
		}
	}
	return s
}
func (s scenes) attributes() M {
	a := M{"state": "ON", "options": s.labels}
	if s.current != "" {
		a["current_option"] = s.current
	}
	return a
}
func (s scenes) command(cmd string, p M) string {
	n := len(s.labels)
	i := slices.Index(s.labels, s.current)
	switch cmd {
	case "select_option":
		name, _ := p["option"].(string)
		return s.commands[name]
	case "select_first":
		i = 0
	case "select_last":
		i = n - 1
	case "select_next", "select_previous":
		if i < 0 || s.fallback {
			if cmd == "select_next" {
				return "plus"
			}
			return "minus"
		}
		if cmd == "select_next" {
			i++
		} else {
			i--
		}
		if i < 0 || i >= n {
			if p["cycle"] == false {
				return ""
			}
			i = (i + n) % n
		}
	default:
		return ""
	}
	return s.commands[s.labels[i]]
}
func (s *session) command(e Entity, cmd string, p M) string {
	if e.Kind == "media_player" {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.mediaCommand(e, cmd, p)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if e.Kind == "select" {
		return e.sceneList(s.texts).command(cmd, p)
	}
	if e.color != "" && cmd == "on" && len(p) > 0 {
		return e.colorCommand(s.texts[e.pos], p)
	}
	return e.command(cmd, p)
}
