package savesync

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"fps-bridge/internal/build"
	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/state"
)

// Settings files are backed up to this device's own space (Config.DeviceID) and never reach another
// device by themselves, while saves go to the space all devices share (docs/SAVES_API.md §7).

// PortSettingsDir is where this device keeps the settings of a port (by key) for every mod.
func PortSettingsDir(key string) string { return filepath.Join(config.DataDir(), "port-settings", key) }

// ConfigName is the config file a port writes into its folder for a mod.
func ConfigName(p quake.Port) string {
	switch config.Slug(p.Name) {
	case "ironwail":
		return "ironwail.cfg"
	case "vkquake":
		return "vkQuake.cfg"
	case "q2pro":
		return "q2config.cfg"
	case "kmquake2":
		return "kmq2config.cfg"
	}
	return "config.cfg"
}

// configNames are all the settings files p may write for a mod of game.
func configNames(p quake.Port, game string) []string {
	names := []string{ConfigName(p)}
	if names[0] != "config.cfg" {
		names = append(names, "config.cfg") // older versions of some ports
	}
	if game == config.GameHalfLife { // Xash3D keeps some of them apart
		names = append(names, "keyboard.cfg", "video.cfg", "opengl.cfg")
	}
	return names
}

// ConfigFolders are where p may keep its config for the game folder gd (named gamedir).
func ConfigFolders(p quake.Port, game, home, gd, gamedir string) []string {
	switch {
	case p.IsIronwail():
		return append(quake.IronwailUserDirs(home, gamedir), gd)
	case p.IsVkQuake2():
		return []string{vkQuake2Config(home), gd}
	case game == config.GameQuake2 && p.Flatpak != "":
		app := filepath.Join(home, ".var", "app", p.Flatpak)
		return []string{filepath.Join(app, ".yq2", gamedir), filepath.Join(app, "data", "YamagiQ2", gamedir)}
	case config.Slug(p.Name) == "yamagi-quake-ii":
		return []string{filepath.Join(YamagiHome(home), gamedir)}
	case config.Slug(p.Name) == "q2pro":
		return []string{filepath.Join(home, ".q2pro", gamedir), gd}
	}
	return []string{gd}
}

// vkQuake2Config is the one folder the packaged vkQuake2 keeps its config in, whatever the mod.
func vkQuake2Config(home string) string {
	conf := os.Getenv("XDG_CONFIG_HOME")
	if conf == "" {
		conf = filepath.Join(home, ".config")
	}
	return filepath.Join(conf, "vkQuake2")
}

// configFolder is the one of ConfigFolders p uses for a mod: what the program says (Ironwail), else
// the first that holds one of names, else the usual one.
func configFolder(p quake.Port, game, home, gd, gamedir string, names []string) string {
	if p.IsVkQuake2() {
		return gd // vkQuake2Config is mapped once, for the port
	}
	if _, known := p.IronwailUserDir(); known {
		return quakeFolder(p, home, gd, gamedir)
	}
	dirs := ConfigFolders(p, game, home, gd, gamedir)
	for _, d := range dirs {
		for _, n := range names {
			if fsutil.Exists(filepath.Join(d, n)) {
				return d
			}
		}
	}
	return dirs[0]
}

// configTargets maps the settings files of the configured ports onto local folders.
func configTargets(cfg *config.Config, st *state.State, game, home string) []target {
	var out []target
	claimed := map[string]bool{} // a file two ports share is backed up once
	add := func(t target) {
		var free []string
		for _, e := range t.exts {
			if k := t.root + "|" + strings.ToLower(e); !claimed[k] {
				claimed[k] = true
				free = append(free, e)
			}
		}
		if t.root != "" && len(free) > 0 {
			t.exts = free
			out = append(out, t)
		}
	}
	wants := func(g string) bool { return game == "" || game == g }

	if wants(config.GameDoom) {
		for _, p := range cfg.Ports {
			if key := config.Slug(p.Name); key != "" && p.ConfigDir != "" {
				add(target{scope: "engine/" + key, root: runner.SettingsDir(expand(p.ConfigDir)), exts: configExts})
				add(target{scope: "engine/" + key, root: PortSettingsDir(key), exts: []string{"own.cfg"}})
			}
		}
	}
	for _, g := range []string{config.GameQuake, config.GameQuake2, config.GameHalfLife} {
		if wants(g) {
			for _, t := range modConfigTargets(cfg, st, g, home) {
				add(t)
			}
		}
	}
	if wants(config.GameBuild) {
		for _, p := range cfg.For(config.GameBuild).Ports {
			key := config.Slug(p.Name)
			root, exts, ok := build.SaveLocation(key, home)
			if !ok {
				continue
			}
			if exts == nil { // a folder for saves only (Raze): the config is above it
				root = filepath.Dir(root)
			}
			add(target{scope: "engine/" + key, root: root, exts: configExts})
		}
	}
	return out
}

