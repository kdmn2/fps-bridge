// Package portset keeps the settings a player wants in every mod of a source port. Quake's family
// of ports has one config per mod folder, so without help each new mod starts with the defaults.
// The bridge takes the settings of the config last changed, keeps them (they sync with the saves,
// as defaults.cfg in the port's engine scope), and has the port run them at every start after the
// mod's own config. What belongs to one screen or machine (resolution, scaling, sound device) is
// left out, so the same settings suit a laptop and a handheld.
package portset

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/savesync"
	"fps-bridge/internal/state"
)

// FileName is the kept settings' name in Dir and on the server.
const FileName = "defaults.cfg"

// RunFile is the copy in a mod's folder that the port runs. The bridge owns it.
const RunFile = "fps-bridge.cfg"

// ErrNoConfig means the port has not written a config yet.
var ErrNoConfig = errors.New("no settings found yet: start a mod once, set things up in its menu and quit")

// Dir is where the kept settings of a port (by key) live on this device.
func Dir(key string) string { return savesync.PortSettingsDir(key) }

// source is a config a port wrote.
type source struct {
	path  string
	title string // the mod it belongs to
	mod   time.Time
}

// configName is the config file a port writes into its folder for a mod.
func configName(p quake.Port) string {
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

// folders are where p may keep its config for the game folder gd (named gamedir).
func folders(p quake.Port, game, home, gd, gamedir string) []string {
	switch {
	case p.IsIronwail():
		return append(quake.IronwailUserDirs(home, gamedir), gd)
	case p.IsVkQuake2():
		conf := os.Getenv("XDG_CONFIG_HOME")
		if conf == "" {
			conf = filepath.Join(home, ".config")
		}
		return []string{filepath.Join(conf, "vkQuake2"), gd}
	case game == config.GameQuake2 && p.Flatpak != "":
		app := filepath.Join(home, ".var", "app", p.Flatpak)
		return []string{filepath.Join(app, ".yq2", gamedir), filepath.Join(app, "data", "YamagiQ2", gamedir)}
	case config.Slug(p.Name) == "yamagi-quake-ii":
		return []string{filepath.Join(savesync.YamagiHome(home), gamedir)}
	case config.Slug(p.Name) == "q2pro":
		return []string{filepath.Join(home, ".q2pro", gamedir), gd}
	}
	return []string{gd}
}

// newest finds the config p changed last, among the base game and the installed mods.
func newest(cfg *config.Config, st *state.State, game string, p quake.Port, home string) (source, error) {
	base := cfg.For(game).BaseDir
	spec := quake.SpecFor(game)
	if spec == nil || base == "" {
		return source{}, ErrNoConfig
	}
	var best source
	look := func(gamedir, title string) {
		for _, d := range folders(p, game, home, filepath.Join(base, gamedir), gamedir) {
			f := filepath.Join(d, configName(p))
			if st, err := os.Stat(f); err == nil && st.Mode().IsRegular() && st.ModTime().After(best.mod) {
				best = source{f, title, st.ModTime()}
			}
		}
	}
	look(spec.BaseFolder, config.GameTitle(game))
	for _, m := range st.Quake {
		if m.GameOf() == game && m.BaseDir == base && m.AddonOf == "" {
			look(m.Gamedir, m.Title)
		}
	}
	if best.path == "" {
		return source{}, ErrNoConfig
	}
	return best, nil
}

// Take keeps the settings p changed last for every mod. It returns the mod they come from.
func Take(cfg *config.Config, st *state.State, game string, p quake.Port, home string) (from string, err error) {
	src, err := newest(cfg, st, game, p, home)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(src.path)
	if err != nil {
		return "", err
	}
	lines := Filter(string(b))
	if len(lines) == 0 {
		return "", ErrNoConfig
	}
	text := fmt.Sprintf("// %s settings for every mod, kept by FPS Bridge\n// from: %s, %s\n%s\n", p.Name, src.title,
		time.Now().Format("2 Jan 2006 15:04"), strings.Join(lines, "\n"))
	dir := Dir(config.Slug(p.Name))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return src.title, fsutil.WriteFileAtomic(filepath.Join(dir, FileName), []byte(text), 0o644)
}

// Drop stops using the kept settings, on every device: the file stays, empty, because the server
// never deletes one.
func Drop(p quake.Port) error {
	f := filepath.Join(Dir(config.Slug(p.Name)), FileName)
	if _, err := os.Stat(f); err != nil {
		return nil
	}
	return fsutil.WriteFileAtomic(f, []byte("// none\n"), 0o644)
}

// Kept says where the kept settings of p come from ("NailBomb, 22 Dec 2026 15:23"); ok is false
// when there are none.
func Kept(p quake.Port) (from string, ok bool) {
	b, err := os.ReadFile(filepath.Join(Dir(config.Slug(p.Name)), FileName))
	if err != nil || len(Filter(string(b))) == 0 {
		return "", false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if s, found := strings.CutPrefix(l, "// from: "); found {
			return strings.TrimSpace(s), true
		}
	}
	return "", true
}

// Apply puts the kept settings of p into a mod's folder, installed by the bridge, and returns the
// arguments that make the port run them; none when there are no kept settings.
func Apply(p quake.Port, modDir string) ([]string, error) {
	target := filepath.Join(modDir, RunFile)
	b, err := os.ReadFile(filepath.Join(Dir(config.Slug(p.Name)), FileName))
	var lines []string
	if err == nil {
		lines = Filter(string(b)) // again: the file may come from another device
	}
	if len(lines) == 0 {
		os.Remove(target)
		return nil, nil
	}
	text := []byte("// Written by FPS Bridge at every start: change settings in the game instead.\n" + strings.Join(lines, "\n") + "\n")
	if old, err := os.ReadFile(target); err != nil || !bytes.Equal(old, text) {
		if err := fsutil.WriteFileAtomic(target, text, 0o644); err != nil {
			return nil, err
		}
	}
	return []string{"+exec", RunFile}, nil
}

var (
	bindLine = regexp.MustCompile(`^(bind|in_bind|bindlist)\s+\S+(\s+\S.*)?$|^unbindall$|^\+(mlook|klook|strafe)$`)
	setLine  = regexp.MustCompile(`^(?:seta?\s+)?([A-Za-z_][A-Za-z0-9_.]*)\s+("[^"]*"|[^\s";]+)\s*$`)

	// perDevice are settings of one screen or machine.
	perDevice = regexp.MustCompile(`(?i)^(vid_|r_mode|r_custom|gl_mode|gl_custom|vk_mode|vk_device|vk_custom|vk_fullscreen|gl_driver|sw_mode|sw_custom|` +
		`r_fullscreen|fullscreen|width$|height$|renderer$|window|al_|s_openal|s_driver|s_sdldriver|snd_device|sound_device|s_device|` +
		`cl_maxfps|vk_msaa|gl_msaa|r_msaa|r_vsync|vk_vsync|gl_swapinterval|gamma_control|joy_device|in_joystickindex)|scale|resolution|display`)
	// notSettings are the game's state, or commands that look like a setting.
	notSettings = regexp.MustCompile(`(?i)^(game|gamedir|basedir|cddir|datadir|map|gamemap|skill|coop|deathmatch|maxclients|maxplayers|timelimit|fraglimit|hostname|` +
		`password|rcon.*|spectator.*|alias|exec|quit|connect|wait|echo|say.*|save|load|killserver|_cl_.*|.*password.*|developer|cheats|sv_cheats|nextserver|paused|` +
		`cfg_.*|startdemos|demos|playdemo|stuffcmds|cmd|bind.*|unbind.*|set|seta|toggle|toggleconsole|writeconfig|saveconfig)$`)
)

// Filter keeps the lines of a config that are the player's settings: key bindings and variables,
// without those of one device and without anything that is not a plain setting.
func Filter(text string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "//") || len(l) > 512 {
			continue
		}
		if bindLine.MatchString(l) {
			out = append(out, l)
			continue
		}
		m := setLine.FindStringSubmatch(l)
		if m == nil || perDevice.MatchString(m[1]) || notSettings.MatchString(m[1]) {
			continue
		}
		out = append(out, l)
	}
	return out
}
