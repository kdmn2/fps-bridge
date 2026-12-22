package gui

import (
	"fmt"
	"image/color"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"fps-bridge/internal/build"
	"fps-bridge/internal/config"
)

// Settings: General sections, then one section per game. Things found on this device are shown
// as found and can be overridden; nothing has to be typed on a handheld unless detection missed.

// Navigation zones of the settings screen.
const (
	zSections = 10
	zBody     = 20
	zSetFoot  = 90
)

// gameSet is one game's settings being edited.
type gameSet struct {
	show                   bool
	baseDir, args, addPath widget.Editor
	baseDirs               []string
	port                   string                    // "" = automatic
	data                   map[string]*widget.Editor // Build: data folder per base game
	found                  map[string][]string       // Build: data folders found per base game
}

// sections lists the settings sections: id and title.
func sections() [][2]string {
	out := [][2]string{{"server", "Server and tokens"}, {"saves", "Saves"}}
	for _, g := range config.AllGames {
		out = append(out, [2]string{g, config.GameTitle(g)})
	}
	return out
}

func (u *ui) openSettings() {
	u.loadSettings()
	u.loadGameSets()
	u.setStatus = ""
	u.screen = screenSettings
	if u.filter != "" {
		u.section = u.filter // open on the game being looked at
	}
}

func (u *ui) closeSettings() {
	u.screen = screenMain
	if u.filter != "" && !u.c.Config().Shown(u.filter) {
		u.setFilter("")
	}
	u.reload()
}

func (u *ui) cycleSection(step int) {
	secs := sections()
	i := 0
	for j, s := range secs {
		if s[0] == u.section {
			i = j
		}
	}
	u.section = secs[(i+step+len(secs))%len(secs)][0]
	u.setBody.Position = layout.Position{}
}

func (u *ui) loadGameSets() {
	u.gameSetsLoaded = true
	cfg := u.c.Config()
	for _, g := range config.AllGames {
		gs := u.gameSet(g)
		gs.show = cfg.Shown(g)
		gs.baseDir.SingleLine, gs.args.SingleLine, gs.addPath.SingleLine = true, true, true
		s := cfg.For(g)
		gs.baseDir.SetText(s.BaseDir)
		gs.args.SetText(s.Args)
		gs.addPath.SetText("")
		gs.port = s.Port
		switch g {
		case config.GameQuake, config.GameQuake2, config.GameHalfLife:
			gs.baseDirs = u.c.GameBaseDirs(g)
		case config.GameBuild:
			gs.found = u.c.BuildDataDirs()
			gs.data = map[string]*widget.Editor{}
			for _, bg := range build.Games {
				ed := &widget.Editor{SingleLine: true}
				ed.SetText(s.DataDirs[bg.Slug])
				gs.data[bg.Slug] = ed
			}
		}
	}
}

// saveAll stores every section.
func (u *ui) saveAll() error {
	if err := u.saveSettings(); err != nil {
		return err
	}
	err := u.c.Update(func(c *config.Config) {
		c.HiddenGames = nil
		for _, g := range config.AllGames {
			gs := u.gameSet(g)
			if !gs.show {
				c.HiddenGames = append(c.HiddenGames, g)
			}
			if g == config.GameDoom {
				continue
			}
			s := c.Settings(g)
			s.Args, s.Port = strings.TrimSpace(gs.args.Text()), gs.port
			if g == config.GameBuild {
				s.DataDirs = map[string]string{}
				for slug, ed := range gs.data {
					if v := strings.TrimSpace(ed.Text()); v != "" {
						s.DataDirs[slug] = v
					}
				}
				continue
			}
			s.BaseDir = strings.TrimSpace(gs.baseDir.Text())
		}
	})
	if err != nil {
		return err
	}
	u.loadGameSets()
	return nil
}

// setRow is one row of a settings section; focus says whether it holds a control.
type setRow struct {
	focus bool
	w     func(gtx layout.Context, item int) layout.Dimensions
}

