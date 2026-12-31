package gui

import (
	"image"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"fps-bridge/internal/config"
	"fps-bridge/internal/ctl"
	"fps-bridge/internal/gamepad"
	"fps-bridge/internal/gyro"
	"fps-bridge/internal/portset"
	"fps-bridge/internal/quake"
)

// A port's settings (package portset): the tabs of its scheme, its keys, and the player's own
// lines. Everything is stored as it is changed.

// What a tab shows, when not one of the scheme's lists of settings.
const (
	tabKeys   = 100
	tabConfig = 101
	tabGyro   = 102 // only the gyro switch: a port without a scheme
	tabNone   = -1
)

const (
	zPortHead = 12
	zTabs     = 14
)

type portTab struct {
	name string
	what int
}

func (u *ui) tabs() []portTab {
	if u.edit == nil {
		return nil
	}
	var out []portTab
	if s := u.edit.Scheme; s != nil {
		for i, t := range s.Tabs {
			out = append(out, portTab{t.Title, i})
			if i == 0 {
				out = append(out, portTab{"Buttons", tabKeys})
			}
		}
	} else if u.gyroPort() != nil {
		out = append(out, portTab{"Gamepad", tabGyro})
	}
	return append(out, portTab{"Config file", tabConfig})
}

// portTab is what the open tab shows.
func (u *ui) portTab() int {
	ts := u.tabs()
	if len(ts) == 0 || u.screen != screenGames {
		return tabNone
	}
	return ts[min(u.tab, len(ts)-1)].what // a tab can go away: the gyro's, with its port
}

func (u *ui) setTab(i int) {
	n := len(u.tabs())
	if n == 0 {
		return
	}
	u.storeOwn()
	u.stopBinding()
	u.tab = (i + n) % n
	u.setStatus, u.dropAsked = "", false
	u.setBody.Position = layout.Position{}
	if u.nav.cur.zone == zBody {
		u.wantFocus(zBody, 0)
	}
}

func (u *ui) said(err error) {
	u.edits++
	if err != nil {
		u.setStatus = "Not saved: " + err.Error()
	} else {
		u.setStatus = ""
	}
}

func (u *ui) portView(gtx layout.Context) layout.Dimensions {
	u.tab = min(u.tab, len(u.tabs())-1)
	u.links(zPortHead, navLinks{left: zSections, up: zTop, down: zTabs})
	u.links(zTabs, navLinks{left: zSections, up: zPortHead, down: zBody})
	u.links(zBody, navLinks{left: zSections, up: zTabs})
	u.rowZone(zPortHead)
	u.rowZone(zTabs)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.inset(0, 24, 14, 0).Layout(gtx, u.portHead) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.inset(0, 0, 14, 0).Layout(gtx, u.portTabs) }),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			switch t := u.portTab(); t {
			case tabKeys:
				return u.keysView(gtx)
			case tabConfig:
				return u.configView(gtx)
			case tabGyro, tabNone:
				return u.settingsView(gtx, nil)
			default:
				return u.settingsView(gtx, u.edit.Scheme.Tabs[t].Settings)
			}
		}))
}

func (u *ui) portHead(gtx layout.Context) layout.Dimensions {
	e := u.edit
	title := config.GameTitle(u.section)
	sub := "These settings apply to every " + title + " map."
	if e.Direct() {
		sub += " They are its own: what you change in its menu shows here too."
	} else if !e.Used() {
		sub = "Each map keeps its own settings until you change something here."
	} else if from := e.From(); from != "" {
		sub += " Started from " + from + "."
	}
	copyBtn, tryBtn := u.clk("port:copy"), u.clk("port:try")
	for copyBtn.Clicked(gtx) {
		from, err := e.CopyLast()
		if u.said(err); err == nil {
			u.setStatus = "Every " + title + " map now starts with your settings from " + from + "."
		}
	}
	for tryBtn.Clicked(gtx) {
		u.tryPort()
	}
	kids := []layout.FlexChild{layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(u.title(e.Port.Label(), 32)), layout.Rigid(u.note(sub, 15)))
	}), u.gapX(12)}
	try := 0
	if !e.Direct() { // one file for every map: there is no last one to copy from
		try = 1
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return u.navButton(gtx, zPortHead, 0, copyBtn, "Copy from last map played", btnQuiet, 0, e.HasLast())
		}), u.gapX(10))
	}
	kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return u.navButton(gtx, zPortHead, try, tryBtn, "Try in game", btnPrimary, 0, u.tryItem() != nil && !u.c.Job().Running)
	}))
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
}

