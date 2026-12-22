package gui

import (
	"context"
	"fmt"
	"gioui.org/f32"
	"image"
	"image/color"
	"time"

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
)

// The main screen (Option B): one library across every game. The header's filter narrows both
// lists to one game and lends it its colour; each row carries the game's badge.

// Navigation zones of the main screen, top to bottom and left to right.
const (
	zFilter  = 10
	zHeader  = 11
	zBanner  = 20
	zCols    = 30
	zColBtns = 35
	zPlay    = 40
	zFooter  = 50
)

// clk returns the clickable kept for key, so rows made each frame keep their state.
func (u *ui) clk(key string) *widget.Clickable {
	if c, ok := u.clicks[key]; ok {
		return c
	}
	c := &widget.Clickable{}
	u.clicks[key] = c
	return c
}

// filterGames is the filter's choices: "" (every game) and the shown games.
func (u *ui) filterGames() []string {
	return append([]string{""}, u.c.Config().ShownGames()...)
}

// setFilter switches the filter and its colour.
func (u *ui) setFilter(g string) {
	if g == u.filter {
		return
	}
	u.filter = g
	u.applyTheme()
	keep := g
	if keep == "" {
		keep = config.GameDoom // "doom" (the old default mode) opens on All
	}
	_ = u.c.SetGame(keep)
}

// cycleFilter moves the filter one step (LB/RB, Page Up/Down).
func (u *ui) cycleFilter(step int) {
	gs := u.filterGames()
	i := 0
	for j, g := range gs {
		if g == u.filter {
			i = j
		}
	}
	u.setFilter(gs[(i+step+len(gs))%len(gs)])
}

// reload fetches the library and the Play list in the background.
func (u *ui) reload() {
	u.loading, u.colsErr = true, ""
	u.refresh()
}

// refresh is reload with the lists left on screen until the new ones are there (after a sync).
func (u *ui) refresh() {
	u.gen++
	gen := u.gen
	u.play = u.c.PlayItems()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		lib, err := u.c.Library(ctx)
		sent, _ := u.c.SentPackages(ctx)
		u.c.UpdatePlayTotals(ctx)
		sel := map[string]bool{}
		for _, id := range u.c.SelectedAll() {
			sel[id] = true
		}
		pending <- func() {
			if gen != u.gen {
				return
			}
			first := u.loading
			u.loading = false
			if err != nil {
				if first {
					u.colsErr = err.Error()
				}
				return
			}
			u.lib, u.colsErr = lib, ""
			// Reload keeps ticks not synced yet; the first load takes the saved choice.
			if !u.loaded {
				u.checked, u.loaded = sel, true
			}
			u.takeSent(sent)
			u.play = u.c.PlayItems() // with the play times just fetched
		}
		u.w.Invalidate()
		if err == nil {
			pctx, pcancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer pcancel()
			if u.c.UpdatePictures(pctx, lib) {
				pending <- func() {
					if gen == u.gen {
						u.play = u.c.PlayItems()
					}
				}
				u.w.Invalidate()
			}
		}
	}()
}

// visibleCols are the library's collections the filter lets through.
func (u *ui) visibleCols() []ctl.LibraryCollection {
	if u.filter == "" {
		return u.lib
	}
	var out []ctl.LibraryCollection
	for _, c := range u.lib {
		if c.Games[u.filter] > 0 || u.filter == config.GameDoom && len(c.PackageIDs) == 0 {
			out = append(out, c)
		}
	}
	return out
}

// visiblePlay are the Play list's items the filter lets through.
func (u *ui) visiblePlay() []ctl.PlayItem {
	var out []ctl.PlayItem
	for _, p := range u.play {
		if u.filter == "" || p.Game == u.filter {
			out = append(out, p)
		}
	}
	// What was played last comes first too, to go on with one press.
	if last := ctl.Continue(out); last != nil && len(out) > 1 {
		again := *last
		again.Continue = true
		out = append([]ctl.PlayItem{again}, out...)
	}
	return out
}