func (u *ui) settingsView(gtx layout.Context) layout.Dimensions {
	secs := sections()
	u.zone(zSections, &u.setSecList, len(secs))
	u.links(zSections, navLinks{right: zBody, down: zSetFoot})
	rows := u.sectionRows()
	var rowOf []int
	for i, r := range rows {
		if r.focus {
			rowOf = append(rowOf, i)
		}
	}
	u.zone(zBody, &u.setBody, len(rowOf))
	z := u.nav.zones[zBody]
	z.rowOf = rowOf
	u.nav.zones[zBody] = z
	u.links(zBody, navLinks{left: zSections, down: zSetFoot})
	u.rowZone(zSetFoot)
	u.links(zSetFoot, navLinks{up: zBody})

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.label("Settings", u.theme.heading, 26)),
		layout.Rigid(layout.Spacer{Height: u.dp(10)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Dp(u.dp(260))
					gtx.Constraints.Max.X = gtx.Constraints.Min.X
					return u.surface(gtx, u.theme.panel, 10, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
						return layout.UniformInset(u.dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return u.list(&u.setSecList).Layout(gtx, len(secs), func(gtx layout.Context, i int) layout.Dimensions {
								return u.sectionButton(gtx, i, secs[i][0], secs[i][1])
							})
						})
					})
				}),
				layout.Rigid(layout.Spacer{Width: u.dp(14)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					item := map[int]int{}
					for o, r := range rowOf {
						item[r] = o
					}
					return u.list(&u.setBody).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
						return layout.Inset{Bottom: u.dp(10), Right: u.dp(36)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return rows[i].w(gtx, item[i])
						})
					})
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: u.dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			// The Save button is handled in handle (gui.go), before this layout runs.
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.zbutton(gtx, zSetFoot, 0, &u.saveBtn, "Save", true, true)
				}),
				layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.zbutton(gtx, zSetFoot, 1, &u.backBtn, "Back", false, true)
				}),
				layout.Rigid(layout.Spacer{Width: u.dp(14)}.Layout),
				layout.Flexed(1, u.label(u.setStatus, muted, 15)),
				layout.Rigid(u.label("LB/RB: section · B: back (unsaved changes are kept until you leave)", muted, 13)),
			)
		}),
	)
}

// sectionButton is one entry of the settings menu, with its game's colour square and state.
func (u *ui) sectionButton(gtx layout.Context, i int, id, title string) layout.Dimensions {
	b := u.clk("sec:" + id)
	for b.Clicked(gtx) {
		u.section = id
		u.setBody.Position = layout.Position{}
		gtx.Execute(op.InvalidateCmd{}) // the body was laid out for the old section: draw again
	}
	return layout.Inset{Bottom: u.dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return u.focusable(gtx, zSections, i, b, nil, func(gtx layout.Context) layout.Dimensions {
			return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				bg := u.theme.panel
				if id == u.section {
					bg = u.theme.button
				} else if b.Hovered() {
					bg = u.theme.row
				}
				return u.surface(gtx, bg, 8, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Inset{Top: u.dp(12), Bottom: u.dp(12), Left: u.dp(10), Right: u.dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if config.ParseGame(id) != id {
									return layout.Dimensions{}
								}
								return layout.Inset{Right: u.dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return u.badge(gtx, id) })
							}),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(u.label(title, u.theme.fg, 17)),
									layout.Rigid(u.label(u.sectionState(id), u.stateColor(id), 13)),
								)
							}),
						)
					})
				})
			})
		})
	})
}

// sectionState is the short state shown beside a section's name.
func (u *ui) sectionState(id string) string {
	cfg := u.c.Config()
	switch id {
	case "server":
		if cfg.ServerURL == "" || cfg.Token == "" {
			return "not set"
		}
		return "set"
	case "saves":
		if cfg.SavesToken == "" {
			return "off"
		}
		if cfg.SaveSpace == "device" {
			return "this device"
		}
		return "shared"
	}
	gs := u.gameSet(id)
	if gs == nil || !gs.show {
		return "hidden"
	}
	switch id {
	case config.GameDoom:
		if len(cfg.Ports) == 0 {
			return "no ports"
		}
	case config.GameBuild:
		if len(cfg.For(id).Ports) == 0 {
			return "no ports"
		}
		if len(gs.found) == 0 {
			return "no game data"
		}
	default:
		if cfg.For(id).BaseDir == "" {
			return "no game folder"
		}
		if cfg.GamePort(id) == nil {
			return "no port"
		}
	}
	return "ready"
}

