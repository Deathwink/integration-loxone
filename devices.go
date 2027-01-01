package main

import (
	"encoding/json"
	"fmt"
	"math"

	"slices"
	"strconv"
	"strings"
)

// Only retain state references used by the remote.
func (e *Entity) bind(v Control, keys ...string) {
	e.refs = map[string]string{}
	for _, k := range keys {
		if id := v.state(k); id != "" {
			e.refs[k] = id
		}
	}
}

// Caller holds the session read lock.
func (s *session) number(id string) (float64, bool) {
	n, ok := s.states[id]
	return n, id != "" && ok && !math.IsNaN(n) && !math.IsInf(n, 0)
}

func (e *Entity) climate(v Control) {
	e.Kind = "climate"
	e.ID += "_climate"
	e.bind(v, "tempActual", "tempTarget", "comfortTemperature", "operatingMode", "currentMode")
	e.Features = []string{"current_temperature"}
	if e.refs["tempTarget"] != "" || e.refs["comfortTemperature"] != "" {
		e.Features = append(e.Features, "target_temperature")
	}
	var details struct{ PossibleCapabilities *int }
	json.Unmarshal(v.Details, &details)
	if e.refs["operatingMode"] != "" {
		if details.PossibleCapabilities == nil || *details.PossibleCapabilities&1 != 0 {
			e.Features = append(e.Features, "heat")
		}
		if details.PossibleCapabilities == nil || *details.PossibleCapabilities&2 != 0 {
			e.Features = append(e.Features, "cool")
		}
	}
	e.Class = ""
	e.Options = M{"temperature_unit": "CELSIUS", "min_temperature": 10.0, "max_temperature": 30.0, "target_temperature_step": 0.5}
	if e.unit == "°F" {
		e.Options = M{"temperature_unit": "FAHRENHEIT", "min_temperature": 50.0, "max_temperature": 86.0, "target_temperature_step": 1.0}
	}
}
func (s *session) climateAttributes(e Entity) M {
	a := M{"state": "UNKNOWN"}
	if value, ok := s.number(e.pos); ok {
		a["current_temperature"] = oneDecimal(value)
	}
	if mode, ok := s.number(e.refs["operatingMode"]); ok {
		switch mode {
		case 0:
			a["state"] = "AUTO"
		case 1, 4:
			a["state"] = "HEAT"
		case 2, 5:
			a["state"] = "COOL"
		case 3:
			a["state"] = "HEAT_COOL"
		}
	}
	for _, key := range []string{"tempTarget", "comfortTemperature"} {
		if t, ok := s.number(e.refs[key]); ok {
			a["target_temperature"] = oneDecimal(t)
			break
		}
	}
	return a
}

// Preserve automatic schedules. In manual mode edit the manual target.
func (s *session) climateCommands(e Entity, cmd string, p M) []string {
	var out []string
	mode, known := s.number(e.refs["operatingMode"])
	switch cmd {
	case "hvac_mode":
		if e.refs["operatingMode"] == "" {
			return nil
		}
		switch p["hvac_mode"] {
		case "HEAT", "COOL":
			if !slices.Contains(e.Features, strings.ToLower(p["hvac_mode"].(string))) {
				return nil
			}
			manual := known && mode >= 3
			mode = 1
			if p["hvac_mode"] == "COOL" {
				mode = 2
			}
			if manual {
				mode += 3
			}
		case "AUTO":
			mode = 0
		default:
			return nil
		}
		known = true
		out = append(out, fmt.Sprintf("setOperatingMode/%.0f", mode))
		if p["temperature"] == nil {
			return out
		}
	case "target_temperature":
	default:
		return nil
	}
	t, ok := p["temperature"].(float64)
	if !ok || math.IsNaN(t) || !slices.Contains(e.Features, "target_temperature") || t < e.Options["min_temperature"].(float64) || t > e.Options["max_temperature"].(float64) {
		return nil
	}
	if !known && e.refs["operatingMode"] != "" {
		return nil
	}
	action := "setComfortModeTemp/"
	if mode >= 3 {
		action = "setManualTemperature/"
	}
	return append(out, action+strconv.FormatFloat(t, 'f', -1, 64))
}

