package gui

import (
	"image"
	"sort"
	"strconv"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"fps-bridge/internal/config"
	"fps-bridge/internal/ctl"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/portset"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

// Play: the map played last, big, and the others below it, the last played first. After a game
// whose settings were changed in its menu, a panel asks what the change is for.

func itoa(n int) string { return strconv.Itoa(n) }

func (u *ui) playable() bool {
	for _, p := range u.play {
		if p.Ready {
			return true
		}
	}
	return false
}

// playOrder is what the filter lets through: the item to go on with (nil when nothing was
// played), and the rest, the last played first.
func (u *ui) playOrder() (hero *ctl.PlayItem, rest []ctl.PlayItem) {
	var items []ctl.PlayItem
	for _, p := range u.play {
		if u.filter == "" || p.Game == u.filter {
			items = append(items, p)
		}
	}
	hero = ctl.Continue(items)
	for i := range items {
		if &items[i] != hero {
			rest = append(rest, items[i])
		}
	}
	sort.SliceStable(rest, func(i, j int) bool { return rest[i].Last.After(rest[j].Last) })
	return hero, rest
}

func (u *ui) playView(gtx layout.Context) layout.Dimensions {
	busy := u.c.Job().Running
	hero, rest := u.playOrder()
	return u.inset(16, 8, 0, 24).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		right := func(w layout.Widget) layout.FlexChild {
			return layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.inset(0, 16, 0, 0).Layout(gtx, w) })
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			right(func(gtx layout.Context) layout.Dimensions { return u.updateBanner(gtx, busy) }),
			right(u.crashBanner),
			right(func(gtx layout.Context) layout.Dimensions { return u.sentBanner(gtx, busy) }),
			right(func(gtx layout.Context) layout.Dimensions { return u.savesBanner(gtx, busy) }),
			right(u.changedPanel),
			right(func(gtx layout.Context) layout.Dimensions { return u.heroView(gtx, hero, busy) }),
			right(u.gameChips), u.gapY(10),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				var rowOf []int // Play in every row, and beside it the port where there is a choice
				first := make([]int, len(rest))
				for i, p := range rest {
					first[i] = len(rowOf)
					if rowOf = append(rowOf, i); p.Choice {
						rowOf = append(rowOf, i)
					}
				}
				u.zone(zPlay, &u.playList, len(rowOf))
				z := u.nav.zones[zPlay]
				z.rowOf = rowOf
				u.nav.zones[zPlay], u.playRows = z, rowOf
				u.links(zPlay, navLinks{up: zFilter})
				if len(rest) == 0 {
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}
				return u.list(&u.playList).Layout(gtx, len(rest), func(gtx layout.Context, i int) layout.Dimensions {
					return u.inset(0, 0, 6, 0).Layout(gtx, func(gtx layout.Context) layout.Dimensions { return u.playRow(gtx, first[i], rest[i], busy) })
				})
			}))
	})
}

// playedText says when an item was played last and for how long in all.
func playedText(p ctl.PlayItem) string {
	if p.Last.IsZero() {
		return ""
	}
	when := "played " + ago(p.Last, time.Now())
	if p.Failed {
		when = "stopped with an error " + ago(p.Last, time.Now())
	}
	if p.Seconds >= 60 {
		when += ", " + duration(p.Seconds) + " in all"
	}
	return when
}

func (u *ui) heroView(gtx layout.Context, p *ctl.PlayItem, busy bool) layout.Dimensions {
	b := u.clk("hero")
	name, sub, act, over := "Nothing played yet", "Pick a map below.", "", "Play"
	switch {
	case p != nil:
		name, sub, act, over = p.Title, p.Sub+", "+playedText(*p), "Play", "Continue"
		if !p.Ready {
			sub = p.Problem
		}
	case !u.playable():
		sub, act = "Choose collections or single maps, and press Sync.", "Get maps"
	}
	for b.Clicked(gtx) {
		switch {
		case p == nil:
			u.open(screenGet)
		case !busy:
			u.playItem(*p)
		}
	}
	return u.inset(8, 0, 18, 0).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p == nil {
					return layout.Dimensions{}
				}
				return u.pictureSize(gtx, p.Picture, 213, 120, 20)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				kids := []layout.FlexChild{layout.Rigid(u.note(over, 16)), layout.Rigid(u.title(name, 52)), layout.Rigid(u.note(sub, 17))}
				if p != nil && p.Note != "" {
					kids = append(kids, layout.Rigid(u.text(p.Note, style{size: 15, color: amber, lines: 2})))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
			}), u.gapX(20),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if act == "" {
					return layout.Dimensions{}
				}
				gtx.Constraints.Min.X = gtx.Dp(u.dp(220))
				play := func(gtx layout.Context) layout.Dimensions {
					return u.navButton(gtx, zHero, 0, b, act, btnPrimary, 76, !busy && (p == nil || p.Ready))
				}
				if p == nil || !p.Choice {
					return play(gtx)
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(play), u.gapY(8),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.portButton(gtx, zHero, 1, *p, 220, busy) }))
			}))
	})
}

