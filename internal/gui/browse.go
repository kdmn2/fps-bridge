package gui

import (
	"image"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"fps-bridge/internal/build"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
)

// The "…" button beside a path opens the device's folders in the window itself: Game Mode has no
// dialog of the system's, and this one works with the controller.

const (
	zPlaces  = 30
	zFolders = 31
	zPick    = 32
)

// topDir is the folder nothing above can be seen of. The tests, which press anything, stay in theirs.
var topDir = "/"

func inTop(dir string) bool {
	return topDir == "/" || dir == topDir || strings.HasPrefix(dir, topDir+"/")
}

// pathAsk is what a path field wants.
type pathAsk struct {
	title string
	files func(name string, mode os.FileMode) bool // the files to choose from; nil: a folder is chosen
	// look says what a folder holds, and whether that is what is looked for. It runs beside the window.
	look  func(dir string, names []string) (string, bool)
	start string // where to begin when the field is empty
	done  func() // after the path was put into the field
}

// browser is the folder browser while it is open. What fill reads arrives later: see read.
type browser struct {
	pathAsk
	ed     *widget.Editor
	dir    string
	reads  int // counts folders opened, so that a late answer is dropped
	busy   bool
	err    string
	items  []pathItem
	note   string
	good   bool
	hidden bool // show names with a dot in front
	places []placeDir
	list   widget.List
	side   widget.List
	back   struct{ zone, index int } // what had the focus
}

type pathItem struct {
	name string
	dir  bool
}

type placeDir struct{ name, dir string }

// browse opens the folders for the field ed.
func (u *ui) browse(ed *widget.Editor, ask pathAsk) {
	b := &browser{pathAsk: ask, ed: ed, busy: true}
	b.list.Axis, b.side.Axis = layout.Vertical, layout.Vertical
	b.back.zone, b.back.index = u.nav.cur.zone, u.nav.cur.index
	u.browsing = b
	from := strings.TrimSpace(ed.Text())
	if from == "" {
		from = ask.start
	}
	// Beside the window, as everything that looks at drives: one may not answer.
	later := func(fn func()) {
		pending <- func() {
			if u.browsing == b {
				fn()
			}
		}
		u.w.Invalidate()
	}
	go func() { ps := placesHere(); later(func() { b.places = ps }) }()
	go func() { dir := startDir(from); later(func() { u.enter(dir, "") }) }()
}

// startDir is the folder to begin in: path itself, or the nearest one around it that exists.
func startDir(path string) string {
	home := fsutil.Home()
	if path == "~" || strings.HasPrefix(path, "~/") {
		path = filepath.Join(home, path[1:])
	}
	for filepath.IsAbs(path) && path != "/" && inTop(filepath.Clean(path)) {
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			return filepath.Clean(path)
		}
		path = filepath.Dir(path)
	}
	return home
}

// placesHere are the folders to begin from: home, Steam's games, SD cards and other drives.
func placesHere() []placeDir {
	home := fsutil.Home()
	out := []placeDir{{"Home", home}}
	drive := func(dir string) string {
		for _, pat := range []string{"/run/media/*/*", "/run/media/*", "/media/*/*", "/mnt/*"} {
			for d := dir; d != "/" && d != "."; d = filepath.Dir(d) {
				if ok, _ := filepath.Match(pat, d); ok {
					return filepath.Base(d)
				}
			}
		}
		return ""
	}
	seen := map[string]bool{home: true}
	add := func(name, dir string) {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || seen[real] || !inTop(real) {
			return
		}
		if st, err := os.Stat(real); err == nil && st.IsDir() {
			seen[real] = true
			out = append(out, placeDir{name, dir})
		}
	}
	for _, d := range quake.SteamLibraries(home) {
		name := "Steam games"
		if on := drive(d); on != "" {
			name += " on " + on
		}
		add(name, d)
	}
	for _, pat := range []string{"/run/media/*/*", "/run/media/*", "/media/*/*", "/mnt/*"} {
		ds, _ := filepath.Glob(pat)
		for _, d := range ds {
			// /run/media/deck holds the drives; a folder of an SD card mounted right below
			// /run/media is no drive.
			if onOwnDrive(d) {
				add(filepath.Base(d), d)
			}
		}
	}
	add("This device", topDir)
	return out
}

