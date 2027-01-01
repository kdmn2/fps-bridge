// Package gui is the native touch-friendly window used in Game Mode.
package gui

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gioui.org/app"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
	"fps-bridge/internal/couchdoom"
	"fps-bridge/internal/ctl"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/gamepad"
	"fps-bridge/internal/gyro"
	"fps-bridge/internal/portset"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/savesync"
	"fps-bridge/internal/update"
)

type screen int

const (
	screenPlay screen = iota
	screenGet
	screenGames  // source ports: games, ports, their settings
	screenServer // saves and server
	screenPorts  // the Doom ports' launcher entries
	screenLaunch
	screenCrash // what a game that failed printed
)

type field struct {
	label  string
	hint   string
	editor widget.Editor
	get    func(c ctlCfg) string
}

type ctlCfg struct{ ServerURL, Engine, DefaultIWAD, LibraryDir, OptionsPath, CouchDoomStateDir, CouchDoomPath, IWADDir, SavesDir, DeviceID, UIPercent string }

type ui struct {
	c     *ctl.Controller
	w     *app.Window
	th    *material.Theme
	scale float32

	fixedScale     bool // FPS_BRIDGE_SCALE is set: do not follow the window size
	uiPercent      int  // the player's adjustment of the automatic scale
	screen         screen
	filter         string // game the library shows, "" = every game
	theme          theme  // colours, accent from the filter
	gen            int    // bumped on each reload, so a late answer is dropped
	nav            navState
	places         map[screen]place // where each top section was left
	pads           chan gamepad.Action
	clicks         map[string]*widget.Clickable // rows made each frame, by key
	roundTick      bool                         // tick draws a radio dot (inside choiceRow)
	partTick       bool                         // tick draws a dash: part of a collection is chosen
	rowIndent      float32                      // checkRow's left inset, for a package row under its collection
	rowWarn        string                       // checkRow adds this as an amber line (collections' missing base games)
	gameSets       map[string]*gameSet          // per-game settings being edited
	gameSetsLoaded bool
	section        string // game shown in Source ports
	portLabel      string // its port whose settings are shown, "" = the game's own page

	// a port's settings
	edit      *portset.Editor
	tab       int
	floats    map[string]*widget.Float
	sliding   map[string]float64 // sliders being dragged: stored when let go
	binding   *binding           // a key being chosen
	ownText   widget.Editor
	madeList  widget.List
	dropAsked bool
	edits     int             // changes stored
	browsing  *browser        // choosing a folder or a file, over everything else
	gyroHere  bool            // this device can lend its gyro to a port
	baseSeen  map[string]bool // folders that hold their game

	changed         *portset.Changed // changed in the last game's menu, not answered yet
	notice          string
	stored          string // fingerprint of what is saved
	changedSettings bool   // since the settings were opened
	savesChecked    bool   // the saves were compared with the server and match

	// ports to download (getports.go)
	offers     []ctl.PortOffer
	offersAt   time.Time
	offersErr  string
	offersBusy bool
	asked      syncAsk         // what the running sync asks
	getting    []ctl.PortOffer // the first is being downloaded, the others wait
	getDone    int64
	getTotal   int64

	setSecList widget.List
	setBody    widget.List

	// library
	lib       []ctl.LibraryCollection
	checked   map[string]bool // collection ids, package ids and "other" chosen
	loaded    bool            // checked holds the choice (it is kept across Reload)
	expanded  map[string]bool // collections opened to list their packages
	colRows   []colRow        // the collection list's rows this frame
	play      []ctl.PlayItem
	playList  widget.List
	chipList  layout.List
	delBtn    widget.Clickable
	colsErr   string
	loading   bool
	colList   widget.List
	logList   widget.List
	allBtn    widget.Clickable
	noneBtn   widget.Clickable
	reloadBtn widget.Clickable
	delFiles  widget.Bool

	// self-update
	upd        *update.Release // newer release offered, nil if none
	updBusy    bool
	wasInFront bool // the window had the focus at some time
	updDone    int64
	updErr     string
	updState   string // what the last check for one found, in words
	updBtn     widget.Clickable
	laterBtn   widget.Clickable

	pictures map[string]*pictureOp // Play list pictures by file
	crash    crashState            // the last game, when it failed

	// packages sent to this device from the server's pages
	sent                 []bmm.SentPackage
	sentTicked           map[string]bool // ticked once; the player may untick them
	sentSync, sentRefuse widget.Clickable

	// actions
	syncBtn        widget.Clickable
	savesBtn       widget.Clickable
	savesBannerBtn widget.Clickable
	savesPend      *savesync.Pending
	savesPendNew   bool      // savesPend was replaced since the last frame
	savesPendAt    time.Time // the frame it was replaced in
	savesRecheck   bool
	savesAsked     bool // a button on Saves and server started the job: its result shows there
	syncing        bool // a library sync was started: refresh the lists when it ends
	pullBtn        widget.Clickable
	pullFrom       widget.Editor
	settingsFrom   widget.Editor
	savesTok       widget.Editor
	savesSet       bool
	cancelBtn      widget.Clickable
	exitBtn        widget.Clickable
	sepSaves       widget.Bool
	autoSaves      widget.Bool
	verifyFiles    widget.Bool
	deviceSaves    widget.Bool // saves in this device's own space instead of the shared one
	devHint        string
	msg            string

	// settings
	fields   []*field
	token    widget.Editor
	tokenSet bool

	// settings sub-screens
	portsNav, launchNav, importBtn, scanBtn, addBtn, screenDone widget.Clickable
	allPorts, noPorts, applyPorts                               widget.Clickable
	portRows                                                    []*portUI
	portList, launchList                                        widget.List
	portStatus                                                  string
	addPath                                                     widget.Editor
	lPrefix, lArgs, lEnv, lResX, lResY, lMonitor                widget.Editor
	lBools                                                      [9]widget.Bool
	setStatus                                                   string
	noMusic                                                     bool // a base game's music on the server was declined
}