// gameChips is the filter: every game, or one.
func (u *ui) gameChips(gtx layout.Context) layout.Dimensions {
	u.rowZone(zFilter)
	games := u.filterGames()
	u.chipList.Axis = layout.Horizontal
	return u.chipList.Layout(gtx, len(games), func(gtx layout.Context, i int) layout.Dimensions {
		g := games[i]
		b := u.clk("filter:" + g)
		for b.Clicked(gtx) {
			u.setFilter(g)
		}
		name := "All games"
		if g != "" {
			name = config.GameTitle(g)
		}
		look, bg := style{weight: font.SemiBold, size: 16, color: muted, lines: 1}, u.theme.bg
		if g == u.filter {
			look.color, bg = u.theme.fg, u.theme.button
		} else if b.Hovered() {
			bg = u.theme.row
		}
		return u.inset(3, 4, 3, 0).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return u.focusable(gtx, zFilter, i, b, nil, func(gtx layout.Context) layout.Dimensions {
				return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return u.box(gtx, bg, 8, 44, u.inset(4, 16, 4, 16), u.text(name, look))
				})
			})
		})
	})
}

// playRow is one line of the list; item is its first control's place in the zone.
func (u *ui) playRow(gtx layout.Context, item int, p ctl.PlayItem, busy bool) layout.Dimensions {
	b := u.clk("play:" + p.Game + ":" + p.ID)
	for b.Clicked(gtx) {
		if !busy { // A on a focused button arrives even while it is disabled
			u.playItem(p)
		}
	}
	return u.box(gtx, u.theme.row, 8, 60, u.inset(5, 8, 5, 12), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.picture(gtx, p.Picture) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.badge(gtx, p.Game) }), u.gapX(14),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				kids := []layout.FlexChild{layout.Rigid(u.strong(p.Title, 18))}
				if !p.Ready && p.Problem != "" {
					kids = append(kids, layout.Rigid(u.text(p.Problem, style{size: 14, color: red, lines: 2})))
				} else {
					kids = append(kids, layout.Rigid(u.note(p.Sub, 14)))
				}
				if p.Note != "" {
					kids = append(kids, layout.Rigid(u.text(p.Note, style{size: 14, color: amber, lines: 2})))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
			}), u.gapX(12), layout.Rigid(u.note(playedText(p), 15)), u.gapX(14),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return u.navButton(gtx, zPlay, item, b, "Play", btnQuiet, 44, p.Ready && !busy)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !p.Choice {
					return layout.Dimensions{}
				}
				return u.inset(0, 0, 0, 8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return u.portButton(gtx, zPlay, item+1, p, 176, busy)
				})
			}))
	})
}

// After the game.

// loadChanged reads what was changed in the last game's menu.
func (u *ui) loadChanged() { u.changed = portset.LastChanged() }

// changedEditor opens the settings of the port the changes were made in.
func (u *ui) changedEditor() *portset.Editor {
	cfg := u.c.Config()
	st, err := state.Load(config.DataDir())
	if err != nil {
		st = &state.State{}
	}
	p := cfg.PortByKey(u.changed.Game, u.changed.Port)
	if p == nil {
		return nil
	}
	return portset.Edit(&cfg, st, u.changed.Game, *p, fsutil.Home())
}

// changeText is one change in words: "Field of view 90 → 100".
func changeText(s *portset.Scheme, c portset.Change) (what, from, to string) {
	if c.Key != "" {
		name := func(cmd string) string {
			if cmd == "" {
				return "nothing"
			}
			return s.ActionName(cmd)
		}
		return portset.KeyLabel(c.Key), name(c.From), name(c.To)
	}
	if set := s.Setting(c.Var); set != nil {
		return set.Name, shown(set, c.From), shown(set, c.To)
	}
	return c.Var, c.From, c.To
}