// enter opens dir. from is the folder in it to put the focus on, "" for the first row.
func (u *ui) enter(dir, from string) {
	b := u.browsing
	b.reads++
	b.dir, b.busy = dir, true
	n, hidden, files, look := b.reads, b.hidden, b.files, b.look
	go func() { // a card or a network folder can take a while
		items, names, err := readFolder(dir, hidden, files)
		note, good := "", false
		if look != nil && err == nil {
			note, good = look(dir, names)
		}
		pending <- func() {
			if u.browsing != b || b.reads != n {
				return
			}
			b.busy, b.items, b.note, b.good, b.err = false, items, note, good, ""
			if err != nil {
				b.err = "This folder cannot be read."
				if os.IsPermission(err) {
					b.err = "This folder may not be opened."
				}
			}
			b.list.Position = layout.Position{}
			for k := range u.clicks { // the rows are others now: none may keep the focus, or a press
				if strings.HasPrefix(k, "path:") {
					delete(u.clicks, k)
				}
			}
			at := 0
			if len(items) > 0 && b.up() == 1 {
				at = 1 // past "Up"
			}
			for i, it := range items {
				if from != "" && it.name == from {
					at = i + b.up()
				}
			}
			if b.rows() == 0 {
				u.wantFocus(zPick, 0)
				return
			}
			b.list.Position.First = max(0, at-3)
			u.wantFocus(zFolders, at)
		}
		u.w.Invalidate()
	}()
}

// up is 1 when the list begins with the way to the folder above.
func (b *browser) up() int {
	if b.dir == "" || b.dir == topDir {
		return 0
	}
	return 1
}

func (b *browser) rows() int { return len(b.items) + b.up() }

// readFolder lists dir: folders first, then the files files wants. names are all of its files.
func readFolder(dir string, hidden bool, files func(string, os.FileMode) bool) (out []pathItem, names []string, err error) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range es {
		mode := e.Type()
		if mode&os.ModeSymlink != 0 || files != nil && mode.IsRegular() {
			st, err := os.Stat(filepath.Join(dir, e.Name()))
			if err != nil {
				continue // a link to nowhere
			}
			mode = st.Mode()
		}
		if mode.IsRegular() {
			names = append(names, e.Name())
		}
		if !hidden && strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if mode.IsDir() || files != nil && mode.IsRegular() && files(e.Name(), mode) {
			out = append(out, pathItem{e.Name(), mode.IsDir()})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].dir != out[j].dir {
			return out[i].dir
		}
		return strings.ToLower(out[i].name) < strings.ToLower(out[j].name)
	})
	return out, names, nil
}

// folderUp goes to the folder above, with the focus on the one it came from.
func (u *ui) folderUp() {
	if b := u.browsing; b.up() == 1 {
		u.enter(filepath.Dir(b.dir), filepath.Base(b.dir))
	}
}

// choosePath puts path into the field and closes the browser.
func (u *ui) choosePath(path string) {
	b := u.browsing
	u.closeBrowser()
	b.ed.SetText(path)
	if b.done != nil {
		b.done()
	}
}

func (u *ui) closeBrowser() {
	b := u.browsing
	u.browsing = nil
	if b.back.zone != 0 {
		u.wantFocus(b.back.zone, b.back.index)
	}
}

// pickFolder chooses the open folder, when a folder is asked for and this one could be read.
func (u *ui) pickFolder() {
	if b := u.browsing; b.files == nil && !b.busy && b.err == "" {
		u.choosePath(b.dir)
	}
}

func (u *ui) toggleHidden() {
	b := u.browsing
	if b.dir == "" {
		return // not there yet
	}
	b.hidden = !b.hidden
	u.enter(b.dir, "")
}

// browseAct is act while the browser is open.
func (u *ui) browseAct(gtx layout.Context, a action) {
	u.nav.visible = true
	switch a {
	case actUp, actDown, actLeft, actRight:
		u.move(gtx, a)
	case actPress:
		u.press()
	case actBack:
		u.closeBrowser()
	case actSync:
		u.pickFolder()
	case actClear:
		u.folderUp()
	}
	u.w.Invalidate()
}