func (e *Entity) audio(v Control) bool {
	var d struct {
		ValidOutputs *bool
		VolumeModes  int
	}
	json.Unmarshal(v.Details, &d)
	if d.ValidOutputs != nil && !*d.ValidOutputs {
		return false
	}
	e.Kind = "media_player"
	e.Class = "speaker"
	e.bind(v, "serverState", "playState", "power", "volume", "volumeStep", "maxVolume", "songName", "title", "artist", "album", "cover", "sourceList", "source", "station")
	e.modern = v.Type == "AudioZoneV2" || v.Type == "AudioPlayerGroup"
	e.pulseVolume = d.VolumeModes&2 != 0
	e.Features = []string{"play_pause", "next", "previous", "volume_up_down", "media_type", "media_title", "media_artist", "media_image_url"}
	if !e.modern && e.refs["power"] != "" {
		e.Features = append(e.Features, "on_off")
	}
	if !e.pulseVolume {
		e.Features = append(e.Features, "volume")
		if e.refs["volume"] != "" {
			e.Features = append(e.Features, "mute_toggle", "mute", "unmute")
		}
	}
	for _, pair := range [][2]string{{"album", "media_album"}, {"sourceList", "select_source"}} {
		if e.refs[pair[0]] != "" && !slices.Contains(e.Features, pair[1]) {
			e.Features = append(e.Features, pair[1])
		}
	}
	return true
}

func (s *session) favorites(e Entity) ([]string, map[string]int) {
	var doc struct {
		Groups []struct {
			Items []struct {
				Slot int
				Name string
			}
		} `json:"getroomfavs_result"`
	}
	names := []string{}
	slots := map[string]int{}
	if json.Unmarshal([]byte(s.texts[e.refs["sourceList"]]), &doc) == nil {
		for _, group := range doc.Groups {
			for _, item := range group.Items {
				name := strings.TrimSpace(item.Name)
				if name == "" || item.Slot < 1 || item.Slot > 8 {
					continue
				}
				if _, exists := slots[name]; exists {
					name += fmt.Sprintf(" (%d)", item.Slot)
				}
				slots[name] = item.Slot
				names = append(names, name)
			}
		}
	}
	return names, slots
}

func (s *session) mediaAttributes(e Entity) M {
	a := M{"state": "UNKNOWN", "media_type": "music", "media_title": e.Name["en"]}
	if server, ok := s.number(e.refs["serverState"]); ok && server != 2 {
		return M{"state": "UNAVAILABLE"}
	}
	if power, ok := s.number(e.refs["power"]); ok && power == 0 {
		a["state"] = "OFF"
	} else if play, ok := s.number(e.refs["playState"]); ok {
		switch play {
		case 0:
			a["state"] = "ON"
		case 1:
			a["state"] = "PAUSED"
		case 2:
			a["state"] = "PLAYING"
		}
	} else if ok {
		a["state"] = "ON"
	}
	if vol, ok := s.number(e.refs["volume"]); ok && !e.pulseVolume && vol >= 0 && vol <= 100 {
		a["volume"] = math.Round(vol)
		a["muted"] = vol == 0
	}
	for _, pair := range [][2]string{{"station", "media_title"}, {"title", "media_title"}, {"songName", "media_title"}, {"artist", "media_artist"}, {"album", "media_album"}} {
		if t := strings.TrimSpace(s.texts[e.refs[pair[0]]]); t != "" {
			a[pair[1]] = t
		}
	}
	track := s.tracks[e.ID]
	for _, entry := range [][2]string{{"media_title", track.Station}, {"media_title", track.Title}, {"media_artist", track.Artist}, {"media_album", track.Album}} {
		if entry[1] != "" {
			a[entry[0]] = entry[1]
		}
	}
	if e.refs["playState"] == "" && a["state"] != "OFF" {
		switch track.Mode {
		case "play", "resume":
			a["state"] = "PLAYING"
		case "pause":
			a["state"] = "PAUSED"
		case "stop":
			a["state"] = "ON"
		}
	}
	cover := ""
	for _, raw := range []string{track.CoverURL, track.Parent.CoverURL, s.texts[e.refs["cover"]]} {
		if cover = e.zone.cover(raw); cover != "" {
			break
		}
	}
	if cover != "" {
		a["media_image_url"] = cover
	} else if a["state"] == "PLAYING" {
		a["media_image_url"] = pauseGuide()
	} else {
		a["media_image_url"] = playGuide()
	}
	if _, ok := a["media_artist"]; !ok {
		label := map[string]string{"PLAYING": "Playing", "ON": "Ready", "PAUSED": "Paused", "OFF": "Off"}[a["state"].(string)]
		if label == "" {
			label = "Loxone"
		}
		if vol, ok := a["volume"].(float64); ok {
			if vol == 0 {
				label += " · Muted"
			} else {
				label += fmt.Sprintf(" · Volume %.0f%%", vol)
			}
		}
		a["media_artist"] = label
	}
	if (e.refs["album"] != "" || e.zone.base != "") && a["media_album"] == nil {
		a["media_album"] = ""
	}
	if e.refs["sourceList"] != "" {
		names, slots := s.favorites(e)
		a["source_list"] = names
		if active, ok := s.number(e.refs["source"]); ok {
			for _, n := range names {
				if float64(slots[n]) == active {
					a["source"] = n
				}
			}
		}
	}
	return a
}

