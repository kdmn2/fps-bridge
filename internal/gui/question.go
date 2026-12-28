package gui

import (
	"image"
	"time"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"fps-bridge/internal/syncer"
)

// syncAsk is the question of the running sync that is on screen.
type syncAsk struct {
	q     *syncer.BaseQuestion
	since time.Time
}

// syncQuestion shows what the running sync asks, on every section, and gives it the focus on the
// two that start syncs (elsewhere the player may be typing).
func (u *ui) syncQuestion(gtx layout.Context) layout.Dimensions {
	q := u.c.Job().Ask
	yes, no := u.clk("need:yes"), u.clk("need:no")
	if q != u.asked.q {
		u.asked = syncAsk{q, gtx.Now}
		if q != nil && (u.screen == screenPlay || u.screen == screenGet) {
			u.wantFocus(zNeed, 0)
		}
	}
	// A press meant for what had the focus just before the question came up is not an answer.
	early := gtx.Now.Sub(u.asked.since) < 600*time.Millisecond
	answer := func(ok bool) {
		if q == nil || early || !u.c.Answer(ok) {
			return
		}
		switch u.screen {
		case screenPlay:
			u.wantFocus(zHero, 0)
		case screenGet:
			u.wantFocus(zFooter, 0)
		}
		u.w.Invalidate()
	}
	for yes.Clicked(gtx) {
		answer(true)
	}
	for no.Clicked(gtx) {
		answer(false)
	}
	if q == nil {
		return layout.Dimensions{}
	}
	u.rowZone(zNeed)
	return u.inset(16, 24, 0, 24).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg, line := blend(u.theme.bg, u.theme.accent, 0.10), blend(u.theme.bg, u.theme.accent, 0.5)
		dims := u.box(gtx, bg, 10, 84, u.inset(12, 16, 12, 18), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(u.title(q.Title, 22)), u.gapY(4), layout.Rigid(u.text(q.Text, style{size: 16, color: u.theme.fg})))
				}), u.gapX(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.navButton(gtx, zNeed, 0, yes, "Download it", btnPrimary, 0, true)
				}), u.gapX(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.navButton(gtx, zNeed, 1, no, "Keep mine", btnQuiet, 0, true)
				}))
		})
		paint.FillShape(gtx.Ops, line, clip.Stroke{Path: clip.UniformRRect(image.Rectangle{Max: dims.Size}, gtx.Dp(u.dp(10))).Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
		return dims
	})
}
