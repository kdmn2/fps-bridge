package ctl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/build"
	"fps-bridge/internal/config"
	"fps-bridge/internal/couchdoom"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/state"
	"fps-bridge/internal/syncer"
)

// LibraryCollection is a server collection as the library shows it: its downloadable packages of
// the games in the library, and how many of them belong to each game.
type LibraryCollection struct {
	bmm.Collection
	Games map[string]int // game -> packages
	// Missing lists base games some of the packages need that this device lacks (servers that
	// send baseGame only).
	Missing []MissingBase
	// Items are the packages one by one, in the collection's order, for choosing them singly.
	Items []LibraryItem
	// Other marks the made-up collection of the packages that are in no collection
	// (CollectionID syncer.OtherCollection).
	Other bool
}

// LibraryItem is one package of a library collection.
type LibraryItem struct {
	ID         string
	Title      string
	Game       string
	Downloaded bool               // on this device now
	Picture    *bmm.ScreenshotRef // the package's main image, nil without one
}

// IsPackageChoice reports whether an entry of a library choice is a single package.
func IsPackageChoice(id string) bool { return syncer.IsPackageChoice(id) }

// ChoiceState says how much of a collection a choice takes: all of it (the collection itself is
// chosen, which also takes packages added to it later), some packages, or none. n counts the
// chosen packages among items (all of them when the collection is chosen).
func (l LibraryCollection) ChoiceState(chosen map[string]bool, items []LibraryItem) (whole bool, n int) {
	if chosen[l.CollectionID] {
		return true, len(items)
	}
	for _, it := range items {
		if chosen[it.ID] {
			n++
		}
	}
	return false, n
}

// ItemsFor are the collection's packages of game ("" = all).
func (l LibraryCollection) ItemsFor(game string) []LibraryItem {
	if game == "" {
		return l.Items
	}
	var out []LibraryItem
	for _, it := range l.Items {
		if it.Game == game {
			out = append(out, it)
		}
	}
	return out
}

// ToggleItem changes the choice of one package of the collection (items are the ones shown, for
// the game filtered to). Unticking one package of a collection chosen whole keeps the others,
// one by one; ticking the last unticked one leaves them chosen one by one.
func (l LibraryCollection) ToggleItem(chosen map[string]bool, items []LibraryItem, id string) {
	if chosen[l.CollectionID] {
		delete(chosen, l.CollectionID)
		for _, it := range l.Items {
			chosen[it.ID] = it.ID != id
		}
		return
	}
	chosen[id] = !chosen[id]
}

// ToggleWhole ticks the whole collection, or unticks it and every package of it chosen singly.
func (l LibraryCollection) ToggleWhole(chosen map[string]bool, items []LibraryItem) {
	whole, n := l.ChoiceState(chosen, items)
	if whole || n > 0 {
		delete(chosen, l.CollectionID)
		for _, it := range items {
			delete(chosen, it.ID)
		}
		return
	}
	chosen[l.CollectionID] = true
}

// GameList returns the collection's games in display order.
func (l LibraryCollection) GameList() []string {
	var out []string
	for _, g := range config.AllGames {
		if l.Games[g] > 0 {
			out = append(out, g)
		}
	}
	return out
}

