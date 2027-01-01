// Package runner knows Doom's source ports: how to find them, which games and maps each plays.
package runner

import (
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"fps-bridge/internal/fsutil"
)

// knownPort describes a source port the bridge finds by itself.
type knownPort struct {
	Name   string         // as the configuration has it
	Family string         // decides the command line (Families)
	File   *regexp.Regexp // matches an executable's lower-cased file name
	Dir    string         // config and data directory, relative to $HOME
}

func port(name, family, filePattern, dir string) knownPort {
	return knownPort{name, family, regexp.MustCompile(`^(` + filePattern + `)([-_.]?v?[0-9][-_.0-9a-z]*)?(\.appimage)?$`), dir}
}

var knownPorts = []knownPort{
	port("uzdoom", "ZDoom", `uzdoom`, ".config/uzdoom"),
	port("gzdoom", "ZDoom", `gzdoom`, ".config/gzdoom"),
	port("lzdoom", "ZDoom", `lzdoom`, ".config/lzdoom"),
	port("dsda-doom", "PrBoom", `dsda-doom`, ".dsda-doom"),
	port("nyan-doom", "PrBoom", `nyan-doom`, ".nyan-doom"),
	port("prboom-plus", "PrBoom", `prboom-plus`, ".prboom-plus"),
	port("woof-doom", "MBF", `woof|woof-doom`, ".local/share/woof-doom"),
	port("nugget-doom", "MBF", `nugget-doom`, ".local/share/nugget-doom"),
	port("vkdoom", "ZDoom", `vkdoom`, ".config/vkdoom"),
	port("zandronum", "ZDoom", `zandronum`, ".config/zandronum"),
	port("cherry-doom", "MBF", `cherry-doom`, ".local/share/cherry-doom"),
	port("eternity", "MBF", `eternity`, ".local/share/eternity"),
	port("chocolate-doom", "ChocolateDoom", `chocolate-doom`, ".local/share/chocolate-doom"),
	port("crispy-doom", "ChocolateDoom", `crispy-doom`, ".local/share/crispy-doom"),
	port("doomretro", "ChocolateDoom", `doomretro`, ".config/doomretro"),
	port("edge-classic", "EDGE", `edge-classic`, ".local/share/edge-classic"),
	// Not of that family: its own command line is asked for by name (IsHelion).
	port("helion", "PrBoom", `helion`, ".config/Helion"),
}

// programExt lists the file endings a source port program can have. Folders and file systems
// that mark every file executable (SD cards, exFAT) would otherwise yield false finds such as
// "uzdoom.ini" or "gzdoom.pk3".
var programExt = map[string]bool{"": true, ".appimage": true, ".x86_64": true, ".bin": true, ".sh": true}

// ProgramExtOK reports whether a file can be a program by its ending.
func ProgramExtOK(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	if programExt[ext] {
		return true
	}
	_, err := strconv.Atoi(strings.TrimPrefix(ext, ".")) // a version such as woof-14.0
	return err == nil && ext != ""
}

// FoundPort is a source port executable found on disk.
type FoundPort struct{ Name, Family, Path, ConfigDir string }

// scan roots under $HOME (searched a few levels deep) and plain PATH directories.
var homeRoots = []string{fsutil.PortsFolder, "Apps", "Applications", "Games", "Documents/games", "Downloads", ".local/bin", ".local/share/applications"}

const maxDepth = 3

// WalkPrograms calls fn for every file where a source port may be: in the usual folders below home,
// then in the PATH directories.
func WalkPrograms(home string, pathDirs []string, fn func(path string)) {
	for _, r := range homeRoots {
		fsutil.Walk(filepath.Join(home, r), maxDepth, fn)
	}
	for _, d := range pathDirs {
		if d != "" {
			fsutil.Walk(d, 1, fn)
		}
	}
}

// known is the port that a lower-cased program name is, nil for none.
func known(name string) *knownPort {
	for i := range knownPorts {
		if knownPorts[i].File.MatchString(name) {
			return &knownPorts[i]
		}
	}
	return nil
}