// tryItem is what Try in game starts: the map of this game played last, else the first one.
func (u *ui) tryItem() *ctl.PlayItem {
	var items []ctl.PlayItem
	for _, p := range u.play {
		if p.Game == u.section && p.Ready && p.ID != "" {
			items = append(items, p)
		}
	}
	if p := ctl.Continue(items); p != nil {
		return p
	}
	if len(items) > 0 {
		return &items[0]
	}
	return nil
}

func (u *ui) tryPort() {
	p := u.tryItem()
	if p == nil || u.c.Job().Running {
		return
	}
	u.flush()
	if err := handOver([]string{"play", "--game", p.Game, "--mod", p.ID, "--port", u.edit.Port.Label()}); err != nil {
		u.setStatus = "Could not start: " + err.Error()
	}
}

func (u *ui) portTabs(gtx layout.Context) layout.Dimensions {
	var kids []layout.FlexChild
	for i, t := range u.tabs() {
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			b := u.clk("tab:" + t.name)
			for b.Clicked(gtx) {
				u.setTab(i)
			}
			look := style{weight: font.SemiBold, size: 17, color: u.theme.fg, lines: 1}
			bg := u.theme.bg
			if i == u.tab {
				bg, look.color = u.theme.accent, u.theme.accentFg
			} else if b.Hovered() {
				bg = u.theme.row
			}
			return u.focusable(gtx, zTabs, i, b, nil, func(gtx layout.Context) layout.Dimensions {
				return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return u.box(gtx, bg, 8, 44, u.inset(4, 16, 4, 16), u.text(t.name, look))
				})
			})
		}), u.gapX(4))
	}
	return layout.Flex{}.Layout(gtx, kids...)
}

// Settings.

func decimals(step float64) int {
	s := strconv.FormatFloat(step, 'f', -1, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return len(s) - i - 1
	}
	return 0
}

// snap rounds v to the setting's steps and keeps it in range.
func snap(s *portset.Setting, v float64) float64 {
	return math.Min(s.Max, math.Max(s.Min, s.Min+math.Round((v-s.Min)/s.Step)*s.Step))
}

// sliderPlace is where v is on the slider, 0 to 1; sliderValue the other way round.
func sliderPlace(s *portset.Setting, v float64) float64 {
	at := math.Min(1, math.Max(0, (v-s.Min)/(s.Max-s.Min)))
	if s.Flip {
		return 1 - at
	}
	return at
}

func sliderValue(s *portset.Setting, at float64) float64 {
	if s.Flip {
		at = 1 - at
	}
	return s.Min + at*(s.Max-s.Min)
}

func number(s *portset.Setting, v float64) string {
	return strconv.FormatFloat(v, 'f', decimals(s.Step), 64)
}

// shown is a value in words.
func shown(s *portset.Setting, value string) string {
	switch s.Kind {
	case portset.Switch:
		if portset.Same(value, "0") {
			return "Off"
		}
		return "On"
	case portset.Choice:
		for _, o := range s.Options {
			if portset.Same(o.Value, value) {
				return o.Label
			}
		}
		return value
	}
	v, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return value
	}
	if s.Flip {
		return strconv.Itoa(int(math.Round((s.Max-v)/(s.Max-s.Min)*100))) + "%"
	}
	if s.Percent {
		return strconv.Itoa(int(math.Round(v*100))) + "%"
	}
	return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) + s.Unit
}

func (u *ui) change(s *portset.Setting, value string) { u.said(u.edit.Set(s, value)) }

