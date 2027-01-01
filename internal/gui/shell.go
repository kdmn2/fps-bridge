package gui

import (
	"fmt"
	"image"
	"strings"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"fps-bridge/internal/config"
	"fps-bridge/internal/ctl"
)

// The window: four sections along the top (LB and RB switch them), the section's own screen, and
// a line at the bottom with what is going on and what the controller's buttons do here.

type section struct {
	screen screen
	name   string
}

var topSections = []section{
	{screenPlay, "Play"}, {screenGet, "Get maps"}, {screenGames, "Source ports"}, {screenServer, "Saves and server"},
}

const (
	zTop  = 1
	zNeed = 2 // a sync's question, below the bar on every section
)

// place is where a section was left: the control in use, how far its form was scrolled, and the
// library's filter at that time. zone is 0 when the focus was on the bar along the top.
type place struct {
	zone, index int
	body        layout.Position
	filter      string
}

// open shows one of the top sections, at the place where it was left.
func (u *ui) open(s screen) {
	u.browsing, u.choosing = nil, nil
	if s == u.screen {
		return
	}
	u.leave()
	u.places[u.screen] = u.here()
	p, back := u.places[s]
	clear(u.folders)
	u.screen, u.setStatus, u.msg, u.notice = s, "", "", ""
	u.savesAsked = false
	u.setBody.Position = layout.Position{}
	switch s {
	case screenPlay: // always at Continue
		u.wantFocus(zHero, 0)
		if !u.playable() {
			u.wantFocus(zTop, 0)
		}
	case screenGet:
		if back && p.filter != u.filter { // another list now
			p, u.colList.Position = place{}, layout.Position{}
		}
		u.wantFocus(zCols, u.colList.Position.First)
		u.resume(p)
	case screenGames:
		u.loadSettings()
		u.loadGameSets()
		u.openGames(p, back)
		u.lookForPorts()
	case screenServer:
		u.loadSettings()
		u.loadGameSets()
		u.wantFocus(zBody, 0)
		u.setBody.Position = p.body
		u.resume(p)
	}
	u.stored = u.fingerprint()
}

// here is the place the open section is at.
func (u *ui) here() place {
	p := place{body: u.setBody.Position, filter: u.filter}
	if u.nav.has && u.nav.cur.zone != zTop {
		p.zone, p.index = u.nav.cur.zone, u.nav.cur.index
	}
	return p
}

// resume puts the focus back on the control that p names, if any.
func (u *ui) resume(p place) {
	if p.zone != 0 {
		u.wantFocus(p.zone, p.index)
	}
}

// wantFocus puts the focus on a control as soon as it is laid out.
func (u *ui) wantFocus(zone, index int) {
	u.nav.cur.zone, u.nav.cur.index, u.nav.has, u.nav.pending = zone, index, true, true
}

// leave stores what is still being typed and lets the lists follow changed settings.
func (u *ui) leave() {
	if u.screen != screenGames && u.screen != screenServer {
		return
	}
	u.stopBinding()
	u.flush()
	if u.changedSettings {
		u.changedSettings = false
		if u.filter != "" && !u.c.Config().Shown(u.filter) {
			u.setFilter("")
		}
		u.reload()
	}
}

// flush stores whatever the settings screens hold that is not stored yet.
func (u *ui) flush() {
	u.storeOwn()
	if fp := u.fingerprint(); fp != u.stored {
		if err := u.storeAll(); err != nil {
			u.setStatus = "Not saved: " + err.Error()
			u.stored = fp // tried: say it once, try again after the next change
			return
		}
		u.changedSettings = true
		u.stored = u.fingerprint()
		if u.setStatus == "" || len(u.setStatus) > 9 && u.setStatus[:9] == "Not saved" {
			u.setStatus = ""
		}
	}
}

// autosave stores a change as soon as it is complete: a switch at once, a text when its field is
// left.
func (u *ui) autosave(gtx layout.Context) {
	if u.screen != screenGames && u.screen != screenServer {
		return
	}
	for _, e := range u.nav.entries {
		if e.ed != nil && gtx.Focused(e.ed) {
			return
		}
	}
	u.flush()
}