func (s *session) mediaCommand(e Entity, cmd string, p M) string {
	suffix := ""
	if e.modern {
		suffix = "/force"
	}
	switch cmd {
	case "on", "off":
		if slices.Contains(e.Features, "on_off") {
			return cmd
		}
	case "play_pause":
		if power, ok := s.number(e.refs["power"]); ok && power == 0 {
			return "play"
		}
		if play, ok := s.number(e.refs["playState"]); ok && play == 2 || !ok && (s.tracks[e.ID].Mode == "play" || s.tracks[e.ID].Mode == "resume") {
			return "pause"
		}
		return "play"
	case "play", "pause", "next":
		return cmd
	case "previous":
		return "prev"
	case "mute", "unmute", "mute_toggle":
		vol, ok := s.number(e.refs["volume"])
		if !ok || e.pulseVolume || vol < 0 || vol > 100 {
			return ""
		}
		if cmd == "mute" || cmd == "mute_toggle" && vol > 0 {
			if vol > 0 {
				if s.restoreVolume == nil {
					s.restoreVolume = map[string]float64{}
				}
				s.restoreVolume[e.ID] = math.Round(vol)
			}
			return "volume/0" + suffix
		}
		if vol != 0 || s.restoreVolume[e.ID] <= 0 {
			return ""
		}
		return s.mediaCommand(e, "volume", M{"volume": s.restoreVolume[e.ID]})
	case "volume":
		vol, ok := p["volume"].(float64)
		if !ok || e.pulseVolume || vol < 0 || vol > 100 || math.Trunc(vol) != vol {
			return ""
		}
		if limit, ok := s.number(e.refs["maxVolume"]); ok && vol > limit {
			return ""
		}
		return fmt.Sprintf("volume/%.0f%s", vol, suffix)
	case "volume_up", "volume_down":
		if e.pulseVolume {
			if cmd == "volume_up" {
				return "volup"
			}
			return "voldown"
		}
		step, ok := s.number(e.refs["volumeStep"])
		if !ok || step < 1 || step > 100 {
			step = 1
		}
		if cmd == "volume_down" {
			step = -step
		}
		return fmt.Sprintf("volume/%+.0f", step)
	case "select_source":
		name, _ := p["source"].(string)
		_, slots := s.favorites(e)
		if n, ok := slots[name]; ok {
			return fmt.Sprintf("playZoneFav/%d%s", n, suffix)
		}
	}
	return ""
}
