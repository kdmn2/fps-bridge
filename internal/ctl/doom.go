package ctl

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/portlaunch"
	"fps-bridge/internal/portset"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/state"
	"fps-bridge/internal/syncer"
)

// DoomMod is one downloaded Doom package, or a game chosen to be played on its own, as Play lists it.
type DoomMod struct {
	PackageID string
	Title     string
	state.Package
}

func doomMods(st *state.State) []DoomMod {
	var out []DoomMod
	for id, p := range st.Packages {
		if len(p.Files) > 0 {
			out = append(out, DoomMod{PackageID: id, Title: p.Title, Package: p})
		}
	}
	for slug, g := range st.DoomGames { // played on their own
		out = append(out, DoomMod{PackageID: syncer.GameChoice(slug), Title: g.Title, Package: state.Package{IWAD: g.IWAD, BaseIWAD: g.BaseIWAD}})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Title), strings.ToLower(out[j].Title)
		return a < b || a == b && out[i].PackageID < out[j].PackageID
	})
	return out
}

// FindDoomMod picks a downloaded Doom package by package id or title (ignoring case).
func FindDoomMod(st *state.State, name string) (DoomMod, error) {
	mods := doomMods(st)
	for _, m := range mods {
		if m.PackageID == name {
			return m, nil
		}
	}
	for _, m := range mods {
		if strings.EqualFold(m.Title, name) {
			return m, nil
		}
	}
	return DoomMod{}, fmt.Errorf("no downloaded Doom package named %q", name)
}

// missing says which of the package's files is gone, nil when all are there.
func (m DoomMod) missing() error {
	files := append([]string{m.IWAD}, m.Files...)
	if m.BaseIWAD != "" {
		files = append(files, m.BaseIWAD)
	}
	for _, f := range files {
		if f == "" || !fsutil.Exists(f) {
			return fmt.Errorf("%s is not there any more; sync again", filepath.Base(f))
		}
	}
	return nil
}

func isZDoom(p *config.Port) bool { return strings.EqualFold(p.Family, "ZDoom") }

// cannotPlay says why a port does not play the maps of a game, "" when it does.
func cannotPlay(p *config.Port, game runner.IWADGame) string {
	switch {
	case p == nil:
		return "not set up"
	case !game.Plays(p.Name, p.Family) && game.OwnGame():
		return "does not play " + game.Title
	}
	return ""
}

// doomPort is the port a package starts with: the one asked for, else the one settled for it
// (settledPort), else the default one. That one makes way for a port that plays the map's
// game, and for one of ZDoom's family when the map needs it. note says what the player may want to
// know about the choice.
func doomPort(cfg config.Config, st *state.State, m DoomMod, portID string) (p *config.Port, note string, err error) {
	game := runner.GameOfIWAD(m.IWAD)
	// asked: by the player, who may know better than the bridge; named: there is a reason for it.
	asked, named := portID != "", true
	var v *quake.Port
	if portID != "" {
		if v = cfg.PortByKey(config.GameDoom, config.Slug(portID)); v == nil {
			v, err = cfg.PortByID(config.GameDoom, portID)
		}
	} else if v, asked, note = settledPort(cfg, st, config.GameDoom, m.PackageID, m.Port, func(v *quake.Port) bool {
		return cannotPlay(cfg.DoomPort(*v), game) == ""
	}); v == nil {
		named = false
		v, err = cfg.PortByID(config.GameDoom, "")
	}
	if err != nil {
		return nil, note, err
	}
	if p = cfg.DoomPort(*v); p == nil {
		return nil, note, fmt.Errorf("%s is not set up", v.Name)
	}
	plays := game.Plays(p.Name, p.Family)
	if asked {
		if !plays && game.OwnGame() {
			return nil, note, fmt.Errorf("%s does not play %s; %s", v.Name, game.Title, game.Players())
		}
		return p, note, nil
	}
	needs := !named && !isZDoom(p) && runner.NeedsZDoom(m.Files, game.Engine)
	if plays && !needs {
		return p, note, nil
	}
	// The first port here that plays the game, and is one of ZDoom's family if that is asked.
	other := func(mustZDoom bool) *config.Port {
		for _, o := range cfg.For(config.GameDoom).Ports {
			z := cfg.DoomPort(o)
			if z != nil && o.Problem() == "" && game.Plays(z.Name, z.Family) && (isZDoom(z) || !mustZDoom) {
				return z
			}
		}
		return nil
	}
	if plays {
		if z := other(true); z != nil {
			return z, "needs what only " + z.DoomView().Name + " and its kind have", nil
		}
		return p, "needs UZDoom or one of its kind, which is not on this device", nil
	}
	for _, mustZDoom := range []bool{needs, false} { // a port that plays the game is better than none
		if z := other(mustZDoom); z != nil {
			return z, game.Title + ", which " + v.Name + " does not play", nil
		}
	}
	if game.OwnGame() {
		return nil, note, fmt.Errorf("none of the source ports here plays %s; %s", game.Title, game.Players())
	}
	return p, game.Title + " needs UZDoom or one of its kind, which is not on this device", nil
}

// DoomPlayCommand builds what "play --game doom --mod" runs, and the port's name.
func DoomPlayCommand(cfg config.Config, st *state.State, mod, portID string) (*exec.Cmd, string, error) {
	m, err := FindDoomMod(st, mod)
	if err != nil {
		return nil, "", err
	}
	if err := m.missing(); err != nil {
		return nil, "", fmt.Errorf("%s: %w", m.Title, err)
	}
	p, _, err := doomPort(cfg, st, m, portID)
	if err != nil {
		return nil, "", err
	}
	l := portlaunch.Doom{IWAD: m.IWAD, Base: m.BaseIWAD, Files: m.Files, Game: runner.GameOfIWAD(m.IWAD), Extra: portset.DirectArgs(&cfg, p.DoomView())}
	if !cfg.SharedSaves {
		l.SaveDir = cfg.SaveDir(m.PackageID, p.Name)
	}
	cmd, err := l.Command(cfg, *p)
	return cmd, runner.Title(p.Name), err
}

// PrepareDoomPlay readies the port right before the start: the folder for the map's saves, and the
// player's own settings lines.
func PrepareDoomPlay(cfg config.Config, st *state.State, mod, portID string) error {
	m, err := FindDoomMod(st, mod)
	if err != nil {
		return err
	}
	p, _, err := doomPort(cfg, st, m, portID)
	if err != nil {
		return err
	}
	if !cfg.SharedSaves {
		if err := os.MkdirAll(cfg.SaveDir(m.PackageID, p.Name), 0o755); err != nil {
			return fmt.Errorf("the folder for the saves: %w", err)
		}
	}
	if err := portset.ApplyDirect(&cfg, p.DoomView()); err != nil {
		return fmt.Errorf("your own settings lines: %w", err)
	}
	return nil
}

// doomItems are the Doom lines of the Play list.
func doomItems(cfg config.Config, st *state.State) []PlayItem {
	var out []PlayItem
	for _, m := range doomMods(st) {
		it := PlayItem{Game: config.GameDoom, ID: m.PackageID, Title: m.Title, Sub: "Doom · " + filepath.Base(m.IWAD)}
		p, note, err := doomPort(cfg, st, m, "")
		if err == nil {
			err = m.missing()
		}
		if p != nil {
			it.Port = p.DoomView().Label()
		}
		if it.Note = note; err != nil {
			it.Problem = err.Error()
		} else {
			it.Ready = true
		}
		out = append(out, it)
	}
	return out
}