func (u *ui) changedPanel(gtx layout.Context) layout.Dimensions {
	c := u.changed
	if c == nil {
		return layout.Dimensions{}
	}
	u.rowZone(zAsk)
	every, only, undo := u.clk("ask:every"), u.clk("ask:only"), u.clk("ask:undo")
	answer := func(do func(*portset.Editor) error, said string) {
		if u.changed == nil {
			return // pressed twice at once: answered already
		}
		e := u.changedEditor()
		if e == nil {
			portset.Dismiss()
			u.changed = nil
			return
		}
		if err := do(e); err != nil {
			u.msg = "Could not keep the settings: " + err.Error()
			return
		}
		u.changed, u.notice = nil, said
		u.wantFocus(zHero, 0)
		if cfg := u.c.Config(); said != "" && cfg.ServerURL != "" && cfg.SavesToken != "" && !u.c.Job().Running {
			u.c.StartSaves("") // carries them to the other devices
		}
	}
	title := config.GameTitle(c.Game)
	for every.Clicked(gtx) {
		answer(func(e *portset.Editor) error { return e.UseEverywhere(c) }, "Every "+title+" map now starts with them.")
	}
	for only.Clicked(gtx) {
		answer(func(e *portset.Editor) error { return e.OnlyHere(c) }, "")
	}
	for undo.Clicked(gtx) {
		answer(func(e *portset.Editor) error { return e.Undo(c) }, "")
	}
	if u.changed == nil {
		return layout.Dimensions{}
	}
	head := "You changed " + itoa(len(c.Changes)) + " settings while playing " + c.Title
	if len(c.Changes) == 1 {
		head = "You changed a setting while playing " + c.Title
	}
	scheme := portset.SchemeFor(quake.Port{Name: quake.PortName(c.Game, c.Port)})
	return u.inset(0, 0, 14, 0).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg, line := blend(u.theme.bg, u.theme.accent, 0.10), blend(u.theme.bg, u.theme.accent, 0.5)
		dims := u.box(gtx, bg, 10, 84, u.inset(12, 16, 12, 18), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					var kids []layout.FlexChild
					for i, ch := range c.Changes {
						if i == 3 {
							kids = append(kids, layout.Rigid(u.note("and "+itoa(len(c.Changes)-3)+" more", 16)))
							break
						}
						what, from, to := changeText(scheme, ch)
						kids = append(kids, layout.Rigid(u.note(what+" "+from+" →", 16)), u.gapX(6), layout.Rigid(u.strong(to, 16)), u.gapX(22))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(u.title(head, 22)), u.gapY(4),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return layout.Flex{}.Layout(gtx, kids...) }))
				}), u.gapX(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.navButton(gtx, zAsk, 0, every, "Use in every map", btnPrimary, 0, true)
				}), u.gapX(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.navButton(gtx, zAsk, 1, only, "Only this map", btnQuiet, 0, true)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if c.Gamedir == "" {
						return layout.Dimensions{} // the base game's own config is not ours to change
					}
					return u.inset(0, 0, 0, 8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return u.navButton(gtx, zAsk, 2, undo, "Undo", btnQuiet, 0, true)
					})
				}))
		})
		paint.FillShape(gtx.Ops, line, clip.Stroke{Path: clip.UniformRRect(image.Rectangle{Max: dims.Size}, gtx.Dp(u.dp(10))).Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
		return dims
	})
}

// pictureSize draws a picture w by h with a gap at its right, nothing without one.
func (u *ui) pictureSize(gtx layout.Context, file string, w, h, gap float32) layout.Dimensions {
	p := u.pictureOf(file)
	if p == nil {
		return layout.Dimensions{}
	}
	return u.inset(0, gap, 0, 0).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(gtx.Dp(u.dp(w)), gtx.Dp(u.dp(h)))
		gtx.Constraints = layout.Exact(size)
		defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(u.dp(5))).Push(gtx.Ops).Pop()
		paint.Fill(gtx.Ops, u.theme.panel)
		if p.op != nil {
			widget.Image{Src: *p.op, Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
		}
		return layout.Dimensions{Size: size}
	})
}

// getView is Get maps: the server's collections, and Sync.
func (u *ui) getView(gtx layout.Context) layout.Dimensions {
	job := u.c.Job()
	return u.inset(16, 24, 12, 24).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.gameChips), u.gapY(10),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return u.collectionsPanel(gtx, job.Running) }),
			u.gapY(10),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.footer(gtx, job) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.progress(gtx, job) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.logView(gtx, job) }))
	})
}