// newUI is the window's state with what is stored read in, before there is a window.
func newUI(c *ctl.Controller) *ui {
	u := &ui{c: c, checked: map[string]bool{}, expanded: map[string]bool{}, clicks: map[string]*widget.Clickable{}, places: map[screen]place{}, scale: 1,
		pads: make(chan gamepad.Action, 32), gameSets: map[string]*gameSet{}, section: config.GameDoom, floats: map[string]*widget.Float{}, sliding: map[string]float64{}, baseSeen: map[string]bool{}}
	if v, err := strconv.ParseFloat(scaleEnv(), 32); err == nil && v > 0.3 && v < 5 {
		u.scale, u.fixedScale = float32(v), true
	}
	u.uiPercent = c.Config().UIPercent
	if g := config.ParseGame(c.Config().Game); g != config.GameDoom && c.Config().Shown(g) {
		u.filter = g // the filter shown last (Doom was the old default mode: start on All)
	}
	u.colList.Axis = layout.Vertical
	u.playList.Axis = layout.Vertical
	u.setSecList.Axis = layout.Vertical
	u.setBody.Axis = layout.Vertical
	u.portList.Axis = layout.Vertical
	u.launchList.Axis = layout.Vertical
	u.addPath.SingleLine = true
	u.logList.Axis = layout.Vertical
	u.logList.ScrollToEnd = true // follow new lines until the user scrolls up
	u.madeList.Axis = layout.Vertical
	u.th = material.NewTheme()
	u.th.Shaper, u.th.Face = newShaper(), faceText
	u.applyTheme()
	u.th.TextSize = unit.Sp(18 * u.scale)
	mk := func(label, hint string, get func(ctlCfg) string) {
		f := &field{label: label, hint: hint, get: get}
		f.editor.SingleLine = true
		u.fields = append(u.fields, f)
	}
	mk("Server URL", "http://192.168.1.10:8080", func(c ctlCfg) string { return c.ServerURL })
	mk("Engine for new presets (blank = automatic)", "uzdoom", func(c ctlCfg) string { return c.Engine })
	mk("IWAD when a map names none (blank = DOOM2.WAD)", "DOOM2.WAD", func(c ctlCfg) string { return c.DefaultIWAD })
	mk("Download folder", "", func(c ctlCfg) string { return c.LibraryDir })
	mk("DoomRunnerPlus options.json (only used by the one-time import)", "", func(c ctlCfg) string { return c.OptionsPath })
	mk("couch-doom state folder (found automatically)", "", func(c ctlCfg) string { return c.CouchDoomStateDir })
	mk("couch-doom program (found automatically)", "", func(c ctlCfg) string { return c.CouchDoomPath })
	mk("IWAD folder (the folder with DOOM2.WAD and friends)", "/home/deck/Documents/doom/iwad", func(c ctlCfg) string { return c.IWADDir })
	mk("Saves folder (empty: <download folder>/saves; may use ~, <package> and <port>)", "~/Documents/games/doom/saves/<package>/<port>", func(c ctlCfg) string { return c.SavesDir })
	mk("This device's name on the server (letters, digits, hyphens)", "steamdeck", func(c ctlCfg) string { return c.DeviceID })
	mk("Interface size in % (empty: fitted to the screen; 50 to 200)", "100", func(c ctlCfg) string { return c.UIPercent })
	u.pullFrom.SingleLine = true
	u.settingsFrom.SingleLine = true
	u.savesTok.SingleLine = true
	u.savesTok.Mask = '•'
	u.token.SingleLine = true
	u.token.Mask = '•'
	u.loadSettings()
	u.loadCrash()
	u.loadChanged()
	u.msg = u.plays().TakeNote()
	u.w = new(app.Window)
	return u
}

