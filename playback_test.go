package main

import (
	"encoding/base64"
	"image/png"
	"slices"
	"strings"
	"testing"
)

func TestPlaybackGuide(t *testing.T) {
	c, err := discover([]byte(`{"controls":{"z":{"name":"Study","type":"AudioZoneV2","states":{"volume":"vol","playState":"play","power":"p","cover":"art","songName":"track","artist":"artist"}}}}`))
	if err != nil || len(c) != 1 {
		t.Fatal(err)
	}
	e := c["lox_z"]
	for _, feature := range []string{"media_image_url", "media_type", "media_title", "media_artist", "play_pause", "previous", "next"} {
		if !slices.Contains(e.Features, feature) {
			t.Fatal(feature)
		}
	}
	s := session{states: map[string]float64{"play": 2, "vol": 42, "p": 1}}
	s.watchTexts(c)
	a := s.attributes(e)
	if a["media_title"] != "Study" || a["media_artist"] != "Playing · Volume 42%" || a["media_type"] != "music" || a["media_image_url"] != pauseGuide() {
		t.Fatal("missing zone or playback info")
	}
	s.states["play"] = 1
	if s.attributes(e)["media_image_url"] != playGuide() || playGuide() == pauseGuide() || s.command(e, "play_pause", nil) != "play" {
		t.Fatal("paused state")
	}
	for _, data := range []string{playGuide(), pauseGuide()} {
		raw, ok := strings.CutPrefix(data, "data:image/png;base64,")
		img, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(raw)))
		if !ok || err != nil || img.Bounds().Dx() != 420 || img.Bounds().Dy() != 420 {
			t.Fatal("invalid guide", err)
		}
	}
	s.texts["art"] = "https://example.org/song.jpg"
	s.texts["track"] = "Song"
	s.texts["artist"] = "Artist"
	a = s.attributes(e)
	if a["media_image_url"] != s.texts["art"] || a["media_artist"] != "Artist" || a["media_title"] != "Song" {
		t.Fatal("metadata overwritten")
	}
	s.texts["art"] = ""
	s.texts["track"] = ""
	s.texts["artist"] = ""
	s.states["vol"] = 0
	s.states["play"] = 2
	s.states["p"] = 0
	a = s.attributes(e)
	if a["media_image_url"] != playGuide() || a["media_title"] != "Study" || a["media_artist"] != "Off · Muted" || s.command(e, "play_pause", nil) != "play" {
		t.Fatal("stale playback state")
	}
}
