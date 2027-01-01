package main

import (
	"encoding/json"
	"strings"
)

// The EFM embeds its hierarchy in details.nodes. A Group is a visual
// container, while a metered parent already includes its descendants.
type nodeConfig struct {
	NodeType, Title, Icon, CtrlUUID, ActualEfmState string
	Nodes                                           []nodeConfig
}

type flowNode struct {
	role, name, icon string
	input, backup    powerInput
	level            string
	children         []*flowNode
}

type liveNode struct {
	Icon     string     `json:"icon,omitempty"`
	Name     string     `json:"name"`
	Role     string     `json:"role"`
	Power    *float64   `json:"power,omitempty"`
	Level    *float64   `json:"level,omitempty"`
	Children []liveNode `json:"children,omitempty"`
}

var flowNames = map[string]string{"pv": "Production", "grid": "Grid", "home": "Consumption", "battery": "Battery", "group": "Group"}

func flowRole(kind string) string {
	switch strings.ToLower(kind) {
	case "production", "production power", "produktion":
		return "pv"
	case "grid":
		return "grid"
	case "storage":
		return "battery"
	case "group":
		return "group"
	default:
		return "home"
	}
}

func (m *monitor) configureTree(v Control, meters map[string]Control) {
	var d struct {
		Nodes []nodeConfig
	}
	if json.Unmarshal(v.Details, &d) != nil || len(d.Nodes) == 0 {
		return
	}
	var build func(nodeConfig, bool) *flowNode
	build = func(c nodeConfig, aggregate bool) *flowNode {
		meter := meters[roomKey(c.CtrlUUID)]
		role := flowRole(c.NodeType)
		n := &flowNode{role: role, name: strings.TrimSpace(c.Title), icon: c.Icon}
		if n.icon == "" {
			n.icon = meter.DefaultIcon
		}
		if n.name == "" {
			n.name = meter.Name
		}
		if n.name == "" && role == "home" && c.NodeType != "" && !strings.EqualFold(c.NodeType, "Load") {
			n.name = c.NodeType
		}
		if n.name == "" {
			n.name = flowNames[role]
		}
		if key := c.ActualEfmState; key != "" {
			id := v.state(key)
			if id == "" && !strings.HasPrefix(strings.ToLower(key), "actual") {
				id = strings.ToLower(key)
			}
			n.input = powerInput{id, powerScale(v)}
		}
		n.backup = powerInput{meter.state("actual", "actualValue"), powerScale(meter)}
		if role == "battery" {
			n.level = meter.state("storage", "storageValue", "Slvl", "soc", "stateOfCharge")
		}
		for _, sub := range c.Nodes {
			n.children = append(n.children, build(sub, aggregate && role == "group"))
		}
		if aggregate && role != "group" {
			m.branches[role] = append(m.branches[role], n)
			m.addStatistics(role, meter)
			if n.level != "" {
				m.nodes["soc"] = append(m.nodes["soc"], powerInput{n.level, 1})
			}
		}
		return n
	}
	for _, cfg := range d.Nodes {
		m.roots = append(m.roots, build(cfg, true))
	}
	// Some Miniservers advertise storage totals even without a storage node.
	if len(m.branches["battery"]) == 0 {
		delete(m.totals, "battery")
		delete(m.totals, "soc")
	}
}

// Positive values point towards loads. Grid imports and generation point
// towards the junction. Storage is positive while charging in this driver.
func away(role string, v float64) float64 {
	if role == "grid" || role == "pv" {
		return -v
	}
	return v
}

func (n *flowNode) reading(s *session) (float64, bool) {
	for _, in := range []powerInput{n.input, n.backup} {
		if x, ok := s.number(in.id); ok {
			if n.role == "battery" {
				x = -x
			}
			return x * in.scale, true
		}
	}
	sum := 0.0
	for _, child := range n.children {
		x, ok := child.reading(s)
		if !ok {
			return 0, false
		}
		sum += away(child.role, x)
	}
	return away(n.role, sum), len(n.children) > 0
}

func (n *flowNode) live(s *session) liveNode {
	v := liveNode{Name: n.name, Role: n.role, Icon: n.icon}
	if value, ok := n.reading(s); ok {
		v.Power = &value
	}
	if level, ok := s.number(n.level); ok {
		v.Level = &level
	}
	for _, sub := range n.children {
		v.Children = append(v.Children, sub.live(s))
	}
	return v
}

func (m *monitor) liveTree(s *session, values map[string]float64) []liveNode {
	var roots []liveNode
	for _, n := range m.roots {
		v := n.live(s)
		if len(m.branches[n.role]) == 1 {
			if x, ok := values[n.role]; ok && v.Power == nil {
				v.Power = &x
			}
			if n.role == "battery" && v.Level == nil {
				if level, ok := values["soc"]; ok {
					v.Level = &level
				}
			}
		}
		roots = append(roots, v)
	}
	if len(roots) > 0 {
		return roots
	}
	// Older monitors and inferred meters expose only aggregate states.
	for _, role := range []string{"pv", "battery", "home", "grid"} {
		if !m.available(role) {
			continue
		}
		v := liveNode{Name: flowNames[role], Role: role}
		if x, ok := values[role]; ok {
			v.Power = &x
		}
		if role == "battery" {
			if x, ok := values["soc"]; ok {
				v.Level = &x
			}
		}
		roots = append(roots, v)
	}
	return roots
}
