package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

type lightColor struct {
	hue, saturation, level, kelvin float64
}

func parseColor(raw string) (lightColor, bool) {
	mode, params, ok := strings.Cut(strings.TrimSpace(raw), "(")
	if !ok || !strings.HasSuffix(params, ")") {
		return lightColor{}, false
	}
	parts := strings.Split(strings.TrimSuffix(params, ")"), ",")
	var c lightColor
	var fields []*float64
	switch mode {
	case "hsv":
		fields = []*float64{&c.hue, &c.saturation, &c.level}
	case "temp":
		fields = []*float64{&c.level, &c.kelvin}
	default:
		return c, false
	}
	if len(parts) != len(fields) {
		return c, false
	}
	for i, s := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return c, false
		}
		*fields[i] = v
	}
	return c, c.hue <= 360 && c.level <= 100 && c.saturation <= 100 && (mode != "temp" || c.kelvin >= 1000 && c.kelvin <= 10000)
}

const cold = 6500
const warm = 2700

func (e Entity) colorAttributes(raw string) M {
	c, ok := parseColor(raw)
	if !ok {
		return M{"state": "UNKNOWN"}
	}
	a := M{"state": "OFF", "brightness": math.Round(c.level * 255 / 100)}
	if c.level > 0 {
		a["state"] = "ON"
	}
	if c.kelvin != 0 {
		a["color_temperature"] = math.Round(100 * (cold - min(cold, max(warm, c.kelvin))) / (cold - warm))
	} else {
		a["hue"] = math.Round(c.hue)
		a["saturation"] = math.Round(c.saturation * 255 / 100)
	}
	return a
}

func (e Entity) colorCommand(raw string, p M) string {
	c, ok := parseColor(raw)
	rgb := p["hue"] != nil || p["saturation"] != nil
	temp := p["color_temperature"] != nil
	if rgb && temp || rgb && !slices.Contains(e.Features, "color") || temp && !slices.Contains(e.Features, "color_temperature") {
		return ""
	}
	if !ok && !rgb && !temp {
		return ""
	}
	if c.level == 0 {
		c.level = 100
	}
	if rgb {
		c.kelvin = 0
	}
	for key, input := range p {
		v, ok := input.(float64)
		if !ok || v < 0 || v != math.Trunc(v) {
			return ""
		}
		switch {
		case key == "brightness" && v <= 255:
			c.level = math.Round(v * 100 / 255)
		case key == "hue" && v <= 360:
			c.hue = v
		case key == "saturation" && v <= 255:
			c.saturation = math.Round(v * 100 / 255)
		case key == "color_temperature" && v <= 100:
			c.kelvin = cold - v*(cold-warm)/100
		default:
			return ""
		}
	}
	if c.kelvin != 0 {
		return fmt.Sprintf("temp(%.0f,%.0f)", c.level, c.kelvin)
	}
	return fmt.Sprintf("hsv(%.0f,%.0f,%.0f)", c.hue, c.saturation, c.level)
}
