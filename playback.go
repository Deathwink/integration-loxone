package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"sync"
)

// The native player handles taps on the artwork. Use a static guide for
// each playback state when the zone provides no artwork of its own.
var playGuide = sync.OnceValue(func() string { return playbackGuide(false) })
var pauseGuide = sync.OnceValue(func() string { return playbackGuide(true) })

func playbackGuide(playing bool) string {
	const size = 420
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	// Mirror the outer skip symbols around the central play/pause button.
	pixel := func(x, y int) color.RGBA {
		const scale = 4
		ink := color.RGBA{12, 24, 30, 255}
		white := color.RGBA{242, 250, 253, 255}
		if y < 0 {
			y = -y
		}
		if x*x+y*y <= 62*62*scale*scale {
			if playing {
				if x < 0 {
					x = -x
				}
				if x >= 7*scale && x <= 21*scale && y <= 24*scale {
					return ink
				}
			} else if x >= -16*scale && x+2*y <= 32*scale {
				return ink
			}
			return color.RGBA{102, 220, 202, 255}
		}
		if x < 0 {
			x = -x
		}
		x -= 131 * scale
		if x*x+y*y <= 42*42*scale*scale {
			if y <= 18*scale && (x >= 12*scale && x <= 17*scale || x >= -15*scale && x*2+3*y <= 24*scale) {
				return white
			}
			return color.RGBA{36, 58, 68, 255}
		}
		return ink
	}
	// Four samples per pixel soften diagonal edges on the small screen.
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b int
			for _, dy := range []int{-1, 1} {
				for _, dx := range []int{-1, 1} {
					c := pixel(4*(x-size/2)+dx, 4*(y-size/2)+dy)
					r += int(c.R)
					g += int(c.G)
					b += int(c.B)
				}
			}
			img.SetRGBA(x, y, color.RGBA{uint8(r / 4), uint8(g / 4), uint8(b / 4), 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}