func (u *ui) stateColor(id string) color.NRGBA {
	switch u.sectionState(id) {
	case "ready", "set", "shared", "this device":
		return green
	case "hidden", "off":
		return muted
	}
	return orange
}

// Row builders. Each control row registers its item in the body zone.

func (u *ui) rowLabel(text string, c color.NRGBA, size float32) setRow {
	return setRow{w: func(gtx layout.Context, _ int) layout.Dimensions { return u.label(text, c, size)(gtx) }}
}

func (u *ui) rowEditor(label, hint string, ed *widget.Editor) setRow {
	return setRow{focus: true, w: func(gtx layout.Context, item int) layout.Dimensions {
		return u.focusable(gtx, zBody, item, nil, ed, func(gtx layout.Context) layout.Dimensions {
			return u.editorRow(gtx, label, hint, ed)
		})
	}}
}

func (u *ui) rowButton(key, text string, onClick func()) setRow {
	return setRow{focus: true, w: func(gtx layout.Context, item int) layout.Dimensions {
		b := u.clk(key)
		for b.Clicked(gtx) {
			onClick()
		}
		return layout.Flex{}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return u.zbutton(gtx, zBody, item, b, text, false, true)
		}))
	}}
}

func (u *ui) rowToggle(key string, on *bool, text, sub string) setRow {
	return setRow{focus: true, w: func(gtx layout.Context, item int) layout.Dimensions {
		b := u.clk(key)
		for b.Clicked(gtx) {
			*on = !*on
		}
		return u.checkRow(gtx, zBody, item, b, *on, text, sub, nil)
	}}
}

func (u *ui) rowChoice(key string, on bool, text, sub string, pick func()) setRow {
	return setRow{focus: true, w: func(gtx layout.Context, item int) layout.Dimensions {
		b := u.clk(key)
		for b.Clicked(gtx) {
			pick()
		}
		return u.choiceRow(gtx, zBody, item, b, on, text, sub)
	}}
}

// sectionRows builds the shown section's rows.
func (u *ui) sectionRows() []setRow {
	f := func(i int) *widget.Editor { return &u.fields[i].editor }
	fl := func(i int) string { return u.fields[i].label }
	switch u.section {
	case "server":
		tok, stok := "API token", "Saves token (from the server's API page; enables save sync)"
		if u.tokenSet {
			tok += " (saved; leave blank to keep)"
		}
		if u.savesSet {
			stok += " (saved; leave blank to keep)"
		}
		return []setRow{
			u.rowLabel("Server and tokens", u.theme.heading, 21),
			u.rowEditor(fl(0), u.fields[0].hint, f(0)),
			u.rowEditor(tok, "", &u.token),
			u.rowEditor(stok, "", &u.savesTok),
			u.rowEditor(fl(9), u.fields[9].hint, f(9)),
			u.rowEditor(fl(3), "", f(3)),
			u.rowEditor(fl(10), u.fields[10].hint, f(10)),
			u.rowToggle("t:verify", &u.verifyFiles.Value, "Check installed files on every sync",
				"re-downloads or re-unpacks whatever differs from the manager; slower, most of all with big Quake mods"),
		}
	case "saves":
		return []setRow{
			u.rowLabel("Saves", u.theme.heading, 21),
			u.rowToggle("t:auto", &u.autoSaves.Value, "Sync saves automatically when FPS Bridge opens", "needs the saves token"),
			u.rowToggle("t:device", &u.deviceSaves.Value, "Keep this device's saves apart",
				"off: every device shares one save space, so the next device continues where you left off"),
			u.rowLabel("Copy another device's saves here (its name, as on the server's Saves page):", muted, 14),
			u.rowEditor("Device to pull from", "", &u.pullFrom),
			u.rowButton("b:pull", "Pull saves now", func() { u.pullBtn.Click() }),
		}
	case config.GameDoom:
		return u.doomRows(f, fl)
	case config.GameBuild:
		return u.buildRows()
	}
	return u.gameDirRows(u.section)
}

