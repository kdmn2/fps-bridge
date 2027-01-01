// Package portlaunch builds the command line that starts a Doom port.
package portlaunch

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"fps-bridge/internal/config"
	"fps-bridge/internal/runner"
)

// Doom is one start of a Doom port.
type Doom struct {
	IWAD    string
	Base    string // the original's IWAD, when IWAD is an add-on that needs it (Game.Needs)
	Game    runner.IWADGame
	Files   []string // in load order; .deh and .bex among them become patches
	SaveDir string   // "" = the port's own
	Extra   []string // for the port itself, last
}

// Command builds it, with the launch settings of cfg and those of the port. Only switches the port
// knows are passed on: Woof and what comes from it (Nugget Doom) refuse to start with any other.
func (d Doom) Command(cfg config.Config, p config.Port) (*exec.Cmd, error) {
	if d.IWAD == "" {
		return nil, errors.New("no IWAD to start with")
	}
	l, helion := cfg.Launch, runner.IsHelion(p.Name)
	zdoom, mbf := strings.EqualFold(p.Family, "ZDoom"), strings.EqualFold(p.Family, "MBF")
	iwad := d.IWAD
	var files, patches []string
	if d.Base != "" && !zdoom { // DSDA-Doom takes Deathkings as a file on top of Hexen
		iwad, files = d.Base, []string{d.IWAD}
	}
	args := append([]string{"-iwad", iwad}, d.Game.GameArgs(p.Name)...)
	for _, f := range d.Files {
		switch strings.ToLower(filepath.Ext(f)) {
		case ".deh", ".bex":
			patches = append(patches, f)
		default:
			files = append(files, f)
		}
	}
	if len(files) > 0 {
		args = append(append(args, "-file"), files...)
	}
	if len(patches) > 0 {
		args = append(append(args, "-deh"), patches...)
	}
	if d.SaveDir != "" {
		name := "-save"
		if zdoom || helion {
			name = "-savedir"
		}
		args = append(args, name, d.SaveDir)
	}
	add := func(on bool, a ...string) {
		if on {
			args = append(args, a...)
		}
	}
	if !helion && !mbf {
		add(l.ResX > 0, "-width", strconv.Itoa(l.ResX))
		add(l.ResY > 0, "-height", strconv.Itoa(l.ResY))
	}
	add(l.PistolStart && !zdoom, "-pistolstart")
	add(l.FastMonsters, "-fast")
	add(l.NoMonsters, "-nomonsters")
	add(l.NoMusic, "-nomusic")
	add(l.Respawn && !helion, "-respawn")
	add(l.NoSFX && !helion, "-nosfx")
	add(l.NoSound && !helion, "-nosound")
	if n, err := strconv.Atoi(strings.TrimSpace(p.Compat)); err == nil && n >= 0 {
		add(zdoom, "+compatmode", strconv.Itoa(n))
		add(!zdoom && !helion && !d.Game.OwnGame(), "-complevel", strconv.Itoa(n))
	}
	add(zdoom && l.PistolStart, "+sv_pistolstart", "1")
	add(zdoom && l.Cheats, "+sv_cheats", "1")
	add(zdoom && l.ShowFPS, "+vid_fps", "1")
	add(zdoom && l.Monitor > 0, "+vid_adapter", strconv.Itoa(l.Monitor))
	args = append(args, d.Extra...)
	args = append(append(args, Words(l.Args)...), Words(p.Args)...)

	words := append(Words(l.Prefix), p.Path)
	cmd := exec.Command(words[0], append(words[1:], args...)...)
	cmd.Dir = filepath.Dir(p.Path)
	env := config.ParseEnv(l.Env)
	for k, v := range config.ParseEnv(p.Env) {
		env[k] = v
	}
	if d.Base != "" && zdoom {
		// ZDoom takes the add-on as the IWAD and looks for the original in its search folders only,
		// not beside it.
		env["DOOMWADDIR"] = filepath.Dir(d.Base)
		cmd.Dir = filepath.Dir(d.Base)
	}
	if len(env) > 0 {
		var set []string
		for k, v := range env {
			set = append(set, k+"="+v)
		}
		sort.Strings(set)
		cmd.Env = append(os.Environ(), set...)
	}
	return cmd, nil
}

// Words splits a command line as typed; quotes hold words with spaces together.
func Words(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	in := false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '"' || r == '\'':
			quote, in = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}