// selected lists the ticked collections and packages the server still has.
func (u *ui) selected() []string {
	var ids []string
	seen := map[string]bool{}
	add := func(id string) {
		if u.checked[id] && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, col := range u.lib {
		add(col.CollectionID)
	}
	for _, col := range u.lib {
		for _, it := range col.Items {
			add(it.ID)
		}
	}
	return ids
}

// colRow is one row of the collection list: a collection, or (item >= 0) one of its packages.
type colRow struct {
	col  int // index into visibleCols
	item int // index into the collection's ItemsFor(filter); -1 for the collection
}

// buildColRows lists the rows of the visible collections, packages under the opened ones.
func (u *ui) buildColRows(cols []ctl.LibraryCollection) []colRow {
	var rows []colRow
	for i, col := range cols {
		rows = append(rows, colRow{i, -1})
		if u.expanded[col.CollectionID] {
			for j := range col.ItemsFor(u.filter) {
				rows = append(rows, colRow{i, j})
			}
		}
	}
	return rows
}

// treeMove opens and closes collections with the controller like a tree: Right opens a closed
// collection, Left closes an open one, Left on a package goes up to its collection. It reports
// whether it used the move (else the move goes on to the next zone).
func (u *ui) treeMove(gtx layout.Context, a action) bool {
	i := u.nav.cur.index
	if i < 0 || i >= len(u.colRows) {
		return false
	}
	r := u.colRows[i]
	cols := u.visibleCols()
	if r.col >= len(cols) {
		return false
	}
	id := cols[r.col].CollectionID
	switch {
	case a == actRight && r.item < 0 && !u.expanded[id] && len(cols[r.col].ItemsFor(u.filter)) > 0:
		u.expanded[id] = true
	case a == actLeft && r.item < 0 && u.expanded[id]:
		u.expanded[id] = false
	case a == actLeft && r.item >= 0:
		u.focusAt(gtx, zCols, i-r.item-1)
	default:
		return false
	}
	u.w.Invalidate()
	return true
}

// startSync syncs the ticked collections for the filtered game, or every shown game.
func (u *ui) startSync() {
	if err := u.c.StartLibrary(u.selected(), u.lib, u.filter, u.delFiles.Value); err != nil {
		u.msg = err.Error()
	} else {
		u.msg, u.syncing = "", true
	}
}

// syncEnded shows what a finished (or stopped) sync changed: the Play list and what is on this
// device.
func (u *ui) syncEnded() {
	if u.syncing && !u.c.Job().Running {
		u.syncing = false
		u.refresh()
	}
}

// playItem starts one Play entry: couch-doom in place of this window, anything else through
// "fps-bridge play --game <game> [--mod <id>]" (saves synced before and after; see handOver).
func (u *ui) playItem(p ctl.PlayItem) {
	if !p.Ready {
		u.msg = "Cannot start " + p.Title + ": " + p.Problem
		return
	}
	if p.Game == config.GameDoom && p.ID == "" {
		if err := openProgram(u.c.Config().CouchDoomPath); err != nil {
			u.msg = "Could not start couch-doom: " + err.Error()
		}
		return
	}
	args := []string{"play", "--game", p.Game}
	if p.ID != "" {
		args = append(args, "--mod", p.ID)
	}
	if err := handOver(args); err != nil {
		u.msg = "Could not start: " + err.Error()
	}
}

// badge draws a game's badge.
func (u *ui) badge(gtx layout.Context, g string) layout.Dimensions {
	return u.pill(gtx, gameBadge(g), gameColor(g), badgeText, 13, 6)
}

// pill draws text on a rounded box.
func (u *ui) pill(gtx layout.Context, txt string, bg, fg color.NRGBA, size, radius float32) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	gtx.Constraints.Min = image.Point{X: gtx.Dp(u.dp(34))}
	dims := layout.Inset{Top: u.dp(3), Bottom: u.dp(3), Left: u.dp(7), Right: u.dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Label(u.th, unit.Sp(size*u.scale), txt)
		l.Color, l.Font.Weight, l.Alignment = fg, 700, text.Middle
		gtx.Constraints.Min.X = gtx.Constraints.Min.X - gtx.Dp(u.dp(14))
		if gtx.Constraints.Min.X < 0 {
			gtx.Constraints.Min.X = 0
		}
		return l.Layout(gtx)
	})
	call := macro.Stop()
	rr := gtx.Dp(u.dp(radius))
	paint.FillShape(gtx.Ops, bg, clip.UniformRRect(image.Rectangle{Max: dims.Size}, rr).Op(gtx.Ops))
	call.Add(gtx.Ops)
	return dims
}

