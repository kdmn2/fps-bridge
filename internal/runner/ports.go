package runner

import (
	"fps-bridge/internal/fsutil"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// knownPort describes a source port fps-bridge can register in DoomRunnerPlus by itself.
// Entries marked unverified are best guesses for the family name and config folder.
type knownPort struct {
	Name   string         // engine name shown in DoomRunnerPlus
	Family string         // DoomRunnerPlus family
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
	// DoomRunner has no Helion family (its families: ZDoom, ChocolateDoom, PrBoom, MBF, EDGE, KEX),
	// and an unknown one makes couch-doom use Chocolate Doom's "-merge". PrBoom passes "-file".
	// The config folder is an unverified guess.
	// Families as DoomRunner (and couch-doom) know them.
	port("vkdoom", "ZDoom", `vkdoom`, ".config/vkdoom"),
	port("zandronum", "ZDoom", `zandronum`, ".config/zandronum"),
	port("cherry-doom", "MBF", `cherry-doom`, ".local/share/cherry-doom"),
	port("eternity", "MBF", `eternity`, ".local/share/eternity"),
	port("chocolate-doom", "ChocolateDoom", `chocolate-doom`, ".local/share/chocolate-doom"),
	port("crispy-doom", "ChocolateDoom", `crispy-doom`, ".local/share/crispy-doom"),
	port("doomretro", "ChocolateDoom", `doomretro`, ".config/doomretro"),
	port("edge-classic", "EDGE", `edge-classic`, ".local/share/edge-classic"),
	port("helion", "PrBoom", `helion`, ".config/Helion"),
}

// programExt lists the file endings a source port program can have. Folders and file systems
// that mark every file executable (SD cards, exFAT) would otherwise yield false finds such as
// "uzdoom.ini" or "gzdoom.pk3".
var programExt = map[string]bool{"": true, ".appimage": true, ".x86_64": true, ".bin": true, ".sh": true}

func programExtOK(path string) bool {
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

// ScanPorts looks for known source port executables below home and in the PATH directories.
// For each port the first match wins; home locations are tried before PATH.
func ScanPorts(home string, pathDirs []string) []FoundPort {
	found := map[string]FoundPort{}
	consider := func(path string) {
		base := strings.ToLower(filepath.Base(path))
		for _, kp := range knownPorts {
			if _, dup := found[kp.Name]; dup || !kp.File.MatchString(base) {
				continue
			}
			if !programExtOK(path) || ProgramProblem(path) != "" {
				continue
			}
			dir := filepath.Join(home, kp.Dir)
			found[kp.Name] = FoundPort{Name: kp.Name, Family: kp.Family, Path: path, ConfigDir: dir}
		}
	}
	for _, r := range homeRoots {
		fsutil.Walk(filepath.Join(home, r), maxDepth, consider)
	}
	for _, d := range pathDirs {
		if d != "" {
			fsutil.Walk(d, 1, consider)
		}
	}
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
	for _, kp := range knownPorts {
		if kp.File.MatchString(strings.ToLower(name)) {
			return FoundPort{Name: kp.Name, Family: kp.Family, ConfigDir: filepath.Join(home, kp.Dir)}, true
		}
	}
	return FoundPort{}, false
}

// Families are DoomRunner's engine families, which decide the command-line flags used.
var Families = []string{"ZDoom", "PrBoom", "MBF", "ChocolateDoom", "EDGE", "KEX"}

// GuessFamily returns the family of a known port from its program or display name, or "".
func GuessFamily(name string) string {
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)))
	for _, kp := range knownPorts {
		if kp.File.MatchString(base) {
			return kp.Family
		}
	}
	return ""
}

// ConfigDirFor returns where a known port keeps its config below home, or "".
func ConfigDirFor(home, name string) string {
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)))
	for _, kp := range knownPorts {
		if kp.File.MatchString(base) {
			return filepath.Join(home, kp.Dir)
		}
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
