package ctl

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/gyro"
	"fps-bridge/internal/portset"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/savesync"
	"fps-bridge/internal/state"
)

// QuakeMod is one installed Quake package, as Play lists it.
type QuakeMod struct {
	PackageID string
	state.QuakePackage
}

// QuakeMods lists the Quake packages installed in the current base folder, by title.
func (c *Controller) QuakeMods() []QuakeMod { return c.GameMods(config.GameQuake) }

// GameMods lists a gamedir game's packages installed in its current base folder, by title.
func (c *Controller) GameMods(game string) []QuakeMod {
	st, err := state.Load(config.DataDir())
	if err != nil {
		return nil
	}
	cfg := c.Config()
	return gameMods(st, game, cfg.For(game).BaseDir)
}

func quakeMods(st *state.State, basedir string) []QuakeMod {
	return gameMods(st, config.GameQuake, basedir)
}

// startMap is where Play starts a mod: the map the server names, else for Quake II the first
// level found in the mod's own files. "" leaves the choice to the game's menu.
func (m QuakeMod) startMap() string {
	if m.StartMap != "" || m.GameOf() != config.GameQuake2 {
		return m.StartMap
	}
	return quake.Quake2StartMap(filepath.Join(m.BaseDir, m.Gamedir))
}

func gameMods(st *state.State, game, basedir string) []QuakeMod {
	var out []QuakeMod
	for id, p := range st.Quake {
		if p.GameOf() == game && p.BaseDir == basedir && fsutil.Exists(filepath.Join(p.BaseDir, p.Gamedir)) && len(p.Files) > 0 {
			out = append(out, QuakeMod{id, p})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title) })
	return out
}

// FindQuakeMod picks an installed Quake mod by package id, gamedir or title (ignoring case).
func FindQuakeMod(st *state.State, basedir, name string) (QuakeMod, error) {
	return FindGameMod(st, config.GameQuake, basedir, name)
}

// FindGameMod picks an installed mod of a gamedir game by package id, gamedir or title.
func FindGameMod(st *state.State, game, basedir, name string) (QuakeMod, error) {
	mods := gameMods(st, game, basedir)
	if name == "" {
		if len(mods) == 1 {
			return mods[0], nil
		}
		return QuakeMod{}, fmt.Errorf("%d %s mods are installed; name one (package id or gamedir)", len(mods), config.GameTitle(game))
	}
	for _, m := range mods {
		if m.PackageID == name || strings.EqualFold(m.Gamedir, name) || strings.EqualFold(m.Title, name) {
			return m, nil
		}
	}
	return QuakeMod{}, fmt.Errorf("no installed %s mod named %q", config.GameTitle(game), name)
}

// QuakeLaunch is the launch of one mod with the configured port and arguments.
func QuakeLaunch(cfg config.Config, m QuakeMod) (*quake.Port, quake.Launch, error) {
	p, err := cfg.QuakePortByID("")
	if err != nil {
		return nil, quake.Launch{}, err
	}
	return p, quake.Launch{BaseDir: m.BaseDir, Gamedir: m.Gamedir, BaseGame: m.BaseGame, StartMap: m.StartMap, Extra: cfg.Quake.Args}, nil
}

// QuakePlayCommand builds what "play --game quake" runs, from the state alone (no server):
//   - with mod (package id, gamedir or title): the port (portID, or the default one) on that
//     mod: -basedir, -game, the mission pack switch, the extra arguments and +map;
//   - without mod and without portID: couch-quake when it is found below home or in pathDirs;
//   - otherwise: the port with -basedir only, i.e. plain Quake.
//
// It returns the command and a name for messages.
func QuakePlayCommand(cfg config.Config, st *state.State, mod, portID, home string, pathDirs []string) (*exec.Cmd, string, error) {
	return GamePlayCommand(cfg, st, config.GameQuake, mod, portID, home, pathDirs)
}

// modPort is the port a mod starts with: the one asked for, else the one the server names for the
// package (a port key) when this device has it, else the game's default.
func modPort(cfg config.Config, game, wants, portID string) (*quake.Port, error) {
	if portID == "" {
		if p := cfg.PortByKey(game, wants); p != nil {
			return p, nil
		}
	}
	return cfg.PortByID(game, portID)
}

