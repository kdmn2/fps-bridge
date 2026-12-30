// Package quake finds Quake source ports and Quake base folders on this device, finds the base
// game a mod needs, and builds the command line that starts a mod.
package quake

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/runner"
)

// knownPort describes a Quake source port the bridge can find by itself. Flatpak IDs marked
// "guess" in the table were not checked against Flathub.
type knownPort struct {
	Name    string
	File    *regexp.Regexp // matches an executable's lower-cased file name
	Flatpak string         // Flatpak application ID, "" if none is known
}

func qport(name, filePattern, flatpak string) knownPort {
	return knownPort{name, regexp.MustCompile(`^(` + filePattern + `)([-_.]?v?[0-9][-_.0-9a-z]*)?([-_.](anylinux|linux64|linux|x86_64|amd64|x64|64|i386|i686))*(\.appimage|\.x86_64)?$`), flatpak}
}

// Port is a Quake source port: a program, or a Flatpak run through the flatpak command.
type Port struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`    // program; empty for a Flatpak
	Flatpak string `json:"flatpak,omitempty"` // Flatpak application ID
	Gyro    bool   `json:"gyro,omitempty"`    // give it the built-in controls' gyro while it runs (package gyro)
}

// Label is how the port is shown.
func (p Port) Label() string {
	switch {
	case p.Flatpak != "":
		return p.Name + " (Flatpak)"
	case strings.HasSuffix(strings.ToLower(p.Path), ".appimage"):
		return p.Name + " (AppImage)"
	}
	return p.Name
}

// FlatpakRoots are the system and user Flatpak installations.
func FlatpakRoots(home string) []string {
	return []string{"/var/lib/flatpak/app", filepath.Join(home, ".local/share/flatpak/app")}
}

var homeRoots = []string{fsutil.PortsFolder, "Apps", "Applications", "Games", "Documents/games", "Downloads", ".local/bin"}

const maxDepth = 3

// ScanPorts looks for Quake ports (see Spec.ScanPorts).
func ScanPorts(home string, pathDirs, flatpakRoots []string) []Port {
	return Quake1.ScanPorts(home, pathDirs, flatpakRoots)
}

// ScanPorts looks for the game's ports: programs and AppImages below home's usual folders and in
// the PATH directories, and Flatpaks in flatpakRoots. The first match of each kind wins.
func (s *Spec) ScanPorts(home string, pathDirs, flatpakRoots []string) []Port {
	found := map[string]Port{}
	consider := func(p string) {
		name := s.portName(p)
		was, dup := found[name]
		if name == "" || dup && !(s.ID == "halflife" && xashAppImage64(was)) {
			return
		}
		if !programExtOK(strings.ToLower(filepath.Base(p))) || runner.ProgramProblem(p) != "" {
			return
		}
		if yes, ok := is64Bit(p); dup && (yes || !ok) {
			return // only a 32-bit Xash3D is better than the one found: it runs Steam's Half-Life
		}
		found[name] = Port{Name: name, Path: p}
	}
	for _, r := range homeRoots {
		fsutil.Walk(filepath.Join(home, r), maxDepth, consider)
	}
	for _, d := range pathDirs {
		if d != "" {
			fsutil.Walk(d, 1, consider)
		}
	}
	var out []Port
	if s.ID == "halflife" {
		// Steam's own Half-Life, started through the steam command.
		for _, d := range pathDirs {
			if st := filepath.Join(d, "steam"); d != "" && runner.ProgramProblem(st) == "" {
				out = append(out, Port{Name: SteamHalfLife, Path: st})
				break
			}
		}
	}
	for _, kp := range s.ports {
		if p, ok := found[kp.Name]; ok {
			out = append(out, p)
		}
	}
	for _, kp := range s.ports {
		if kp.Flatpak == "" {
			continue
		}
		for _, r := range flatpakRoots {
			if fsutil.Exists(filepath.Join(r, kp.Flatpak, "current", "active")) {
				out = append(out, Port{Name: kp.Name, Flatpak: kp.Flatpak})
				break
			}
		}
	}
	return out
}

// portName is the known port the program at p looks like, "" for none.
func (s *Spec) portName(p string) string {
	base := strings.ToLower(filepath.Base(p))
	if s.ID == "quake" && strings.HasPrefix(base, "vkquake2") {
		return "" // a Quake II port, not version 2 of vkQuake
	}
	for _, kp := range s.ports {
		if kp.File != nil && kp.File.MatchString(base) {
			if s.ID == "quake2" && looksLikeVkQuake2(p) {
				return VkQuake2
			}
			return kp.Name
		}
	}
	return ""
}

// KnownPort is the name of the game's port that a program called name is, "" for none.
func (s *Spec) KnownPort(name string) string { return s.portName(name) }

// PortFromPath makes a Quake port of a program chosen by hand (see Spec.PortFromPath).
func PortFromPath(p string) Port { return Quake1.PortFromPath(p) }

// PortFromPath makes a port of a program chosen by hand, named after the known port it looks like.
func (s *Spec) PortFromPath(p string) Port {
	if name := s.portName(p); name != "" {
		return Port{Name: name, Path: p}
	}
	name := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	return Port{Name: name, Path: p}
}

// Problem says why the port cannot be started, or "".
func (p Port) Problem() string {
	if p.Flatpak != "" {
		return ""
	}
	return runner.ProgramProblem(p.Path)
}

// ProcessName is the name the port's process runs under, for "is it running" checks, or "".
func (p Port) ProcessName() string {
	n := ""
	switch {
	case p.Path != "":
		n = strings.ToLower(filepath.Base(p.Path))
	case p.Flatpak != "":
		for _, sp := range []*Spec{&Quake1, &Quake2, &HalfLife, &BuildPorts} {
			for _, kp := range sp.ports {
				if kp.Flatpak == p.Flatpak {
					n = strings.ToLower(kp.Name)
				}
			}
		}
	}
	if p.Name == SteamHalfLife {
		n = "hl_linux" // the game's process, not steam's
	}
	if len(n) > 15 {
		n = n[:15]
	}
	return n
}

// FlatpakDataDirs lists the per-app folders of the known Quake Flatpaks below home.
func FlatpakDataDirs(home string) []string { return Quake1.FlatpakDataDirs(home) }

// FlatpakDataDirs lists the per-app folders of the game's known Flatpaks below home.
func (s *Spec) FlatpakDataDirs(home string) []string {
	var out []string
	for _, kp := range s.ports {
		if kp.Flatpak != "" {
			out = append(out, filepath.Join(home, ".var", "app", kp.Flatpak))
		}
	}
	return out
}

// programExtOK rejects data files that share a port's name (ironwail.cfg, quakespasm.pak) on file
// systems that mark everything executable.
func programExtOK(base string) bool {
	ext := filepath.Ext(base)
	switch ext {
	case "", ".appimage", ".x86_64", ".bin", ".sh":
		return true
	}
	_, err := strconv.Atoi(strings.TrimPrefix(ext, ".")) // a version, as in ironwail-0.8.0
	return err == nil
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}
