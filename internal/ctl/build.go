package ctl

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"fps-bridge/internal/build"
	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

// BuildMod is one downloaded Build engine package, as Play lists it.
type BuildMod struct {
	PackageID string
	state.BuildPackage
}

// BuildMods lists the downloaded Build packages, by title.
func (c *Controller) BuildMods() []BuildMod {
	st, err := state.Load(config.DataDir())
	if err != nil {
		return nil
	}
	return buildMods(st)
}

func buildMods(st *state.State) []BuildMod {
	var out []BuildMod
	for id, p := range st.Build {
		ok := len(p.Groups) > 0
		for _, g := range p.Groups {
			ok = ok && fsutil.Exists(g)
		}
		if ok {
			out = append(out, BuildMod{id, p})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title) })
	return out
}

// FindBuildMod picks a downloaded Build package by package id or title (ignoring case).
func FindBuildMod(st *state.State, name string) (BuildMod, error) {
	mods := buildMods(st)
	if name == "" {
		if len(mods) == 1 {
			return mods[0], nil
		}
		return BuildMod{}, fmt.Errorf("%d Build packages are downloaded; name one (package id or title)", len(mods))
	}
	for _, m := range mods {
		if m.PackageID == name || strings.EqualFold(m.Title, name) {
			return m, nil
		}
	}
	return BuildMod{}, fmt.Errorf("no downloaded Build package named %q", name)
}

// BuildPort picks the port for base game g: portID when given (it must run g), else the first
// configured, usable port in g's order of preference (EDuke32 for Duke, Raze for Blood, ...).
func BuildPort(cfg config.Config, g *build.Game, portID string) (*quake.Port, error) {
	if strings.TrimSpace(portID) != "" {
		p, err := cfg.PortByID(config.GameBuild, portID)
		if err != nil {
			return nil, err
		}
		if !g.Runs(p.Name) {
			return nil, fmt.Errorf("%s does not run %s; use one of: %s", p.Name, g.Title, strings.Join(g.Ports, ", "))
		}
		return p, nil
	}
	gs := cfg.For(config.GameBuild)
	// The chosen default port first, when it runs this game.
	if gs.Port != "" {
		if p, err := cfg.PortByID(config.GameBuild, gs.Port); err == nil && g.Runs(p.Name) {
			return p, nil
		}
	}
	for _, name := range g.Ports {
		for i := range gs.Ports {
			p := &gs.Ports[i]
			if strings.EqualFold(p.Name, name) && p.Problem() == "" {
				return p, nil
			}
		}
	}
	return nil, fmt.Errorf("no port for %s found; install one of %s and scan in Settings (Build mode)", g.Title, strings.Join(g.Ports, ", "))
}

// buildModPort is the port a package starts with: the one asked for, else the one settled for it that
// runs the game, else BuildPort's choice. note is for the player.
func buildModPort(cfg config.Config, st *state.State, g *build.Game, m BuildMod, portID string) (p *quake.Port, note string, err error) {
	if portID == "" {
		runs := func(p *quake.Port) bool { return g.Runs(p.Name) }
		if p, _, note = settledPort(cfg, st, config.GameBuild, m.PackageID, m.Port, runs); p != nil {
			return p, note, nil
		}
	}
	p, err = BuildPort(cfg, g, portID)
	return p, note, err
}

// BuildPlayCommand builds what "play --game build" runs: the best port for the package's base
// game, with its data folder, the package's ZIPs, its CON/DEF and the map (mapName, else the
// package's only map; with several maps the game's menu starts).
func BuildPlayCommand(cfg config.Config, st *state.State, mod, portID, mapName, home string) (*exec.Cmd, string, error) {
	m, err := FindBuildMod(st, mod)
	if err != nil {
		return nil, "", err
	}
	g := build.GameBySlug(m.BaseGame)
	if g == nil {
		return nil, "", fmt.Errorf("%s: unknown base game %q", m.Title, m.BaseGame)
	}
	gs := cfg.For(config.GameBuild)
	dirs := build.FindData(g, gs.DataDirs[g.Slug], home, nil)
	if len(dirs) == 0 {
		return nil, "", fmt.Errorf("%s needs %s, but no %s was found; set its folder in Settings (Build mode)", m.Title, g.Title, g.File)
	}
	p, _, err := buildModPort(cfg, st, g, m, portID)
	if err != nil {
		return nil, "", err
	}
	l := build.Launch{Game: g, DataDir: dirs[0], Groups: m.Groups, Con: m.Con, Def: m.Def, Extra: gs.Args, Map: mapName}
	if l.Map == "" {
		l.Map = startMap(m)
	}
	cmd, err := build.Command(*p, l)
	if err != nil {
		return nil, "", err
	}
	return cmd, p.Name, nil
}