// Library lists the server's collections across every game in the library.
func (c *Controller) Library(ctx context.Context) ([]LibraryCollection, error) {
	cfg := c.Config()
	if cfg.ServerURL == "" || cfg.Token == "" {
		return nil, errors.New("set the server URL and token in Settings first")
	}
	cl := bmm.New(cfg.ServerURL, cfg.Token)
	cols, err := cl.Collections(ctx)
	if err != nil {
		return nil, err
	}
	pkgs, err := cl.ReleasedPackages(ctx, "")
	if err != nil {
		return nil, err
	}
	released := make(map[string]string, len(pkgs))
	for id, p := range pkgs {
		released[id] = p.Family
	}
	out := libraryCollections(cols, released, cfg.ShownGames())
	have := func(string, string) bool { return false }
	if st, err := state.Load(config.DataDir()); err == nil {
		have = func(game, id string) bool {
			switch game {
			case config.GameDoom:
				if slug, isGame := strings.CutPrefix(id, syncer.GameChoice("")); isGame {
					_, ok := st.DoomGames[slug]
					return ok
				}
				_, ok := st.Packages[id]
				return ok
			case config.GameBuild:
				_, ok := st.Build[id]
				return ok
			}
			p, ok := st.Quake[id]
			return ok && p.GameOf() == game
		}
	}
	out = withItems(out, cols, pkgs, cfg.ShownGames(), have)
	markMissing(out, pkgs, newBaseFinder(cfg, fsutil.Home()).found)
	if slices.Contains(cfg.ShownGames(), config.GameDoom) {
		if games, err := cl.BaseGames(ctx); err == nil { // the maps are worth showing without them
			out = withGames(out, games, have)
		}
	}
	return out, nil
}

// withGames adds the "Games" collection: the Doom-engine games the server has an IWAD of, to play
// without a map.
func withGames(lib []LibraryCollection, games []bmm.BaseGame, have func(game, id string) bool) []LibraryCollection {
	col := LibraryCollection{Collection: bmm.Collection{CollectionID: syncer.GamesCollection, Name: "Games",
		Description: "Doom, Heretic and the like on their own, without a map"}, Games: map[string]int{}}
	for _, g := range games {
		if g.Family != config.GameDoom || len(g.Files) == 0 {
			continue
		}
		it := LibraryItem{ID: syncer.GameChoice(g.Slug), Title: g.Title, Game: config.GameDoom}
		if it.Title == "" {
			it.Title = g.Slug
		}
		it.Downloaded = have(it.Game, it.ID)
		col.Items = append(col.Items, it)
	}
	if len(col.Items) == 0 {
		return lib
	}
	sort.Slice(col.Items, func(i, j int) bool {
		return strings.ToLower(col.Items[i].Title) < strings.ToLower(col.Items[j].Title)
	})
	for _, it := range col.Items {
		col.PackageIDs = append(col.PackageIDs, it.ID)
	}
	col.Games[config.GameDoom] = len(col.Items)
	return append(lib, col)
}

// Noun is what the collection holds, for "3 packages".
func (l LibraryCollection) Noun() string {
	if l.CollectionID == syncer.GamesCollection {
		return "game"
	}
	return "package"
}

// withItems lists each collection's packages one by one and adds the "Other" collection: the
// released packages of the shown games that are in no collection on the server, by title.
func withItems(lib []LibraryCollection, cols []bmm.Collection, pkgs map[string]bmm.ReleasedPackage, shown []string, have func(game, id string) bool) []LibraryCollection {
	item := func(id string) LibraryItem {
		p := pkgs[id]
		t := p.Title
		if t == "" {
			t = id
		}
		return LibraryItem{ID: id, Title: t, Game: p.Family, Downloaded: have(p.Family, id), Picture: p.Picture}
	}
	for i := range lib {
		lib[i].Items = nil
		for _, id := range lib[i].PackageIDs {
			lib[i].Items = append(lib[i].Items, item(id))
		}
	}
	inCol := map[string]bool{}
	for _, c := range cols {
		for _, id := range c.PackageIDs {
			inCol[id] = true
		}
	}
	isShown := map[string]bool{}
	for _, g := range shown {
		isShown[g] = true
	}
	other := LibraryCollection{Collection: bmm.Collection{CollectionID: syncer.OtherCollection, Name: syncer.OtherGroup,
		Description: "packages in no collection"}, Games: map[string]int{}, Other: true}
	for id, p := range pkgs {
		if !inCol[id] && isShown[p.Family] {
			other.Items = append(other.Items, item(id))
			other.Games[p.Family]++
		}
	}
	if len(other.Items) == 0 {
		return lib
	}
	sort.Slice(other.Items, func(i, j int) bool {
		a, b := strings.ToLower(other.Items[i].Title), strings.ToLower(other.Items[j].Title)
		if a != b {
			return a < b
		}
		return other.Items[i].ID < other.Items[j].ID
	})
	for _, it := range other.Items {
		other.PackageIDs = append(other.PackageIDs, it.ID)
	}
	return append(lib, other)
}

