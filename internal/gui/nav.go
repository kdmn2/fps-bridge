package gui

import (
	"image"

	"fps-bridge/internal/gamepad"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
)

// Controller and keyboard navigation. Gio moves focus only with Tab on Linux, so the window keeps
// its own map of what can be focused: each focusable control is registered while it is laid out,
// with a zone (header, a list, a button row) and its index in that zone. The D-pad, the left
// stick and the arrow keys move between them; A, Return or Space presses the focused control (a
// focused widget.Clickable reacts to Return and Space itself). Touch and mouse work as before:
// the focus ring is shown only after controller or keyboard input and hidden at the next tap.

// action is one controller or keyboard command; the controller's own (package gamepad).
type action = gamepad.Action

const (
	actUp       = gamepad.Up
	actDown     = gamepad.Down
	actLeft     = gamepad.Left
	actRight    = gamepad.Right
	actPress    = gamepad.Press    // A
	actBack     = gamepad.Back     // B, Escape
	actPrevGame = gamepad.PrevGame // LB, Page Up
	actNextGame = gamepad.NextGame // RB, Page Down
	actSync     = gamepad.Sync     // X
	actMenu     = gamepad.Menu     // Start: source ports
	actClear    = gamepad.Clear    // Y
	actPrevTab  = gamepad.PrevTab  // LT
	actNextTab  = gamepad.NextTab  // RT
)

// navEntry is one focusable control laid out this frame.
type navEntry struct {
	zone, index int
	clk         *widget.Clickable // nil for an editor
	ed          *widget.Editor
}

// navZone describes a zone: its list (when its items scroll) and how many items it has.
type navZone struct {
	list  *widget.List
	count int
	row   bool // items side by side: left and right move within the zone first
	links navLinks
	cols  int   // items in rows of this many, moved through as a grid (0: one a row)
	rowOf []int // item -> list row, when a list has rows without controls (nil: the same)
}

// navLinks names the zone a direction leads to from a zone's edge (0: the next zone in order; the
// zone itself: up and down end there).
type navLinks struct{ up, down, left, right int }

type navState struct {
	visible bool // show the focus ring (the last input was a controller or a key)
	cur     struct{ zone, index int }
	has     bool // cur is set
	pending bool // focus cur as soon as it is laid out (it was scrolled into view)
	entries []navEntry
	zones   map[int]navZone
	ptr     int // tag for the pass-through pointer handler
	auto    int // controls registered without a zone this frame
}

// autoZone is where controls without a zone go, one zone each, in layout order.
const autoZone = 1000

// beginFrame forgets last frame's controls.
func (n *navState) beginFrame() {
	n.entries = n.entries[:0]
	n.zones = map[int]navZone{}
	n.auto = 0
}

// zone declares a zone whose items are rows of list (nil: all of them are always laid out). Zone
// ids follow the screen, top to bottom and left to right.
func (u *ui) zone(id int, list *widget.List, count int) {
	z := u.nav.zones[id]
	z.list, z.count = list, count
	u.nav.zones[id] = z
	if c := &u.nav.cur; u.nav.pending && c.zone == id && count > 0 && c.index >= count {
		c.index = count - 1 // the list got shorter while another section was open
		u.reveal(id, c.index)
	}
}

// links sets where the directions lead from zone id's edges.
func (u *ui) links(id int, l navLinks) {
	z := u.nav.zones[id]
	z.links = l
	u.nav.zones[id] = z
}

// rowZone declares a zone whose items sit side by side (a row of buttons, the game filter).
func (u *ui) rowZone(id int) {
	z := u.nav.zones[id]
	z.row = true
	u.nav.zones[id] = z
}

// focusable lays out w, which draws clk (or the editor ed), registered as item index of zone,
// with a focus ring around it when it has the focus and the ring is shown.
func (u *ui) focusable(gtx layout.Context, zone, index int, clk *widget.Clickable, ed *widget.Editor, w layout.Widget) layout.Dimensions {
	u.nav.entries = append(u.nav.entries, navEntry{zone, index, clk, ed})
	var tag event.Tag = clk
	if clk == nil {
		tag = ed
	}
	if u.nav.pending && u.nav.cur.zone == zone && u.nav.cur.index == index {
		u.nav.pending = false
		gtx.Execute(key.FocusCmd{Tag: tag})
	}
	focused := gtx.Focused(tag)
	if focused && !u.nav.pending { // else it is about to go elsewhere
		u.nav.cur.zone, u.nav.cur.index, u.nav.has = zone, index, true
	}
	if !focused || !u.nav.visible {
		return w(gtx)
	}
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	call := macro.Stop()
	call.Add(gtx.Ops)
	pad := gtx.Dp(unit.Dp(3))
	r := image.Rectangle{Min: image.Pt(-pad, -pad), Max: dims.Size.Add(image.Pt(pad, pad))}
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(r.Size())
	widget.Border{Color: u.theme.focus, Width: unit.Dp(3), CornerRadius: u.dp(10)}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: gtx.Constraints.Max} })
	return dims
}

