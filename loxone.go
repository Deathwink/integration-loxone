package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type M = map[string]any
type Control struct {
	StatisticV2                                    json.RawMessage
	Name, Type, Room, UUIDAction, Cat, DefaultIcon string
	Details                                        json.RawMessage
	IsSecured, IsLocked                            bool
	States                                         map[string]json.RawMessage
	SubControls                                    map[string]json.RawMessage
}
type Entity struct {
	panel                                           string
	zone                                            audioZone
	refs                                            map[string]string
	modern, pulseVolume                             bool
	flow                                            *monitor
	metric                                          string
	ID                                              string            `json:"entity_id"`
	Kind                                            string            `json:"entity_type"`
	Name                                            map[string]string `json:"name"`
	Area                                            string            `json:"area,omitempty"`
	Features                                        []string          `json:"features,omitempty"`
	Class                                           string            `json:"device_class,omitempty"`
	Attributes                                      M                 `json:"attributes,omitempty"`
	Description                                     map[string]string `json:"description,omitempty"`
	Options                                         M                 `json:"options,omitempty"`
	uuid, action, pos, up, down, unit, moods, color string
}
type Catalog map[string]Entity

var validID = regexp.MustCompile("^[a-zA-Z0-9_-]+$")

var circuitID = regexp.MustCompile("^[a-zA-Z0-9_-]+/AI[0-9]+$")

// A control may also have non-scalar states, e.g. arrays of UUIDs.
// Only decode the state references required by this entity.
func (v Control) state(names ...string) string {
	for _, name := range names {
		var id string
		if json.Unmarshal(v.States[name], &id) == nil && id != "" {
			return strings.ToLower(id)
		}
	}
	return ""
}

func roomKey(id string) string { return strings.ToLower(strings.ReplaceAll(id, "-", "")) }

