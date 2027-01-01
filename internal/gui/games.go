package gui

import (
	"image"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"fps-bridge/internal/build"
	"fps-bridge/internal/config"
	"fps-bridge/internal/ctl"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/portset"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/state"
)

// Source ports: the games in a list at the left, with the ports of the open one below it, and
// beside it the game's page (folder, which port) or a port's settings (portpage.go).

func buildSlugs() []string {
	var out []string
	for _, g := range build.Games {
		out = append(out, g.Slug)
	}
	return out
}

// sideRow is a line of the list: a game, or one of its ports.
type sideRow struct {
	game string
	port string // label, "" for the game itself
}

// settingPorts are the ports of g whose settings the bridge handles.
func (u *ui) settingPorts(g string) []quake.Port {
	if quake.SpecFor(g) == nil && g != config.GameDoom {
		return nil
	}
	var out []quake.Port
	for _, p := range u.c.Config().For(g).Ports {
		// Doom's others have their launch options only, under More ports.
		if p.Problem() == "" && (g != config.GameDoom || portset.SchemeFor(p) != nil) {
			out = append(out, p)
		}
	}
	return out
}

func (u *ui) sideRows() []sideRow {
	var out []sideRow
	for _, g := range config.AllGames {
		out = append(out, sideRow{game: g})
		if g == u.section {
			for _, p := range u.settingPorts(g) {
				out = append(out, sideRow{g, p.Label()})
			}
		}
	}
	return out
}

func (u *ui) sideIndex() int {
	for i, r := range u.sideRows() {
		if r.game == u.section && r.port == u.portLabel {
			return i
		}
	}
	return 0
}

// openGames goes back to the page p was on (back: there was one), unless the library shows another
// game since. Else it starts on the game being looked at, at its port's settings when there are any.
func (u *ui) openGames(p place, back bool) {
	if back && (u.filter == "" || u.filter == p.filter) {
		label := u.portLabel
		u.showPort(u.section, label) // reads the port's settings again
		u.wantFocus(zSections, u.sideIndex())
		if u.portLabel == label { // the port is still there
			u.setBody.Position = p.body
			u.resume(p)
		}
		return
	}
	g := u.filter
	if g == "" {
		if p := ctl.Continue(u.play); p != nil {
			g = p.Game
		}
	}
	if g == "" && len(u.play) > 0 {
		g = u.play[0].Game
	}
	if g == "" {
		g = u.section
	}
	if config.ParseGame(g) != g {
		g = config.GameDoom
	}
	cfg := u.c.Config()
	label := ""
	if p := cfg.GamePort(g); p != nil && portset.SchemeFor(*p) != nil {
		label = p.Label()
	}
	u.showPort(g, label)
	u.wantFocus(zSections, u.sideIndex())
}

// showPort opens a game's page (label "") or one of its ports.
func (u *ui) showPort(g, label string) {
	if g != u.section || label != u.portLabel {
		u.flush()
		u.stopBinding()
		u.setStatus = ""
		u.setBody.Position = layout.Position{}
	}
	u.section, u.portLabel, u.edit = g, label, nil
	if label == "" {
		return
	}
	for _, p := range u.settingPorts(g) {
		if p.Label() == label {
			u.openEditor(g, p)
			return
		}
	}
	u.portLabel = ""
}

func (u *ui) openEditor(g string, p quake.Port) {
	st, err := state.Load(config.DataDir())
	if err != nil {
		st = &state.State{}
		u.setStatus = "Could not read what is installed: " + err.Error()
	}
	cfg := u.c.Config()
	u.edit = portset.Edit(&cfg, st, g, p, fsutil.Home())
	u.ownText.SetText(u.edit.Own())
	u.dropAsked = false
	if n := len(u.tabs()); u.tab >= n {
		u.tab = n - 1
	}
}