// step moves a setting one step, as left and right on the controller do; around says to start
// again after the last choice (A).
func (u *ui) step(s *portset.Setting, by int, around bool) {
	cur := u.edit.Value(s)
	switch s.Kind {
	case portset.Switch:
		on := !portset.Same(cur, "0")
		if around {
			on = !on
		} else {
			on = by > 0
		}
		if on {
			u.change(s, "1")
		} else {
			u.change(s, "0")
		}
	case portset.Choice:
		i := -1
		for j, o := range s.Options {
			if portset.Same(o.Value, cur) {
				i = j
			}
		}
		if i += by; around {
			i = (i + len(s.Options)) % len(s.Options)
		}
		if i >= 0 && i < len(s.Options) {
			u.change(s, s.Options[i].Value)
		}
	default:
		v, _ := strconv.ParseFloat(cur, 64)
		if s.Flip {
			by = -by
		}
		u.change(s, number(s, snap(s, v+float64(by)*s.Step)))
	}
}

// focusedSetting is the setting the controller is on, nil when it is somewhere else.
func (u *ui) focusedSetting() *portset.Setting {
	t := u.portTab()
	if t < 0 || t >= tabKeys || u.nav.cur.zone != zBody || !u.nav.has {
		return nil
	}
	ss := u.edit.Scheme.Tabs[t].Settings
	if i := u.nav.cur.index - u.gyroRows(); i >= 0 && i < len(ss) {
		return &ss[i]
	}
	return nil
}

// gyroPort is the port shown, when it can use this device's own gyro.
func (u *ui) gyroPort() *quake.Port {
	if !u.gyroHere {
		return nil
	}
	for _, p := range u.settingPorts(u.section) {
		if p.Label() == u.portLabel && gyro.Supported(p.Name, p.Flatpak) {
			return &p
		}
	}
	return nil
}

// gyroRows is how many rows the gyro switch takes above the open tab's settings: it is on the
// first tab, which is about the gamepad.
func (u *ui) gyroRows() int {
	if t := u.portTab(); (t == 0 || t == tabGyro) && u.gyroPort() != nil {
		return 1
	}
	return 0
}

// onGyro reports whether the controller is on the gyro switch.
func (u *ui) onGyro() bool {
	return u.nav.has && u.nav.cur.zone == zBody && u.nav.cur.index == 0 && u.gyroRows() == 1
}

func (u *ui) setGyro(on bool) {
	if p := u.gyroPort(); p != nil && p.Gyro != on {
		if on && u.edit != nil {
			if err := u.edit.StartTilting(); err != nil {
				u.said(err)
				return
			}
		}
		u.said(u.c.SetGyro(u.section, u.portLabel, on))
	}
}

func (u *ui) gyroRow(gtx layout.Context) layout.Dimensions {
	p, b := u.gyroPort(), u.clk("gyro:"+u.section+":"+u.portLabel)
	for p != nil && b.Clicked(gtx) {
		u.setGyro(!p.Gyro)
		p = u.gyroPort()
	}
	if p == nil {
		return layout.Dimensions{} // the port's program went away just now (it is being updated)
	}
	state := "Off"
	if p.Gyro {
		state = "On"
	}
	help := "Uses the built-in gyro. The controller acts as a PlayStation DualSense while the game runs, so button names may change."
	return u.focusable(gtx, zBody, 0, b, nil, func(gtx layout.Context) layout.Dimensions {
		return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return u.box(gtx, u.theme.row, 8, 60, u.inset(8, 92, 8, 18), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(u.text("Enable gyro", style{weight: font.SemiBold, size: 18, color: u.theme.heading, lines: 1})),
									u.gapX(10), layout.Rigid(u.outlined("Screen and hardware", ownLine, ownText)))
							}),
							layout.Rigid(u.text(help, style{size: 14, color: muted, lines: 2})))
					}), u.gapX(20), layout.Rigid(u.strong(state, 16)), u.gapX(12), layout.Rigid(u.switchMark(p.Gyro)))
			})
		})
	})
}

