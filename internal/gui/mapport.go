package gui

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"fps-bridge/internal/ctl"
)

// The small button beside Play names the port a map starts with and opens the list to choose
// another one for this map alone.

const zPorts = 30

// portPicker is that list while it is open, over the whole window.
type portPicker struct {
	item ctl.PlayItem
	ctl.PortChoice
	list widget.List
	back struct{ zone, index int } // what had the focus
}

// portButton is the button; w is its width, so that they line up below each other.
func (u *ui) portButton(gtx layout.Context, zone, index int, p ctl.PlayItem, w float32, busy bool) layout.Dimensions {
	b := u.clk("port:" + p.Game + ":" + p.ID)
	for b.Clicked(gtx) {
		if !busy && u.choosing == nil {
			u.pickPort(p, zone, index)
		}
	}
	// Which build it is, the list tells.
	name := strings.TrimSuffix(strings.TrimSuffix(p.Port, " (AppImage)"), " (Flatpak)")
	if name == "" {
		name = "Choose port"
	}
	gtx.Constraints.Min.X = gtx.Dp(u.dp(w))
	gtx.Constraints.Max.X = gtx.Constraints.Min.X
	return u.focusable(gtx, zone, index, b, nil, func(gtx layout.Context) layout.Dimensions {
		return u.tapButton(gtx, b, name+"…", btnQuiet, 44, !busy)
	})
}

// onPortButton reports whether such a button has the focus: the second control of its row.
func (u *ui) onPortButton() bool {
	n, ro := &u.nav, u.playRows
	i := n.cur.index
	return n.cur.zone == zHero && i == 1 || n.cur.zone == zPlay && i > 0 && i < len(ro) && ro[i] == ro[i-1]
}

func (u *ui) pickPort(p ctl.PlayItem, zone, index int) {
	c, err := u.c.PortChoice(p.Game, p.ID)
	if err != nil {
		u.msg = err.Error()
		return
	}
	u.msg = ""
	k := &portPicker{item: p, PortChoice: c}
	k.list.Axis = layout.Vertical
	k.back.zone, k.back.index = zone, index
	u.choosing = k
	at := 0
	for i, o := range c.Ports {
		if o.Label == c.Chosen {
			at = i + 1
		}
	}
	k.list.Position.First = max(0, at-3)
	u.wantFocus(zPorts, at)
}

// closePicker goes back to the map. The list below Continue may be in another order by now, but a
// choice does not change that.
func (u *ui) closePicker() {
	k := u.choosing
	u.choosing = nil
	u.wantFocus(k.back.zone, k.back.index)
}

func (u *ui) choosePort(label string) {
	k := u.choosing
	if err := u.c.ChoosePort(k.item.Game, k.item.ID, label); err != nil {
		u.msg = "The port was not changed: " + err.Error()
	} else {
		u.play = u.c.PlayItems()
	}
	u.closePicker()
}

func (u *ui) pickerAct(gtx layout.Context, a action) {
	u.nav.visible = true
	switch a {
	case actUp, actDown:
		u.move(gtx, a)
	case actPress:
		u.press()
	case actBack:
		u.closePicker()
	}
	u.w.Invalidate()
}

// pickerView draws the list. A press can close it while it is drawn, so it keeps to k.
func (u *ui) pickerView(gtx layout.Context) layout.Dimensions {
	k := u.choosing
	n := len(k.Ports) + 1
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			return u.inset(22, 24, 14, 24).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(u.note("Source port for", 16)),
					layout.Rigid(u.title(k.Title, 32)), u.gapY(4),
					layout.Rigid(u.text("For this one only. Each port has its own saved games, so those made with another port stay there.",
						style{size: 15, color: muted, lines: 2})), u.gapY(14),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = gtx.Constraints.Max
						u.zone(zPorts, &k.list, n)
						u.links(zPorts, navLinks{up: zPorts, down: zPorts})
						return u.list(&k.list).Layout(gtx, n, func(gtx layout.Context, i int) layout.Dimensions {
							return u.inset(3, 8, 3, 4).Layout(gtx, func(gtx layout.Context) layout.Dimensions { return u.pickerRow(gtx, k, i) })
						})
					}), u.gapY(10),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						b := u.clk("pick:cancel")
						for b.Clicked(gtx) {
							if u.choosing == k {
								u.closePicker()
							}
						}
						gtx.Constraints.Min.X = 0
						return u.tapButton(gtx, b, "Cancel", btnQuiet, 0, true)
					}))
			})
		}),
		layout.Rigid(u.bottomBar))
}

func (u *ui) pickerRow(gtx layout.Context, k *portPicker, i int) layout.Dimensions {
	name, sub, label, off := "Automatic", "No port here can start it", "", false
	if k.Auto != "" {
		sub = "Now " + k.Auto
		if k.Why != "" {
			sub += ", " + k.Why
		}
	}
	if i > 0 {
		o := k.Ports[i-1]
		name, sub, label, off = o.Label, o.Note, o.Label, o.Off
	}
	b := u.clk("pick:" + label)
	for b.Clicked(gtx) {
		if u.choosing == k && !off {
			u.choosePort(label)
		}
	}
	if off {
		u.rowWarn, sub = sub, ""
		defer func() { u.rowWarn = "" }()
	}
	return u.choiceRow(gtx, zPorts, i, b, label == k.Chosen, name, sub)
}