func discover(b []byte) (Catalog, error) {
	var data struct {
		MediaServer json.RawMessage
		Rooms       map[string]json.RawMessage
		Controls    map[string]json.RawMessage
		Cats        map[string]struct{ Name string }
	}
	if json.Unmarshal(b, &data) != nil || data.Controls == nil {
		return nil, errors.New("invalid structure")
	}
	var servers map[string]audioServer
	json.Unmarshal(data.MediaServer, &servers)
	rooms := map[string]string{}
	for key, raw := range data.Rooms {
		var r struct{ Name, UUID string }
		if json.Unmarshal(raw, &r) != nil || r.Name == "" {
			continue
		}
		rooms[roomKey(key)] = r.Name
		if r.UUID != "" {
			rooms[roomKey(r.UUID)] = r.Name
		}
	}
	out := Catalog{}
	meters := collectMeters(data.Controls)
	hasMonitor := false
	received, published := map[string]bool{}, map[string]bool{}
	skipped := map[string]int{}
	put := func(e Entity, room string) {
		e.Area = rooms[room]
		if room != "" {
			published[room] = true
		}
		if e.Area != "" {
			e.Description = map[string]string{"en": e.Area}
			for lang, name := range e.Name {
				if !strings.EqualFold(name, e.Area) && !strings.HasPrefix(strings.ToLower(name), strings.ToLower(e.Area)+" ") {
					e.Name[lang] = e.Area + " · " + name
				}
			}
		}
		out[e.ID] = e
	}
	var add func(string, json.RawMessage, string, string, bool)
	add = func(key string, raw json.RawMessage, parentRoom, parentName string, circuit bool) {
		var v Control
		if json.Unmarshal(raw, &v) != nil {
			skipped["invalid"]++
			return
		}
		room := roomKey(v.Room)
		if room == "" || strings.Trim(room, "0") == "" {
			room = parentRoom
		}
		if room != "" {
			received[room] = true
		}
		if v.IsSecured || v.IsLocked {
			skipped["protected"]++
			return
		}
		id := v.UUIDAction
		if id == "" {
			id = key
		}
		lighting := v.Type == "LightControllerV2" || v.Type == "LightController" || v.Type == "CentralLightController"
		for k, sub := range v.SubControls {
			add(k, sub, room, v.Name, lighting)
		}
		if v.Name == "" {
			skipped["unnamed"]++
			return
		}
		isCircuit := circuit && circuitID.MatchString(key)
		if isCircuit {
			id = key
		} else if circuit && circuitID.MatchString(id) {
			isCircuit = true
		} else if !validID.MatchString(id) {
			skipped["invalid_id"]++
			return
		}
		if isCircuit && parentName != "" && !strings.EqualFold(parentName, rooms[room]) && !strings.HasPrefix(strings.ToLower(v.Name), strings.ToLower(parentName)) {
			v.Name = parentName + " · " + v.Name
		}
		category := data.Cats[v.Cat].Name
		entityID := "lox_" + strings.ReplaceAll(id, "/", "_")
		// A top-level definition takes precedence over a nested reference.
		if _, exists := out[entityID]; exists && parentName != "" {
			return
		}
		e := Entity{ID: entityID, uuid: id, Name: map[string]string{"en": v.Name}, pos: v.state("position", "value", "active"), up: v.state("up"), down: v.state("down")}
		switch v.Type {
		case "Switch":
			e.Kind = "switch"
			if circuit || lightingName(category) || lightingName(v.DefaultIcon) || (category == "" && lightingName(v.Name)) {
				e.Kind = "light"
			}
			e.Features = []string{"on_off"}
			e.pos = v.state("active", "value", "position")
		case "Dimmer", "EIBDimmer":
			e.Kind = "light"
			e.Features = []string{"on_off", "dim"}
		case "ColorPicker", "ColorPickerV2":
			e.Kind = "light"
			e.pos = v.state("color")
			e.color = strings.ToLower(v.detail("pickerType"))
			if e.color == "" {
				e.color = "rgb"
			}
			e.Features = []string{"on_off", "dim"}
			if !strings.Contains(e.color, "lumitech") && !strings.Contains(e.color, "tunable") && e.color != "temp" {
				e.Features = append(e.Features, "color")
			}
			if strings.Contains(e.color, "lumitech") || strings.Contains(e.color, "tunable") || strings.Contains(e.color, "white") || strings.Contains(e.color, "temp") || strings.Contains(e.color, "rgbw") {
				e.Features = append(e.Features, "color_temperature")
			}
		case "Jalousie", "CentralJalousie":
			e.Kind = "cover"
			e.Class = "blind"
			e.Features = []string{"open", "close", "stop", "position"}
		case "InfoOnlyAnalog", "InfoOnlyDigital", "PresenceDetector", "MotionSensor":
			e.classifySensor(v, category)
			e.pos = v.state("value", "active", "position")
		case "AudioZoneV2", "AudioZone", "MediaClient", "AudioPlayerGroup":
			if !e.audio(v) {
				skipped["no_audio_output"]++
				return
			}
			e.configureAudio(v, servers)
		case "Intercom", "IntercomV2":
			if v.state("bell") == "" {
				return
			}
			e.Kind, e.Class, e.unit, e.pos = "sensor", "binary", "sound", v.state("bell")
			refs := map[string]string{"lastBellEvents": v.state("lastBellEvents"), "lastBellTimestamp": v.state("lastBellTimestamp")}
			if v.Type == "IntercomV2" {
				refs["answers"] = v.state("answers")
				refs["muted"] = v.state("muted")
			}
			put(Entity{ID: e.ID + "_intercom", Kind: "webview", panel: "intercom", uuid: id, pos: e.pos, refs: refs, Name: map[string]string{"en": v.Name + " · Intercom"}}, room)
			put(Entity{ID: e.ID + "_dismiss", Kind: "button", uuid: id, action: "answer", Name: map[string]string{"en": v.Name + " · Dismiss ring"}}, room)
		case "EFM", "EnergyManager2", "EnergyFlowMonitor":
			hasMonitor = true
			publishMonitor(e, newMonitor(v, meters), room, put)
			return
		case "IRoomController", "IRoomControllerV2", "IRoomControllerV2021":
			e.pos = v.state("tempActual")
			if e.pos == "" {
				skipped["no_temperature"]++
				return
			}
			e.classifySensor(v, category)
			if v.state("operatingMode", "tempTarget", "comfortTemperature") != "" {
				e.climate(v)
			} else {
				e.Name = map[string]string{"en": v.Name + " · Temperature"}
			}
		case "Pushbutton", "PushButton":
			e.Kind = "button"
			e.action = "pulse"
		case "LightControllerV2", "LightController", "CentralLightController":
			e.Kind = "select"
			e.moods = v.state("moodList")
			e.pos = v.state("activeMoods")
			e.Name = map[string]string{"en": v.Name + " · Scenes"}
		default:
			skipped["unsupported"]++
			return
		}
		put(e, room)
	}
	for k, raw := range data.Controls {
		add(k, raw, "", "", false)
	}
	if !hasMonitor && len(meters) > 0 {
		publishMonitor(Entity{ID: "lox_energy", Name: map[string]string{"en": "Energy flow"}}, inferredMonitor(meters), "", put)
	}
	log.Printf("Loxone catalog: rooms=%d control_rooms=%d exported_rooms=%d controls=%d entities=%d skipped=%v", len(data.Rooms), len(received), len(published), len(data.Controls), len(out), skipped)
	return out, nil
}