// portNote says that a package asks for a port this device does not have, "" otherwise.
func portNote(cfg config.Config, game, wants string) string {
	if wants == "" || cfg.PortByKey(game, wants) != nil {
		return ""
	}
	return "made for " + quake.PortName(game, wants) + ", which is not on this device"
}

// GamePlayCommand is QuakePlayCommand for any gamedir game; couch-quake is Quake's only.
func GamePlayCommand(cfg config.Config, st *state.State, game, mod, portID, home string, pathDirs []string) (*exec.Cmd, string, error) {
	gs := cfg.For(game)
	spec := quake.SpecFor(game)
	if spec == nil {
		return nil, "", fmt.Errorf("%s is not a game installed into a mod folder", game)
	}
	l := quake.Launch{Spec: spec, BaseDir: gs.BaseDir, Extra: gs.Args}
	wants := ""
	if mod != "" {
		m, err := FindGameMod(st, game, gs.BaseDir, mod)
		if err != nil {
			return nil, "", err
		}
		l = quake.Launch{Spec: spec, BaseDir: m.BaseDir, Gamedir: m.Gamedir, BaseGame: m.BaseGame, StartMap: m.startMap(), Extra: gs.Args}
		wants = m.Port
	} else if portID == "" && game == config.GameQuake {
		if exe := quake.LocateCouchQuake(home, pathDirs); exe != "" {
			cmd := exec.Command(exe)
			cmd.Dir = filepath.Dir(exe)
			return cmd, "couch-quake", nil
		}
	}
	if l.BaseDir == "" {
		return nil, "", fmt.Errorf("the %s base folder is not set (Settings, in %s mode)", spec.Title, spec.Title)
	}
	p, err := modPort(cfg, game, wants, portID)
	if err != nil {
		return nil, "", err
	}
	l.LinkDir = filepath.Join(config.DataDir(), "vkquake2")
	l.Settings = portset.Args(*p, l.Gamedir) // the file it names is written by PrepareGamePlay
	cmd, err := l.Command(*p)
	if err != nil {
		return nil, "", err
	}
	return cmd, p.Name, nil
}

// WantsGyro reports whether the port that GamePlayCommand starts is set to use the built-in gyro.
// couch-quake starts its ports itself.
func WantsGyro(cfg config.Config, st *state.State, game, mod, portID string) bool {
	wants := ""
	if game == config.GameDoom {
		m, err := FindDoomMod(st, mod)
		if err != nil {
			return false
		}
		p, _, err := doomPort(cfg, m, portID)
		return err == nil && p.Gyro && gyro.Supported(runner.Title(p.Name), "")
	}
	if mod != "" {
		m, err := FindGameMod(st, game, cfg.For(game).BaseDir, mod)
		if err != nil {
			return false
		}
		wants = m.Port
	}
	p, err := modPort(cfg, game, wants, portID)
	return err == nil && p.Gyro && gyro.Supported(p.Name, p.Flatpak)
}

// SetGyro stores whether a game's port (by label) uses the built-in gyro.
func (c *Controller) SetGyro(game, label string, on bool) error {
	return c.Update(func(n *config.Config) {
		if game == config.GameDoom {
			for i := range n.Ports {
				if n.Ports[i].DoomView().Label() == label {
					n.Ports[i].Gyro = on
				}
			}
			return
		}
		ps := n.Settings(game).Ports
		for i := range ps {
			if ps[i].Label() == label {
				ps[i].Gyro = on
			}
		}
	})
}

