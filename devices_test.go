package main

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestNativeDevices(t *testing.T) {
	c, err := discover([]byte(`{"controls":{
 "music":{"type":"AudioZoneV2","name":"Kitchen","states":{"volume":"vol","playState":"play","serverState":"server","volumeStep":"step"}},
 "old":{"type":"AudioZone","name":"Hall","states":{"power":"power","songName":"name","sourceList":"fav","source":"slot","cover":"url"}},
 "ext":{"type":"MediaClient","name":"Amp","details":{"volumeModes":2}},
 "disabled":{"type":"AudioZoneV2","name":"Absent","details":{"validOutputs":false}},
 "zone":{"type":"IRoomControllerV2","name":"Room","states":{"tempActual":"t","tempTarget":"set","operatingMode":"mode"}},
 "heat":{"type":"IRoomControllerV2021","name":"Bath","details":{"possibleCapabilities":1},"states":{"tempActual":"t","operatingMode":"mode","tempTarget":"set"}},
 "hidden":{"type":"IRoomController","isLocked":true,"name":"Other","states":{"tempActual":"t","tempTarget":"set"}}
 }}`))
	if err != nil || len(c) != 5 {
		t.Fatal(err, c)
	}
	s := session{states: map[string]float64{"t": 20.1, "set": 21, "mode": 0, "vol": 24, "step": 3, "play": 2, "server": 2, "slot": 4}}
	s.watchTexts(c)
	if _, ok := s.texts["name"]; !ok {
		t.Fatal("missing text subscription")
	}
	s.texts["name"] = "Track"
	s.texts["fav"] = `{"getroomfavs_result":[{"items":[{"name":"Jazz","slot":4}]}]}`
	s.texts["url"] = "https://example.org/cover.jpg"
	music, old, ext := c["lox_music"], c["lox_old"], c["lox_ext"]
	if music.Kind != "media_player" || s.attributes(music)["state"] != "PLAYING" || s.attributes(music)["volume"] != 24.0 || s.command(music, "play_pause", nil) != "pause" || s.command(music, "volume", M{"volume": 30.0}) != "volume/30/force" || s.command(music, "volume_down", nil) != "volume/-3" {
		t.Fatal(s.attributes(music))
	}
	if s.command(music, "mute", nil) != "volume/0/force" {
		t.Fatal("mute")
	}
	s.states["vol"] = 0
	if s.command(music, "unmute", nil) != "volume/24/force" || s.attributes(music)["muted"] != true {
		t.Fatal("restore volume")
	}
	if s.attributes(old)["media_title"] != "Track" || s.attributes(old)["source"] != "Jazz" || s.command(old, "select_source", M{"source": "Jazz"}) != "playZoneFav/4" || s.command(old, "volume", M{"volume": 17.0}) != "volume/17" {
		t.Fatal(s.attributes(old))
	}
	if s.command(ext, "volume_up", nil) != "volup" || s.command(ext, "volume", M{"volume": 2.0}) != "" || s.command(music, "volume", M{"volume": 101.0}) != "" || s.command(old, "select_source", M{"source": "other"}) != "" {
		t.Fatal("audio validation")
	}
	zone := c["lox_zone_climate"]
	if zone.Kind != "climate" || s.attributes(zone)["state"] != "AUTO" || s.attributes(zone)["current_temperature"] != 20.1 || s.attributes(zone)["target_temperature"] != 21.0 {
		t.Fatal(zone)
	}
	if legacy, ok := c.resolve("lox_zone"); !ok || s.attributes(legacy)["value"] != 20.1 {
		t.Fatal("legacy sensor")
	}
	if !slices.Equal(s.climateCommands(zone, "hvac_mode", M{"hvac_mode": "COOL", "temperature": 23.5}), []string{"setOperatingMode/2", "setComfortModeTemp/23.5"}) {
		t.Fatal("automatic mode")
	}
	s.states["mode"] = 4
	if !slices.Equal(s.climateCommands(zone, "target_temperature", M{"temperature": 20.5}), []string{"setManualTemperature/20.5"}) || s.attributes(zone)["state"] != "HEAT" {
		t.Fatal("manual mode")
	}
	if s.climateCommands(c["lox_heat_climate"], "hvac_mode", M{"hvac_mode": "COOL"}) != nil || s.climateCommands(zone, "hvac_mode", M{"hvac_mode": "HEAT", "temperature": 99.0}) != nil {
		t.Fatal("invalid HVAC command")
	}
}

func TestEnergyFlow(t *testing.T) {
	c, err := discover([]byte(`{"controls":{
 "a":{"type":"Meter","name":"Battery","states":{"storage":"soc","actual":"bat"}},
 "efm":{"type":"EFM","name":"Flow","details":{"actualFormat":"%.0fW","nodes":[
 {"nodeType":"Production","actualEfmState":"actual0"},{"nodeType":"Production","actualEfmState":"actual1"},{"nodeType":"Storage","ctrlUuid":"a"}]},
 "states":{"Gpwr":"grid","actual0":"p1","actual1":"p2","Ppwr":"total"}}
 }}`))
	if err != nil || len(c) != 8 {
		t.Fatal(err, c)
	}
	s := session{states: map[string]float64{"grid": -1000, "p1": 3000, "p2": 2000, "bat": -2, "soc": 70}}
	m := c["lox_efm_flow"].flow
	values := m.values(&s)
	if values["pv"] != 5 || values["home"] != 2 || values["battery"] != 2 || values["self"] != 80 || values["independent"] != 100 || values["soc"] != 70 {
		t.Fatal(values)
	}
	delete(s.states, "p1")
	if s.attributes(c["lox_efm_home"])["state"] != "UNAVAILABLE" {
		t.Fatal("partial data")
	}
	s.states["total"] = 3000
	s.states["grid"] = 1000
	s.states["bat"] = 1
	if m.values(&s)["home"] != 5 || m.values(&s)["independent"] != 80 {
		t.Fatal(m.values(&s))
	}
	var d dashboard
	d.attach(&s, c)
	check := func(peer string, code int) {
		req := httptest.NewRequest("GET", "http://127.0.0.1:10091/energy/lox_efm_flow/values", nil)
		req.RemoteAddr = peer
		w := httptest.NewRecorder()
		d.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatal(w.Code)
		}
		if code == 200 {
			var data map[string]float64
			if json.Unmarshal(w.Body.Bytes(), &data) != nil || data["home"] != 5 {
				t.Fatal(w.Body)
			}
		}
	}
	check("192.0.2.1:1212", 403)
	check("127.0.0.1:1212", 200)
	d.detach(&s)
	check("127.0.0.1:1212", 503)
}

func TestInferredMeterRoles(t *testing.T) {
	c, err := discover([]byte(`{"controls":{
 "grid":{"type":"Meter","name":"Rete","details":{"type":"bidirectional"},"states":{"actual":"g"}},
 "pv":{"type":"Meter","name":"Fotovoltaico","states":{"actual":"p"}},
 "b":{"type":"Meter","name":"Storage","isLocked":true,"details":{"type":"storage"},"states":{"actual":"b"}}
 }}`))
	if err != nil {
		t.Fatal(err)
	}
	s := session{states: map[string]float64{"g": -.2, "p": 1.2, "b": 3}}
	if s.attributes(c["lox_energy_home"])["value"] != 1.0 || c["lox_energy_battery"].Kind != "" {
		t.Fatal(c)
	}
}