func (u *ui) browseHints() []hint {
	out := []hint{{"A", "Open"}, {"Y", "Up"}}
	if u.browsing.files == nil {
		out = append(out, hint{"X", "Use this folder"})
	} else {
		out[0].does = "Open or choose"
	}
	return append(out, hint{"B", "Cancel"})
}

// browseView draws the browser over the whole window. A press can close it while it is drawn, so
// it keeps to b.
func (u *ui) browseView(gtx layout.Context) layout.Dimensions {
	b := u.browsing
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Exact(image.Pt(min(gtx.Dp(u.dp(264)), gtx.Constraints.Max.X), gtx.Constraints.Max.Y))
					fill(gtx, u.theme.panel)
					u.zone(zPlaces, &b.side, len(b.places))
					u.links(zPlaces, navLinks{right: zFolders, down: zPlaces})
					return u.inset(12, 10, 12, 10).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return u.list(&b.side).Layout(gtx, len(b.places), func(gtx layout.Context, i int) layout.Dimensions {
							return u.placeRow(gtx, b, i)
						})
					})
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return u.inset(18, 24, 14, 24).Layout(gtx, func(gtx layout.Context) layout.Dimensions { return u.foldersView(gtx, b) })
				}))
		}),
		layout.Rigid(u.bottomBar))
}

func (u *ui) placeRow(gtx layout.Context, b *browser, i int) layout.Dimensions {
	p := b.places[i]
	c := u.clk("place:" + p.dir)
	for c.Clicked(gtx) {
		if u.browsing == b {
			u.enter(p.dir, "")
		}
	}
	bg := u.theme.panel
	if b.dir == p.dir {
		bg = u.theme.button
	} else if c.Hovered() {
		bg = u.theme.row
	}
	return u.inset(2, 0, 2, 0).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return u.focusable(gtx, zPlaces, i, c, nil, func(gtx layout.Context) layout.Dimensions {
			return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return u.box(gtx, bg, 8, 52, u.inset(6, 12, 6, 14), u.strong(p.name, 17))
			})
		})
	})
}

func (u *ui) foldersView(gtx layout.Context, b *browser) layout.Dimensions {
	note, c := b.note, orange
	switch {
	case b.busy:
		note, c = "Reading…", muted
	case b.err != "":
		note, c = b.err, red
	case b.good:
		c = green
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.title(b.title, 26)), u.gapY(4),
		layout.Rigid(u.text(b.dir, style{face: faceMono, size: 15, color: u.theme.fg, lines: 2})), u.gapY(2),
		layout.Rigid(u.text(note, style{size: 15, color: c, lines: 1})), u.gapY(10),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			u.zone(zFolders, &b.list, b.rows())
			u.links(zFolders, navLinks{left: zPlaces, right: zPick, down: zPick, up: zFolders})
			return u.list(&b.list).Layout(gtx, b.rows(), func(gtx layout.Context, i int) layout.Dimensions {
				return u.folderLine(gtx, b, i)
			})
		}), u.gapY(12),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.browseButtons(gtx, b) }))
}

func (u *ui) folderLine(gtx layout.Context, b *browser, i int) layout.Dimensions {
	it, key := pathItem{"Up to " + filepath.Base(filepath.Dir(b.dir)), true}, "up"
	if n := i - b.up(); n >= 0 {
		if n >= len(b.items) {
			return layout.Dimensions{}
		}
		it = b.items[n]
		key = "in:" + it.name
	}
	c := u.clk("path:" + key)
	for c.Clicked(gtx) {
		switch {
		case u.browsing != b || b.busy: // closed, or on its way to another folder
		case key == "up":
			u.folderUp()
		case it.dir:
			u.enter(filepath.Join(b.dir, it.name), "")
		default:
			u.choosePath(filepath.Join(b.dir, it.name))
		}
	}
	bg := u.theme.bg
	if c.Hovered() {
		bg = u.theme.row
	}
	return u.inset(2, 8, 2, 4).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return u.focusable(gtx, zFolders, i, c, nil, func(gtx layout.Context) layout.Dimensions {
			return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return u.box(gtx, bg, 8, 46, u.inset(4, 12, 4, 12), func(gtx layout.Context) layout.Dimensions {
					look := style{weight: font.SemiBold, size: 17, color: u.theme.fg, lines: 1}
					if key == "up" {
						look = style{size: 16, color: muted, lines: 1}
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(u.pathMark(it.dir, key == "up")), u.gapX(14), layout.Flexed(1, u.text(it.name, look)))
				})
			})
		})
	})
}