func (u *ui) settingsView(gtx layout.Context, ss []portset.Setting) layout.Dimensions {
	first := u.gyroRows()
	u.zone(zBody, &u.setBody, first+len(ss))
	return u.list(&u.setBody).Layout(gtx, first+len(ss), func(gtx layout.Context, i int) layout.Dimensions {
		return u.inset(0, 0, 6, 0).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if i < first {
				return u.gyroRow(gtx)
			}
			return u.settingRow(gtx, i, &ss[i-first])
		})
	})
}

func (u *ui) settingRow(gtx layout.Context, i int, s *portset.Setting) layout.Dimensions {
	b, reset := u.clk("set:"+s.Var), u.clk("reset:"+s.Var)
	for b.Clicked(gtx) {
		if s.Kind != portset.Slider {
			u.step(s, 1, true)
		}
	}
	for reset.Clicked(gtx) {
		u.change(s, s.Default)
	}
	return u.focusable(gtx, zBody, i, b, nil, func(gtx layout.Context) layout.Dimensions {
		return u.box(gtx, u.theme.row, 8, 60, u.inset(6, 8, 6, 0), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					// The controls at the right take their own presses; the text is the row's.
					return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return u.inset(0, 8, 0, 18).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							kids := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								name := []layout.FlexChild{layout.Rigid(u.text(s.Name, style{weight: font.SemiBold, size: 18, color: u.theme.heading, lines: 1}))}
								if s.Device {
									name = append(name, u.gapX(10), layout.Rigid(u.outlined("Screen and hardware", ownLine, ownText)))
								}
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx, name...)
							})}
							if s.Note != "" {
								kids = append(kids, layout.Rigid(u.note(s.Note, 14)))
							}
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
						})
					})
				}),
				layout.Rigid(u.width(170, true, u.text(s.Var, style{face: faceMono, size: 13, color: muted, lines: 1}))), u.gapX(20),
				layout.Rigid(u.width(300, true, func(gtx layout.Context) layout.Dimensions { return u.control(gtx, s, b) })), u.gapX(8),
				layout.Rigid(u.width(76, false, func(gtx layout.Context) layout.Dimensions {
					if !u.edit.Changed(s) {
						return layout.Dimensions{}
					}
					return reset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return u.box(gtx, u.theme.row, 8, 44, u.inset(4, 8, 4, 12), u.text("Reset", style{weight: font.SemiBold, size: 15, color: u.theme.accent, lines: 1}))
					})
				})))
		})
	})
}

func (u *ui) control(gtx layout.Context, s *portset.Setting, row *widget.Clickable) layout.Dimensions {
	cur := u.edit.Value(s)
	switch s.Kind {
	case portset.Switch:
		b := u.clk("flip:" + s.Var)
		for b.Clicked(gtx) {
			u.step(s, 1, true)
		}
		return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return u.box(gtx, u.theme.row, 8, 44, layout.Inset{}, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Rigid(u.strong(shown(s, cur), 16)), u.gapX(12), layout.Rigid(u.switchMark(!portset.Same(cur, "0"))))
			})
		})
	case portset.Choice:
		return u.surface(gtx, u.theme.bg, 8, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.UniformInset(u.dp(2)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				var kids []layout.FlexChild
				for _, o := range s.Options {
					kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						b := u.clk("opt:" + s.Var + ":" + o.Value)
						for b.Clicked(gtx) {
							u.change(s, o.Value)
						}
						look, bg := style{weight: font.SemiBold, size: 15, color: u.theme.fg, lines: 1, align: text.Middle}, u.theme.bg
						if portset.Same(o.Value, cur) {
							look.color, bg = u.theme.accentFg, u.theme.accent
						} else if b.Hovered() {
							bg = u.theme.panel
						}
						return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return u.box(gtx, bg, 6, 44, u.inset(4, 2, 4, 2), u.text(o.Label, look))
						})
					}))
				}
				return layout.Flex{}.Layout(gtx, kids...)
			})
		})
	}
	f := u.floats[s.Var]
	if f == nil {
		f = &widget.Float{}
		u.floats[s.Var] = f
	}
	v, _ := strconv.ParseFloat(cur, 64)
	if f.Update(gtx) {
		u.sliding[s.Var] = snap(s, sliderValue(s, float64(f.Value)))
	}
	if at, ok := u.sliding[s.Var]; ok {
		if v = at; !f.Dragging() { // let go: store it
			delete(u.sliding, s.Var)
			u.change(s, number(s, at))
		}
	} else {
		f.Value = float32(sliderPlace(s, v))
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			sl := material.Slider(u.th, f)
			sl.Color, sl.FingerSize = u.theme.accent, u.dp(44)
			return sl.Layout(gtx)
		}), u.gapX(8),
		layout.Rigid(u.width(56, true, u.strong(shown(s, strconv.FormatFloat(v, 'f', -1, 64)), 18))))
}