// surface fills the area of w with bg and rounded corners.
func (u *ui) surface(gtx layout.Context, bg color.NRGBA, radius float32, w layout.Widget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	call := macro.Stop()
	paint.FillShape(gtx.Ops, bg, clip.UniformRRect(image.Rectangle{Max: dims.Size}, gtx.Dp(u.dp(radius))).Op(gtx.Ops))
	call.Add(gtx.Ops)
	return dims
}

// zbutton is a button registered for navigation as item idx of zone.
func (u *ui) zbutton(gtx layout.Context, zone, idx int, b *widget.Clickable, txt string, primary, enabled bool) layout.Dimensions {
	return u.focusable(gtx, zone, idx, b, nil, func(gtx layout.Context) layout.Dimensions {
		return u.plainButton(gtx, b, txt, primary, enabled)
	})
}

// checkRow is a whole-row toggle: a tick box, the text and an optional trailing widget. The row
// is the touch target, so a thumb need not hit the box.
func (u *ui) checkRow(gtx layout.Context, zone, idx int, b *widget.Clickable, on bool, txt string, sub string, trail layout.Widget) layout.Dimensions {
	return u.focusable(gtx, zone, idx, b, nil, func(gtx layout.Context) layout.Dimensions {
		return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			bg := u.theme.row
			if b.Hovered() {
				bg = lighten(bg)
			}
			return u.surface(gtx, bg, 8, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				pad := u.dp(10)
				size := float32(18)
				if u.rowIndent > 0 {
					pad, size = u.dp(7), 16
				}
				return layout.Inset{Top: pad, Bottom: pad, Left: u.dp(12), Right: u.dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.tick(gtx, on) }),
						layout.Rigid(layout.Spacer{Width: u.dp(12)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							warn := u.rowWarn
							if sub == "" && warn == "" {
								return u.label(txt, u.theme.fg, size)(gtx)
							}
							lines := []layout.FlexChild{layout.Rigid(u.label(txt, u.theme.fg, size))}
							if sub != "" {
								lines = append(lines, layout.Rigid(u.label(sub, muted, 14)))
							}
							if warn != "" {
								lines = append(lines, layout.Rigid(u.label(warn, amber, 14)))
							}
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if trail == nil {
								return layout.Dimensions{}
							}
							return layout.Inset{Left: u.dp(8)}.Layout(gtx, trail)
						}),
					)
				})
			})
		})
	})
}

// choiceRow is a whole-row radio choice (a round tick).
func (u *ui) choiceRow(gtx layout.Context, zone, idx int, b *widget.Clickable, on bool, txt, sub string) layout.Dimensions {
	u.roundTick = true
	defer func() { u.roundTick = false }()
	return u.checkRow(gtx, zone, idx, b, on, txt, sub, nil)
}