// Run opens the window and blocks until it is closed.
func Run(c *ctl.Controller) {
	u := newUI(c)
	go func() {
		u.w.Option(app.Title("FPS Bridge"), app.Size(unit.Dp(1280), unit.Dp(800)))
		c.OnChange = func() { u.w.Invalidate() }
		raw := make(chan gamepad.Action, 32)
		go gamepad.Watch(raw)
		go func() {
			for a := range raw {
				select {
				case u.pads <- a:
				default:
				}
				u.w.Invalidate()
			}
		}()
		u.checkUpdate()
		u.lookForPorts()
		go func() {
			if gyro.Available() {
				pending <- func() { u.gyroHere = true }
				u.w.Invalidate()
			}
			gyro.RecoverWhenDone(config.DataDir(), func(err error) {
				msg := "The controller is still a DualSense, and could not be put back: " + err.Error()
				pending <- func() { u.msg = msg }
				u.w.Invalidate()
			})
		}()
		go func() { // games played while the server was away
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			ctl.ReportPlays(ctx, c.Config())
		}()
		if cfg0 := c.Config(); cfg0.AutoSyncSaves && cfg0.ServerURL != "" && cfg0.SavesToken != "" {
			if err := c.StartSaves(""); err != nil {
				msg := "Saves were not synced automatically: " + err.Error()
				pending <- func() { u.msg = msg }
			}
			pending <- func() { u.savesRecheck = true }
		} else {
			u.checkSaves()
		}
		cfg := c.Config()
		if cfg.ServerURL == "" || cfg.Token == "" {
			u.open(screenServer)
		} else {
			u.reload()
			u.wantFocus(zHero, 0)
			if u.changed != nil {
				u.wantFocus(zAsk, 0)
			}
		}
		if err := u.loop(); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(0)
	}()
	app.Main()
}

// checkUpdate looks for a newer release in the background and offers it on the main screen.
func (u *ui) checkUpdate() {
	if u.updState == updChecking || u.updBusy {
		return
	}
	u.updState = updChecking
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		rel, err := update.Check(ctx, update.Version)
		pending <- func() {
			switch {
			case err != nil: // told on Saves and server only: a handheld is often offline
				u.updState = "Could not look for a newer version: " + err.Error()
			case rel != nil:
				u.upd, u.updErr, u.updState = rel, "", rel.Tag+" is available"
			case update.Version == "dev":
				u.updState = "This build does not look for updates"
			default:
				u.updState = "This is the newest version"
			}
		}
		u.w.Invalidate()
	}()
}

const updChecking = "Looking for a newer version…"

