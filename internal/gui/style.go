package gui

import (
	"embed"
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Type: Barlow for text, its semi-condensed cut for titles, JetBrains Mono for console names. All
// three are under the SIL Open Font License (fonts/*-OFL.txt); other scripts use system fonts.

//go:embed fonts/*.ttf
var fontFiles embed.FS

const (
	faceText = "Barlow"
	faceHead = "Barlow Semi Condensed"
	faceMono = "JetBrains Mono"
)

func newShaper() *text.Shaper {
	var faces []font.FontFace
	for _, f := range []struct {
		file, face string
		weight     font.Weight
	}{
		{"Barlow-Regular", faceText, font.Normal}, {"Barlow-SemiBold", faceText, font.SemiBold}, {"Barlow-Bold", faceText, font.Bold},
		{"BarlowSemiCondensed-SemiBold", faceHead, font.SemiBold}, {"BarlowSemiCondensed-Bold", faceHead, font.Bold},
		{"JetBrainsMono-Regular", faceMono, font.Normal},
	} {
		b, err := fontFiles.ReadFile("fonts/" + f.file + ".ttf")
		if err != nil {
			continue
		}
		if face, err := opentype.Parse(b); err == nil {
			faces = append(faces, font.FontFace{Font: font.Font{Typeface: font.Typeface(f.face), Weight: f.weight}, Face: face})
		}
	}
	return text.NewShaper(text.WithCollection(faces))
}

// style is how one text is drawn.
type style struct {
	face   font.Typeface
	weight font.Weight
	size   float32
	color  color.NRGBA
	lines  int // 0 = as many as it takes
	align  text.Alignment
}

func (u *ui) text(s string, st style) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(u.th, unit.Sp(st.size*u.scale), s)
		l.Font = font.Font{Typeface: faceText, Weight: st.weight}
		if st.face != "" {
			l.Font.Typeface = st.face
		}
		l.Color, l.MaxLines, l.Alignment = st.color, st.lines, st.align
		return l.Layout(gtx)
	}
}

// strong is a name or a value, title a heading, note an explanation in one line.
func (u *ui) strong(s string, size float32) layout.Widget {
	return u.text(s, style{weight: font.SemiBold, size: size, color: u.theme.fg, lines: 1})
}

func (u *ui) title(s string, size float32) layout.Widget {
	w := font.SemiBold
	if size >= 30 {
		w = font.Bold
	}
	return u.text(s, style{face: faceHead, weight: w, size: size, color: u.theme.heading, lines: 1})
}

func (u *ui) note(s string, size float32) layout.Widget {
	return u.text(s, style{size: size, color: muted, lines: 1})
}

func (u *ui) gapX(w float32) layout.FlexChild {
	return layout.Rigid(layout.Spacer{Width: u.dp(w)}.Layout)
}

func (u *ui) gapY(h float32) layout.FlexChild {
	return layout.Rigid(layout.Spacer{Height: u.dp(h)}.Layout)
}

func fill(gtx layout.Context, c color.NRGBA) {
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: gtx.Constraints.Max}.Op())
}

// card is a row or panel: at least minH high, content centred up and down.
func (u *ui) box(gtx layout.Context, bg color.NRGBA, radius, minH float32, in layout.Inset, w layout.Widget) layout.Dimensions {
	return u.surface(gtx, bg, radius, func(gtx layout.Context) layout.Dimensions {
		if h := gtx.Dp(u.dp(minH)); gtx.Constraints.Min.Y < h && h <= gtx.Constraints.Max.Y {
			gtx.Constraints.Min.Y = h
		}
		size := gtx.Constraints.Min
		macro := op.Record(gtx.Ops)
		dims := in.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			return w(gtx)
		})
		call := macro.Stop()
		if dims.Size.Y < size.Y {
			defer op.Offset(image.Pt(0, (size.Y-dims.Size.Y)/2)).Push(gtx.Ops).Pop()
			dims.Size.Y = size.Y
		}
		call.Add(gtx.Ops)
		return dims
	})
}

