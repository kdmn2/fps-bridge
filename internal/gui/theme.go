package gui

import (
	"image/color"

	"fps-bridge/internal/config"
)

// theme is the window's colour set: one shared dark look for every game. The game filter lends
// its game's colour to the accent (primary buttons, focus ring), and each game has a badge colour.
type theme struct {
	bg, fg, panel, row, accent, accentFg, button, muted, heading, track, indicator, focus color.NRGBA
}

func rgb(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 0xff} }

var baseTheme = theme{
	bg: rgb(0x17, 0x18, 0x1c), fg: rgb(0xe8, 0xe6, 0xe1), panel: rgb(0x1d, 0x1f, 0x25), row: rgb(0x24, 0x26, 0x2d),
	accent: rgb(0x8a, 0xb4, 0xff), accentFg: rgb(0x0e, 0x14, 0x20), button: rgb(0x2f, 0x32, 0x3b),
	muted: rgb(0xa9, 0xa5, 0x9c), heading: rgb(0xf2, 0xf0, 0xea),
	track: color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0x18}, indicator: color.NRGBA{R: 0xc8, G: 0xcc, B: 0xd6, A: 0xa0},
	focus: rgb(0xff, 0xff, 0xff),
}

// gameColor is a game's badge colour; dark text reads on all of them.
func gameColor(g string) color.NRGBA {
	switch g {
	case config.GameDoom:
		return rgb(0xe0, 0x5a, 0x4f)
	case config.GameQuake:
		return rgb(0xc0, 0x8a, 0x52)
	case config.GameQuake2:
		return rgb(0x7f, 0xae, 0x74)
	case config.GameHalfLife:
		return rgb(0xf0, 0x8a, 0x2c)
	case config.GameBuild:
		return rgb(0xe8, 0xc2, 0x1a)
	}
	return baseTheme.accent
}

// gameBadge is a game's short code on its badge.
func gameBadge(g string) string {
	switch g {
	case config.GameDoom:
		return "D"
	case config.GameQuake:
		return "Q"
	case config.GameQuake2:
		return "Q2"
	case config.GameHalfLife:
		return "HL"
	case config.GameBuild:
		return "B"
	}
	return "?"
}

var badgeText = rgb(0x12, 0x12, 0x12)

// applyTheme sets the colours for the game in view. UI goroutine only.
func (u *ui) applyTheme() {
	t := baseTheme
	if g := u.accentGame(); g != "" {
		t.accent, t.accentFg = gameColor(g), badgeText
	}
	u.theme = t
	u.th.Palette.Bg, u.th.Palette.Fg = t.bg, t.fg
	u.th.Palette.ContrastBg, u.th.Palette.ContrastFg = t.accent, t.accentFg
	muted = t.muted
}
