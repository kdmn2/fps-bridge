package gui

import (
	"context"
	"strings"
	"time"

	"fps-bridge/internal/bmm"

	"gioui.org/layout"
)

// takeSent ticks the packages sent to this device from the server's pages, once each, and lists
// them in a banner until they are synced or refused.
func (u *ui) takeSent(sent []bmm.SentPackage) {
	known := map[string]bool{}
	for _, col := range u.lib {
		for _, it := range col.Items {
			known[it.ID] = true
		}
	}
	if u.sentTicked == nil {
		u.sentTicked = map[string]bool{}
	}
	u.sent = nil
	for _, p := range sent {
		if !known[p.PackageID] {
			continue // of a game hidden here
		}
		u.sent = append(u.sent, p)
		if !u.sentTicked[p.PackageID] {
			u.sentTicked[p.PackageID] = true
			if !u.chosen(p.PackageID) {
				u.checked[p.PackageID] = true
			}
		}
	}
}

// chosen reports whether a package is ticked, by itself or with a collection.
func (u *ui) chosen(id string) bool {
	if u.checked[id] {
		return true
	}
	for _, col := range u.lib {
		if u.checked[col.CollectionID] {
			for _, it := range col.Items {
				if it.ID == id {
					return true
				}
			}
		}
	}
	return false
}

func (u *ui) handleSent(gtx layout.Context) {
	for u.sentSync.Clicked(gtx) {
		if !u.c.Job().Running {
			u.setFilter("") // the packages may be of several games
			u.startSync()
		}
	}
	for u.sentRefuse.Clicked(gtx) {
		ids := make([]string, 0, len(u.sent))
		for _, p := range u.sent {
			ids = append(ids, p.PackageID)
			delete(u.checked, p.PackageID)
		}
		u.sent = nil
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			u.c.RefuseSent(ctx, ids)
		}()
	}
}

func (u *ui) sentBanner(gtx layout.Context, busy bool) layout.Dimensions {
	if len(u.sent) == 0 || busy {
		return layout.Dimensions{}
	}
	names := make([]string, 0, len(u.sent))
	for i, p := range u.sent {
		if i == 4 && len(u.sent) > 5 {
			names = append(names, "and more")
			break
		}
		names = append(names, p.Title)
	}
	return layout.Inset{Bottom: u.dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, u.label("Sent to this device from the manager: "+strings.Join(names, ", ")+".", green, 16)),
			layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				u.rowZone(zBanner)
				return u.zbutton(gtx, zBanner, 5, &u.sentSync, "Install now", true, true)
			}),
			layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return u.zbutton(gtx, zBanner, 6, &u.sentRefuse, "Not here", false, true)
			}),
		)
	})
}