// watchPointer notes taps and clicks anywhere (passing them on), to hide the focus ring.
func (u *ui) watchPointer(gtx layout.Context) {
	for {
		e, ok := gtx.Event(pointer.Filter{Target: &u.nav.ptr, Kinds: pointer.Press})
		if !ok {
			break
		}
		if _, ok := e.(pointer.Event); ok {
			u.nav.visible = false
		}
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &u.nav.ptr)
}

// keyActions turns key presses into actions. Return and Space are left to the focused control.
func (u *ui) keyActions(gtx layout.Context) []action {
	var out []action
	names := map[key.Name]action{
		key.NameUpArrow: actUp, key.NameDownArrow: actDown, key.NameLeftArrow: actLeft, key.NameRightArrow: actRight,
		key.NameEscape: actBack, key.NamePageUp: actPrevGame, key.NamePageDown: actNextGame,
	}
	filters := []event.Filter{key.Filter{Name: key.NameEscape}, key.Filter{Name: key.NamePageUp}, key.Filter{Name: key.NamePageDown}}
	// A text field keeps the arrows it needs itself.
	typing := u.typing(gtx)
	if typing == nil {
		filters = append(filters, key.Filter{Name: key.NameLeftArrow}, key.Filter{Name: key.NameRightArrow})
	}
	if typing == nil || typing.SingleLine {
		filters = append(filters, key.Filter{Name: key.NameUpArrow}, key.Filter{Name: key.NameDownArrow})
	}
	for {
		e, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		if ke, ok := e.(key.Event); ok && ke.State == key.Press {
			if a, ok := names[ke.Name]; ok {
				out = append(out, a)
			}
		}
	}
	return out
}

// typing is the text field with the focus, nil for none.
func (u *ui) typing(gtx layout.Context) *widget.Editor {
	for _, e := range u.nav.entries {
		if e.ed != nil && gtx.Focused(e.ed) {
			return e.ed
		}
	}
	return nil
}

// move handles a direction: up and down step through the zone (and on into the zone before or
// after at its ends), left and right go to the zone beside it, at the same position as far as it
// goes. With nothing focused yet, the first control gets the focus.
func (u *ui) move(gtx layout.Context, a action) {
	n := &u.nav
	n.visible = true
	if len(n.entries) == 0 {
		return
	}
	zones := u.zoneOrder()
	if !n.has || !u.zoneKnown(n.cur.zone) {
		u.focusAt(gtx, n.entries[0].zone, n.entries[0].index)
		return
	}
	z, i := n.cur.zone, n.cur.index
	zi := indexOf(zones, z)
	l := n.zones[z].links
	row := n.zones[z].row
	if c := n.zones[z].cols; c > 1 {
		if j, ok := gridStep(i, u.zoneCount(z), c, a); ok {
			u.focusAt(gtx, z, j)
			return
		}
	}
	if ro := n.zones[z].rowOf; n.zones[z].cols < 2 && i < len(ro) {
		if j, ok := rowStep(ro, i, a); ok {
			u.focusAt(gtx, z, j)
			return
		} else if a == actDown {
			i = len(ro) - 1 // on into the next zone, also from the first of two in the last row
		} else if a == actUp {
			i = 0
		}
	}
	switch a {
	case actUp:
		if i > 0 && !row && n.zones[z].cols < 2 {
			u.focusAt(gtx, z, i-1)
		} else if l.up == z {
			return
		} else if l.up != 0 && u.zoneKnown(l.up) {
			u.focusAt(gtx, l.up, u.enterUp(l.up))
		} else if zi > 0 {
			pz := zones[zi-1]
			u.focusAt(gtx, pz, u.enterUp(pz))
		}
	case actDown:
		if i < u.zoneCount(z)-1 && !row && n.zones[z].cols < 2 {
			u.focusAt(gtx, z, i+1)
		} else if l.down == z {
			return
		} else if l.down != 0 && u.zoneKnown(l.down) {
			u.focusAt(gtx, l.down, u.firstShown(l.down))
		} else if zi < len(zones)-1 {
			u.focusAt(gtx, zones[zi+1], u.firstShown(zones[zi+1]))
		}
	case actLeft, actRight:
		if z == zCols && u.screen == screenGet && u.treeMove(gtx, a) {
			return
		}
		step := 1
		if a == actLeft {
			step = -1
		}
		// A zone laid out as a row (buttons side by side) moves within itself first.
		if u.nav.zones[z].row {
			if j := i + step; j >= 0 && j < u.zoneCount(z) {
				u.focusAt(gtx, z, j)
				return
			}
		}
		t := l.right
		if a == actLeft {
			t = l.left
		}
		if t == 0 || !u.zoneKnown(t) {
			nz := zi + step
			if nz < 0 || nz >= len(zones) {
				return
			}
			t = zones[nz]
		}
		// Into a list: the row in view nearest to the same height; else the same position.
		j := u.firstShown(t)
		if !n.zones[t].row && n.zones[t].list == nil {
			j = i
		}
		if c := u.zoneCount(t); j >= c {
			j = c - 1
		}
		u.focusAt(gtx, t, j)
	}
}