// PrepareGamePlay readies an installed mod for the port that will run it, right before the start:
// the player's settings for every mod are put into its folder; and vkQuake2 only reads paks named
// pak0.pak to pak9.pak, so the mod's others get such a name too. A Half-Life mod without a
// liblist.gam gets one. Ironwail's saves are put where
// the installed build reads them. Only folders the bridge installed are touched.
func PrepareGamePlay(cfg config.Config, st *state.State, game, mod, portID string) error {
	if game == config.GameQuake {
		// Also done by every saves sync; this is for players without one.
		savesync.MoveIronwailSaves(&cfg, st, fsutil.Home(), func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) })
	}
	if quake.SpecFor(game) == nil || mod == "" {
		return nil
	}
	m, err := FindGameMod(st, game, cfg.For(game).BaseDir, mod)
	if err != nil {
		return err
	}
	p, err := modPort(cfg, game, m.Port, portID)
	if err != nil {
		return err
	}
	if err := portset.Apply(*p, filepath.Join(m.BaseDir, m.Gamedir)); err != nil {
		return fmt.Errorf("your settings for every mod: %w", err)
	}
	if game == config.GameHalfLife {
		if err := quake.WriteLiblist(filepath.Join(m.BaseDir, m.Gamedir), m.Title, m.BaseGame, m.startMap()); err != nil {
			return fmt.Errorf("the mod's %s: %w", quake.Liblist, err)
		}
	}
	if !p.IsVkQuake2() {
		return nil
	}
	return quake.NumberPaks(filepath.Join(m.BaseDir, m.Gamedir))
}

// RunBetweenSaves runs syncSaves, then cmd (waiting for it to exit), then syncSaves again. A
// failed saves sync never keeps the player from playing; the result is then 1, as it is when the
// game fails.
func RunBetweenSaves(name string, cmd *exec.Cmd, syncSaves func() int, stderr io.Writer) int {
	return RunBetweenSavesSwapped(name, cmd, syncSaves, nil, stderr)
}

// RunBetweenSavesSwapped is RunBetweenSaves that also gives the game its own saves while it runs
// (swap: begin before the start, end after the exit; nil = none). A swap that cannot begin keeps
// the game from starting, so saves of different packages never mix.
func RunBetweenSavesSwapped(name string, cmd *exec.Cmd, syncSaves func() int, swap *SaveSwap, stderr io.Writer) int {
	return RunBetweenSavesWith(name, cmd.Run, syncSaves, swap, stderr)
}

// RunBetweenSavesWith is RunBetweenSavesSwapped with run starting the game and waiting for it.
func RunBetweenSavesWith(name string, run func() error, syncSaves func() int, swap *SaveSwap, stderr io.Writer) int {
	before := syncSaves()
	if swap != nil {
		if err := swap.Begin(); err != nil {
			fmt.Fprintf(stderr, "%s: could not give it its own saves, not started: %v\n", name, err)
			return 1
		}
	}
	runErr := run()
	if runErr != nil {
		fmt.Fprintf(stderr, "%s: %v\n", name, runErr)
	}
	var swapErr error
	if swap != nil {
		if swapErr = swap.End(); swapErr != nil {
			fmt.Fprintf(stderr, "%s: putting its saves back: %v (it is retried at the next start)\n", name, swapErr)
		}
	}
	after := syncSaves()
	if runErr != nil || swapErr != nil || before != 0 || after != 0 {
		return 1
	}
	return 0
}

// CheckQuakePlay reports why "play --game quake" with mod ("" = couch-quake or plain Quake) could
// not start, without starting anything; label names what would start.
func (c *Controller) CheckQuakePlay(mod string) (label string, err error) {
	return c.CheckGamePlay(config.GameQuake, mod)
}

// CheckGamePlay is CheckQuakePlay for any gamedir game.
func (c *Controller) CheckGamePlay(game, mod string) (label string, err error) {
	st, err := state.Load(config.DataDir())
	if err != nil {
		return "", err
	}
	_, label, err = GamePlayCommand(c.Config(), st, game, mod, "", fsutil.Home(), filepath.SplitList(os.Getenv("PATH")))
	return label, err
}

// ScanQuakePorts looks for Quake ports on this device, adds the new ones and drops listed ones
// that are gone. It returns the labels of those added.
func (c *Controller) ScanQuakePorts() ([]string, error) { return c.ScanGamePorts(config.GameQuake) }

