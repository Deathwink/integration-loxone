package main

import (
	"encoding/json"
	"math"
	"strings"
)

type powerInput struct {
	id    string
	scale float64
}
type monitor struct {
	stats  []statSource
	nodes  map[string][]powerInput
	totals map[string]powerInput
}

var metrics = []struct{ key, label, unit string }{
	{"pv", "Production", "kW"}, {"home", "Consumption", "kW"}, {"grid", "Grid (+ import)", "kW"}, {"battery", "Storage (+ charge)", "kW"}, {"soc", "Battery level", "%"}, {"self", "Self-consumption", "%"}, {"independent", "Self-sufficiency", "%"},
}

func powerScale(v Control) float64 {
	return unitScale(v.detail("actualFormat"))
}
func unitScale(format string) float64 {
	format = strings.TrimSuffix(strings.TrimSpace(format), "h")
	if strings.HasSuffix(format, "kW") || format == "" {
		return 1
	}
	if strings.HasSuffix(format, "MW") {
		return 1000
	}
	if strings.HasSuffix(format, "W") {
		return .001
	}
	return 1
}

func newMonitor(v Control, meters map[string]Control) *monitor {
	m := &monitor{nodes: map[string][]powerInput{}, totals: map[string]powerInput{}}
	for role, key := range map[string]string{"pv": "Ppwr", "grid": "Gpwr", "battery": "Spwr", "soc": "Ssoc", "home": "Cpwr"} {
		if id := v.state(key, strings.ToLower(key)); id != "" {
			scale := powerScale(v)
			if role == "soc" {
				scale = 1
			}
			m.totals[role] = powerInput{id, scale}
		}
	}
	var d struct {
		Nodes []struct{ NodeType, CtrlUuid, ActualEfmState string }
	}
	json.Unmarshal(v.Details, &d)
	// Like loxli, count top-level nodes only. Child loads are already included.
	for _, n := range d.Nodes {
		role := map[string]string{"Grid": "grid", "Production": "pv", "Storage": "battery", "Load": "home"}[n.NodeType]
		if role == "" {
			continue
		}
		meter := meters[roomKey(n.CtrlUuid)]
		m.addStatistics(role, meter)
		id, scale := v.state(n.ActualEfmState), powerScale(v)
		if id == "" {
			id, scale = meter.state("actual"), powerScale(meter)
		}
		if id == "" && n.ActualEfmState != "" && !strings.HasPrefix(n.ActualEfmState, "actual") {
			id, scale = strings.ToLower(n.ActualEfmState), powerScale(v)
		}
		m.nodes[role] = append(m.nodes[role], powerInput{id, scale})
		if role == "battery" {
			if soc := meter.state("storage", "Slvl", "soc", "stateOfCharge"); soc != "" {
				m.nodes["soc"] = append(m.nodes["soc"], powerInput{soc, 1})
			}
		}
	}
	return m
}

func (m *monitor) has(role string) bool {
	if m.totals[role].id != "" {
		return true
	}
	for _, n := range m.nodes[role] {
		if n.id != "" {
			return true
		}
	}
	return false
}
func (m *monitor) available(key string) bool {
	switch key {
	case "home":
		return m.has("home") || m.has("grid") && m.has("pv")
	case "self":
		return m.has("pv") && m.has("grid")
	case "independent":
		return m.available("home") && m.has("grid")
	}
	return m.has(key)
}

// Read all values under the same session lock. Never substitute zero for
// a missing reading from a configured meter.
func (m *monitor) values(s *session) map[string]float64 {
	r := map[string]float64{}
	for _, role := range []string{"pv", "grid", "battery", "home", "soc"} {
		nodes := m.nodes[role]
		total, complete := 0.0, len(nodes) > 0
		for _, n := range nodes {
			val, ok := s.number(n.id)
			if !ok {
				complete = false
				break
			}
			total += val * n.scale
		}
		if role == "soc" && len(nodes) > 1 {
			complete = false
		}
		if !complete {
			input := m.totals[role]
			val, ok := s.number(input.id)
			if !ok {
				continue
			}
			total = val * input.scale
		}
		if role == "battery" {
			total = -total
		}
		if !math.IsInf(total, 0) && !math.IsNaN(total) {
			r[role] = total
		}
	}
	grid, g := r["grid"]
	pv, p := r["pv"]
	battery, b := r["battery"]
	if _, ok := r["home"]; !ok && g && p && (b || !m.has("battery") && len(m.nodes["battery"]) == 0) {
		r["home"] = max(0, pv+grid-battery)
	}
	if g && p && pv > .05 {
		r["self"] = max(0, 100*(1+min(0, grid)/pv))
	}
	if home := r["home"]; g && home > .01 {
		r["independent"] = max(0, 100*(1-max(0, grid)/home))
	}
	return r
}

func publishMonitor(e Entity, m *monitor, room string, put func(Entity, string)) {
	name := e.Name["en"]
	count := 0
	for _, metric := range metrics {
		if !m.available(metric.key) {
			continue
		}
		sensor := Entity{Kind: "sensor", ID: e.ID + "_" + metric.key, flow: m, metric: metric.key, Name: map[string]string{"en": name + " · " + metric.label}, unit: metric.unit, Class: "custom", Options: M{"decimals": 0, "custom_unit": metric.unit}}
		if metric.unit == "kW" {
			sensor.Class = "power"
			sensor.Options["decimals"] = 3
		}
		if metric.key == "soc" {
			sensor.Class = "battery"
		}
		put(sensor, room)
		count++
	}
	if count > 0 {
		e.Kind = "webview"
		e.flow = m
		e.ID += "_flow"
		put(e, room)
	}
}

func collectMeters(controls map[string]json.RawMessage) map[string]Control {
	meters := map[string]Control{}
	for key, raw := range controls {
		var v Control
		if json.Unmarshal(raw, &v) != nil || v.Type != "Meter" || v.IsLocked || v.IsSecured {
			continue
		}
		if v.UUIDAction == "" {
			v.UUIDAction = key
		}
		meters[roomKey(v.UUIDAction)] = v
	}
	return meters
}

func inferredMonitor(meters map[string]Control) *monitor {
	m := newMonitor(Control{}, nil)
	for _, v := range meters {
		role := ""
		switch {
		case v.detail("type") == "storage":
			role = "battery"
		case containsTerm(v.Name, "pv", "solar", "fotovoltaico", "photovoltaik", "solare"):
			role = "pv"
		case v.detail("type") == "bidirectional" && containsTerm(v.Name, "grid", "rete", "netz", "netzbezug", "bezug"):
			role = "grid"
		default:
			continue
		}
		m.addStatistics(role, v)
		if id := v.state("actual"); id != "" {
			m.nodes[role] = append(m.nodes[role], powerInput{id, powerScale(v)})
			if role == "battery" {
				if id := v.state("storage", "Slvl", "soc", "stateOfCharge"); id != "" {
					m.nodes["soc"] = append(m.nodes["soc"], powerInput{id, 1})
				}
			}
		}
	}
	return m
}