func (u *ui) gamesView(gtx layout.Context) layout.Dimensions {
	rows := u.sideRows()
	u.zone(zSections, &u.setSecList, len(rows))
	u.links(zSections, navLinks{right: zBody, up: zTop})
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(u.dp(264)), gtx.Constraints.Max.Y))
			fill(gtx, u.theme.panel)
			return u.inset(12, 10, 12, 10).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return u.list(&u.setSecList).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
					return u.sideRow(gtx, i, rows[i])
				})
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return u.inset(18, 8, 0, 24).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if u.edit != nil {
					return u.portView(gtx)
				}
				u.links(zBody, navLinks{left: zSections, up: zTop})
				return u.formView(gtx, u.gamePage())
			})
		}),
	)
}

// sideName is a port's label, without its kind when no other port here has the same name.
func (u *ui) sideName(r sideRow) string {
	name, n := "", 0
	ps := u.settingPorts(r.game)
	for _, p := range ps {
		if p.Label() == r.port {
			name = p.Name
		}
	}
	for _, p := range ps {
		if p.Name == name {
			n++
		}
	}
	if n != 1 {
		return r.port
	}
	return name
}

func (u *ui) sideRow(gtx layout.Context, i int, r sideRow) layout.Dimensions {
	b := u.clk("side:" + r.game + ":" + r.port)
	for b.Clicked(gtx) {
		u.showPort(r.game, r.port)
	}
	on := r.game == u.section && r.port == u.portLabel
	bg := u.theme.panel
	switch {
	case on:
		bg = u.theme.button
	case b.Hovered():
		bg = u.theme.row
	}
	left := float32(0)
	if r.port != "" {
		left = 42
	}
	return u.inset(2, 0, 2, left).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return u.focusable(gtx, zSections, i, b, nil, func(gtx layout.Context) layout.Dimensions {
			return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				if r.port != "" {
					return u.box(gtx, bg, 8, 46, u.inset(4, 12, 4, 14), u.strong(u.sideName(r), 17))
				}
				return u.box(gtx, bg, 8, 56, u.inset(4, 10, 4, 10), func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.badge(gtx, r.game) }), u.gapX(12),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(u.strong(config.GameTitle(r.game), 17)),
								layout.Rigid(u.text(u.sectionState(r.game), style{size: 13, color: u.stateColor(r.game), lines: 1})))
						}))
				})
			})
		})
	})
}

// gamePage is a game's own page.
func (u *ui) gamePage() []setRow {
	switch u.section {
	case config.GameDoom:
		return u.doomRows()
	case config.GameBuild:
		return u.buildRows()
	}
	return u.gameDirRows(u.section)
}

// formView lays out a settings page: rows in one scrolling list, controls in zone zBody.
func (u *ui) formView(gtx layout.Context, rows []setRow) layout.Dimensions {
	var rowOf []int
	for i, r := range rows {
		if r.focus {
			rowOf = append(rowOf, i)
		}
		if r.pair {
			rowOf = append(rowOf, i)
		}
	}
	u.zone(zBody, &u.setBody, len(rowOf))
	z := u.nav.zones[zBody]
	z.rowOf = rowOf
	u.nav.zones[zBody] = z
	item := map[int]int{}
	for o, r := range rowOf {
		if o == 0 || rowOf[o-1] != r {
			item[r] = o
		}
	}
	return u.list(&u.setBody).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		return u.inset(0, 0, 8, 0).Layout(gtx, func(gtx layout.Context) layout.Dimensions { return rows[i].w(gtx, item[i]) })
	})
}

// gameHead is a game page's title with the switch that shows the game in the library.
func (u *ui) gameHead(g string) setRow {
	gs := u.gameSet(g)
	state := u.sectionState(g)
	if state != "" {
		state = strings.ToUpper(state[:1]) + state[1:]
	}
	return setRow{focus: true, w: func(gtx layout.Context, item int) layout.Dimensions {
		b := u.clk("t:show:" + g)
		for b.Clicked(gtx) {
			gs.show = !gs.show
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(u.title(config.GameTitle(g), 32)),
					layout.Rigid(u.text(state, style{size: 15, color: u.stateColor(g), lines: 1})))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return u.focusable(gtx, zBody, item, b, nil, func(gtx layout.Context) layout.Dimensions {
					return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return u.box(gtx, u.theme.bg, 8, 46, u.inset(4, 8, 4, 12), func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(u.text("Show in the library", style{size: 16, color: u.theme.fg, lines: 1})), u.gapX(14), layout.Rigid(u.switchMark(gs.show)))
						})
					})
				})
			}))
	}}
}

