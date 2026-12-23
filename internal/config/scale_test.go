package config

import "testing"

func TestUIScale(t *testing.T) {
	for _, c := range []struct {
		w, h float32
		pct  int
		want float32
	}{
		{1280, 800, 0, 1},     // Steam Deck
		{1920, 1080, 0, 1.35}, // 1080p TV: height limits
		{3840, 2160, 0, 2.7},
		{7680, 4320, 0, 3},  // capped
		{800, 500, 0, 0.75}, // small window
		{1280, 800, 200, 2},
		{1280, 800, 10, 0.5}, // percent is clamped to 50
	} {
		if got := UIScale(c.w, c.h, c.pct); got != c.want {
			t.Errorf("UIScale(%v, %v, %d) = %v, want %v", c.w, c.h, c.pct, got, c.want)
		}
	}
}