// checkSaves compares the saves with the server in the background and shows a banner when they differ.
func (u *ui) checkSaves() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		p, ok, err := u.c.CheckSaves(ctx)
		hint := ""
		if ok {
			if devs, derr := u.c.SaveDevices(ctx); derr == nil && len(devs) > 0 {
				var parts []string
				for _, d := range devs {
					s := fmt.Sprintf("%s (%d files", d.DeviceID, d.FileCount)
					if t, err := time.Parse(time.RFC3339, d.LastUploadAt); err == nil {
						s += ", last upload " + t.Local().Format("2006-01-02 15:04")
					}
					parts = append(parts, s+")")
				}
				hint = "Devices on the server: " + strings.Join(parts, "; ")
			}
		}
		pending <- func() {
			had := len(u.conflicts())
			u.savesPendNew = true
			u.devHint, u.savesChecked = hint, ok && err == nil && p.None()
			if !ok || err != nil || p.None() {
				u.savesPend = nil
			} else {
				u.savesPend = &p
			}
			if u.screen == screenServer && had > 0 && len(u.conflicts()) != had && u.nav.cur.zone == zBody {
				u.wantFocus(zBody, 0) // the rows moved: show where the focus is
				u.setBody.Position = layout.Position{}
			}
		}
		u.w.Invalidate()
	}()
}

func (u *ui) savesBanner(gtx layout.Context, running bool) layout.Dimensions {
	p := u.savesPend
	if p == nil {
		return layout.Dimensions{}
	}
	var parts []string
	if p.ToUpload > 0 {
		parts = append(parts, fmt.Sprintf("%d to upload to the server", p.ToUpload))
	}
	if p.ToDownload > 0 {
		parts = append(parts, fmt.Sprintf("%d to download from the server", p.ToDownload))
	}
	if p.Conflicts > 0 {
		parts = append(parts, fmt.Sprintf("%d changed on both sides", p.Conflicts))
	}
	msg, button := "Unsynced saves: "+strings.Join(parts, ", ")+".", "Sync saves"
	if u.onlyConflicts() {
		msg, button = differs(len(p.Items))+" between this device and the server.", "Choose which to keep"
	}
	return layout.Inset{Bottom: u.dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, u.label(msg, green, 16)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				u.rowZone(zBanner)
				return u.zbutton(gtx, zBanner, 2, &u.savesBannerBtn, button, true, !running)
			}),
		)
	})
}

// installUpdate downloads and installs the offered release, then restarts into it.
func (u *ui) installUpdate() {
	rel := u.upd
	u.updBusy, u.updErr, u.updDone = true, "", 0
	go func() {
		err := update.Apply(context.Background(), rel, func(n int64) {
			pending <- func() { u.updDone = n }
			u.w.Invalidate()
		})
		if err == nil {
			err = update.Restart() // only returns on failure
		}
		pending <- func() { u.updBusy, u.updErr = false, "Update failed: "+err.Error() }
		u.w.Invalidate()
	}()
}

func (u *ui) updateBanner(gtx layout.Context, running bool) layout.Dimensions {
	if u.upd == nil {
		return layout.Dimensions{}
	}
	return layout.Inset{Bottom: u.dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		msg := fmt.Sprintf("New version %s available (you have %s). Update now?", u.upd.Tag, update.Version)
		switch {
		case u.updBusy:
			msg = fmt.Sprintf("Downloading %s… %s of %s", u.upd.Tag, fmtBytes(u.updDone), fmtBytes(u.upd.Size))
		case u.updErr != "":
			msg = u.updErr
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, u.label(msg, green, 16)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if u.updBusy {
					return layout.Dimensions{}
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						u.rowZone(zBanner)
						return u.zbutton(gtx, zBanner, 0, &u.updBtn, "Update", true, !running)
					}),
					layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return u.zbutton(gtx, zBanner, 1, &u.laterBtn, "Later", false, true)
					}),
				)
			}),
		)
	})
}

// rescale fits text and controls to the window, whatever the screen's resolution.
func (u *ui) rescale(size image.Point, pxPerDp float32) {
	if !u.fixedScale && pxPerDp > 0 {
		u.scale = config.UIScale(float32(size.X)/pxPerDp, float32(size.Y)/pxPerDp, u.uiPercent)
	}
	u.th.TextSize = unit.Sp(18 * u.scale)
	u.th.FingerSize = u.dp(38)
}

