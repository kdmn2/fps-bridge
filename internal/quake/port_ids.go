package quake

import (
	"path/filepath"
	"strings"
)

// IronwailFlatpak is Ironwail's Flatpak application ID.
const IronwailFlatpak = "io.github.andrei_drexler.ironwail"

// IronwailUserDirs are the folders where Ironwail may keep a gamedir's saves and config.cfg
// instead of the gamedir itself: ~/.ironwail/<gamedir>, and the Flatpak's copy of that folder
// (~/.var/app/<id>/.ironwail/<gamedir>, a guess at where the sandbox keeps ~/.ironwail).
func IronwailUserDirs(home, gamedir string) []string {
	return []string{
		filepath.Join(home, ".ironwail", gamedir),
		filepath.Join(home, ".var", "app", IronwailFlatpak, ".ironwail", gamedir),
		filepath.Join(home, ".var", "app", IronwailFlatpak, "data", "ironwail", gamedir),
	}
}

// IsIronwail reports whether p is Ironwail.
func (p Port) IsIronwail() bool {
	return p.Flatpak == IronwailFlatpak || strings.EqualFold(p.Name, "Ironwail")
}

// Matches reports whether id names this port: its label, name, Flatpak ID, program path or
// program file name, ignoring case.
func (p Port) Matches(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	for _, s := range []string{p.Label(), p.Name, p.Flatpak, p.Path, filepath.Base(p.Path)} {
		if s != "" && s != "." && strings.EqualFold(s, id) {
			return true
		}
	}
	return false
}
