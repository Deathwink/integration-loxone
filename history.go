package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"
)

// Statistics V2 records use Unix seconds followed by one little-endian
// double per group output. Only request groups declared by this meter.
type statSource struct {
	meter, group, role     string
	width, index, negative int
	scale                  float64
	counter                bool
}

func (m *monitor) addStatistics(role string, v Control) {
	if !validID.MatchString(v.UUIDAction) {
		return
	}
	var stat struct {
		Groups []struct {
			ID          json.RawMessage
			Mode        int
			Accumulated bool
			DataPoints  []struct{ Output string }
		}
	}
	if json.Unmarshal(v.StatisticV2, &stat) != nil {
		return
	}
	seen := map[string]bool{}
	for _, g := range stat.Groups {
		group := objectID(g.ID)
		if group == "" || g.Mode == 0 || len(g.DataPoints) > 64 {
			continue
		}
		neg := -1
		for i, p := range g.DataPoints {
			if p.Output == "totalNeg" {
				neg = i
			}
		}
		for i, p := range g.DataPoints {
			key := role
			scale := powerScale(v)
			switch {
			case g.Accumulated && p.Output == "total":
				if format := v.detail("totalFormat"); format != "" {
					scale = unitScale(format)
				}
			case !g.Accumulated && p.Output == "actual":
			case !g.Accumulated && role == "battery" && (p.Output == "storage" || p.Output == "soc" || p.Output == "Slvl"):
				key = "soc"
				scale = 1
			default:
				continue
			}
			if seen[p.Output] {
				continue
			}
			seen[p.Output] = true
			m.stats = append(m.stats, statSource{v.UUIDAction, group, key, len(g.DataPoints), i, neg, scale, g.Accumulated})
		}
	}
}

type historyRequest struct {
	link    *session
	command string
	reply   chan []byte
	ctx     context.Context
}

type point struct {
	Time     int64   `json:"t"`
	Value    float64 `json:"v"`
	Negative float64 `json:"n,omitempty"`
}

func (src statSource) decode(data []byte, from, until int64) []point {
	size := 4 + 8*src.width
	if len(data)%size != 0 || len(data) == 0 || data[0] == '<' && len(data) > 1 && data[1] == '?' {
		return nil
	}
	var points []point
	for len(data) >= size {
		row := data[:size]
		data = data[size:]
		t := int64(binary.LittleEndian.Uint32(row))
		if t < from || t >= until {
			continue
		}
		read := func(i int) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(row[4+8*i:])) * src.scale }
		v, n := read(src.index), 0.0
		if src.counter && src.negative >= 0 {
			n = read(src.negative)
		}
		if math.IsNaN(v) || math.IsNaN(n) || math.IsInf(v, 0) || math.IsInf(n, 0) {
			continue
		}
		// The display uses the Loxone convention, positive battery = discharge.
		p := point{t, v, n}
		if !src.counter && len(points) > 0 && points[len(points)-1].Time/300 == t/300 {
			points[len(points)-1] = p
		} else {
			points = append(points, p)
		}
	}
	return points
}

func (d *dashboard) history(w http.ResponseWriter, r *http.Request, s *session, m *monitor) {
	q := r.URL.Query()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	until, _ := strconv.ParseInt(q.Get("until"), 10, 64)
	period := q.Get("period")
	maxDays := map[string]int64{"power": 1, "day": 1, "week": 7, "month": 31, "year": 366}[period]
	if maxDays == 0 || from < 946684800 || until <= from || until > 4294967295 || until-from > maxDays*86400+7200 {
		http.Error(w, "Invalid period", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	series := map[string][][]point{}
	unit := map[string]string{"day": "hour", "week": "day", "month": "day", "year": "month"}[period]
	for _, src := range m.stats {
		if q.Get("summary") == "1" && src.role != "pv" && src.role != "grid" {
			continue
		}
		if src.counter != (period != "power") {
			continue
		}
		kind, resolution := "raw", "all"
		if src.counter {
			kind, resolution = "diff", unit
		}
		cmd := fmt.Sprintf("jdev/sps/getStatistic/%s/%s/%d/%d/%s/%s", src.meter, kind, from, until-1, resolution, src.group)
		req := historyRequest{s, cmd, make(chan []byte, 1), ctx}
		select {
		case s.history <- req:
		case <-ctx.Done():
			http.Error(w, "Timeout", 504)
			return
		case <-s.done:
			http.Error(w, "Offline", 503)
			return
		}
		select {
		case data := <-req.reply:
			series[src.role] = append(series[src.role], src.decode(data, from, until))
		case <-ctx.Done():
			http.Error(w, "Timeout", 504)
			return
		case <-s.done:
			http.Error(w, "Offline", 503)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(series)
}
