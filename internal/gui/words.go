package gui

import (
	"fmt"
	"time"
)

// duration is a play time in words: "45 s", "12 min", "2 h 5 min".
func duration(seconds int) string {
	switch m := (seconds + 30) / 60; {
	case seconds < 60:
		return fmt.Sprintf("%d s", seconds)
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m%60 == 0:
		return fmt.Sprintf("%d h", m/60)
	default:
		return fmt.Sprintf("%d h %d min", m/60, m%60)
	}
}

// ago is a past day in words, as seen from now: "today", "yesterday", "3 days ago", else the date.
func ago(t, now time.Time) string {
	day := func(t time.Time) time.Time {
		y, m, d := t.In(now.Location()).Date()
		return time.Date(y, m, d, 12, 0, 0, 0, time.UTC)
	}
	switch n := int(day(now).Sub(day(t)).Hours()) / 24; {
	case n <= 0:
		return "today"
	case n == 1:
		return "yesterday"
	case n < 7:
		return fmt.Sprintf("%d days ago", n)
	default:
		return t.In(now.Location()).Format("2 Jan 2006")
	}
}