func (e Entity) command(cmd string, p M) string {
	switch e.Kind {
	case "button":
		if cmd == "push" {
			return e.action
		}
	case "switch", "light":
		if cmd == "on" && p["brightness"] != nil {
			if !slices.Contains(e.Features, "dim") {
				return ""
			}
			v, ok := p["brightness"].(float64)
			if ok && v >= 0 && v <= 255 && math.Trunc(v) == v {
				return strconv.Itoa(int(math.Round(v * 100 / 255)))
			}
			return ""
		}
		if cmd == "on" || cmd == "off" {
			return cmd
		}
	case "cover":
		if cmd == "position" {
			v, ok := p["position"].(float64)
			if ok && v >= 0 && v <= 100 && math.Trunc(v) == v {
				return fmt.Sprintf("manualPosition/%.4f", 100-v)
			}
		}
		return map[string]string{"open": "FullUp", "close": "FullDown", "stop": "stop"}[cmd]
	}
	return ""
}
func (s *session) attributes(e Entity) M {
	if e.Kind == "sensor" && strings.HasPrefix(e.ID, "uc_loxone_") {
		return releases.attributes(e.ID)
	}
	if e.Kind == "button" {
		return M{"state": "AVAILABLE"}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	bad := M{"state": "UNAVAILABLE"}
	switch e.Kind {
	case "media_player":
		return s.mediaAttributes(e)
	case "climate":
		return s.climateAttributes(e)
	case "webview":
		return M{"state": "ON"}
	}
	if e.flow != nil {
		if value, ok := e.flow.values(s)[e.metric]; ok {
			return e.measurementAttributes(value)
		}
		return bad
	}
	if e.Kind == "select" {
		return e.sceneList(s.texts).attributes()
	}
	if e.color != "" {
		return e.colorAttributes(s.texts[e.pos])
	}
	if e.Kind == "light" && e.pos == "" {
		return M{"state": "UNKNOWN"}
	}
	v, ok := s.states[e.pos]
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return bad
	}
	if e.Kind == "sensor" {
		return e.measurementAttributes(v)
	}
	if e.Kind == "cover" {
		if v < 0 || v > 1 {
			return bad
		}
		state := "OPEN"
		if v == 1 {
			state = "CLOSED"
		}
		if s.states[e.up] > 0 {
			state = "OPENING"
		} else if s.states[e.down] > 0 {
			state = "CLOSING"
		}
		return M{"state": state, "position": math.Round(100 * (1 - v))}
	}
	a := M{"state": "OFF"}
	if v > 0 {
		a["state"] = "ON"
	}
	if e.Kind == "light" && slices.Contains(e.Features, "dim") {
		a["brightness"] = math.Round(min(100, max(0, v)) * 255 / 100)
	}
	return a
}