// startMap is the map Play starts when none is asked for: the server's (manifest
// layout.startMap), else the package's main map when that is clear (build.MainMap), else "" for
// the game's menu.
func startMap(m BuildMod) string {
	if m.StartMap != "" {
		return m.StartMap
	}
	return build.MainMap(m.Maps, buildNames(m)...)
}

// buildNames are the names a package's main map may carry: its title and its own ZIP's name.
func buildNames(m BuildMod) []string {
	names := []string{m.Title}
	if n := len(m.Groups); n > 0 {
		names = append(names, filepath.Base(m.Groups[n-1]))
	}
	return names
}

// CheckBuildPlay reports why a Build package could not start, without starting anything.
func (c *Controller) CheckBuildPlay(mod string) (label string, err error) {
	st, err := state.Load(config.DataDir())
	if err != nil {
		return "", err
	}
	_, label, err = BuildPlayCommand(c.Config(), st, mod, "", "", fsutil.Home())
	return label, err
}

// ScanBuildPorts looks for Build ports on this device, like ScanGamePorts.
func (c *Controller) ScanBuildPorts() ([]string, error) {
	home := fsutil.Home()
	found := quake.BuildPorts.ScanPorts(home, filepath.SplitList(os.Getenv("PATH")), quake.FlatpakRoots(home))
	cfg := c.Config()
	var kept []quake.Port
	for _, p := range cfg.For(config.GameBuild).Ports {
		if p.Problem() == "" && (p.Flatpak == "" || containsFlatpak(found, p.Flatpak)) {
			kept = append(kept, p)
		}
	}
	var added []string
	for _, f := range found {
		dup := false
		for _, k := range kept {
			dup = dup || (f.Flatpak != "" && f.Flatpak == k.Flatpak) || (f.Path != "" && f.Path == k.Path)
		}
		if !dup {
			kept = append(kept, f)
			added = append(added, f.Label())
		}
	}
	return added, c.Update(func(n *config.Config) { n.Settings(config.GameBuild).Ports = kept })
}

// AddBuildPort adds a Build port program by path.
func (c *Controller) AddBuildPort(path string) error {
	path = strings.TrimSpace(path)
	if strings.HasPrefix(path, "~/") {
		path = filepath.Join(fsutil.Home(), path[2:])
	}
	p := quake.BuildPorts.PortFromPath(path)
	if prob := p.Problem(); prob != "" {
		return errors.New(prob)
	}
	return c.Update(func(n *config.Config) {
		gs := n.Settings(config.GameBuild)
		for _, k := range gs.Ports {
			if k.Path == p.Path {
				return
			}
		}
		gs.Ports = append(gs.Ports, p)
	})
}

// BuildDataDirs lists, per Build base game, the folders holding its data on this device.
func (c *Controller) BuildDataDirs() map[string][]string {
	cfg := c.Config()
	gs := cfg.For(config.GameBuild)
	out := map[string][]string{}
	for i := range build.Games {
		g := &build.Games[i]
		if d := build.FindData(g, gs.DataDirs[g.Slug], fsutil.Home(), nil); len(d) > 0 {
			out[g.Slug] = d
		}
	}
	return out
}

// SaveSwap gives one package a port's shared save folder while it plays (build.BeginSaveSwap).
type SaveSwap struct {
	PortDir string
	Exts    []string
	Owner   string // the package's own save folder (cfg.SaveDir)
	Hold    string // where the port folder's other saves wait meanwhile
}

func (s *SaveSwap) Begin() error { return build.BeginSaveSwap(s.PortDir, s.Exts, s.Owner, s.Hold) }
func (s *SaveSwap) End() error   { return build.EndSaveSwap(s.PortDir) }

// BuildSaveSwap is the save swap for playing Build package mod with port (by name), or nil when
// the port's save folder is not known (its saves then stay shared).
func BuildSaveSwap(cfg config.Config, st *state.State, mod, port, home string) *SaveSwap {
	m, err := FindBuildMod(st, mod)
	if err != nil {
		return nil
	}
	dir, exts, ok := build.SaveLocation(config.Slug(port), home)
	if !ok {
		return nil
	}
	return &SaveSwap{PortDir: dir, Exts: exts, Owner: cfg.SaveDir(m.PackageID, port), Hold: cfg.SaveDir(heldSaves, port)}
}

// heldSaves names the folder (in place of a package id) that keeps a Build port's own saves
// while a package plays.
const heldSaves = "build-port-saves"
