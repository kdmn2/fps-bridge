package gui

import (
	"fmt"
	"image/color"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"fps-bridge/internal/build"
	"fps-bridge/internal/config"
	"fps-bridge/internal/portset"
	"fps-bridge/internal/update"
)

// The forms of Source ports and Saves and server. Things found on this device are shown as found
// and can be overridden; nothing has to be typed on a handheld unless detection missed. There is
// no Save button: see autosave (shell.go).

// Navigation zones of the settings screen.
const (
	zSections = 10
	zBody     = 20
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

func (u *ui) loadGameSets() {
	u.gameSetsLoaded = true
	u.noMusic = u.c.MusicDeclined()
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

// storeAll stores every section.
func (u *ui) storeAll() error {
	if err := u.saveSettings(); err != nil {
		return err
	}
	return u.c.Update(func(c *config.Config) {
		c.HiddenGames = nil
		for _, g := range config.AllGames {
			gs := u.gameSet(g)
			if !gs.show {
				c.HiddenGames = append(c.HiddenGames, g)
			}
			if g == config.GameDoom {
				c.Launch.Args = strings.TrimSpace(gs.args.Text())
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
}

// setRow is one row of a settings section; focus says whether it holds a control.
type setRow struct {
	focus bool
	pair  bool // two controls, items item and item+1
	w     func(gtx layout.Context, item int) layout.Dimensions
}

// sectionState is the short state shown beside a section's name.
func (u *ui) sectionState(id string) string {
	cfg := u.c.Config()
	gs := u.gameSet(id)
	if gs == nil || !gs.show {
		return "hidden"
	}
	switch id {
	case config.GameDoom:
		if cfg.GamePort(id) == nil {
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
	if u.portUpdates(id) > 0 {
		return "newer port available"
	}
	return "ready"
}

func (u *ui) stateColor(id string) color.NRGBA {
	switch u.sectionState(id) {
	case "ready", "newer port available":
		return green
	case "hidden":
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

// rowPath is a field for a folder or a file, which can be looked for instead of typed.
func (u *ui) rowPath(label, hint string, ed *widget.Editor, ask pathAsk) setRow {
	return setRow{focus: true, pair: true, w: func(gtx layout.Context, item int) layout.Dimensions {
		b := u.clk(fmt.Sprintf("browse:%p", ed))
		for b.Clicked(gtx) {
			u.browse(ed, ask)
		}
		return u.pathRow(gtx, label, hint, ed, func(part int, w layout.Widget) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				if part == 0 {
					return u.focusable(gtx, zBody, item, nil, ed, w)
				}
				return u.focusable(gtx, zBody, item+1, b, nil, w)
			}
		}, b)
	}}
}

func (u *ui) rowButton(key, text string, onClick func()) setRow {
	return setRow{focus: true, w: func(gtx layout.Context, item int) layout.Dimensions {
		b := u.clk(key)
		for b.Clicked(gtx) {
			onClick()
		}
		return layout.Flex{}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return u.navButton(gtx, zBody, item, b, text, btnQuiet, 0, true)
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

func (u *ui) doomRows() []setRow {
	g := config.GameDoom
	f := func(i int) *widget.Editor { return &u.fields[i].editor }
	fl := func(i int) string { return u.fields[i].label }
	cfg := u.c.Config()
	rows := []setRow{u.gameHead(g), u.rowHead("Game folder"),
		u.rowPath(fl(7), u.fields[7].hint, f(7), askIWADs("IWAD folder")),
		u.rowEditor(fl(2), u.fields[2].hint, f(2)),
		u.rowHead("Port that starts Doom maps"),
		u.rowLabel("A map can ask for another one on the server's page. Maps that need ZDoom's features start with UZDoom or its kind.", muted, 15)}
	cur := strings.TrimSpace(f(1).Text())
	auto := "The first of the list that works"
	if p := cfg.GamePort(g); p != nil && cur == "" {
		auto = "Now " + p.Label()
	}
	rows = append(rows, u.rowChoice("e:", cur == "", "Automatic", auto, func() { f(1).SetText("") }))
	for _, v := range cfg.For(g).Ports {
		p := cfg.DoomPort(v)
		if p == nil {
			continue
		}
		name, label, where := p.Name, v.Label(), v.Path
		usable := v.Problem() == ""
		if !usable {
			where = "Not usable: " + v.Problem()
		}
		r := u.rowChoice("e:"+name, strings.EqualFold(cur, name), label, where, func() { f(1).SetText(name) })
		if usable && portset.SchemeFor(v) != nil {
			r = u.withSettings(r, g, label)
		}
		rows = append(rows, r)
	}
	rows = append(rows, u.offerRows(g)...)
	rows = append(rows, u.missingRow(g)...)
	return append(rows,
		u.rowButton("b:findports", "Search this device again", u.findPorts),
		u.rowButton("b:ports", "More about the ports: add one by its path, launch options…", func() { u.portsNav.Click() }),
		u.rowButton("b:launchset", "Launch settings for every port…", func() { u.launchNav.Click() }),
		u.rowHead("Saved games"),
		u.rowPath(fl(8), u.fields[8].hint, f(8), pathAsk{title: "Saves folder"}),
		u.rowToggle("t:sep", &u.sepSaves.Value, "Keep each map's saved games in its own folder", ""),
		u.rowHead("couch-doom, if you use it as well"),
		u.rowPath(fl(5), "", f(5), pathAsk{title: "couch-doom state folder"}),
		u.rowPath(fl(6), "", f(6), askProgram("couch-doom program", nil)),
		u.rowButton("b:launch", "Create couch-doom launcher entries now", u.updateLauncherEntries),
		u.rowLabel("One-time import from DoomRunnerPlus:", muted, 14),
		u.rowPath(fl(4), "", f(4), pathAsk{title: "DoomRunnerPlus options.json", files: endsIn(".json")}),
		u.rowButton("b:import", "Import ports, IWAD folder and presets", func() { u.importBtn.Click() }),
	)
}

func (u *ui) buildRows() []setRow {
	g := config.GameBuild
	gs := u.gameSet(g)
	cfg := u.c.Config()
	rows := []setRow{u.gameHead(g),
		u.rowLabel("Game data (never downloaded). Found in Steam (also on the SD card), GOG and Heroic folders; choose another with … or type it.", muted, 14)}
	for _, bg := range build.Games {
		bg := bg
		state := "not found: " + bg.File
		if d := gs.found[bg.Slug]; len(d) > 0 {
			state = "found: " + d[0]
		}
		rows = append(rows, u.rowPath(bg.Title+" · "+state, "folder holding "+bg.File, gs.data[bg.Slug], askBuildDir(bg, gs.found[bg.Slug])))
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
	rows = append(rows, u.offerRows(g)...)
	add := func() {
		if err := u.c.AddBuildPort(gs.addPath.Text()); err != nil {
			u.setStatus = "Could not add: " + err.Error()
		} else {
			u.setStatus = "Added."
			gs.addPath.SetText("")
		}
	}
	rows = append(rows,
		u.rowButton("b:scan:build", "Find Build ports on this device", func() {
			added, err := u.c.ScanBuildPorts()
			u.setStatus = scanStatus("Build", added, err)
		}),
		u.rowPath("Add a port program by path", "", &gs.addPath, askProgram("Add a Build port", add)),
		u.rowButton("b:add:build", "Add program", add),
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

// updateLine and updateButton are the bridge's own update on Saves and server.
func (u *ui) updateLine() string {
	switch {
	case u.updBusy && u.upd != nil:
		return fmt.Sprintf("Downloading %s… %s of %s", u.upd.Tag, fmtBytes(u.updDone), fmtBytes(u.upd.Size))
	case u.updErr != "":
		return u.updErr
	}
	return u.updState
}

func (u *ui) updateButton() string {
	if u.upd != nil {
		return "Update to " + u.upd.Tag
	}
	return "Look for a newer version"
}

func (u *ui) copySettings(from string) {
	u.setStatus = ""
	if err := u.c.CopySettings(from); err != nil {
		u.setStatus = err.Error()
		return
	}
	u.savesPend, u.savesRecheck, u.savesAsked = nil, true, true
}

// serverRows is the Saves and server page.
func (u *ui) serverRows() []setRow {
	f := func(i int) *widget.Editor { return &u.fields[i].editor }
	fl := func(i int) string { return u.fields[i].label }
	tok, stok := "API token", "Saves token (from the server's API page; enables save sync)"
	if u.tokenSet {
		tok += " (saved; leave blank to keep)"
	}
	if u.savesSet {
		stok += " (saved; leave blank to keep)"
	}
	rows := append([]setRow{u.pageHead("Saves and server", "Where maps come from, and where your saves go.")}, u.conflictRows()...)
	return append(rows,
		u.rowHead("Server"),
		u.rowEditor(fl(0), u.fields[0].hint, f(0)),
		u.rowEditor(tok, "", &u.token),
		u.rowEditor(stok, "", &u.savesTok),
		u.rowEditor(fl(9), u.fields[9].hint, f(9)),
		u.rowHead("Saves"),
		u.rowToggle("t:auto", &u.autoSaves.Value, "Sync saves automatically when FPS Bridge opens", "needs the saves token"),
		u.rowToggle("t:device", &u.deviceSaves.Value, "Keep this device's saves apart",
			"off: every device shares one save space, so the next device continues where you left off"),
		u.rowEditor("Copy another device's saves here (its name, as on the server's Saves page)", "", &u.pullFrom),
		u.rowButton("b:pull", "Copy its saves now", func() { u.pullBtn.Click() }),
		u.rowHead("Settings files"),
		u.rowLabel("The settings of your source ports are backed up with the saves, for this device alone: other devices keep their own.", muted, 15),
		u.rowEditor("Copy another device's settings here (its name, as on the server's Saves page)", "", &u.settingsFrom),
		u.rowButton("b:settings", "Copy its settings now", func() {
			from := strings.TrimSpace(u.settingsFrom.Text())
			if from == "" {
				u.setStatus = "Type the other device's name first."
				return
			}
			u.copySettings(from)
		}),
		u.rowButton("b:restore", "Bring this device's settings back from the backup", func() { u.copySettings("") }),
		u.rowHead("FPS Bridge "+update.Version),
		u.rowLabel(u.updateLine(), muted, 15),
		u.rowButton("b:update", u.updateButton(), func() {
			if u.upd != nil {
				u.updBtn.Click()
				return
			}
			u.checkUpdate()
		}),
		u.rowHead("This device"),
		u.rowPath(fl(3), "", f(3), pathAsk{title: "Download folder"}),
		u.rowEditor(fl(10), u.fields[10].hint, f(10)),
		u.rowToggle("t:verify", &u.verifyFiles.Value, "Check installed files on every sync",
			"re-downloads or re-unpacks whatever differs from the manager; slower, most of all with big Quake mods"),
	)
}