// Keys.

// binding is a key being chosen: the next one pressed is for cmd.
type binding struct {
	cmd, name string
	pad       bool
	index     int // of its chip, to go back to
	until     time.Time
	presses   chan string // from the controller
}

func (u *ui) startBinding(a portset.Action, pad bool, index int) {
	u.binding = &binding{cmd: a.Cmd, name: a.Name, pad: pad, index: index, until: time.Now().Add(5 * time.Second), presses: make(chan string, 4)}
	raw := make(chan string, 4)
	out := u.binding.presses
	go func() {
		for {
			select {
			case k := <-raw:
				out <- k
				u.w.Invalidate()
			case <-time.After(6 * time.Second):
				return
			}
		}
	}()
	gamepad.Capture(raw)
	u.setStatus = ""
}

func (u *ui) stopBinding() {
	if u.binding == nil {
		return
	}
	gamepad.Capture(nil)
	u.wantFocus(zBody, u.binding.index)
	u.binding = nil
}

func (u *ui) bindingText() string {
	if u.binding.pad {
		return "Press the gamepad button for " + u.binding.name + ", or wait 5 seconds to cancel."
	}
	return "Press the key or mouse button for " + u.binding.name + ", or Esc to cancel."
}

// quakeKey is what the ports call a key of the window, "" for one they cannot use.
func quakeKey(n key.Name) string {
	switch n {
	case key.NameLeftArrow:
		return "LEFTARROW"
	case key.NameRightArrow:
		return "RIGHTARROW"
	case key.NameUpArrow:
		return "UPARROW"
	case key.NameDownArrow:
		return "DOWNARROW"
	case key.NameReturn:
		return "ENTER"
	case key.NameEnter:
		return "KP_ENTER"
	case key.NameHome:
		return "HOME"
	case key.NameEnd:
		return "END"
	case key.NameDeleteBackward:
		return "BACKSPACE"
	case key.NameDeleteForward:
		return "DEL"
	case key.NamePageUp:
		return "PGUP"
	case key.NamePageDown:
		return "PGDN"
	case key.NameTab, key.NameSpace, key.NameCtrl, key.NameShift, key.NameAlt:
		return strings.ToUpper(string(n))
	case ";":
		return "SEMICOLON"
	case "`", "~", "^", `"`, "$":
		return ""
	}
	if len(n) == 1 && n[0] > ' ' && n[0] < 0x7f {
		return strings.ToLower(string(n))
	}
	if len(n) >= 2 && n[0] == 'F' && n[1] >= '1' && n[1] <= '9' {
		return string(n)
	}
	return ""
}