func (u *ui) dp(v float32) unit.Dp { return unit.Dp(v * u.scale) }

func (u *ui) loadSettings() {
	cfg := u.c.Config()
	cc := ctlCfg{cfg.ServerURL, cfg.Engine, cfg.DefaultIWAD, cfg.LibraryDir, cfg.OptionsPath, cfg.CouchDoomStateDir, cfg.CouchDoomPath, cfg.IWADDir, cfg.SavesDir, cfg.DeviceID, ""}
	if cfg.UIPercent > 0 {
		cc.UIPercent = strconv.Itoa(cfg.UIPercent)
	}
	u.sepSaves.Value = !cfg.SharedSaves
	u.autoSaves.Value = cfg.AutoSyncSaves
	u.verifyFiles.Value = cfg.VerifyFiles
	u.deviceSaves.Value = cfg.SaveSpace == "device"
	for _, f := range u.fields {
		f.editor.SetText(f.get(cc))
	}
	u.token.SetText("")
	u.tokenSet = cfg.Token != ""
	u.savesTok.SetText("")
	u.savesSet = cfg.SavesToken != ""
}

// saveSettings stores what is typed on the settings screen.
func (u *ui) saveSettings() error {
	vals := make([]string, len(u.fields))
	for i, f := range u.fields {
		vals[i] = strings.TrimSpace(f.editor.Text())
	}
	tok := strings.TrimSpace(u.token.Text())
	stok := strings.TrimSpace(u.savesTok.Text())
	percent := 0
	if v := strings.TrimSuffix(vals[10], "%"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 50 || n > 200 {
			return fmt.Errorf("interface size must be a number from 50 to 200, or empty")
		}
		percent = n
	}
	err := u.c.Update(func(c *config.Config) {
		c.UIPercent = percent
		c.ServerURL, c.Engine, c.DefaultIWAD, c.LibraryDir, c.OptionsPath, c.CouchDoomStateDir, c.CouchDoomPath, c.IWADDir, c.SavesDir = vals[0], vals[1], vals[2], vals[3], vals[4], vals[5], vals[6], vals[7], vals[8]
		c.DeviceID = vals[9]
		if stok != "" {
			c.SavesToken = stok
		}
		c.SharedSaves = !u.sepSaves.Value
		c.AutoSyncSaves = u.autoSaves.Value
		c.VerifyFiles = u.verifyFiles.Value
		c.SaveSpace = ""
		if u.deviceSaves.Value {
			c.SaveSpace = "device"
		}
		if tok != "" {
			c.Token = tok
		}
	})
	if err != nil {
		return err
	}
	u.uiPercent = percent
	if len(u.c.Config().Ports) == 0 {
		u.c.ScanPorts() // nothing to launch with yet: look on this device
	}
	u.token.SetText("")
	u.tokenSet = u.c.Config().Token != ""
	u.savesTok.SetText("")
	u.savesSet = u.c.Config().SavesToken != ""
	return nil
}

// updateLauncherEntries writes one couch-doom launcher entry per source port right now.
func (u *ui) updateLauncherEntries() {
	// Save first so the checkbox and folders typed above are what gets used.
	if err := u.saveSettings(); err != nil {
		u.setStatus = "Could not save: " + err.Error()
		return
	}
	r, err := u.c.UpdateLauncherEntries()
	switch {
	case err != nil:
		u.setStatus = "Could not create launcher entries: " + err.Error()
	case r.Note != "":
		u.setStatus = r.Note
	default:
		u.setStatus = "couch-doom launchers: " + strings.Join(r.Written, ", ") + ". Use Choose launcher in couch-doom."
		if len(r.Skipped) > 0 {
			u.setStatus += " Left out: " + strings.Join(r.Skipped, "; ")
		}
	}
}

// findPorts scans this device for source ports; ports that are gone or not executable are dropped.
func (u *ui) findPorts() {
	added, err := u.c.ScanPorts()
	switch {
	case err != nil:
		u.setStatus = "Could not scan for source ports: " + err.Error()
	case len(added) == 0:
		u.setStatus = "No new source ports found on this device."
	default:
		for i := range added {
			added[i] = runner.Title(added[i])
		}
		u.setStatus = "Added: " + strings.Join(added, ", ")
	}
	u.play = u.c.PlayItems()
}