// modConfigTargets are the settings a Quake-family port writes for each installed mod and for the
// base games, and those the bridge keeps for the port (package portset).
func modConfigTargets(cfg *config.Config, st *state.State, game, home string) []target {
	var ports []quake.Port
	seen := map[string]bool{}
	addPort := func(p *quake.Port) {
		if p == nil || p.Problem() != "" {
			return
		}
		if k := config.Slug(p.Name); k != "" && !seen[k] {
			seen[k] = true
			ports = append(ports, *p)
		}
	}
	if game == config.GameQuake {
		addPort(cfg.QuakePort())
	}
	all := cfg.For(game).Ports
	for i := range all {
		addPort(&all[i])
	}

	var out []target
	folder := func(scope, gd, gamedir string, base bool) {
		if !fsutil.Exists(gd) {
			return
		}
		if len(ports) == 0 && game == config.GameQuake && !base {
			out = append(out, target{scope: scope, root: gd, prefix: "quake/", exts: []string{"config.cfg"}})
		}
		for _, p := range ports {
			names := configNames(p, game)
			root := filepath.Clean(configFolder(p, game, home, gd, gamedir, names))
			inGame := root == filepath.Clean(gd)
			if base || !inGame { // in a mod's own folder it may be the mod's
				names = append(names, "autoexec.cfg")
			}
			out = append(out, target{scope: scope, root: root, prefix: config.Slug(p.Name) + "/", exts: names, ask: base && inGame})
		}
	}
	var ids []string
	for id, p := range st.Quake {
		if p.GameOf() == game && p.AddonOf == "" && p.BaseDir != "" && p.Gamedir != "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		p := st.Quake[id]
		folder("package/"+id, filepath.Join(p.BaseDir, p.Gamedir), p.Gamedir, false)
	}
	if spec, base := quake.SpecFor(game), expand(cfg.For(game).BaseDir); spec != nil && base != "" {
		folders := spec.Reserved()
		sort.Strings(folders)
		for _, f := range folders {
			folder("engine/"+game+"-"+strings.ToLower(f), filepath.Join(base, f), f, true)
		}
	}
	for _, p := range ports {
		key := config.Slug(p.Name)
		if p.IsVkQuake2() {
			out = append(out, target{scope: "engine/" + key, root: vkQuake2Config(home), exts: []string{"config.cfg"}})
		}
		dir := PortSettingsDir(key)
		out = append(out, target{scope: "engine/" + key, root: dir, exts: []string{"defaults.cfg", "device.cfg"}},
			target{scope: "engine/" + key, root: filepath.Join(dir, "maps"), prefix: "maps/", exts: []string{".cfg"}})
	}
	return out
}

var (
	// SetLine is a config line that gives a variable a value.
	SetLine = regexp.MustCompile(`^(?:seta?\s+)?([A-Za-z_][A-Za-z0-9_.]*)\s+("[^"]*"|[^\s";]+)\s*$`)

	// PerDevice are the variables of one screen or machine.
	PerDevice = regexp.MustCompile(`(?i)^(vid_|r_mode|r_custom|gl_mode|gl_custom|vk_mode|vk_device|vk_custom|vk_fullscreen|gl_driver|sw_mode|sw_custom|` +
		`r_fullscreen|fullscreen|width$|height$|renderer$|window|al_|s_openal|s_driver|s_sdldriver|snd_device|sound_device|s_device|` +
		`cl_maxfps|vk_msaa|gl_msaa|r_msaa|r_vsync|vk_vsync|gl_swapinterval|gamma_control|joy_device|in_joystickindex|gyro_calibration|host_maxfps)|scale|resolution|display`)
)

// foreign is another device's settings file as this device should have it: in what Quake's family
// of ports writes, the lines about the screen and hardware stay this device's own. ok is false for
// a file that is only about the other device.
func foreign(scope, path string, theirs, mine []byte) (data []byte, ok bool) {
	name := path[strings.LastIndex(path, "/")+1:]
	if strings.HasPrefix(scope, "engine/") && path == "device.cfg" {
		return nil, false
	}
	perMod := strings.HasPrefix(scope, "package/")
	for _, g := range []string{config.GameQuake, config.GameQuake2, config.GameHalfLife} {
		perMod = perMod || strings.HasPrefix(scope, "engine/"+g+"-")
	}
	if !perMod || !hasExt(name, []string{".cfg"}) {
		return theirs, true
	}
	screen := func(l string) bool {
		m := SetLine.FindStringSubmatch(strings.TrimSpace(l))
		return m != nil && PerDevice.MatchString(m[1])
	}
	var own, out []string
	for _, l := range strings.Split(string(mine), "\n") {
		if screen(l) {
			own = append(own, l)
		}
	}
	placed := false
	for _, l := range strings.Split(string(theirs), "\n") {
		if !screen(l) {
			out = append(out, l)
		} else if !placed {
			placed = true
			out = append(out, own...)
		}
	}
	if !placed && len(own) > 0 {
		out = append(append([]string{}, own...), out...)
	}
	return []byte(strings.Join(out, "\n")), true
}