// ScanPorts looks for known source port executables below home and in the PATH directories.
// For each port the first match wins; home locations are tried before PATH.
func ScanPorts(home string, pathDirs []string) []FoundPort {
	found := map[string]FoundPort{}
	consider := func(path string) {
		kp := known(strings.ToLower(filepath.Base(path)))
		if kp == nil {
			return
		}
		if _, dup := found[kp.Name]; dup || !ProgramExtOK(path) || ProgramProblem(path) != "" {
			return
		}
		found[kp.Name] = FoundPort{Name: kp.Name, Family: kp.Family, Path: path, ConfigDir: filepath.Join(home, kp.Dir)}
	}
	WalkPrograms(home, pathDirs, consider)
	out := make([]FoundPort, 0, len(found))
	for _, f := range found {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// titles are the names of the known ports as their makers write them. Each has the port's key: its
// name in lower-case letters, digits and hyphens is the one in knownPorts.
var titles = map[string]string{
	"uzdoom": "UZDoom", "gzdoom": "GZDoom", "lzdoom": "LZDoom", "vkdoom": "VKDoom", "zandronum": "Zandronum",
	"nugget-doom": "Nugget Doom", "woof-doom": "Woof! Doom", "cherry-doom": "Cherry Doom", "eternity": "Eternity",
	"dsda-doom": "DSDA-Doom", "nyan-doom": "Nyan Doom", "prboom-plus": "PrBoom-plus", "helion": "Helion",
	"chocolate-doom": "Chocolate Doom", "crispy-doom": "Crispy Doom", "doomretro": "DoomRetro", "edge-classic": "EDGE-Classic",
}

// Title is a port's name for people, or the name itself.
func Title(name string) string {
	if t, ok := titles[strings.ToLower(name)]; ok {
		return t
	}
	return name
}

// Rank orders the ports as the bridge chooses among them: the ones it has settings for first.
func Rank(name string) int {
	order := []string{"uzdoom", "nugget-doom", "helion", "gzdoom", "woof-doom", "dsda-doom"}
	for i, n := range order {
		if strings.EqualFold(n, name) {
			return i
		}
	}
	return len(order)
}

// KnownNames are the names of the ports the bridge can find by itself.
func KnownNames() []string {
	var out []string
	for _, kp := range knownPorts {
		out = append(out, kp.Name)
	}
	return out
}

// KnownPort is the Doom port that a program called name is; ok is false for none.
func KnownPort(home, name string) (p FoundPort, ok bool) {
	if kp := known(strings.ToLower(name)); kp != nil {
		return FoundPort{Name: kp.Name, Family: kp.Family, ConfigDir: filepath.Join(home, kp.Dir)}, true
	}
	return FoundPort{}, false
}

// stem is a program's lower-cased name without its ending.
func stem(name string) string {
	return strings.ToLower(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)))
}

// Families are the kinds of ports, which decide the command-line flags used.
var Families = []string{"ZDoom", "PrBoom", "MBF", "ChocolateDoom", "EDGE", "KEX"}

// GuessFamily returns the family of a known port from its program or display name, or "".
func GuessFamily(name string) string {
	if kp := known(stem(name)); kp != nil {
		return kp.Family
	}
	return ""
}

// ConfigDirFor returns where a known port keeps its config below home, or "".
func ConfigDirFor(home, name string) string {
	if kp := known(stem(name)); kp != nil {
		return filepath.Join(home, kp.Dir)
	}
	return ""
}

// SettingsDir is the folder a port really uses when its settings are said to be in dir. Helion's is
// ~/.config/Helion, unless there is a ~/.config/helion from its older versions; making that one would
// hide the player's settings from it.
func SettingsDir(dir string) string {
	if !strings.EqualFold(filepath.Base(dir), "helion") {
		return dir
	}
	old := filepath.Join(filepath.Dir(dir), "helion")
	if _, err := os.Stat(old); err == nil {
		return old
	}
	return filepath.Join(filepath.Dir(dir), "Helion")
}

// ProgramProblem says why the program at path cannot be started as a source port, or "" if it can.
func ProgramProblem(path string) string {
	if path == "" {
		return "no program set"
	}
	info, err := os.Stat(path) // follows symlinks, so a dangling link is "not found"
	switch {
	case err != nil:
		return "not found at " + path
	case info.IsDir():
		return path + " is a folder, not a program"
	case !info.Mode().IsRegular():
		return path + " is not a program"
	case info.Mode().Perm()&0o111 == 0:
		return path + " is not executable"
	}
	return ""
}

// IsHelion reports whether a port name is Helion, whose command line differs from every family: it
// knows -iwad -file -deh -config -savedir -warp -skill +map -nomonsters -fast -nomusic -pistolstart
// -loadgame +complevel and little else, and treats unknown switches as values.
func IsHelion(port string) bool { return strings.Contains(strings.ToLower(port), "helion") }

// EngineID is the id older bridges gave a port of this name; a configuration may still name one.
func EngineID(name string) string {
	sum := sha1.Sum([]byte(strings.ToLower(name)))
	return strings.ToUpper(hex.EncodeToString(sum[:4]))
}

// ListIWADs are the files in an IWAD folder that can be one.
func ListIWADs(dir string) []string {
	var out []string
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".wad", ".iwad", ".pk3", ".ipk3", ".pk7", ".ipk7":
			if !e.IsDir() {
				out = append(out, filepath.Join(dir, e.Name()))
			}
		}
	}
	return out
}
