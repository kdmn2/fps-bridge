package quake

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
)

// Launch is what starting one installed mod needs.
type Launch struct {
	Spec     *Spec // nil = Quake
	BaseDir  string
	Gamedir  string
	BaseGame string // base game slug: quake, hipnotic, rogue
	StartMap string
	Extra    string   // extra arguments, split on spaces
	Settings []string // arguments that run the player's settings for every mod, before Extra
	LinkDir  string   // folder of the bridge's own for vkQuake2's AppImage (see linkVkQuake2)
}

func (l Launch) spec() *Spec {
	if l.Spec == nil {
		return &Quake1
	}
	return l.Spec
}

// Args builds a Quake port's command line: -basedir, -game, the mission pack switch, the extra
// arguments, then +map. Without a gamedir the port starts plain Quake.
func (l Launch) Args() []string { return l.ArgsFor(Port{}) }

// ArgsFor builds port's command line for the launch's game.
func (l Launch) ArgsFor(p Port) []string { return l.spec().args(p, l) }

// Command returns the command that starts the mod with port. A Flatpak is given access to the
// base folder, which is usually outside its sandbox.
func (l Launch) Command(p Port) (*exec.Cmd, error) {
	if l.BaseDir == "" {
		return nil, errors.New("no " + l.spec().Title + " base folder set")
	}
	if p.Flatpak != "" {
		args := append([]string{"run", "--filesystem=" + l.BaseDir, p.Flatpak}, l.ArgsFor(p)...)
		return exec.Command("flatpak", args...), nil
	}
	if prob := p.Problem(); prob != "" {
		return nil, errors.New(p.Name + ": " + prob)
	}
	if l.spec().ID == "halflife" {
		if err := XashMismatch(p, l.BaseDir, l.Gamedir, hlFolders[l.BaseGame]); err != nil {
			return nil, err
		}
	}
	links := l.linksVkQuake2(p)
	if links { // before the arguments, which hold the way from there to the base folder
		if err := linkVkQuake2(l.LinkDir, l.BaseDir); err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
	}
	cmd := exec.Command(p.Path, l.ArgsFor(p)...)
	cmd.Dir = l.BaseDir
	if links {
		cmd.Env = append(os.Environ(), "VKQUAKE2_DATA="+l.LinkDir)
	}
	if l.spec().ID == "halflife" && p.Name != SteamHalfLife {
		cmd.Env = append(os.Environ(), "XASH3D_BASEDIR="+l.BaseDir) // Xash3D reads the game folder from here
	}
	return cmd, nil
}