// pending carries state changes made by background goroutines to the UI goroutine.
var pending = make(chan func(), 16)

func (u *ui) loop() error {
	var ops op.Ops
	tick := time.NewTicker(700 * time.Millisecond)
	defer tick.Stop()
	go func() {
		for range tick.C {
			if u.c.Job().Running {
				u.w.Invalidate()
			}
		}
	}()
	for {
		switch e := u.w.Event().(type) {
		case app.DestroyEvent:
			u.flush()
			return e.Err
		case app.ConfigEvent:
			u.focusChanged(e.Config.Focused)
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			u.draw(gtx, e.Size, e.Metric.PxPerDp)
			e.Frame(gtx.Ops)
		}
	}
}

// focusChanged makes the controller leave the window alone while another program is in front, a
// game started from Steam for one. Until the window has been in front once it counts as being
// there: a system that never tells must not leave the player without a controller.
func (u *ui) focusChanged(focused bool) {
	u.wasInFront = u.wasInFront || focused
	gamepad.Away(u.wasInFront && !focused)
}

// draw applies what has happened since the last frame and lays out the next one.
func (u *ui) draw(gtx layout.Context, size image.Point, pxPerDp float32) {
	for drained := false; !drained; {
		select {
		case fn := <-pending:
			fn()
		default:
			drained = true
		}
	}
	paint.Fill(gtx.Ops, u.th.Palette.Bg)
	u.rescale(size, pxPerDp)
	u.actions(gtx) // uses last frame's controls
	u.autosave(gtx)
	u.applyTheme()
	u.nav.beginFrame()
	u.handle(gtx)
	before := u.glance()
	switch {
	case u.browsing != nil:
		u.browseView(gtx)
	case u.screen <= screenServer:
		u.shell(gtx)
	default:
		sub := map[screen]layout.Widget{screenPorts: u.portsView, screenLaunch: u.launchView, screenCrash: u.crashView}[u.screen]
		layout.UniformInset(u.dp(16)).Layout(gtx, sub)
	}
	u.watchPointer(gtx)
	u.coverBinding(gtx)
	if u.glance() != before {
		u.w.Invalidate() // a press changed what was already drawn above it
	}
}

func (u *ui) handle(gtx layout.Context) {
	if u.savesPendNew {
		u.savesPendNew, u.savesPendAt = false, gtx.Now
	}
	u.syncEnded()
	u.handleCrash(gtx)
	u.handleSent(gtx)
	u.handleScreens(gtx)
	for u.delBtn.Clicked(gtx) {
		u.delFiles.Value = !u.delFiles.Value
	}
	for u.updBtn.Clicked(gtx) {
		if u.upd != nil && !u.updBusy && !u.c.Job().Running {
			u.installUpdate()
		}
	}
	for u.laterBtn.Clicked(gtx) {
		u.upd, u.updErr = nil, ""
	}
	for u.allBtn.Clicked(gtx) {
		for _, col := range u.visibleCols() {
			for _, it := range col.ItemsFor(u.filter) {
				delete(u.checked, it.ID)
			}
			u.checked[col.CollectionID] = true
		}
	}
	for u.noneBtn.Clicked(gtx) {
		for _, col := range u.visibleCols() {
			delete(u.checked, col.CollectionID)
			for _, it := range col.ItemsFor(u.filter) {
				delete(u.checked, it.ID)
			}
		}
	}
	for u.reloadBtn.Clicked(gtx) {
		u.reload()
	}
	for u.syncBtn.Clicked(gtx) {
		u.startSync()
	}
	for u.savesBannerBtn.Clicked(gtx) {
		if u.onlyConflicts() {
			u.open(screenServer)
			u.setBody.Position = layout.Position{}
			u.wantFocus(zBody, 0) // the first of them
			continue
		}
		u.savesBtn.Click()
	}
	if u.savesRecheck && !u.c.Job().Running {
		u.savesRecheck = false
		u.checkSaves()
	}
	for u.savesBtn.Clicked(gtx) {
		u.savesPend, u.savesRecheck = nil, true
		if err := u.c.StartSaves(""); err != nil {
			u.msg = err.Error()
		} else {
			u.msg = ""
		}
	}
	for u.pullBtn.Clicked(gtx) {
		from := strings.TrimSpace(u.pullFrom.Text())
		if from == "" {
			u.msg = "Type the name of the device to pull from (see the server's Saves page)."
		} else if err := u.c.StartSaves(from); err != nil {
			u.msg = err.Error()
			u.setStatus = err.Error()
		} else {
			u.msg = ""
			u.setStatus, u.savesAsked = "", true
			u.savesPend, u.savesRecheck = nil, true
		}
	}
	for u.cancelBtn.Clicked(gtx) {
		u.c.Cancel()
	}
}