// tick draws a tick box (or a radio dot inside choiceRow).
func (u *ui) tick(gtx layout.Context, on bool) layout.Dimensions {
	s := gtx.Dp(u.dp(26))
	r := gtx.Dp(u.dp(5))
	if u.roundTick {
		r = s / 2
	}
	box := image.Rectangle{Max: image.Pt(s, s)}
	if on {
		paint.FillShape(gtx.Ops, u.theme.accent, clip.UniformRRect(box, r).Op(gtx.Ops))
		if u.roundTick { // radio choice: a dot
			in := s / 4
			inner := image.Rectangle{Min: image.Pt(in, in), Max: image.Pt(s-in, s-in)}
			paint.FillShape(gtx.Ops, u.theme.accentFg, clip.UniformRRect(inner, (s-2*in)/2).Op(gtx.Ops))
		} else if u.partTick { // part of a collection: a dash
			f := float32(s)
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(f*0.26, f*0.5))
			p.LineTo(f32.Pt(f*0.74, f*0.5))
			paint.FillShape(gtx.Ops, u.theme.accentFg, clip.Stroke{Path: p.End(), Width: f * 0.13}.Op())
		} else { // tick box: a check mark
			f := float32(s)
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(f*0.24, f*0.52))
			p.LineTo(f32.Pt(f*0.43, f*0.71))
			p.LineTo(f32.Pt(f*0.77, f*0.31))
			paint.FillShape(gtx.Ops, u.theme.accentFg, clip.Stroke{Path: p.End(), Width: f * 0.13}.Op())
		}
	} else {
		paint.FillShape(gtx.Ops, u.theme.muted, clip.Stroke{Path: clip.UniformRRect(box, r).Path(gtx.Ops), Width: float32(gtx.Dp(u.dp(2)))}.Op())
	}
	return layout.Dimensions{Size: box.Max}
}

func lighten(c color.NRGBA) color.NRGBA {
	add := func(v uint8) uint8 {
		if v > 0xff-0x10 {
			return 0xff
		}
		return v + 0x10
	}
	return color.NRGBA{R: add(c.R), G: add(c.G), B: add(c.B), A: c.A}
}

// header is the main screen's top row: the name, the game filter, Settings and Exit.
func (u *ui) header(gtx layout.Context, busy bool) layout.Dimensions {
	u.rowZone(zFilter)
	u.rowZone(zHeader)
	games := u.filterGames()
	for _, g := range games {
		for b := u.clk("filter:" + g); b.Clicked(gtx); {
			u.setFilter(g)
		}
	}
	// The chips scroll sideways (drag) when the window is too narrow for all of them.
	u.chipList.Axis = layout.Horizontal
	chips := func(gtx layout.Context) layout.Dimensions {
		return u.chipList.Layout(gtx, len(games), func(gtx layout.Context, i int) layout.Dimensions {
			g := games[i]
			b := u.clk("filter:" + g)
			return layout.Inset{Right: u.dp(6), Top: u.dp(4), Bottom: u.dp(4), Left: u.dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return u.focusable(gtx, zFilter, i, b, nil, func(gtx layout.Context) layout.Dimensions {
					return u.chip(gtx, b, g, g == u.filter)
				})
			})
		})
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.logo(gtx, 40) }),
		layout.Rigid(layout.Spacer{Width: u.dp(10)}.Layout),
		layout.Rigid(u.label("FPS Bridge", u.theme.heading, 24)),
		layout.Rigid(layout.Spacer{Width: u.dp(20)}.Layout),
		layout.Flexed(1, chips),
		layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return u.zbutton(gtx, zHeader, 0, &u.settings, "Settings", false, !busy)
		}),
		layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return u.zbutton(gtx, zHeader, 1, &u.exitBtn, "Exit", false, !busy)
		}),
	)
}

// chip draws one filter choice: "All", or a game with its colour square.
func (u *ui) chip(gtx layout.Context, b *widget.Clickable, g string, on bool) layout.Dimensions {
	label := "All"
	if g != "" {
		label = config.GameTitle(g)
	}
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg, fg := u.theme.button, u.theme.fg
		if on {
			bg, fg = u.theme.fg, u.theme.bg
		} else if b.Hovered() {
			bg = lighten(bg)
		}
		return u.surface(gtx, bg, 22, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: u.dp(11), Bottom: u.dp(11), Left: u.dp(14), Right: u.dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if g == "" {
							return layout.Dimensions{}
						}
						s := gtx.Dp(u.dp(12))
						paint.FillShape(gtx.Ops, gameColor(g), clip.UniformRRect(image.Rectangle{Max: image.Pt(s, s)}, gtx.Dp(u.dp(3))).Op(gtx.Ops))
						return layout.Inset{Right: u.dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Dimensions{Size: image.Pt(s, s)}
						})
					}),
					layout.Rigid(u.label(label, fg, 16)),
				)
			})
		})
	})
}