func (u *ui) showRow(g string) setRow {
	gs := u.gameSet(g)
	return u.rowToggle("t:show:"+g, &gs.show, "Show "+config.GameTitle(g)+" in the library", "off: its collections and Play entries are hidden and not synced")
}

func (u *ui) doomRows(f func(int) *widget.Editor, fl func(int) string) []setRow {
	rows := []setRow{u.rowLabel("Doom", u.theme.heading, 21), u.showRow(config.GameDoom)}
	if len(u.engines) > 0 {
		rows = append(rows, u.rowLabel("Engine for new presets", muted, 14))
		cur := strings.TrimSpace(f(1).Text())
		auto := "Automatic"
		if u.engAuto != "" {
			auto += " (" + u.engAuto + ")"
		}
		rows = append(rows, u.rowChoice("e:", cur == "", auto, "", func() { f(1).SetText("") }))
		for _, e := range u.engines {
			name := e.Name
			rows = append(rows, u.rowChoice("e:"+name, cur == name, name, e.Family, func() { f(1).SetText(name) }))
		}
	} else {
		rows = append(rows, u.rowEditor(fl(1), u.fields[1].hint, f(1)))
	}
	rows = append(rows,
		u.rowButton("b:findports", "Find source ports on this device", u.findPorts),
		u.rowEditor(fl(2), u.fields[2].hint, f(2)),
		u.rowEditor(fl(7), u.fields[7].hint, f(7)),
		u.rowEditor(fl(8), u.fields[8].hint, f(8)),
		u.rowToggle("t:sep", &u.sepSaves.Value, "Keep each map's saved games in its own folder", "applies at the next sync"),
		u.rowEditor(fl(5), "", f(5)),
		u.rowEditor(fl(6), "", f(6)),
		u.rowButton("b:launch", "Create couch-doom launcher entries now", u.updateLauncherEntries),
		u.rowButton("b:ports", "Source ports…", func() { u.portsNav.Click() }),
		u.rowButton("b:launchset", "Launch settings…", func() { u.launchNav.Click() }),
		u.rowLabel("One-time import from DoomRunnerPlus:", muted, 14),
		u.rowEditor(fl(4), "", f(4)),
		u.rowButton("b:import", "Import ports, IWAD folder and presets", func() { u.importBtn.Click() }),
	)
	return rows
}

func (u *ui) gameDirRows(g string) []setRow {
	gs := u.gameSet(g)
	cfg := u.c.Config()
	title := config.GameTitle(g)
	folder := map[string]string{config.GameQuake: "id1/pak0.pak", config.GameQuake2: "baseq2/pak0.pak", config.GameHalfLife: "valve/halflife.wad"}[g]
	rows := []setRow{u.rowLabel(title, u.theme.heading, 21), u.showRow(g),
		u.rowLabel("Game folder: the one holding "+folder+". Mods are installed beside it, one folder each.", muted, 14)}
	cur := strings.TrimSpace(gs.baseDir.Text())
	typed := cur != ""
	for _, d := range gs.baseDirs {
		if d == cur {
			typed = false
		}
	}
	if typed {
		// A typed path is the choice too: shown ticked, with what is in it.
		sub := "typed; press Save to use it"
		if !u.c.IsGameBaseDir(g, cur) {
			sub = "no " + folder + " here yet: press Save to use it; base files the server offers are put here"
		}
		rows = append(rows, u.rowChoice("bd:"+g+":typed", true, cur, sub, func() {}))
	}
	for _, d := range gs.baseDirs {
		d := d
		rows = append(rows, u.rowChoice("bd:"+g+":"+d, d == cur, d, "", func() { gs.baseDir.SetText(d) }))
	}
	if len(gs.baseDirs) == 0 {
		rows = append(rows, u.rowLabel("None found in Steam (also on the SD card), GOG, Heroic or the ports' folders.", orange, 14))
	}
	rows = append(rows, u.rowEditor("Or type its path", "", &gs.baseDir))
	rows = append(rows, u.rowLabel("Port used by Play (the list is in order of preference)", muted, 14))
	auto := "Automatic (first usable one)"
	if p := cfg.GamePort(g); p != nil && gs.port == "" {
		auto += ": " + p.Label()
	}
	rows = append(rows, u.rowChoice("p:"+g+":", gs.port == "", auto, "", func() { gs.port = "" }))
	for _, p := range cfg.For(g).Ports {
		label, sub := p.Label(), p.Path
		if prob := p.Problem(); prob != "" {
			sub = "not usable: " + prob
		}
		rows = append(rows, u.rowChoice("p:"+g+":"+label, gs.port == label, label, sub, func() { gs.port = label }))
	}
	rows = append(rows,
		u.rowButton("b:scan:"+g, "Find "+title+" ports on this device", func() {
			added, err := u.c.ScanGamePorts(g)
			u.setStatus = scanStatus(title, added, err)
			gs.baseDirs = u.c.GameBaseDirs(g)
		}),
		u.rowEditor("Add a port program by path", "", &gs.addPath),
		u.rowButton("b:add:"+g, "Add program", func() {
			if err := u.c.AddGamePort(g, gs.addPath.Text()); err != nil {
				u.setStatus = "Could not add: " + err.Error()
			} else {
				u.setStatus = "Added."
				gs.addPath.SetText("")
			}
		}),
		u.rowEditor("Extra arguments for every "+title+" launch", "", &gs.args),
	)
	return append(rows, u.portSettingsRows(g)...)
}