// libraryCollections keeps each collection's released packages of the shown games. Collections
// with none are dropped, unless they are empty on the server too and their game is shown (Doom
// when the server does not name the game, as before). When the server names the collection's
// game, members of other games are skipped.
func libraryCollections(cols []bmm.Collection, released map[string]string, shown []string) []LibraryCollection {
	isShown := map[string]bool{}
	for _, g := range shown {
		isShown[g] = true
	}
	var out []LibraryCollection
	for _, col := range cols {
		lc := LibraryCollection{Collection: col, Games: map[string]int{}}
		lc.PackageIDs = nil
		for _, id := range col.PackageIDs {
			if f, ok := released[id]; ok && isShown[f] && (col.Family == "" || f == col.Family) {
				lc.PackageIDs = append(lc.PackageIDs, id)
				lc.Games[f]++
			}
		}
		home := col.Family
		if home == "" {
			home = config.GameDoom
		}
		if len(lc.PackageIDs) == 0 && !(len(col.PackageIDs) == 0 && isShown[home]) {
			continue
		}
		out = append(out, lc)
	}
	return out
}

// SelectedAll returns the collections chosen for any game.
func (c *Controller) SelectedAll() []string {
	st, err := state.Load(config.DataDir())
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, g := range config.AllGames {
		for _, id := range st.SelectedFor(g) {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	return out
}

// gamePlan is one game's part of a library sync.
type gamePlan struct {
	game     string
	selected []string
}

// planGames splits a library selection by game. only limits it to one game ("" = every shown
// game). A game is synced when some chosen collection or package holds its packages, or when it
// had a choice before (so unticking its last collection removes its packages). A package chosen
// on its own goes to its game's choice.
func planGames(selected []string, cols []LibraryCollection, prev func(string) []string, shown []string, only string) []gamePlan {
	isSel := map[string]bool{}
	for _, id := range selected {
		isSel[id] = true
	}
	gameOf := map[string]string{}
	for _, col := range cols {
		for _, it := range col.Items {
			gameOf[it.ID] = it.Game
		}
	}
	var out []gamePlan
	for _, g := range shown {
		if only != "" && g != only {
			continue
		}
		var sel []string
		for _, col := range cols {
			if isSel[col.CollectionID] && (col.Games[g] > 0 || g == config.GameDoom && len(col.PackageIDs) == 0) {
				sel = append(sel, col.CollectionID)
			}
		}
		for _, id := range selected {
			if (IsPackageChoice(id) || syncer.IsGameChoice(id)) && gameOf[id] == g {
				sel = append(sel, id)
			}
		}
		if len(sel) == 0 && len(prev(g)) == 0 {
			continue
		}
		if sel == nil {
			sel = []string{}
		}
		out = append(out, gamePlan{g, sel})
	}
	return out
}

// StartLibrary syncs a library selection in the background: each game in turn (only = one game,
// "" = every shown game), each with the chosen collections holding its packages. A game that
// fails (no base folder set, say) is reported and the others still run.
func (c *Controller) StartLibrary(selected []string, cols []LibraryCollection, only string, deleteFiles bool) error {
	c.mu.Lock()
	if c.job.Running {
		c.mu.Unlock()
		return errors.New("a sync is already running")
	}
	st, err := state.Load(config.DataDir())
	if err != nil {
		c.mu.Unlock()
		return err
	}
	cfg := c.cfg.Clone()
	plans := planGames(selected, cols, st.SelectedFor, cfg.ShownGames(), only)
	if len(plans) == 0 {
		c.mu.Unlock()
		return errors.New("tick at least one collection or package first")
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.job = Job{Running: true}
	c.mu.Unlock()
	c.changed()

	go func() {
		defer cancel()
		var errs []string
		synced, skipped := 0, 0
		for _, pl := range plans {
			if ctx.Err() != nil {
				break
			}
			title := config.GameTitle(pl.game)
			c.mutate(func(j *Job) { j.Log = append(j.Log, "— "+title+" —"); j.Done, j.Total = 0, 0 })
			deps := syncer.Deps{
				Cfg: &cfg, Client: bmm.New(cfg.ServerURL, cfg.Token), State: st, DeleteFiles: deleteFiles,
				LocateCouchDoom: func() (string, string) {
					return couchdoom.Locate(fsutil.Home(), filepath.SplitList(os.Getenv("PATH")))
				},
				Log:      func(m string) { c.mutate(func(j *Job) { j.Log = append(j.Log, m) }) },
				Progress: func(n int64) { c.mutate(func(j *Job) { j.Done += n }) },
				Total:    func(n int64) { c.mutate(func(j *Job) { j.Total = n }) },
				AskBase:  c.askBase,
			}
			res, err := syncer.ForGame(pl.game)(ctx, deps, pl.selected)
			if res != nil {
				synced, skipped = synced+res.Synced, skipped+res.Skipped
				if res.BaseDir != "" {
					g, dir := pl.game, res.BaseDir
					if uerr := c.Update(func(n *config.Config) { n.Settings(g).BaseDir = dir }); uerr != nil {
						c.mutate(func(j *Job) { j.Log = append(j.Log, "Could not save the base folder: "+uerr.Error()) })
					} else {
						c.mutate(func(j *Job) { j.Log = append(j.Log, title+" base folder set to "+dir) })
					}
				}
				if len(res.DataDirs) > 0 {
					g, dirs := pl.game, res.DataDirs
					if uerr := c.Update(func(n *config.Config) { n.SetDataDirs(g, dirs) }); uerr != nil {
						c.mutate(func(j *Job) { j.Log = append(j.Log, "Could not save the data folders: "+uerr.Error()) })
					}
				}
			}
			if err != nil {
				errs = append(errs, title+": "+err.Error())
				c.mutate(func(j *Job) { j.Log = append(j.Log, title+": "+err.Error()) })
			}
		}
		c.mutate(func(j *Job) {
			j.Running, j.Finished = false, true
			j.Synced, j.Skipped = synced, skipped
			if ctx.Err() != nil {
				errs = append(errs, "cancelled")
			}
			j.Error = strings.Join(errs, "; ")
		})
	}()
	return nil
}

// PlayItem is one thing the Play list can start.
type PlayItem struct {
	Game    string // family
	ID      string // package id; "" = the game's own launcher (couch-doom, couch-quake, plain Quake)
	Title   string
	Sub     string // base game, port, map
	Ready   bool   // false: Problem says why it cannot start
	Problem string
	Note    string // something to know that does not keep it from starting
	// Last and Seconds are the last play and the time played, on every device the server knows.
	Last     time.Time
	Seconds  int
	Failed   bool   // the last play ended with an error
	Picture  string // file with the package's picture, "" without one
	Continue bool   // the item played last, listed again at the top
}

// PlayItems lists what can be started across the shown games, by title within each game.
func (c *Controller) PlayItems() []PlayItem {
	cfg := c.Config()
	st, err := state.Load(config.DataDir())
	if err != nil {
		return nil
	}
	home := fsutil.Home()
	var out []PlayItem
	for _, g := range cfg.ShownGames() {
		var items []PlayItem
		switch g {
		case config.GameDoom:
			items = doomItems(cfg, st)
		case config.GameQuake, config.GameQuake2, config.GameHalfLife:
			title := config.GameTitle(g)
			if g == config.GameQuake {
				if label, err := GamePlayCommandLabel(cfg, st, g, home); err == nil {
					t := "Quake"
					if label == "couch-quake" {
						t = "couch-quake"
					}
					items = append(items, PlayItem{Game: g, Title: t, Sub: "Quake · " + label, Ready: true})
				}
			}
			for _, m := range gameMods(st, g, cfg.For(g).BaseDir) {
				sub := title + " · " + m.Gamedir
				if sm := m.startMap(); sm != "" {
					sub += " · starts at " + sm
				}
				it := PlayItem{Game: g, ID: m.PackageID, Title: m.Title, Note: portNote(cfg, g, m.Port)}
				if p, err := modPort(cfg, g, m.Port, ""); err == nil {
					it.Ready = true
					sub += " · " + p.Label()
				} else {
					it.Problem = err.Error()
				}
				it.Sub = sub
				items = append(items, it)
			}
		case config.GameBuild:
			for _, m := range buildMods(st) {
				bg := build.GameBySlug(m.BaseGame)
				it := PlayItem{Game: g, ID: m.PackageID, Title: m.Title, Sub: m.BaseGame}
				if bg != nil {
					it.Sub = bg.Title
					it.Note = portNote(cfg, g, m.Port)
					if p, err := buildModPort(cfg, bg, m, ""); err == nil {
						it.Sub += " · " + p.Name
						it.Ready = true
					} else {
						it.Problem = err.Error()
					}
				}
				if n := len(m.Maps); n > 1 {
					if mm := startMap(m); mm != "" {
						it.Sub += " · " + path.Base(mm)
					} else {
						it.Sub += fmt.Sprintf(" · %d maps", n)
					}
				}
				items = append(items, it)
			}
		}
		sort.SliceStable(items, func(i, j int) bool {
			if (items[i].ID == "") != (items[j].ID == "") {
				return (items[i].ID == "") == (g != config.GameDoom) // the game's own launcher first, couch-doom last
			}
			return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title)
		})
		out = append(out, items...)
	}
	totals := playTotals()
	for i := range out {
		it := &out[i]
		t := totals[it.Game+"|"+it.ID]
		it.Last, it.Seconds, it.Failed = t.Last, t.Seconds, t.Failed
		it.Picture = PictureOf(it.ID)
	}
	return out
}

// GamePlayCommandLabel is what "play --game <game>" without a mod would start, or an error.
func GamePlayCommandLabel(cfg config.Config, st *state.State, game, home string) (string, error) {
	_, label, err := GamePlayCommand(cfg, st, game, "", "", home, filepath.SplitList(os.Getenv("PATH")))
	return label, err
}

// StartPlay starts a Play entry as a separate process and returns at once (the web page's Play):
// couch-doom itself, or "fps-bridge play --game <game> [--mod <id>]", which syncs saves around
// the game. The window uses its own hand-over instead, to stay in Game Mode's focus.
func (c *Controller) StartPlay(game, id string) error {
	var item *PlayItem
	for _, p := range c.PlayItems() {
		if p.Game == game && p.ID == id {
			p := p
			item = &p
		}
	}
	if item == nil {
		return fmt.Errorf("nothing to play named %q for %s", id, config.GameTitle(game))
	}
	if !item.Ready {
		return fmt.Errorf("cannot start %s: %s", item.Title, item.Problem)
	}
	var cmd *exec.Cmd
	if game == config.GameDoom && id == "" {
		p, err := couchdoom.Program(c.Config().CouchDoomPath)
		if err != nil {
			return err
		}
		cmd = exec.Command(p)
		cmd.Dir = filepath.Dir(p)
	} else {
		self := os.Getenv("APPIMAGE")
		if self == "" {
			var err error
			if self, err = os.Executable(); err != nil {
				return err
			}
		}
		args := []string{"--config", c.CfgPath, "play", "--game", game}
		if id != "" {
			args = append(args, "--mod", id)
		}
		cmd = exec.Command(self, args...)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// MusicDeclined reports whether the player once answered no to music the server has for a base game.
func (c *Controller) MusicDeclined() bool {
	st, err := state.Load(config.DataDir())
	return err == nil && len(st.NoMusic) > 0
}

// AskMusicAgain forgets those answers, so the next sync asks again.
func (c *Controller) AskMusicAgain() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.job.Running {
		return errors.New("wait until the sync is done")
	}
	st, err := state.Load(config.DataDir())
	if err != nil {
		return err
	}
	st.NoMusic = nil
	return st.Save()
}