// mainView is the library screen.
func (u *ui) mainView(gtx layout.Context) layout.Dimensions {
	job := u.c.Job()
	busy := job.Running
	gap := layout.Spacer{Height: u.dp(10)}.Layout
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.header(gtx, busy) }),
		layout.Rigid(gap),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.updateBanner(gtx, busy) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.crashBanner(gtx) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.sentBanner(gtx, busy) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.savesBanner(gtx, busy) }),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(2, func(gtx layout.Context) layout.Dimensions { return u.collectionsPanel(gtx, busy) }),
				layout.Rigid(layout.Spacer{Width: u.dp(14)}.Layout),
				layout.Flexed(3, func(gtx layout.Context) layout.Dimensions { return u.playPanel(gtx, busy) }),
			)
		}),
		layout.Rigid(gap),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.footer(gtx, job) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !job.Running && !job.Finished || job.Total == 0 {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: u.dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return material.ProgressBar(u.th, float32(job.Done)/float32(job.Total)).Layout(gtx)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.logView(gtx, job) }),
	)
}

// panel draws a titled panel filling its space.
func (u *ui) panel(gtx layout.Context, title, note string, body layout.Widget) layout.Dimensions {
	return u.surface(gtx, u.theme.panel, 10, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.UniformInset(u.dp(14)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
						layout.Rigid(u.label(title, u.theme.heading, 19)),
						layout.Rigid(layout.Spacer{Width: u.dp(10)}.Layout),
						layout.Flexed(1, u.label(note, muted, 14)))
				}),
				layout.Rigid(layout.Spacer{Height: u.dp(10)}.Layout),
				layout.Flexed(1, body),
			)
		})
	})
}

func (u *ui) collectionsPanel(gtx layout.Context, busy bool) layout.Dimensions {
	cols := u.visibleCols()
	u.colRows = u.buildColRows(cols)
	u.zone(zCols, &u.colList, len(u.colRows))
	u.rowZone(zColBtns)
	u.links(zCols, navLinks{right: zPlay, down: zColBtns})
	u.links(zColBtns, navLinks{up: zCols, right: zPlay, down: zFooter})
	note := "tick what to keep on this device; ▸ lists the packages"
	return u.panel(gtx, "Collections", note, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				switch {
				case u.loading:
					return u.label("Loading collections…", muted, 16)(gtx)
				case u.colsErr != "":
					return u.label(u.colsErr, red, 16)(gtx)
				case len(cols) == 0:
					if u.filter != "" {
						return u.label("No collections with "+config.GameTitle(u.filter)+" packages on the server.", muted, 16)(gtx)
					}
					return u.label("No collections on the server yet.", muted, 16)(gtx)
				}
				if busy {
					gtx = gtx.Disabled()
				}
				rows := u.colRows
				return u.list(&u.colList).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
					r := rows[i]
					col := cols[r.col]
					items := col.ItemsFor(u.filter)
					if r.item >= 0 {
						return u.itemRow(gtx, i, col, items, items[r.item], busy)
					}
					return u.collectionRow(gtx, i, col, items, busy)
				})
			}),
			layout.Rigid(layout.Spacer{Height: u.dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return u.zbutton(gtx, zColBtns, 0, &u.allBtn, "All", false, !busy)
					}),
					layout.Rigid(layout.Spacer{Width: u.dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return u.zbutton(gtx, zColBtns, 1, &u.noneBtn, "None", false, !busy)
					}),
					layout.Rigid(layout.Spacer{Width: u.dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return u.zbutton(gtx, zColBtns, 2, &u.reloadBtn, "Reload", false, !busy)
					}),
				)
			}),
		)
	})
}

