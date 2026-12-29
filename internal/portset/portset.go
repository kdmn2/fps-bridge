// Package portset keeps the settings a player wants in every mod of a source port. Quake's family
// of ports has one config per mod folder, so without help each new mod starts with the defaults.
// The bridge takes the settings of the config last changed, keeps them (backed up with this device's
// settings, as defaults.cfg in the port's engine scope), and has the port run them at every start after the
// mod's own config. What belongs to one screen or machine (resolution, scaling, sound device) is
// left out, so the same settings suit a laptop and a handheld.
package portset

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"fps-bridge/internal/config"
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

// newest finds the config p changed last, among the base game and the installed mods.
func newest(cfg *config.Config, st *state.State, game string, p quake.Port, home string) (source, error) {
	base := cfg.For(game).BaseDir
	spec := quake.SpecFor(game)
	if spec == nil || base == "" {
		return source{}, ErrNoConfig
	}
	var best source
	look := func(gamedir, title string) {
		for _, d := range savesync.ConfigFolders(p, game, home, filepath.Join(base, gamedir), gamedir) {
			f := filepath.Join(d, savesync.ConfigName(p))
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

// Apply puts the kept settings of p for the mod in modDir (its folder, installed by the bridge) into
// that folder, for Args to name, and removes them when there are none.
func Apply(p quake.Port, modDir string) error {
	target := filepath.Join(modDir, RunFile)
	ls := plain(p, plan(p, filepath.Base(modDir)))
	if len(ls) == 0 {
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return writeChanged(target, "// Written by FPS Bridge at every start: change settings in the game or in the bridge instead.\n"+strings.Join(ls, "\n")+"\n")
}

var (
	bindLine = regexp.MustCompile(`^(bind|in_bind|bindlist)\s+\S+(\s+\S.*)?$|^unbindall$|^\+(mlook|klook|strafe)$`)
	setLine  = savesync.SetLine

	// notSettings are the game's state, or commands that look like a setting.
	notSettings = regexp.MustCompile(`(?i)^(game|gamedir|basedir|cddir|datadir|map|gamemap|skill|coop|deathmatch|maxclients|maxplayers|timelimit|fraglimit|hostname|` +
		`password|rcon.*|spectator.*|alias|exec|quit|connect|wait|echo|say.*|save|load|killserver|_cl_.*|.*password.*|developer|cheats|sv_cheats|nextserver|paused|` +
		`cfg_.*|saved[1-4]|savedgamecfg|scratch[1-4]|startdemos|demos|playdemo|stuffcmds|cmd|bind.*|unbind.*|set|seta|toggle|toggleconsole|writeconfig|saveconfig)$`)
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
		if m == nil || savesync.PerDevice.MatchString(m[1]) || notSettings.MatchString(m[1]) {
			continue
		}
		out = append(out, l)
	}
	return out
}
