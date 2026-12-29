package gui

import (
	"fmt"
	"time"

	"gioui.org/layout"

	"fps-bridge/internal/savesync"
)

// Saves that changed here and on another device: the first thing on Saves and server, one row
// each with a button per side.

func (u *ui) conflicts() []savesync.Conflict {
	if u.savesPend == nil {
		return nil
	}
	return u.savesPend.Items
}

// onlyConflicts: a sync would do nothing more, the player has to choose.
func (u *ui) onlyConflicts() bool {
	p := u.savesPend
	return p != nil && len(p.Items) > 0 && p.ToUpload == 0 && p.ToDownload == 0
}

func differs(n int) string {
	if n == 1 {
		return "1 save differs"
	}
	return fmt.Sprintf("%d saves differ", n)
}

// when is a save's time; the newer side says so.
func when(t, other time.Time) string {
	if t.IsZero() {
		return "unknown time"
	}
	s := t.Local().Format("2 Jan 2006 15:04")
	if t.After(other) && !other.IsZero() {
		s += " (newer)"
	}
	return s
}

func (u *ui) conflictRows() []setRow {
	cs := u.conflicts()
	if len(cs) == 0 {
		return nil
	}
	rows := []setRow{u.rowHead("Choose which saves to keep"),
		u.rowLabel("These changed here and on another device. The version you don't choose is kept too: this device's in the same folder, the server's among its older versions.", muted, 15)}
	for _, c := range cs {
		rows = append(rows, u.conflictRow(c))
	}
	return rows
}

func (u *ui) conflictRow(c savesync.Conflict) setRow {
	return setRow{focus: true, pair: true, w: func(gtx layout.Context, item int) layout.Dimensions {
		here, server := u.clk("keep:"+c.ID), u.clk("take:"+c.ID)
		// A second press meant for the row that was here a moment ago chooses nothing.
		idle := !u.c.Job().Running && gtx.Now.Sub(u.savesPendAt) > 600*time.Millisecond
		pick := func(useServer bool) {
			if !idle || u.savesRecheck {
				return
			}
			u.savesRecheck, u.savesAsked = true, true
			u.setStatus = ""
			if err := u.c.SettleSave(c.ID, useServer); err != nil {
				u.setStatus = err.Error()
			}
		}
		for here.Clicked(gtx) {
			pick(false)
		}
		for server.Clicked(gtx) {
			pick(true)
		}
		return u.box(gtx, u.theme.row, 8, 62, u.inset(8, 10, 8, 18), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(u.strong(c.Title+" · "+c.What, 17)),
						layout.Rigid(u.note("This device: "+when(c.Here, c.Server), 15)), layout.Rigid(u.note("Server: "+when(c.Server, c.Here), 15)))
				}), u.gapX(10),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.navButton(gtx, zBody, item, here, "Keep this device's", btnQuiet, 0, true)
				}), u.gapX(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.navButton(gtx, zBody, item+1, server, "Use the server's", btnQuiet, 0, true)
				}))
		})
	}}
}
