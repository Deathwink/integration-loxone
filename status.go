package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"
)

const version = "0.2.10"
const statusPrefix = "jdev/sps/pairedapp/state/"

func battery(ctx context.Context, key string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1/api/system/power/battery", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := localHTTP.Do(req)
	if err != nil {
		return "", offline
	}
	defer res.Body.Close()
	var b struct {
		Capacity *int
		Status   string
		Power    *bool `json:"power_supply"`
	}
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&b) != nil || b.Capacity == nil || *b.Capacity < 0 || *b.Capacity > 100 {
		return "", protocol
	}
	plugged := 0
	if b.Power != nil {
		if *b.Power {
			plugged = 1
		}
	} else if b.Status == "CHARGING" || b.Status == "FULL" {
		plugged = 1
	} else if b.Status != "DISCHARGING" {
		return "", protocol
	}
	return fmt.Sprintf("powersupply/%d/%d", plugged, *b.Capacity), nil
}
func (s *session) report(ctx context.Context, status string) {
	if _, err := s.call(ctx, statusPrefix+status); err != nil {
		log.Print("Loxone: tablet status update was not acknowledged")
	}
}