// readBinding takes the next key, mouse button or gamepad button for the action that waits for one. It
// covers the window meanwhile, so that a click chooses nothing else.
func (u *ui) readBinding(gtx layout.Context) {
	b := u.binding
	if b == nil {
		return
	}
	got := ""
	all := key.ModCtrl | key.ModShift | key.ModAlt | key.ModSuper | key.ModCommand
	for got == "" {
		e, ok := gtx.Event(key.Filter{Optional: all}, key.Filter{Name: key.NameTab, Optional: all}, key.Filter{Name: key.NameEscape, Optional: all})
		if !ok {
			break
		}
		if ke, ok := e.(key.Event); ok && ke.State == key.Press {
			if ke.Name == key.NameEscape {
				u.stopBinding()
				return
			}
			if !b.pad {
				got = quakeKey(ke.Name)
			}
		}
	}
	for got == "" {
		e, ok := gtx.Event(pointer.Filter{Target: b, Kinds: pointer.Press | pointer.Scroll, ScrollY: pointer.ScrollRange{Min: -1, Max: 1}})
		if !ok {
			break
		}
		pe, ok := e.(pointer.Event)
		if !ok || b.pad {
			continue
		}
		switch {
		case pe.Kind == pointer.Scroll && pe.Scroll.Y < 0:
			got = "MWHEELUP"
		case pe.Kind == pointer.Scroll && pe.Scroll.Y > 0:
			got = "MWHEELDOWN"
		case pe.Kind == pointer.Press && pe.Buttons.Contain(pointer.ButtonPrimary):
			got = "MOUSE1"
		case pe.Kind == pointer.Press && pe.Buttons.Contain(pointer.ButtonSecondary):
			got = "MOUSE2"
		case pe.Kind == pointer.Press && pe.Buttons.Contain(pointer.ButtonTertiary):
			got = "MOUSE3"
		}
	}
	select {
	case k := <-b.presses:
		if b.pad {
			if got = u.edit.Scheme.PadKey(k); got == "" {
				u.stopBinding()
				u.setStatus = u.edit.Port.Name + " cannot use the " + portset.KeyLabel(k) + " button for this. Choose another one."
				return
			}
		}
	default:
	}
	if got != "" {
		u.stopBinding()
		was, err := u.edit.Bind(b.cmd, got)
		if u.said(err); err == nil {
			u.setStatus = b.name + " is on " + portset.KeyLabel(got) + "."
			if was != "" {
				u.setStatus += " It was " + u.edit.Scheme.ActionName(was) + " before, which has lost that key."
			}
		}
		return
	}
	if time.Now().After(b.until) {
		u.stopBinding()
		return
	}
	gtx.Execute(op.InvalidateCmd{At: b.until.Add(20 * time.Millisecond)})
}

// coverBinding catches presses anywhere while a key is chosen.
func (u *ui) coverBinding(gtx layout.Context) {
	if u.binding == nil {
		return
	}
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, u.binding)
}

func (u *ui) keysView(gtx layout.Context) layout.Dimensions {
	s := u.edit.Scheme
	n := max(len(s.Move), len(s.Fight))
	rowOf := make([]int, 0, 4*n)
	for i := range 4 * n {
		rowOf = append(rowOf, i/4)
	}
	u.zone(zBody, &u.setBody, 4*n)
	z := u.nav.zones[zBody]
	z.rowOf, z.cols = rowOf, 4
	u.nav.zones[zBody] = z
	half := func(title string, as []portset.Action, right int) func(gtx layout.Context, i int) layout.Dimensions {
		return func(gtx layout.Context, i int) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			if i < 0 {
				head := func(s string) layout.Widget {
					return u.text(s, style{size: 14, color: muted, lines: 1, align: text.Middle})
				}
				return u.inset(0, 8, 0, 16).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Flexed(1, u.title(title, 19)),
						layout.Rigid(u.chipCell(head("Keyboard"))), u.gapX(8), layout.Rigid(u.chipCell(head("Gamepad"))))
				})
			}
			if i >= len(as) {
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
			}
			a := as[i]
			return u.box(gtx, u.theme.row, 8, 52, u.inset(4, 8, 4, 16), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Flexed(1, u.strong(a.Name, 17)),
					layout.Rigid(u.chipCell(func(gtx layout.Context) layout.Dimensions { return u.keyChip(gtx, a, false, 4*i+right) })), u.gapX(8),
					layout.Rigid(u.chipCell(func(gtx layout.Context) layout.Dimensions { return u.keyChip(gtx, a, true, 4*i+right+1) })))
			})
		}
	}
	left, right := half("Move and act", s.Move, 0), half("Fight", s.Fight, 2)
	pair := func(gtx layout.Context, i int) layout.Dimensions {
		space := float32(0)
		if i < 0 {
			space = 24 // the list below leaves this much for its scrollbar
		}
		return u.inset(0, space, 5, 0).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return left(gtx, i) }), u.gapX(18),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return right(gtx, i) }))
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return pair(gtx, -1) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if u.edit.HasLast() || u.edit.Used() && !u.edit.Direct() {
				return layout.Dimensions{}
			}
			return u.inset(0, 24, 8, 0).Layout(gtx, u.text("Start any map once and quit it: the keys the game came with are shown here then.", style{size: 15, color: orange}))
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return u.list(&u.setBody).Layout(gtx, n, pair) }))
}