// glance is what a press handled while the window is drawn can change elsewhere in it.
func (u *ui) glance() string {
	return fmt.Sprint(u.screen, u.filter, u.section, u.portLabel, u.tab, u.binding != nil, u.changed != nil, u.edits, u.dropAsked, u.setStatus, u.msg, u.notice, len(u.getting), u.browsing != nil)
}

// button is a button that the controller reaches in layout order (screens without zones).
func (u *ui) button(gtx layout.Context, b *widget.Clickable, text string, primary, enabled bool) layout.Dimensions {
	u.nav.auto++
	return u.focusable(gtx, autoZone+u.nav.auto, 0, b, nil, func(gtx layout.Context) layout.Dimensions {
		return u.plainButton(gtx, b, text, primary, enabled)
	})
}

// plainButton draws a button.
func (u *ui) plainButton(gtx layout.Context, b *widget.Clickable, text string, primary, enabled bool) layout.Dimensions {
	look := btnQuiet
	if primary {
		look = btnPrimary
	}
	return u.tapButton(gtx, b, text, look, 0, enabled)
}

func (u *ui) label(text string, c color.NRGBA, size float32) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(u.th, unit.Sp(size*u.scale), text)
		l.Color = c
		return l.Layout(gtx)
	}
}

var (
	muted  = color.NRGBA{R: 0x9a, G: 0x9a, B: 0xa4, A: 0xff}
	red    = color.NRGBA{R: 0xff, G: 0x6b, B: 0x5e, A: 0xff}
	amber  = color.NRGBA{R: 0xf0, G: 0xb4, B: 0x3c, A: 0xff}
	green  = color.NRGBA{R: 0x8f, G: 0xd1, B: 0x8a, A: 0xff}
	orange = color.NRGBA{R: 0xf0, G: 0xb3, B: 0x6a, A: 0xff}
)

func fmtBytes(n int64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.2f GB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	}
	return fmt.Sprintf("%d KB", n/1000)
}

//go:embed icon.png
var iconPNG []byte

var iconOp = func() paint.ImageOp {
	img, err := png.Decode(bytes.NewReader(iconPNG))
	if err != nil {
		return paint.ImageOp{}
	}
	return paint.NewImageOp(img)
}()

// logo draws the app icon at a square size of dp.
func (u *ui) logo(gtx layout.Context, dp float32) layout.Dimensions {
	px := gtx.Dp(u.dp(dp))
	if iconOp.Size().X == 0 {
		return layout.Dimensions{}
	}
	gtx.Constraints = layout.Exact(image.Pt(px, px))
	return widget.Image{Src: iconOp, Fit: widget.Contain, Position: layout.Center}.Layout(gtx)
}

// list returns a list style with a wide, high-contrast scrollbar that is easy
// to grab with a finger.
func (u *ui) list(state *widget.List) material.ListStyle {
	l := material.List(u.th, state)
	l.Track.MajorPadding = u.dp(2)
	l.Track.MinorPadding = u.dp(4)
	l.Track.Color = u.theme.track
	l.Indicator.MinorWidth = u.dp(16)
	l.Indicator.CornerRadius = u.dp(8)
	l.Indicator.MajorMinLen = u.dp(64)
	l.Indicator.Color = u.theme.indicator
	l.Indicator.HoverColor = u.theme.fg
	return l
}

