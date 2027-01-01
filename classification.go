package main

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// LoxAPP3 stores a printf-style display format in details.format.
// Like loxli's unit_of, retain the suffix after the numeric conversion.
var numberFormat = regexp.MustCompile(`%[-+ 0-9]*(?:\.([0-9]+))?[fFdiuUgGeE]`)

func (v Control) detail(name string) string {
	var fields map[string]json.RawMessage
	var val string
	if json.Unmarshal(v.Details, &fields) == nil {
		json.Unmarshal(fields[name], &val)
	}
	return val
}
func (v Control) measurement() (string, M) {
	unit := v.detail("unit")
	format := v.detail("format")
	opts := M{}
	if found := numberFormat.FindStringSubmatchIndex(format); found != nil {
		if unit == "" {
			unit = strings.ReplaceAll(format[found[1]:], "%%", "%")
		}
		if found[2] >= 0 {
			if n, err := strconv.Atoi(format[found[2]:found[3]]); err == nil && n <= 6 {
				opts["decimals"] = n
			}
		}
	}
	return strings.TrimSpace(unit), opts
}

func terms(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) })
}
func containsTerm(s string, words ...string) bool {
	for _, part := range terms(s) {
		for _, w := range words {
			if part == w {
				return true
			}
		}
	}
	return false
}
func lightingName(s string) bool {
	return containsTerm(s, "luce", "luci", "illuminazione", "lampada", "lampade", "lampadario", "faretti", "faretto", "plafoniera", "light", "lights", "lighting", "lightbulb", "bulb", "licht", "beleuchtung", "lamp", "lampe", "éclairage")
}

func (e *Entity) classifySensor(v Control, category string) {
	e.Kind = "sensor"
	label := v.Name + " " + v.DefaultIcon
	if v.Type == "InfoOnlyDigital" || v.Type == "PresenceDetector" || v.Type == "MotionSensor" {
		e.Class = "binary"
		switch {
		case v.Type == "MotionSensor" || containsTerm(label, "movimento", "motion", "bewegung"):
			e.unit = "motion"
		case v.Type == "PresenceDetector" || containsTerm(label, "presenza", "presence", "occupancy", "präsenz"):
			e.unit = "occupancy"
		case containsTerm(label, "finestra", "finestre", "window", "fenster"):
			e.unit = "window"
		case containsTerm(label, "porta", "door", "tür"):
			e.unit = "door"
		}
		return
	}
	unit, opts := v.measurement()
	e.Options = opts
	e.Class = "custom"
	normalized := strings.ToLower(strings.ReplaceAll(unit, " ", ""))
	if (v.Type == "IRoomController" || v.Type == "IRoomControllerV2") && normalized != "°f" && normalized != "℉" {
		normalized = "°c"
	}
	switch normalized {
	case "°c", "℃":
		e.Class = "temperature"
		unit = "°C"
	case "°f", "℉":
		e.Class = "temperature"
		unit = "°F"
	case "w", "kw", "mw":
		e.Class = "power"
	case "wh", "kwh", "mwh":
		e.Class = "energy"
	case "v", "mv", "kv":
		e.Class = "voltage"
	case "a", "ma":
		e.Class = "current"
	case "lx", "lux":
		unit = "lx"
	case "%rh", "%ur", "%rf", "rh%", "ur%", "%r.h.", "%u.r.":
		e.Class, unit = "humidity", "%"
	case "°":
		if !containsTerm(label, "angolo", "direzione", "vento", "angle", "wind") {
			e.Class, unit = "temperature", "°C"
		}
	case "%", "":
		// A percent value alone could be a battery, shading or another reading.
		switch {
		case containsTerm(label, "umidità", "umidita", "umid", "humidity", "feuchte", "luftfeuchtigkeit", "feuchtigkeit", "humidité", "rh", "ur"):
			e.Class = "humidity"
			unit = "%"
		case containsTerm(label, "batteria", "batterie", "battery", "akku"):
			e.Class = "battery"
			unit = "%"
		case unit == "" && containsTerm(label, "temperatura", "temperature", "temp", "temperatur", "température"):
			e.Class = "temperature"
			unit = "°C"
		case containsTerm(category, "umidità", "umidita", "humidity"):
			e.Class = "humidity"
			unit = "%"
		case unit == "" && containsTerm(category, "temperature", "temperatura", "temperatur"):
			e.Class = "temperature"
			unit = "°C"
		}
	}
	if e.Class == "temperature" {
		opts["native_unit"] = unit
		opts["decimals"] = 1
	}
	if unit != "" && e.Class != "temperature" {
		opts["custom_unit"] = unit
	}
	e.unit = unit
}

func oneDecimal(v float64) float64 { return math.Round(v*10) / 10 }
func (e Entity) measurementAttributes(v float64) M {
	if e.Class == "temperature" {
		v = oneDecimal(v)
	}
	a := M{"state": "ON", "value": v}
	if e.Class == "binary" {
		a["value"] = "off"
		if v != 0 {
			a["value"] = "on"
		}
	}
	if e.unit != "" {
		a["unit"] = e.unit
	}
	return a
}