func (u *ui) rowHead(s string) setRow {
	return setRow{w: func(gtx layout.Context, _ int) layout.Dimensions {
		return u.inset(12, 0, 0, 0).Layout(gtx, u.title(s, 21))
	}}
}

// dashed is a bordered row for what is not here.
func (u *ui) dashed(gtx layout.Context, w layout.Widget) layout.Dimensions {
	dims := u.box(gtx, u.theme.bg, 8, 62, u.inset(8, 10, 8, 18), w)
	r := gtx.Dp(u.dp(8))
	paint.FillShape(gtx.Ops, keyLine, clip.Stroke{Path: clip.UniformRRect(image.Rectangle{Max: dims.Size}, r).Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
	return dims
}

// missingPorts names the known ports of g this device does not have.
func (u *ui) missingPorts(g string) string {
	here := map[string]bool{}
	for _, p := range u.c.Config().For(g).Ports {
		if p.Problem() == "" {
			here[config.Slug(p.Name)] = true
		}
	}
	for _, o := range u.offers {
		if o.Game == g {
			here[config.Slug(o.Port)] = true // it has a row of its own
		}
	}
	var known, out []string
	if s := quake.SpecFor(g); s != nil {
		known = s.PortNames()
	} else {
		for _, n := range runner.KnownNames() {
			known = append(known, runner.Title(n))
		}
	}
	for _, n := range known {
		if !here[config.Slug(n)] {
			out = append(out, n)
		}
	}
	return strings.Join(out, ", ")
}

// withSettings puts a button beside a port's row that opens its settings.
func (u *ui) withSettings(r setRow, g, label string) setRow {
	pickRow := r.w
	r.w = func(gtx layout.Context, item int) layout.Dimensions {
		b := u.clk("ps:" + g + ":" + label)
		for b.Clicked(gtx) {
			u.showPort(g, label)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return pickRow(gtx, item) }), u.gapX(8),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return u.tapButton(gtx, b, "Settings", btnPrimary, 0, true)
			}))
	}
	return r
}

func (u *ui) missingRow(g string) []setRow {
	missing := u.missingPorts(g)
	if missing == "" {
		return nil
	}
	return []setRow{{w: func(gtx layout.Context, _ int) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return u.dashed(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(u.strong("Not on this device", 17)), layout.Rigid(u.note(missing, 15)))
		})
	}}}
}

