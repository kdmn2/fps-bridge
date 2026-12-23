package gui

import (
	"io"
	"strings"
	"time"

	"fps-bridge/internal/config"
	"fps-bridge/internal/playlog"

	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/widget"
)

// crashState is the last game when it failed: a banner on the main screen, and a screen with what
// it printed. The window starts again after every game, so it is read once.
type crashState struct {
	play                      *playlog.Play
	lines                     []string
	list                      widget.List
	showBtn, hideBtn, copyBtn widget.Clickable
	copied                    bool
}

func (u *ui) plays() *playlog.Log { return playlog.Open(config.DataDir()) }

func (u *ui) loadCrash() {
	u.crash.play = u.plays().Failure()
}

func (u *ui) openCrash() {
	c := &u.crash
	c.lines = strings.Split(u.plays().Output(c.play.ID), "\n")
	c.list.Axis = layout.Vertical
	c.list.ScrollToEnd = len(c.lines) > 24 // the reason is at the end
	c.list.Position = layout.Position{}
	c.copied = false
	u.screen = screenCrash
}

// dismissCrash hides the banner for good.
func (u *ui) dismissCrash() {
	if p := u.crash.play; p != nil {
		u.plays().Mark([]string{p.ID}, func(p *playlog.Play) { p.Seen = true })
	}
	u.crash.play = nil
	u.screen = screenPlay
}

func (u *ui) handleCrash(gtx layout.Context) {
	c := &u.crash
	for c.showBtn.Clicked(gtx) {
		if c.play != nil {
			u.openCrash()
		}
	}
	for c.hideBtn.Clicked(gtx) {
		u.dismissCrash()
	}
	for c.copyBtn.Clicked(gtx) {
		if c.play != nil {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(u.crashReport()))})
			c.copied = true
		}
	}
}

// crashReport is the text to send to someone who can help.
func (u *ui) crashReport() string {
	p := u.crash.play
	return p.Title + " (" + config.GameTitle(p.Game) + ", " + p.Port + ")\n" + p.Detail +
		"\nCommand: " + commandLine(p.Command) + "\nIn: " + p.Dir + "\n\n" + strings.Join(u.crash.lines, "\n") + "\n"
}

// commandLine is a command as it could be typed.
func commandLine(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\"'$\\&;()<>|*?[]#~`") {
			a = shQuote(a)
		}
		q[i] = a
	}
	return strings.Join(q, " ")
}

func (u *ui) crashBanner(gtx layout.Context) layout.Dimensions {
	p := u.crash.play
	if p == nil {
		return layout.Dimensions{}
	}
	return layout.Inset{Bottom: u.dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, u.label(p.Title+" stopped with an error: "+p.Detail, red, 16)),
			layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				u.rowZone(zBanner)
				return u.zbutton(gtx, zBanner, 3, &u.crash.showBtn, "Show why", true, true)
			}),
			layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return u.zbutton(gtx, zBanner, 4, &u.crash.hideBtn, "Dismiss", false, true)
			}),
		)
	})
}

func (u *ui) crashView(gtx layout.Context) layout.Dimensions {
	c := &u.crash
	p := c.play
	if p == nil {
		u.screen = screenPlay
		return layout.Dimensions{}
	}
	gap := layout.Rigid(layout.Spacer{Height: u.dp(8)}.Layout)
	when := p.Started.Local().Format("15:04")
	if time.Since(p.Started) > 12*time.Hour {
		when = p.Started.Local().Format("2 January 15:04")
	}
	copyText := "Copy all of this"
	if c.copied {
		copyText = "Copied"
	}
	children := []layout.FlexChild{
		layout.Rigid(u.label(p.Title+" stopped with an error", u.theme.heading, 26)), gap,
		layout.Rigid(u.label(p.Detail, red, 17)), gap,
		layout.Rigid(u.label(config.GameTitle(p.Game)+" · "+p.Port+" · started "+when+" · ran for "+duration(p.Seconds), muted, 14)), gap,
	}
	if len(p.Command) > 0 {
		children = append(children, layout.Rigid(u.label("Command: "+commandLine(p.Command), muted, 14)), gap)
	}
	children = append(children,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return u.surface(gtx, u.theme.row, 8, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = gtx.Constraints.Max
				return layout.UniformInset(u.dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if len(c.lines) == 0 || len(c.lines) == 1 && c.lines[0] == "" {
						return u.label("The game printed nothing.", muted, 14)(gtx)
					}
					return u.list(&c.list).Layout(gtx, len(c.lines), func(gtx layout.Context, i int) layout.Dimensions {
						return u.label(c.lines[i], u.theme.fg, 13)(gtx)
					})
				})
			})
		}), gap,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.button(gtx, &u.screenDone, "Back", true, true) }),
				layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.button(gtx, &c.copyBtn, copyText, false, true) }),
				layout.Rigid(layout.Spacer{Width: u.dp(14)}.Layout),
				layout.Flexed(1, u.label("Up and down scroll", muted, 13)),
			)
		}),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// scrollCrash moves the log by lines (D-pad, arrow keys); false when another screen is shown.
func (u *ui) scrollCrash(a action) bool {
	if u.screen != screenCrash || a != actUp && a != actDown {
		return false
	}
	step := float32(8)
	if a == actUp {
		step = -8
	}
	u.crash.list.ScrollBy(step)
	return true
}