func (u *ui) buildRows() []setRow {
	g := config.GameBuild
	gs := u.gameSet(g)
	cfg := u.c.Config()
	rows := []setRow{u.rowLabel("Build engine games", u.theme.heading, 21), u.showRow(g),
		u.rowLabel("Game data (never downloaded). Found in Steam (also on the SD card), GOG and Heroic folders; type a folder to override.", muted, 14)}
	for _, bg := range build.Games {
		bg := bg
		state := "not found: " + bg.File
		if d := gs.found[bg.Slug]; len(d) > 0 {
			state = "found: " + d[0]
		}
		rows = append(rows, u.rowEditor(bg.Title+" · "+state, "folder holding "+bg.File, gs.data[bg.Slug]))
	}
	rows = append(rows, u.rowLabel("Ports, in order of preference per game (the first one installed is used):", muted, 14))
	for _, bg := range build.Games {
		rows = append(rows, u.rowLabel(fmt.Sprintf("%s: %s", bg.Title, strings.Join(bg.Ports, " › ")), u.theme.fg, 15))
	}
	rows = append(rows, u.rowChoice("p:build:", gs.port == "", "Automatic: the best installed port for each game", "", func() { gs.port = "" }))
	for _, p := range cfg.For(g).Ports {
		label, sub := p.Label(), p.Path
		if prob := p.Problem(); prob != "" {
			sub = "not usable: " + prob
		}
		rows = append(rows, u.rowChoice("p:build:"+label, gs.port == label, "Prefer "+label, sub+" (for the games it runs)", func() { gs.port = label }))
	}
	rows = append(rows,
		u.rowButton("b:scan:build", "Find Build ports on this device", func() {
			added, err := u.c.ScanBuildPorts()
			u.setStatus = scanStatus("Build", added, err)
		}),
		u.rowEditor("Add a port program by path", "", &gs.addPath),
		u.rowButton("b:add:build", "Add program", func() {
			if err := u.c.AddBuildPort(gs.addPath.Text()); err != nil {
				u.setStatus = "Could not add: " + err.Error()
			} else {
				u.setStatus = "Added."
				gs.addPath.SetText("")
			}
		}),
		u.rowEditor("Extra arguments for every Build launch", "", &gs.args),
	)
	return rows
}

func scanStatus(title string, added []string, err error) string {
	switch {
	case err != nil:
		return "Scan failed: " + err.Error()
	case len(added) == 0:
		return "No new " + title + " ports found."
	}
	return "Added: " + strings.Join(added, ", ")
}

// gameSet returns game's settings being edited, creating them on first use.
func (u *ui) gameSet(g string) *gameSet {
	if !u.gameSetsLoaded {
		u.loadGameSets() // first use: read the saved values, so nothing shows as hidden by mistake
	}
	gs := u.gameSets[g]
	if gs == nil {
		gs = &gameSet{}
		u.gameSets[g] = gs
	}
	return gs
}