// rowStep is the item a direction leads to in a list where a row can hold two controls: up and
// down go to the first of another row, left and right stay in the row. False at its edge.
func rowStep(rowOf []int, i int, a action) (int, bool) {
	step := 1
	if a == actUp || a == actLeft {
		step = -1
	}
	j := i + step
	if a == actLeft || a == actRight {
		return j, j >= 0 && j < len(rowOf) && rowOf[j] == rowOf[i]
	}
	for j >= 0 && j < len(rowOf) && rowOf[j] == rowOf[i] {
		j += step
	}
	if j < 0 || j >= len(rowOf) {
		return 0, false
	}
	for j > 0 && rowOf[j-1] == rowOf[j] {
		j--
	}
	return j, true
}

// gridStep is the item a direction leads to in a grid of c columns, false at its edge.
func gridStep(i, count, c int, a action) (int, bool) {
	j := i
	switch a {
	case actUp:
		j -= c
	case actDown:
		j += c
	case actLeft:
		if i%c == 0 {
			return 0, false
		}
		j--
	case actRight:
		if i%c == c-1 {
			return 0, false
		}
		j++
	}
	return j, j >= 0 && j < count
}

// focusAt focuses item i of zone z, scrolling its list first when it is not laid out.
func (u *ui) focusAt(gtx layout.Context, z, i int) {
	if i < 0 {
		i = 0
	}
	n := &u.nav
	n.cur.zone, n.cur.index, n.has = z, i, true
	for _, e := range n.entries {
		if e.zone == z && e.index == i {
			if e.clk != nil {
				gtx.Execute(key.FocusCmd{Tag: e.clk})
			} else {
				gtx.Execute(key.FocusCmd{Tag: e.ed})
			}
			u.reveal(z, i)
			return
		}
	}
	u.reveal(z, i)
	n.pending = true
	u.w.Invalidate()
}

// reveal scrolls zone z's list so that item i is in view.
func (u *ui) reveal(z, i int) {
	zn, ok := u.nav.zones[z]
	if !ok || zn.list == nil {
		return
	}
	if zn.rowOf != nil && i < len(zn.rowOf) {
		i = zn.rowOf[i]
	}
	p := &zn.list.Position
	switch {
	case i < p.First || (i == p.First && p.Offset > 0):
		p.First, p.Offset = i, 0
	case p.Count > 0 && i >= p.First+p.Count-1:
		p.First, p.Offset = i-p.Count+2, 0
		if p.First < 0 {
			p.First = 0
		}
	}
}

// press activates the focused control (A on the controller).
func (u *ui) press() {
	n := &u.nav
	n.visible = true
	if u.choosing == nil && u.c.Job().Running && (u.screen == screenPlay || u.screen == screenGet) {
		switch n.cur.zone {
		case zTop, zNeed, zFilter, zFooter, zAsk:
		default:
			return // only Cancel and friends while a sync runs
		}
	}
	for _, e := range n.entries {
		if e.zone == n.cur.zone && e.index == n.cur.index && e.clk != nil {
			e.clk.Click()
			return
		}
	}
}