// collectionRow is a collection's row: a tick for the whole of it (a dash when some packages are
// chosen one by one), how many packages it has and how many are here, its games, and ▸ / ▾ to
// list its packages.
func (u *ui) collectionRow(gtx layout.Context, i int, col ctl.LibraryCollection, items []ctl.LibraryItem, busy bool) layout.Dimensions {
	b := u.clk("col:" + col.CollectionID)
	for b.Clicked(gtx) {
		if !busy {
			col.ToggleWhole(u.checked, items)
		}
	}
	ex := u.clk("expand:" + col.CollectionID)
	for ex.Clicked(gtx) {
		u.expanded[col.CollectionID] = !u.expanded[col.CollectionID]
	}
	whole, n := col.ChoiceState(u.checked, items)
	here := 0
	for _, it := range items {
		if it.Downloaded {
			here++
		}
	}
	total := len(col.PackageIDs)
	if u.filter != "" {
		total = col.Games[u.filter]
	}
	sub := fmt.Sprintf("%d package", total)
	if total != 1 {
		sub += "s"
	}
	if !whole && n > 0 {
		sub += fmt.Sprintf(" · %d chosen", n)
	}
	if here > 0 {
		sub += fmt.Sprintf(" · %d on this device", here)
	}
	if col.Description != "" {
		sub += " · " + col.Description
	}
	games := col.GameList()
	return layout.Inset{Bottom: u.dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				u.rowWarn = col.MissingNote(u.filter)
				u.partTick = !whole && n > 0
				defer func() { u.rowWarn, u.partTick = "", false }()
				return u.checkRow(gtx, zCols, i, b, whole || n > 0, col.Name, sub, func(gtx layout.Context) layout.Dimensions {
					fc := make([]layout.FlexChild, 0, len(games))
					for _, g := range games {
						g := g
						fc = append(fc, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: u.dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return u.badge(gtx, g) })
						}))
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, fc...)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if len(items) == 0 {
					return layout.Dimensions{}
				}
				arrow := "▸"
				if u.expanded[col.CollectionID] {
					arrow = "▾"
				}
				return layout.Inset{Left: u.dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return u.plainButton(gtx, ex, arrow, false, true)
				})
			}),
		)
	})
}

// itemRow is one package under an opened collection: its own tick, and whether it is here.
func (u *ui) itemRow(gtx layout.Context, i int, col ctl.LibraryCollection, items []ctl.LibraryItem, it ctl.LibraryItem, busy bool) layout.Dimensions {
	b := u.clk("item:" + col.CollectionID + ":" + it.ID)
	for b.Clicked(gtx) {
		if !busy {
			col.ToggleItem(u.checked, items, it.ID)
		}
	}
	on := u.checked[col.CollectionID] || u.checked[it.ID]
	var sub string
	switch {
	case it.Downloaded && !on:
		sub = "on this device · unticked"
	case it.Downloaded:
		sub = "on this device"
	case on:
		sub = "downloaded at the next sync"
	}
	return layout.Inset{Bottom: u.dp(4), Left: u.dp(28)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		var trail layout.Widget
		if u.filter == "" {
			trail = func(gtx layout.Context) layout.Dimensions { return u.badge(gtx, it.Game) }
		}
		u.rowIndent = 1
		defer func() { u.rowIndent = 0 }()
		return u.checkRow(gtx, zCols, i, b, on, it.Title, sub, trail)
	})
}