// fingerprint is everything the settings screens can change, to tell when to store it.
func (u *ui) fingerprint() string {
	s := fmt.Sprint(u.sepSaves.Value, u.autoSaves.Value, u.verifyFiles.Value, u.deviceSaves.Value, "\x00", u.token.Text(), "\x00", u.savesTok.Text())
	for _, f := range u.fields {
		s += "\x00" + f.editor.Text()
	}
	for _, g := range config.AllGames {
		gs := u.gameSet(g)
		s += fmt.Sprint("\x01", gs.show, gs.port, "\x00", gs.baseDir.Text(), "\x00", gs.args.Text())
		for _, slug := range buildSlugs() {
			if ed := gs.data[slug]; ed != nil {
				s += "\x00" + ed.Text()
			}
		}
	}
	return s
}

// accentGame is the game whose colour the window wears.
func (u *ui) accentGame() string {
	if u.screen == screenGames {
		return u.section
	}
	if u.filter == "" {
		if p := ctl.Continue(u.play); p != nil {
			return p.Game
		}
	}
	return u.filter
}

func (u *ui) shell(gtx layout.Context) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.topBar),
		layout.Rigid(u.syncQuestion),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			// The bar was laid out first: a press on it may have opened another section just now, and
			// the one that was open cannot be drawn any more.
			switch u.screen {
			case screenGet:
				return u.getView(gtx)
			case screenGames:
				return u.gamesView(gtx)
			case screenServer:
				return u.serverView(gtx)
			}
			return u.playView(gtx)
		}),
		layout.Rigid(u.bottomBar),
	)
}

func (u *ui) topBar(gtx layout.Context) layout.Dimensions {
	u.rowZone(zTop)
	h := gtx.Dp(u.dp(64))
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
	fill(gtx, u.theme.panel)
	var kids []layout.FlexChild
	kids = append(kids, u.gapX(20),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return u.logo(gtx, 36)
		}), u.gapX(12), layout.Rigid(u.title("FPS Bridge", 23)), u.gapX(20), layout.Rigid(u.keyCap("LB")), u.gapX(6))
	for i, s := range topSections {
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			b := u.clk("top:" + s.name)
			for b.Clicked(gtx) {
				u.open(s.screen)
			}
			return u.focusable(gtx, zTop, i, b, nil, func(gtx layout.Context) layout.Dimensions {
				return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					on := s.screen == u.screen
					c := muted
					if on || b.Hovered() {
						c = u.theme.heading
					}
					gtx.Constraints.Min.Y = 0
					dims := u.inset(18, 18, 0, 18).Layout(gtx, u.text(s.name, style{face: faceHead, weight: font.SemiBold, size: 21, color: c, lines: 1}))
					dims.Size.Y = h
					if on {
						t := gtx.Dp(u.dp(4))
						paint.FillShape(gtx.Ops, u.theme.accent, clip.Rect{Min: image.Pt(0, h-t), Max: dims.Size}.Op())
					}
					return dims
				})
			})
		}))
	}
	kids = append(kids, u.gapX(6), layout.Rigid(u.keyCap("RB")),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return u.inset(0, 14, 0, 10).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.E.Layout(gtx, u.note(u.savesState(), 15))
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			for u.exitBtn.Clicked(gtx) {
				if !u.c.Job().Running {
					u.flush()
					u.w.Perform(system.ActionClose)
				}
			}
			gtx.Constraints.Min = image.Point{}
			return u.navButton(gtx, zTop, len(topSections), &u.exitBtn, "Exit", btnQuiet, 44, !u.c.Job().Running)
		}), u.gapX(16))
	return bar(gtx, kids)
}

// bar lays kids out in one line, centred up and down.
func bar(gtx layout.Context, kids []layout.FlexChild) layout.Dimensions {
	return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
	})
}

// savesState is the saves' state in two or three words.
func (u *ui) savesState() string {
	cfg := u.c.Config()
	switch {
	case u.c.Job().Running:
		return "Syncing…"
	case cfg.ServerURL == "" || cfg.Token == "":
		return "No server set"
	case cfg.SavesToken == "":
		return "Saves sync is off"
	case u.onlyConflicts():
		return "Saves to choose"
	case u.savesPend != nil:
		return "Saves to sync"
	case u.savesChecked:
		return "Saves are synced"
	}
	return ""
}