// zoneOrder lists this frame's zones in id order (ids are given top to bottom, left to right).
func (u *ui) zoneOrder() []int {
	seen := map[int]bool{}
	var out []int
	for id := range u.nav.zones {
		seen[id] = true
	}
	for _, e := range u.nav.entries {
		seen[e.zone] = true
	}
	for id := range seen {
		if u.zoneCount(id) > 0 {
			out = append(out, id)
		}
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// firstShown is the first item of zone z laid out this frame (0 when none is).
func (u *ui) firstShown(z int) int {
	best := -1
	for _, e := range u.nav.entries {
		if e.zone == z && (best < 0 || e.index < best) {
			best = e.index
		}
	}
	if best < 0 {
		return 0
	}
	return best
}

// enterUp is where Up lands in zone z: the last row of a list, the first of buttons side by side,
// the open section at the top.
func (u *ui) enterUp(z int) int {
	if z == zTop {
		for i, s := range topSections {
			if s.screen == u.screen {
				return i
			}
		}
	}
	if u.nav.zones[z].row || z == zHero { // at Continue, Play is above the port
		return u.firstShown(z)
	}
	return u.lastShown(z)
}

// lastShown is the last item of zone z laid out this frame.
func (u *ui) lastShown(z int) int {
	best := -1
	for _, e := range u.nav.entries {
		if e.zone == z && e.index > best {
			best = e.index
		}
	}
	if best < 0 {
		return u.zoneCount(z) - 1
	}
	return best
}

func (u *ui) zoneKnown(z int) bool {
	for _, id := range u.zoneOrder() {
		if id == z {
			return true
		}
	}
	return false
}

// zoneCount is the number of items of zone z: its declared count, else the controls laid out.
func (u *ui) zoneCount(z int) int {
	if zn, ok := u.nav.zones[z]; ok && zn.count > 0 {
		return zn.count
	}
	c := 0
	for _, e := range u.nav.entries {
		if e.zone == z && e.index+1 > c {
			c = e.index + 1
		}
	}
	return c
}

func indexOf(xs []int, x int) int {
	for i, v := range xs {
		if v == x {
			return i
		}
	}
	return -1
}

// actions applies this frame's controller and keyboard input.
func (u *ui) actions(gtx layout.Context) {
	if u.binding != nil {
		u.readBinding(gtx) // everything pressed now is the key being chosen
		for len(u.pads) > 0 {
			<-u.pads
		}
		return
	}
	acts := u.keyActions(gtx)
	for drained := false; !drained; {
		select {
		case a := <-u.pads:
			acts = append(acts, a)
		default:
			drained = true
		}
	}
	for _, a := range acts {
		u.act(gtx, a)
		if u.binding != nil {
			return
		}
	}
}

func (u *ui) act(gtx layout.Context, a action) {
	if u.browsing != nil {
		u.browseAct(gtx, a)
		return
	}
	if u.choosing != nil {
		u.pickerAct(gtx, a)
		return
	}
	top := -1 // which of the sections along the top is shown
	for i, s := range topSections {
		if s.screen == u.screen {
			top = i
		}
	}
	switch a {
	case actUp, actDown, actLeft, actRight:
		if u.scrollCrash(a) {
			return
		}
		if u.onGyro() && u.nav.visible && (a == actLeft || a == actRight) {
			u.setGyro(a == actRight)
			u.w.Invalidate()
			return
		}
		if s := u.focusedSetting(); s != nil && u.nav.visible && (a == actLeft || a == actRight) {
			u.step(s, map[action]int{actLeft: -1, actRight: 1}[a], false)
			u.w.Invalidate()
			return
		}
		u.move(gtx, a)
	case actPress:
		u.press()
		u.w.Invalidate()
	case actBack:
		u.nav.visible = true
		if top >= 0 {
			u.back(gtx)
			return
		}
		u.screenDone.Click()
		u.w.Invalidate()
	case actPrevGame, actNextGame:
		if top < 0 {
			return
		}
		u.nav.visible = true
		step := 1
		if a == actPrevGame {
			step = len(topSections) - 1
		}
		u.open(topSections[(top+step)%len(topSections)].screen)
	case actPrevTab, actNextTab:
		u.nav.visible = true
		step := 1
		if a == actPrevTab {
			step = -1
		}
		switch {
		case u.screen == screenPlay || u.screen == screenGet:
			u.cycleFilter(step)
		case u.portTab() != tabNone:
			u.setTab(u.tab + step)
		}
	case actClear:
		if s := u.focusedSetting(); s != nil {
			u.change(s, s.Default)
		} else if u.onGyro() {
			u.setGyro(false)
		} else if u.portTab() == tabKeys {
			u.clearKey()
		}
	case actSync:
		if (u.screen == screenPlay || u.screen == screenGet) && !u.c.Job().Running {
			u.syncBtn.Click()
			u.w.Invalidate()
		}
	case actMenu:
		if top >= 0 {
			u.open(screenGames)
		}
	}
}
