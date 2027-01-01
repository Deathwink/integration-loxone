package main

import (
	"context"
	_ "embed"
	"encoding/json"

	"net/http"
	"strconv"
	"strings"
	"time"
)

//go:embed intercom.html
var intercomPage []byte

type panelInput struct {
	Action, ID, Label string
	Index             int
}

func (d *dashboard) panel(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/panel/")
	d.RLock()
	s, e := d.link, d.items[id]

	d.RUnlock()
	if s == nil || e.panel == "" {
		http.Error(w, "Unavailable", 503)
		return
	}
	if r.Method == "GET" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(intercomPage)
		return
	}
	var in panelInput
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&in) != nil {
		w.WriteHeader(400)
		return
	}
	var out M
	code := 400
	if in.Action == "live" {
		s.liveCamera(w, r, e)
		return
	}
	if e.panel == "intercom" {
		state := s.bellState(e)
		if in.Action == "state" {
			out, code = state, 200
		} else {
			cmd := bellCommand(e, state, in)
			if cmd == "" {
				w.WriteHeader(409)
				return
			}
			data := s.panelRequest(r.Context(), cmd)
			if in.Action == "image" {
				if http.DetectContentType(data) != "image/jpeg" {
					w.WriteHeader(404)
					return
				}
				w.Header().Set("Content-Type", "image/jpeg")
				w.Write(data)
				return
			}
			code = 502
			if _, err := value(data); err == nil {
				code = 200
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if code == 200 {
		json.NewEncoder(w).Encode(out)
	}
}

func (s *session) bellState(e Entity) M {
	s.mu.RLock()
	defer s.mu.RUnlock()
	state := M{"name": e.Name["en"]}
	if bell, ok := s.states[e.pos]; ok {
		state["ringing"] = bell == 1
	}
	if muted, ok := s.states[e.refs["muted"]]; ok && e.refs["muted"] != "" {
		state["muted"] = muted == 1
	}
	var answers []string
	if e.refs["answers"] != "" && json.Unmarshal([]byte(s.texts[e.refs["answers"]]), &answers) == nil {
		state["answers"] = answers
	}
	latest := ""
	for _, stamp := range strings.Split(s.texts[e.refs["lastBellEvents"]]+"|"+s.texts[e.refs["lastBellTimestamp"]], "|") {
		if _, err := time.Parse("20060102150405", stamp); err == nil && stamp > latest {
			latest = stamp
		}
	}
	if latest != "" {
		state["snapshot"] = latest
	}
	return state
}

func bellCommand(e Entity, state M, in panelInput) string {
	if !validID.MatchString(e.uuid) {
		return ""
	}
	base := "jdev/sps/io/" + e.uuid + "/"
	switch in.Action {
	case "image":
		if stamp, ok := state["snapshot"].(string); ok && stamp == in.ID {
			return "camimage/" + e.uuid + "/" + stamp
		}
	case "dismiss":
		if state["ringing"] == true {
			return base + "answer"
		}
	case "reply":
		answers, _ := state["answers"].([]string)
		if state["ringing"] == true && in.Index >= 0 && in.Index < len(answers) && in.Label != "" && in.Label == answers[in.Index] {
			return base + "playTts/" + strconv.Itoa(in.Index)
		}
	case "mute":
		if state["muted"] == false {
			return base + "mute/1"
		}
	case "unmute":
		if state["muted"] == true {
			return base + "mute/0"
		}
	}
	return ""
}

// Use the same serialized Miniserver request queue as statistics.
func (s *session) panelRequest(parent context.Context, cmd string) []byte {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	req := historyRequest{s, cmd, make(chan []byte, 1), ctx}
	select {
	case s.history <- req:
	case <-ctx.Done():
		return nil
	case <-s.done:
		return nil
	}
	select {
	case data := <-req.reply:
		return data
	case <-ctx.Done():
		return nil
	case <-s.done:
		return nil
	}
}