type hint struct{ key, does string }

func (u *ui) hints() []hint {
	if u.browsing != nil {
		return u.browseHints()
	}
	if u.choosing != nil {
		return []hint{{"A", "Use this port"}, {"B", "Cancel"}}
	}
	switch u.screen {
	case screenPlay:
		a := "Play"
		if u.onPortButton() {
			a = "Change port"
		}
		return []hint{{"A", a}, {"X", "Sync"}, {"LT RT", "Game"}, {"Start", "Source ports"}}
	case screenGet:
		return []hint{{"A", "Choose"}, {"X", "Sync"}, {"LT RT", "Game"}, {"B", "Back"}}
	case screenGames:
		switch {
		case u.binding != nil:
			return []hint{{"Esc", "Cancel"}}
		case u.portTab() == tabKeys:
			return []hint{{"A", "Change"}, {"Y", "Clear"}, {"LT RT", "Tab"}, {"B", "Back"}}
		case u.portTab() == tabGyro:
			return []hint{{"A", "Change"}, {"LT RT", "Tab"}, {"B", "Back"}}
		case u.portTab() == tabConfig:
			return []hint{{"Steam X", "Keyboard"}, {"LT RT", "Tab"}, {"B", "Back"}}
		case u.portTab() >= 0:
			return []hint{{"D-pad", "Change"}, {"Y", "Reset"}, {"LT RT", "Tab"}, {"B", "Back"}}
		}
	}
	return []hint{{"A", "Choose"}, {"Steam X", "Keyboard"}, {"B", "Back"}}
}

func (u *ui) bottomBar(gtx layout.Context) layout.Dimensions {
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(u.dp(44))))
	fill(gtx, u.theme.panel)
	kids := []layout.FlexChild{u.gapX(24), layout.Flexed(1, u.bottomLine())}
	for _, h := range u.hints() {
		kids = append(kids, u.gapX(20), layout.Rigid(u.keyCap(h.key)), u.gapX(7), layout.Rigid(u.note(h.does, 14)))
	}
	return bar(gtx, append(kids, u.gapX(24)))
}

// bottomLine says what is going on.
func (u *ui) bottomLine() layout.Widget {
	job := u.c.Job()
	line := func(s string, c style) layout.Widget {
		c.size, c.lines = 15, 1
		return u.text(s, c)
	}
	switch {
	case job.Ask != nil && u.binding == nil:
		return line("The sync waits for your answer.", style{color: u.theme.fg})
	case u.binding != nil:
		return line(u.bindingText(), style{color: u.theme.fg})
	case u.msg != "":
		return line(u.msg, style{color: red})
	case u.setStatus != "" && (u.screen == screenGames || u.screen == screenServer):
		return line(u.setStatus, style{color: u.theme.fg})
	case job.Running && job.Total > 0:
		return line(fmt.Sprintf("Syncing: %s of %s", fmtBytes(job.Done), fmtBytes(job.Total)), style{color: u.theme.fg})
	case job.Running:
		return line("Working…", style{color: u.theme.fg})
	case u.browsing != nil || u.choosing != nil:
		return line("", style{})
	case u.screen == screenGames || u.screen == screenServer && !(u.savesAsked && job.Finished):
		return line("Changes save as you make them.", style{color: u.theme.fg})
	case u.notice != "":
		return line(u.notice, style{color: green})
	case job.Error != "":
		return line(job.Error, style{color: red})
	case job.Finished && job.Summary != "":
		return line(job.Summary, style{color: green})
	case job.Finished:
		return line(fmt.Sprintf("Done: %d synced, %d skipped.", job.Synced, job.Skipped), style{color: green})
	case len(u.updatable()) > 0:
		return line("Newer source ports: "+strings.Join(u.updatable(), ", ")+". Get them under Source ports.", style{color: green})
	}
	return line("", style{})
}

// back is B or Escape on the top sections: out of a form to the list beside it, then to Play.
func (u *ui) back(gtx layout.Context) {
	if u.screen == screenGames && u.nav.cur.zone != zSections && u.zoneKnown(zSections) {
		u.focusAt(gtx, zSections, u.sideIndex())
		return
	}
	gtx.Execute(key.FocusCmd{})
	u.open(screenPlay)
}