func (u *ui) logView(gtx layout.Context, job ctl.Job) layout.Dimensions {
	if len(job.Log) == 0 {
		return layout.Dimensions{}
	}
	lines := job.Log
	return layout.Inset{Top: u.dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		h := gtx.Dp(u.dp(84))
		gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
		return u.list(&u.logList).Layout(gtx, len(lines), func(gtx layout.Context, i int) layout.Dimensions {
			return u.label(lines[i], muted, 13)(gtx)
		})
	})
}

func (u *ui) editorRow(gtx layout.Context, label, hint string, ed *widget.Editor) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.label(label, muted, 14)), u.gapY(4),
		layout.Rigid(u.editorBox(hint, ed)),
	)
}

func (u *ui) editorBox(hint string, ed *widget.Editor) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		e := material.Editor(u.th, ed, hint)
		e.HintColor = color.NRGBA{R: muted.R, G: muted.G, B: muted.B, A: 0x90} // a hint must not look like a value
		e.TextSize = unit.Sp(18 * u.scale)
		return widget.Border{Color: muted, Width: unit.Dp(1), CornerRadius: u.dp(6)}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(u.dp(10)).Layout(gtx, e.Layout)
			})
	}
}

// pathRow is editorRow for a folder or a file, with the "…" button that opens the browser. in lays
// out the field and the button as controls of their zone.
func (u *ui) pathRow(gtx layout.Context, label, hint string, ed *widget.Editor, in func(part int, w layout.Widget) layout.Widget, b *widget.Clickable) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.label(label, muted, 14)), u.gapY(4),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, in(0, u.editorBox(hint, ed))), u.gapX(8),
				layout.Rigid(in(1, func(gtx layout.Context) layout.Dimensions { return u.tapButton(gtx, b, "…", btnQuiet, 44, true) })))
		}),
	)
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// replaceProcess is fsutil.Replace; the tests must stay themselves.
var replaceProcess = fsutil.Replace

// openProgram runs couch-doom and comes back to FPS Bridge when it closes. This process is
// replaced by a shell that waits for couch-doom and then starts the bridge again, so Game Mode
// (which tracks this process) stays with it, and the new window checks the saves afresh.
func openProgram(path string) error {
	path, err := couchdoom.Program(path)
	if err != nil {
		return err
	}
	self := os.Getenv("APPIMAGE") // inside an AppImage the executable's own path does not last
	if self == "" {
		if self, err = os.Executable(); err != nil {
			return err
		}
	}
	self, err = filepath.Abs(self)
	if err != nil {
		return err
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a program", path)
	}
	wd, _ := os.Getwd()
	if err := os.Chdir(filepath.Dir(path)); err != nil {
		return err
	}
	const script = `"$1"; cd "$2"; shift 2; exec "$@"`
	args := append([]string{"sh", "-c", script, "sh", path, wd, self}, os.Args[1:]...)
	if err := replaceProcess("/bin/sh", args, os.Environ()); err != nil {
		_ = os.Chdir(wd)
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// shQuote quotes s for sh.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// handOver replaces this process with a shell that runs this program with args (with the same
// flags this window was started with, so the same config is used), waits for it, and then starts
// the window again, like openProgram does for couch-doom.
func handOver(args []string) error {
	self := os.Getenv("APPIMAGE")
	if self == "" {
		var err error
		if self, err = os.Executable(); err != nil {
			return err
		}
	}
	self, err := filepath.Abs(self)
	if err != nil {
		return err
	}
	quote := func(words []string) string {
		q := make([]string, len(words))
		for i, w := range words {
			q[i] = shQuote(w)
		}
		return strings.Join(q, " ")
	}
	again := append([]string{self}, os.Args[1:]...)
	run := append(append([]string{}, again...), args...)
	script := quote(run) + "; exec " + quote(again)
	return replaceProcess("/bin/sh", []string{"sh", "-c", script}, os.Environ())
}

// scaleEnv is FPS_BRIDGE_SCALE, or DOOM_BRIDGE_SCALE as set before the rename to fps-bridge.
func scaleEnv() string {
	if v := os.Getenv("FPS_BRIDGE_SCALE"); v != "" {
		return v
	}
	return os.Getenv("DOOM_BRIDGE_SCALE")
}