func (u *ui) inset(top, right, bottom, left float32) layout.Inset {
	return layout.Inset{Top: u.dp(top), Right: u.dp(right), Bottom: u.dp(bottom), Left: u.dp(left)}
}

// btn is the look of a button.
type btn int

const (
	btnQuiet   btn = iota // text on grey
	btnPrimary            // on the accent colour
	btnBare               // text only
)

// tapButton draws a button of height h (0: the usual 46).
func (u *ui) tapButton(gtx layout.Context, b *widget.Clickable, txt string, look btn, h float32, enabled bool) layout.Dimensions {
	if h == 0 {
		h = 46
	}
	if !enabled {
		gtx = gtx.Disabled()
	}
	bg, fg, weight := u.theme.button, u.theme.fg, font.SemiBold
	switch look {
	case btnPrimary:
		bg, fg, weight = u.theme.accent, u.theme.accentFg, font.Bold
	case btnBare:
		bg, fg = color.NRGBA{}, u.theme.accent
	}
	if b.Hovered() && enabled {
		if look == btnBare {
			bg = u.theme.row
		} else {
			bg = lighten(bg)
		}
	}
	if !enabled {
		bg.A, fg.A = bg.A/2, fg.A/2
	}
	size := float32(16)
	if h > 60 {
		size = 28
	}
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		minX := gtx.Constraints.Min.X
		return u.box(gtx, bg, 8, h, u.inset(4, 18, 4, 18), func(gtx layout.Context) layout.Dimensions {
			if pad := gtx.Dp(u.dp(36)); minX > pad {
				gtx.Constraints.Min.X = minX - pad
			}
			return u.text(txt, style{weight: weight, size: size, color: fg, lines: 1, align: text.Middle})(gtx)
		})
	})
}

// navButton is tapButton as item idx of zone.
func (u *ui) navButton(gtx layout.Context, zone, idx int, b *widget.Clickable, txt string, look btn, h float32, enabled bool) layout.Dimensions {
	return u.focusable(gtx, zone, idx, b, nil, func(gtx layout.Context) layout.Dimensions {
		return u.tapButton(gtx, b, txt, look, h, enabled)
	})
}

// outlined draws a small label in a frame: a key to press, "Screen and hardware".
func (u *ui) outlined(txt string, line, fg color.NRGBA) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return widget.Border{Color: line, Width: unit.Dp(1), CornerRadius: u.dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return u.inset(2, 7, 2, 7).Layout(gtx, u.text(txt, style{weight: font.SemiBold, size: 13, color: fg, lines: 1}))
		})
	}
}

var (
	keyLine  = rgb(0x4b, 0x4e, 0x58)
	ownLine  = rgb(0x4a, 0x62, 0x8f)
	ownText  = rgb(0x8a, 0xb4, 0xff)
	switched = rgb(0x4b, 0x4e, 0x58)
)

func (u *ui) keyCap(k string) layout.Widget { return u.outlined(k, keyLine, muted) }

// switchMark is an on/off switch; the row around it is what one presses.
func (u *ui) switchMark(on bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		w, h, k := gtx.Dp(u.dp(56)), gtx.Dp(u.dp(30)), gtx.Dp(u.dp(22))
		bg, knob, x := switched, u.theme.fg, (h-k)/2
		if on {
			bg, knob, x = u.theme.accent, u.theme.accentFg, w-k-(h-k)/2
		}
		paint.FillShape(gtx.Ops, bg, clip.UniformRRect(image.Rect(0, 0, w, h), h/2).Op(gtx.Ops))
		y := (h - k) / 2
		paint.FillShape(gtx.Ops, knob, clip.UniformRRect(image.Rect(x, y, x+k, y+k), k/2).Op(gtx.Ops))
		return layout.Dimensions{Size: image.Pt(w, h)}
	}
}

// width lays w out exactly dp wide, at its right end when right is set.
func (u *ui) width(dp float32, right bool, w layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		px := gtx.Dp(u.dp(dp))
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = px, px
		dir := layout.W
		if right {
			dir = layout.E
		}
		gtx.Constraints.Min.Y = 0
		return dir.Layout(gtx, w)
	}
}