// pathMark draws a folder, or a sheet for a file.
func (u *ui) pathMark(dir, faint bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		w, h, r := gtx.Dp(u.dp(24)), gtx.Dp(u.dp(18)), gtx.Dp(u.dp(3))
		c := u.theme.accent
		if faint {
			c = muted
		}
		if dir {
			paint.FillShape(gtx.Ops, c, clip.UniformRRect(image.Rect(0, 0, w/2, h/2), r).Op(gtx.Ops))
			paint.FillShape(gtx.Ops, c, clip.UniformRRect(image.Rect(0, h/6, w, h), r).Op(gtx.Ops))
		} else {
			paint.FillShape(gtx.Ops, muted, clip.UniformRRect(image.Rect(w/5, 0, w*4/5, h), r).Op(gtx.Ops))
		}
		return layout.Dimensions{Size: image.Pt(w, h)}
	}
}

func (u *ui) browseButtons(gtx layout.Context, b *browser) layout.Dimensions {
	u.rowZone(zPick)
	u.links(zPick, navLinks{up: zFolders, left: zPlaces})
	use, cancel, dots := u.clk("browse:use"), u.clk("browse:cancel"), u.clk("browse:hidden")
	for use.Clicked(gtx) {
		if u.browsing == b {
			u.pickFolder()
		}
	}
	for cancel.Clicked(gtx) {
		if u.browsing == b {
			u.closeBrowser()
		}
	}
	for dots.Clicked(gtx) {
		if u.browsing == b {
			u.toggleHidden()
		}
	}
	show := "Show hidden"
	if b.hidden {
		show = "Leave out hidden"
	}
	var kids []layout.FlexChild
	n := 0
	add := func(c *widget.Clickable, text string, look btn, on bool) {
		i := n
		n++
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return u.navButton(gtx, zPick, i, c, text, look, 0, on)
		}), u.gapX(8))
	}
	if b.files == nil {
		add(use, "Use this folder", btnPrimary, !b.busy && b.err == "")
	}
	add(cancel, "Cancel", btnQuiet, true)
	add(dots, show, btnQuiet, true)
	return layout.Flex{}.Layout(gtx, kids...)
}

// What the fields ask for.

// program is a file the device can run; an AppImage is listed even when it is not allowed to run
// yet, because adding it then says so.
func program(name string, mode os.FileMode) bool {
	return mode&0o111 != 0 || strings.HasSuffix(strings.ToLower(name), ".appimage")
}

func endsIn(ext string) func(string, os.FileMode) bool {
	return func(name string, _ os.FileMode) bool { return strings.HasSuffix(strings.ToLower(name), ext) }
}

// askProgram is for a field with a port's program; done adds it.
func askProgram(title string, done func()) pathAsk {
	return pathAsk{title: title, files: program, done: done}
}

func (u *ui) askGameDir(g, title, file string) pathAsk {
	return pathAsk{title: title + " folder", look: func(dir string, _ []string) (string, bool) {
		if u.c.IsGameBaseDir(g, dir) {
			return title + " is here.", true
		}
		return "No " + file + " in this folder.", false
	}}
}

func askBuildDir(g build.Game, found []string) pathAsk {
	a := pathAsk{title: g.Title + " folder", look: func(_ string, names []string) (string, bool) {
		for _, n := range names {
			if strings.EqualFold(n, g.File) {
				return n + " is here.", true
			}
		}
		return "No " + g.File + " in this folder.", false
	}}
	if len(found) > 0 {
		a.start = found[0]
	}
	return a
}

func askIWADs(title string) pathAsk {
	return pathAsk{title: title, look: func(_ string, names []string) (string, bool) {
		n := 0
		for _, f := range names {
			if strings.HasSuffix(strings.ToLower(f), ".wad") {
				n++
			}
		}
		switch n {
		case 0:
			return "No WADs in this folder.", false
		case 1:
			return "1 WAD is here.", true
		}
		return itoa(n) + " WADs are here.", true
	}}
}