// ScanGamePorts is ScanQuakePorts for any gamedir game.
func (c *Controller) ScanGamePorts(game string) ([]string, error) {
	spec := quake.SpecFor(game)
	if spec == nil {
		return nil, fmt.Errorf("no port list for %s", game)
	}
	home := fsutil.Home()
	found := spec.ScanPorts(home, filepath.SplitList(os.Getenv("PATH")), quake.FlatpakRoots(home))
	cfg := c.Config()
	var kept []quake.Port
	for _, p := range cfg.For(game).Ports {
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
		for i := range kept {
			// A 64-bit Xash3D that cannot run this Half-Life makes way for a build that can.
			if k := &kept[i]; !dup && game == config.GameHalfLife && f.Path != "" && f.Name == k.Name &&
				quake.XashMismatch(*k, cfg.For(game).BaseDir) != nil && quake.XashMismatch(f, cfg.For(game).BaseDir) == nil {
				k.Path, dup = f.Path, true
				added = append(added, k.Label())
			}
		}
		if !dup {
			kept = append(kept, f)
			added = append(added, f.Label())
		}
	}
	return added, c.Update(func(n *config.Config) { n.Settings(game).Ports = kept })
}

func containsFlatpak(ps []quake.Port, id string) bool {
	for _, p := range ps {
		if p.Flatpak == id {
			return true
		}
	}
	return false
}

// AddQuakePort adds a Quake port program by path.
func (c *Controller) AddQuakePort(path string) error { return c.AddGamePort(config.GameQuake, path) }

// AddGamePort adds a port program of a gamedir game by path.
func (c *Controller) AddGamePort(game, path string) error {
	spec := quake.SpecFor(game)
	if spec == nil {
		return fmt.Errorf("no port list for %s", game)
	}
	path = strings.TrimSpace(path)
	if strings.HasPrefix(path, "~/") {
		path = filepath.Join(fsutil.Home(), path[2:])
	}
	p := spec.PortFromPath(path)
	if prob := p.Problem(); prob != "" {
		return errors.New(prob)
	}
	return c.Update(func(n *config.Config) {
		gs := n.Settings(game)
		for _, k := range gs.Ports {
			if k.Path == p.Path {
				return
			}
		}
		gs.Ports = append(gs.Ports, p)
	})
}

// QuakeBaseDirs lists the Quake base folders found on this device, the configured one first.
func (c *Controller) QuakeBaseDirs() []string { return c.GameBaseDirs(config.GameQuake) }

// IsGameBaseDir reports whether dir (~ allowed) holds the gamedir game: its base folder with the
// identifying file (id1/pak0.pak for Quake).
func (c *Controller) IsGameBaseDir(game, dir string) bool {
	spec := quake.SpecFor(game)
	if spec == nil {
		return false
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		dir = filepath.Join(fsutil.Home(), strings.TrimPrefix(dir, "~"))
	}
	return spec.IsBaseDir(dir)
}

// GameBaseDirs lists a gamedir game's base folders found on this device, the configured one
// first.
func (c *Controller) GameBaseDirs(game string) []string {
	spec := quake.SpecFor(game)
	cfg := c.Config()
	cur := cfg.For(game).BaseDir
	out := []string{}
	if cur != "" {
		out = append(out, cur)
	}
	if spec == nil {
		return out
	}
	for _, d := range spec.FindBaseDirs(fsutil.Home()) {
		if d != cur {
			out = append(out, d)
		}
	}
	return out
}

// WatchSettings notes the settings a game starts with, so the window can ask afterwards what the
// ones changed in its menu are for. Nil when there is nothing to compare (couch-quake).
func WatchSettings(cfg config.Config, st *state.State, game, mod, portID string) *portset.Watch {
	gamedir, title, wants := "", config.GameTitle(game), ""
	if mod != "" {
		m, err := FindGameMod(st, game, cfg.For(game).BaseDir, mod)
		if err != nil {
			return nil
		}
		gamedir, title, wants = m.Gamedir, m.Title, m.Port
	}
	p, err := modPort(cfg, game, wants, portID)
	if err != nil {
		return nil
	}
	return portset.NewWatch(&cfg, game, *p, gamedir, title, fsutil.Home())
}