func (u *ui) gameDirRows(g string) []setRow {
	gs := u.gameSet(g)
	cfg := u.c.Config()
	title := config.GameTitle(g)
	folder := map[string]string{config.GameQuake: "id1/pak0.pak", config.GameQuake2: "baseq2/pak0.pak", config.GameHalfLife: "valve/halflife.wad"}[g]
	rows := []setRow{u.gameHead(g), u.rowHead("Game folder"),
		u.rowLabel("The one holding "+folder+". Mods are installed beside it, one folder each.", muted, 15)}
	cur := strings.TrimSpace(gs.baseDir.Text())
	typed := cur != ""
	for _, d := range gs.baseDirs {
		typed = typed && d != cur
	}
	sub := func(d string) string {
		f := u.folder(g, d)
		if !f.good {
			return "No " + folder + " here. Copy it here, or choose another folder."
		}
		switch f.mods {
		case 0:
			return title + " found"
		case 1:
			return title + " found, 1 mod installed"
		}
		return title + " found, " + itoa(f.mods) + " mods installed"
	}
	if typed {
		rows = append(rows, u.folderRow(g, cur, sub(cur), true, func() {}))
	}
	for _, d := range gs.baseDirs {
		rows = append(rows, u.folderRow(g, d, sub(d), d == cur, func() { gs.baseDir.SetText(d) }))
	}
	if len(gs.baseDirs) == 0 && !typed {
		rows = append(rows, u.rowLabel("None found in Steam (also on the SD card), GOG, Heroic or the ports' folders.", orange, 15))
	}
	rows = append(rows, u.rowPath("Another folder", "", &gs.baseDir, u.askGameDir(g, title, folder)), u.rowHead("Port that starts "+title+" maps"),
		u.rowLabel("A map keeps the port it was first played with. Choose another one for it on the Play page.", muted, 15))
	auto := "The first of the list that works"
	if p := cfg.GamePort(g); p != nil && gs.port == "" {
		auto = "Now " + p.Label()
	}
	rows = append(rows, u.rowChoice("p:"+g+":", gs.port == "", "Automatic", auto, func() { gs.port = "" }))
	for _, p := range cfg.For(g).Ports {
		label, where := p.Label(), p.Path
		usable := p.Problem() == ""
		if !usable {
			where = "Not usable: " + p.Problem()
		} else if p.Flatpak != "" {
			where = p.Flatpak
		}
		r := u.rowChoice("p:"+g+":"+label, gs.port == label, label, where, func() { gs.port = label })
		if usable {
			r = u.withSettings(r, g, label)
		}
		rows = append(rows, r)
	}
	rows = append(rows, u.offerRows(g)...)
	rows = append(rows, u.missingRow(g)...)
	if u.noMusic {
		rows = append(rows, u.rowButton("b:music:"+g, "Ask me again about the server's music", func() {
			if err := u.c.AskMusicAgain(); err != nil {
				u.setStatus = err.Error()
				return
			}
			u.noMusic, u.setStatus = false, "The next sync asks again."
		}))
	}
	add := func() { u.addGamePort(g) }
	return append(rows,
		u.rowButton("b:scan:"+g, "Search this device again", func() {
			u.scanGamePorts(g)
			gs.baseDirs = u.c.GameBaseDirs(g)
		}),
		u.rowPath("Add a port by its path", "/home/deck/Apps/…", &gs.addPath, askProgram("Add a port for "+title, add)),
		u.rowButton("b:add:"+g, "Add program", add))
}

// gameFolder is what a folder chosen for a game holds.
type gameFolder struct {
	good bool // the game itself
	mods int  // those the bridge installed
}

// folder looks into a game folder once: the page asks in every frame.
func (u *ui) folder(g, d string) gameFolder {
	k := g + "|" + d
	f, ok := u.folders[k]
	if !ok {
		f.good = u.c.IsGameBaseDir(g, d)
		for _, m := range u.c.GameMods(g) {
			if m.BaseDir == d && m.AddonOf == "" {
				f.mods++
			}
		}
		u.folders[k] = f
	}
	return f
}

// reloadPlay reads what can be played again, after a sync or another change.
func (u *ui) reloadPlay() {
	u.play = u.c.PlayItems()
	clear(u.folders)
}

// folderRow is a game folder to choose; one without the game in it says so in orange.
func (u *ui) folderRow(g, dir, sub string, on bool, pick func()) setRow {
	good := u.folder(g, dir).good
	return setRow{focus: true, w: func(gtx layout.Context, item int) layout.Dimensions {
		b := u.clk("bd:" + g + ":" + dir)
		for b.Clicked(gtx) {
			pick()
		}
		if !good {
			u.rowWarn, sub = sub, ""
			defer func() { u.rowWarn = "" }()
		}
		return u.choiceRow(gtx, zBody, item, b, on, dir, sub)
	}}
}

// pageHead heads a page without a game.
func (u *ui) pageHead(s, sub string) setRow {
	return setRow{w: func(gtx layout.Context, _ int) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(u.title(s, 32)),
			layout.Rigid(u.text(sub, style{size: 15, color: muted, weight: font.Normal})))
	}}
}

// serverView is Saves and server.
func (u *ui) serverView(gtx layout.Context) layout.Dimensions {
	u.links(zBody, navLinks{up: zTop})
	return u.inset(18, 8, 0, 24).Layout(gtx, func(gtx layout.Context) layout.Dimensions { return u.formView(gtx, u.serverRows()) })
}