func (u *ui) chipCell(w layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		px := gtx.Dp(u.dp(116))
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = px, px
		return w(gtx)
	}
}

// keyChip shows what does an action, and waits for something else when pressed.
func (u *ui) keyChip(gtx layout.Context, a portset.Action, pad bool, index int) layout.Dimensions {
	b := u.clk("key:" + a.Cmd + map[bool]string{true: ":pad"}[pad])
	for b.Clicked(gtx) {
		switch {
		case pad && a.Stick:
			u.setStatus = "Which stick moves is set under Mouse and gamepad, Sticks."
			if s := u.edit.Scheme; s.StickHelp != "" {
				u.setStatus = s.StickHelp
			}
		case !pad && a.Pad:
			u.setStatus = a.Name + " needs a gamepad with motion sensors."
		default:
			u.startBinding(a, pad, index)
			gtx.Execute(key.FocusCmd{}) // Return and Space are keys like any other now
		}
	}
	look, bg := style{weight: font.SemiBold, size: 15, color: u.theme.fg, lines: 1, align: text.Middle}, u.theme.button
	txt := ""
	keys := u.edit.Keys(a.Cmd, pad)
	for i, k := range keys {
		if i > 0 {
			txt += ", "
		}
		txt += portset.KeyLabel(k)
	}
	if len(txt) > 15 {
		look.size, look.lines = 13, 2
	}
	free := false
	switch waiting := u.binding != nil && u.binding.index == index; {
	case waiting:
		txt, bg, look.color, look.weight = "Press one…", u.theme.accent, u.theme.accentFg, font.Bold
	case pad && a.Stick && txt == "":
		txt, bg, look.color = "A stick", u.theme.row, muted
	case !pad && a.Pad && txt == "":
		txt, bg, look.color = "", u.theme.row, muted
	case txt == "":
		txt, bg, look.color, look.weight, free = "Not set", u.theme.row, muted, font.Normal, true
	case b.Hovered():
		bg = lighten(bg)
	}
	return u.focusable(gtx, zBody, index, b, nil, func(gtx layout.Context) layout.Dimensions {
		return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			dims := u.box(gtx, bg, 7, 44, u.inset(2, 6, 2, 6), u.text(txt, look))
			if free {
				paint.FillShape(gtx.Ops, keyLine, clip.Stroke{Path: clip.UniformRRect(image.Rectangle{Max: dims.Size}, gtx.Dp(u.dp(7))).Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
			}
			return dims
		})
	})
}

// clearKey is Y on the Buttons tab.
func (u *ui) clearKey() {
	i := u.nav.cur.index
	as := u.edit.Scheme.Move
	if i%4 >= 2 {
		as = u.edit.Scheme.Fight
	}
	if u.nav.cur.zone == zBody && i/4 < len(as) {
		a := as[i/4]
		if u.said(u.edit.Clear(a.Cmd, i%2 == 1)); u.setStatus == "" {
			u.setStatus = a.Name + " has no " + map[bool]string{true: "gamepad button", false: "key"}[i%2 == 1] + " now."
		}
	}
}

// Config file.

func (u *ui) storeOwn() {
	if u.edit == nil {
		return
	}
	if err := u.edit.SetOwn(u.ownText.Text()); err != nil {
		u.setStatus = "Not saved: " + err.Error()
	}
}