func (u *ui) playPanel(gtx layout.Context, busy bool) layout.Dimensions {
	items := u.visiblePlay()
	u.zone(zPlay, &u.playList, len(items))
	u.links(zPlay, navLinks{left: zCols, down: zFooter, up: zFilter})
	return u.panel(gtx, "Play", "saves are synced before and after; close the game to come back", func(gtx layout.Context) layout.Dimensions {
		if len(items) == 0 {
			msg := "Nothing to play yet: tick collections and press Sync."
			return u.label(msg, muted, 16)(gtx)
		}
		if busy {
			gtx = gtx.Disabled()
		}
		return u.list(&u.playList).Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
			p := items[i]
			key := "play:"
			title := p.Title
			if p.Continue {
				key, title = "continue:", "Continue: "+title
			}
			b := u.clk(key + p.Game + ":" + p.ID)
			for b.Clicked(gtx) {
				if !busy { // A on a focused button arrives even while the list is disabled
					u.playItem(p)
				}
			}
			sub := p.Sub
			if !p.Ready && p.Problem != "" {
				sub = p.Problem
			}
			if !p.Last.IsZero() {
				when := "last played " + ago(p.Last, time.Now())
				if p.Failed {
					when = "stopped with an error " + ago(p.Last, time.Now())
				}
				sub += " · " + when
				if p.Seconds >= 60 {
					sub += ", " + duration(p.Seconds) + " in all"
				}
			}
			note := layout.Rigid(layout.Spacer{}.Layout)
			if p.Note != "" {
				note = layout.Rigid(u.label(p.Note, amber, 14))
			}
			return layout.Inset{Bottom: u.dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return u.surface(gtx, u.theme.row, 8, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Inset{Top: u.dp(8), Bottom: u.dp(8), Left: u.dp(12), Right: u.dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.picture(gtx, p.Picture) }),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.badge(gtx, p.Game) }),
							layout.Rigid(layout.Spacer{Width: u.dp(12)}.Layout),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								c := muted
								if !p.Ready {
									c = red
								}
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(u.label(title, u.theme.fg, 18)),
									layout.Rigid(u.label(sub, c, 14)), note)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return u.zbutton(gtx, zPlay, i, b, "Play", false, p.Ready && !busy)
							}),
						)
					})
				})
			})
		})
	})
}

// footer holds Sync, Cancel, the saves buttons and the status line.
func (u *ui) footer(gtx layout.Context, job ctl.Job) layout.Dimensions {
	u.rowZone(zFooter)
	u.links(zFooter, navLinks{up: zCols})
	busy := job.Running
	syncLabel := "Sync all games"
	if u.filter != "" {
		syncLabel = "Sync " + config.GameTitle(u.filter)
	}
	idx := 0
	next := func() int { idx++; return idx - 1 }
	cfg := u.c.Config()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.zbutton(gtx, zFooter, next(), &u.syncBtn, syncLabel, true, !busy)
				}),
				layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !busy {
						return layout.Dimensions{}
					}
					return u.zbutton(gtx, zFooter, next(), &u.cancelBtn, "Cancel", false, true)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if cfg.SavesToken == "" {
						return layout.Dimensions{}
					}
					return layout.Inset{Left: u.dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return u.zbutton(gtx, zFooter, next(), &u.savesBtn, "Sync saves", false, !busy)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: u.dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return u.zbutton(gtx, zFooter, next(), &u.delBtn, delLabel(u.delFiles.Value), false, !busy)
					})
				}),
				layout.Rigid(layout.Spacer{Width: u.dp(14)}.Layout),
				layout.Flexed(1, u.statusLine(job)),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if u.devHint == "" || cfg.SavesToken == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: u.dp(6)}.Layout(gtx, u.label(u.devHint, muted, 13))
		}),
	)
}

func delLabel(on bool) string {
	if on {
		return "Remove unticked: on"
	}
	return "Remove unticked: off"
}

func (u *ui) statusLine(job ctl.Job) layout.Widget {
	switch {
	case u.msg != "":
		return u.label(u.msg, red, 15)
	case job.Running && job.Total > 0:
		return u.label(fmt.Sprintf("%s of %s", fmtBytes(job.Done), fmtBytes(job.Total)), muted, 16)
	case job.Running:
		return u.label("Working…", muted, 16)
	case job.Error != "":
		return u.label(job.Error, red, 15)
	case job.Finished && job.Summary != "":
		return u.label(job.Summary, green, 16)
	case job.Finished:
		return u.label(fmt.Sprintf("Done: %d synced, %d skipped.", job.Synced, job.Skipped), green, 16)
	}
	return u.label("Controller: A select · B back · X sync · LB/RB game · Start settings", muted, 13)
}
