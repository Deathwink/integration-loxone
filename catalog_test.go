package main

import (
	"encoding/binary"
	"testing"
)

func TestSensorClasses(t *testing.T) {
	c, err := discover([]byte(`{"cats":{"l":{"name":"Illuminazione"}},"controls":{
 "a":{"name":"Ambiente","type":"InfoOnlyAnalog","details":{"format":"%.1f°"},"states":{"value":"t"}},
 "b":{"name":"Umidità bagno","type":"InfoOnlyAnalog","details":{"format":"%.0f%%"}},
 "c":{"name":"Tenda","type":"InfoOnlyAnalog","details":{"format":"%.0f%%"}},
 "d":{"name":"Potenza","type":"InfoOnlyAnalog","details":{"format":"%.3fkW"}},
 "e":{"name":"Porta","type":"InfoOnlyDigital","states":{"active":"open"}},
 "f":{"name":"Tavolo","type":"Switch","cat":"l"},
 "g":{"name":"Presa","type":"Switch"},
 "h":{"name":"Batteria","type":"InfoOnlyAnalog","details":{"unit":"%"}},
 "i":{"name":"Temperatura","type":"InfoOnlyAnalog","details":{"format":"%.1f °F"}}
 }}`))
	if err != nil || len(c) != 9 {
		t.Fatal(err, c)
	}
	for id, class := range map[string]string{"a": "temperature", "b": "humidity", "c": "custom", "d": "power", "e": "binary", "h": "battery", "i": "temperature"} {
		if c["lox_"+id].Class != class {
			t.Error(id, c["lox_"+id])
		}
	}
	s := session{states: map[string]float64{"t": 22.3, "open": 1}}
	if c["lox_f"].Kind != "light" || c["lox_g"].Kind != "switch" || c["lox_i"].Options["native_unit"] != "°F" || c["lox_a"].Options["decimals"] != 1 || c["lox_b"].Options["decimals"] != 0 || c["lox_d"].unit != "kW" {
		t.Error(c)
	}
	if s.attributes(c["lox_a"])["unit"] != "°C" || s.attributes(c["lox_e"])["value"] != "on" || s.attributes(c["lox_e"])["unit"] != "door" {
		t.Error("wrong sensor attributes")
	}
}

func TestLightingCatalog(t *testing.T) {
	c, err := discover([]byte(`{"controls":{"lc":{"type":"LightControllerV2","name":"Binario",
 "states":{"moodList":"00000001-0000-0000-0000000000000000","activeMoods":"00000002-0000-0000-0000000000000000"},
 "subControls":{
 "lc/AI1":{"type":"Dimmer","name":"Salone","states":{"position":"level"}},
 "lc/AI2":{"type":"ColorPickerV2","name":"LED","details":{"pickerType":"RGBW"},"states":{"color":"00000003-0000-0000-0000000000000000"}},
 "lc/AI3":{"type":"Switch","name":"Tavolo","states":{"active":"on"}}
 }}}}`))
	if err != nil || len(c) != 4 {
		t.Fatal(c, err)
	}
	s := session{states: map[string]float64{"level": 50, "on": 1}}
	s.watchTexts(c)
	var frame []byte
	for i, v := range []string{`[{"id":1,"name":"Cinema"},{"id":2,"name":"Cinema"},{"name":"Invalid"}]`, "[2]", "hsv(100,60,40)", "ignored"} {
		block := make([]byte, 36+(len(v)+3)&^3)
		block[0] = byte(i + 1)
		binary.LittleEndian.PutUint32(block[32:], uint32(len(v)))
		copy(block[36:], v)
		frame = append(frame, block...)
	}
	s.readTexts(append(frame, frame[:37]...))
	scene, dim, rgb, sw := c["lox_lc"], c["lox_lc_AI1"], c["lox_lc_AI2"], c["lox_lc_AI3"]
	if len(s.texts) != 3 || scene.Kind != "select" || s.attributes(scene)["current_option"] != "Cinema (2)" || s.command(scene, "select_option", M{"option": "Cinema"}) != "changeTo/1" || s.command(scene, "select_next", nil) != "changeTo/778" || s.command(scene, "select_option", M{"option": "plus"}) != "" {
		t.Error(s.attributes(scene))
	}
	if sw.Kind != "light" || s.command(sw, "on", M{"brightness": 100.0}) != "" || s.attributes(sw)["brightness"] != nil || s.attributes(dim)["brightness"] != 128.0 || s.command(dim, "on", M{"brightness": 255.0}) != "100" {
		t.Error(dim, sw)
	}
	if s.attributes(rgb)["brightness"] != 102.0 || s.command(rgb, "on", M{"brightness": 128.0}) != "hsv(100,60,50)" || s.command(rgb, "on", M{"color_temperature": 100.0}) != "temp(40,2700)" || s.command(rgb, "on", M{"hue": 361.0}) != "" {
		t.Error(s.attributes(rgb))
	}
	for id, cmd := range map[string]string{"lox_lc_AI1_off": "off", "lox_lc_previous": "minus", "lox_lc_off": "changeTo/778"} {
		if e, ok := c.resolve(id); !ok || s.command(e, "push", nil) != cmd {
			t.Error(id)
		}
	}
}