func (u *ui) configView(gtx layout.Context) layout.Dimensions {
	u.zone(zBody, nil, 3)
	e := u.edit
	if !gtx.Focused(&u.ownText) && u.ownText.Text() != e.Own() {
		u.storeOwn()
	}
	drop := u.clk("port:drop")
	for drop.Clicked(gtx) {
		if !u.dropAsked {
			u.dropAsked = true
			continue
		}
		u.dropAsked = false
		if e.Direct() {
			if u.said(e.PutBack()); u.setStatus == "" {
				u.ownText.SetText("")
				u.setStatus = "The file is what it was before the bridge changed anything."
			}
			continue
		}
		if u.said(e.Drop()); u.setStatus == "" {
			u.ownText.SetText("")
			u.setStatus = "Off. Each map keeps the settings it has now."
		}
	}
	dropText := "Stop using all of these"
	dropOn := e.Used() || len(e.Written()) > 0
	if u.dropAsked {
		dropText = "Press again to remove them"
	}
	ownHelp, ownHint := "One setting or key binding per line. They run last, so they win over the tabs.", "set cl_showfps 1"
	argHint := "For example: +set skill 2"
	keptTitle, keptHelp, keptNone := "Kept by the bridge", "Read only: from the tabs and your last map.", "Nothing yet."
	if e.Direct() {
		at, changed := e.Before()
		dropOn = changed
		if dropText = "Put its file back as it was"; changed {
			dropText += " on " + at.Format("2 Jan 2006")
		}
		if u.dropAsked {
			dropText = "Press again to undo every change since then"
		}
		ownHelp, ownHint = e.Scheme.OwnHelp, e.Scheme.OwnHint
		argHint = "For example: -skill 4"
		keptTitle, keptHelp = "Changed from the defaults", "Read only, from "+filepath.Base(e.File())+"."
		keptNone = "Nothing."
	}
	mono := func(ed *widget.Editor, hint string, idx int, all bool) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return u.focusable(gtx, zBody, idx, nil, ed, func(gtx layout.Context) layout.Dimensions {
				line := keyLine
				if gtx.Focused(ed) {
					line = u.theme.accent
				}
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				if all {
					gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
				}
				return widget.Border{Color: line, Width: unit.Dp(2), CornerRadius: u.dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return u.surface(gtx, u.theme.row, 8, func(gtx layout.Context) layout.Dimensions {
						return layout.UniformInset(u.dp(14)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							st := material.Editor(u.th, ed, hint)
							st.Font.Typeface, st.TextSize, st.HintColor = faceMono, unit.Sp(16*u.scale), muted
							return st.Layout(gtx)
						})
					})
				})
			})
		}
	}
	args := &u.gameSet(u.section).args
	written := e.Written()
	return u.inset(0, 24, 16, 0).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{}.Layout(gtx,
			layout.Flexed(3, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(u.title("Your own lines", 19)), u.gapY(4),
					layout.Rigid(u.note(ownHelp, 15)), u.gapY(8),
					layout.Flexed(1, mono(&u.ownText, ownHint, 0, true)),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						ig := e.Ignored()
						if len(ig) == 0 {
							return layout.Dimensions{}
						}
						return u.inset(6, 0, 0, 0).Layout(gtx, u.text("Left out, because these are not settings: "+strings.Join(ig, "; "), style{size: 15, color: orange, lines: 2}))
					}), u.gapY(14),
					layout.Rigid(u.title("Extra launch arguments, for every "+config.GameTitle(u.section)+" port", 19)), u.gapY(8),
					layout.Rigid(mono(args, argHint, 1, false)))
			}), u.gapX(18),
			layout.Flexed(2, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(u.title(keptTitle, 19)), u.gapY(4),
					layout.Rigid(u.note(keptHelp, 15)), u.gapY(8),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return u.surface(gtx, u.theme.panel, 8, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min = gtx.Constraints.Max
							return layout.UniformInset(u.dp(14)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								if len(written) == 0 {
									return layout.NW.Layout(gtx, u.note(keptNone, 15))
								}
								return u.list(&u.madeList).Layout(gtx, len(written), func(gtx layout.Context, i int) layout.Dimensions {
									return u.inset(1, 26, 1, 0).Layout(gtx, u.text(written[i], style{face: faceMono, size: 14, color: muted, lines: 1}))
								})
							})
						})
					}), u.gapY(14),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return u.navButton(gtx, zBody, 2, drop, dropText, btnQuiet, 48, dropOn)
					}))
			}))
	})
}
