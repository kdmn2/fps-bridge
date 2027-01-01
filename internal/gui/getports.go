package gui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gioui.org/layout"

	"fps-bridge/internal/config"
	"fps-bridge/internal/ctl"
	"fps-bridge/internal/runner"
)

// The source ports to download, on each game's page: get one, or bring it up to date.

// lookForPorts fetches the list in the background, unless it is recent.
func (u *ui) lookForPorts() {
	if u.offersBusy || time.Since(u.offersAt) < 10*time.Minute {
		return
	}
	u.offersBusy = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		offers, err := u.c.PortOffers(ctx)
		pending <- func() {
			u.offersBusy = false
			if err != nil {
				u.offersErr = err.Error()
				return
			}
			u.offers, u.offersAt, u.offersErr = u.c.Compare(offers), time.Now(), "" // compared again: one may have been downloaded meanwhile
		}
		u.redraw()
	}()
}

// redraw asks for a frame; there is no window in the tests.
func (u *ui) redraw() {
	if u.c.OnChange != nil {
		u.c.OnChange()
	}
}

func (u *ui) updatable() (names []string) {
	for _, o := range u.offers {
		if o.Update() {
			names = append(names, offerName(o))
		}
	}
	return names
}

// portUpdates counts the ports of g with a newer build.
func (u *ui) portUpdates(g string) (n int) {
	for _, o := range u.offers {
		if o.Game == g && o.Update() {
			n++
		}
	}
	return n
}

// getPorts downloads ports one after the other.
func (u *ui) getPorts(offers ...ctl.PortOffer) {
	idle := len(u.getting) == 0
	for _, o := range offers {
		if u.waiting(o) < 0 {
			u.getting = append(u.getting, o)
		}
	}
	if idle && len(u.getting) > 0 {
		u.getNext()
	}
}

// waiting is o's place in the queue, 0 for the one being downloaded, -1 when it is not in it.
func (u *ui) waiting(o ctl.PortOffer) int {
	for i, q := range u.getting {
		if q.Path == o.Path {
			return i
		}
	}
	return -1
}

func (u *ui) getNext() {
	o := u.getting[0]
	u.getDone, u.getTotal = 0, 0
	go func() {
		var shown time.Time
		st, err := u.c.GetPort(context.Background(), o, func(done, total int64) {
			if now := time.Now(); now.Sub(shown) > 100*time.Millisecond { // called for every few KB
				shown = now
				pending <- func() { u.getDone, u.getTotal = done, total }
				u.redraw()
			}
		})
		pending <- func() { u.gotPort(o, st.Fetched, st.Size, err) }
		u.redraw()
	}()
}

// gotPort takes the end of a download in.
func (u *ui) gotPort(o ctl.PortOffer, fetched, size int64, err error) {
	u.getting = u.getting[1:]
	switch {
	case errors.Is(err, context.Canceled):
	case err != nil:
		u.setStatus = offerName(o) + " was not downloaded: " + err.Error()
		u.offersAt = time.Time{} // the list may be old
		u.lookForPorts()
	case fetched < size:
		u.setStatus = fmt.Sprintf("%s %s is ready. Downloaded %s of %s.", offerName(o), o.Version, fmtBytes(fetched), fmtBytes(size))
	default:
		u.setStatus = fmt.Sprintf("%s %s is ready.", offerName(o), o.Version)
	}
	u.offers = u.c.Compare(u.offers)
	if err == nil {
		u.portChanged(o.Game)
	}
	if len(u.getting) > 0 {
		u.getNext()
	}
}

// offerName is a port's name for people (Doom's are kept in small letters).
func offerName(o ctl.PortOffer) string {
	if o.Game == config.GameDoom {
		return runner.Title(o.Port)
	}
	return o.Port
}

// portChanged lets the open pages follow a port whose program is another one now.
func (u *ui) portChanged(g string) {
	u.play = u.c.PlayItems()
	if g == config.GameDoom {
		if u.screen == screenPorts {
			u.loadPorts()
			u.portStatus = ""
		}
	} else {
		unsaved := u.fingerprint() != u.stored
		u.gameSet(g).port = u.c.Config().For(g).Port
		if !unsaved {
			u.stored = u.fingerprint()
		}
	}
	if u.section == g && u.portLabel != "" {
		for _, p := range u.settingPorts(g) {
			if p.Label() == u.portLabel {
				return
			}
		}
		u.showPort(g, "") // it goes by another label now
	}
}

// offerRows are the ports to download for g.
func (u *ui) offerRows(g string) []setRow {
	var rows []setRow
	for _, o := range u.offers {
		if o.Game == g {
			rows = append(rows, u.offerRow(o))
		}
	}
	if len(rows) == 0 {
		if u.offersErr == "" {
			return nil
		}
		return []setRow{u.rowHead("Ports to download"), u.rowLabel("Could not look for them: "+u.offersErr, orange, 15),
			u.rowButton("b:look:"+g, "Look again", u.lookForPorts)}
	}
	rows = append([]setRow{u.rowHead("Ports to download"),
		u.rowLabel("Built by Compilation Center. An update downloads only what changed.", muted, 15)}, rows...)
	if names := u.updatable(); len(names) > 1 && len(u.getting) == 0 {
		rows = append(rows, u.rowButton("b:getall:"+g, fmt.Sprintf("Update all %d (%s)", len(names), strings.Join(names, ", ")), func() {
			for _, o := range u.offers {
				if o.Update() {
					u.getPorts(o)
				}
			}
		}))
	}
	return rows
}

func (u *ui) offerRow(o ctl.PortOffer) setRow {
	sub := o.Version + ", built " + o.Published.Local().Format("2 Jan 2006")
	button, look := "Get", btnPrimary
	c := muted
	switch {
	case o.Now:
		button = ""
		sub += ". Up to date"
	case o.Have != "":
		button = "Update"
		sub, c = o.Have+" › "+sub, green
	case o.Other != "":
		look = btnQuiet
		sub += ". Takes the place of " + o.Other + ", which stays on this device"
	}
	switch at := u.waiting(o); {
	case at == 0 && u.getTotal > 0:
		button, sub = "", fmt.Sprintf("Downloading %s of %s", fmtBytes(u.getDone), fmtBytes(u.getTotal))
	case at == 0:
		button, sub = "", "Comparing with what is here…"
		if o.Have == "" {
			sub = "Downloading…"
		}
	case at > 0:
		button, sub = "", "Waiting for its turn"
	}
	return setRow{focus: button != "", w: func(gtx layout.Context, item int) layout.Dimensions {
		b := u.clk("get:" + o.Path)
		for b.Clicked(gtx) {
			if button != "" {
				u.getPorts(o)
			}
		}
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return u.box(gtx, u.theme.row, 8, 62, u.inset(8, 10, 8, 18), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(u.strong(offerName(o), 17)),
						layout.Rigid(u.text(sub, style{size: 15, color: c})))
				}), u.gapX(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = 0
					if button == "" {
						return layout.Dimensions{}
					}
					return u.navButton(gtx, zBody, item, b, button, look, 0, true)
				}))
		})
	}}
}
