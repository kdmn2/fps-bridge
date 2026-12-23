package quake

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Spec describes one game installed the "gamedir" way (docs/GAMES.md on the server): Quake,
// Quake II or Half-Life. Mods are unpacked into <base folder>/<gamedir>, beside the base game's
// own folder. The package-level functions (ScanPorts, FindBaseDirs, IsBaseDir, ...) are Quake's.
type Spec struct {
	ID    string // family id: quake, quake2, halflife
	Title string
	// BaseFolder is the base game's folder inside the base folder (id1, baseq2, valve) and
	// IdentFile the file in it that proves an install is there (pak0.pak, halflife.wad).
	BaseFolder string
	IdentFile  string
	// Folders maps base game slugs to their usual folder when the server sends none.
	Folders map[string]string
	ports   []knownPort
	// home lists usual install folders relative to the home folder; steam lists Steam's
	// steamapps/common folder names (and subfolders such as "Quake/rerelease").
	home  []string
	steam []string
	// flatpakSubdirs are folders below a port's Flatpak data folder that may be a base folder.
	flatpakSubdirs []string
	// args builds a port's command line for a launch.
	args func(p Port, l Launch) []string
}

// Specs are the gamedir games this bridge supports, by family id.
var Specs = map[string]*Spec{"quake": &Quake1, "quake2": &Quake2, "halflife": &HalfLife}

// PortName is the name of the known port with a port key (its name in lower-case letters, digits
// and hyphens), the key itself for one this bridge does not know.
func PortName(family, key string) string {
	ports := BuildPorts.ports
	if s := SpecFor(family); s != nil {
		ports = s.ports
	}
	for _, p := range ports {
		if portKey(p.Name) == key {
			return p.Name
		}
	}
	return key
}

// PortNames are the names of the ports the bridge knows for the game.
func (s *Spec) PortNames() []string {
	var out []string
	for _, p := range s.ports {
		out = append(out, p.Name)
	}
	return out
}

var notKey = regexp.MustCompile(`[^a-z0-9]+`)

func portKey(name string) string {
	return strings.Trim(notKey.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// SpecFor returns the spec of a gamedir family, or nil.
func SpecFor(family string) *Spec { return Specs[strings.ToLower(family)] }

// Quake1 is Quake (id1, mission packs hipnotic and rogue).
var Quake1 = Spec{
	ID: "quake", Title: "Quake", BaseFolder: "id1", IdentFile: "pak0.pak",
	Folders: map[string]string{"quake": "id1", "hipnotic": "hipnotic", "rogue": "rogue"},
	ports: []knownPort{
		qport("Ironwail", `ironwail`, "io.github.andrei_drexler.ironwail"),
		qport("Quakespasm-Spiked", `quakespasm-spiked|quakespasm_spiked|qss`, ""),
		qport("Quakespasm", `quakespasm`, "io.sourceforge.quakespasm.QuakeSpasm"), // Flatpak ID: guess
		qport("vkQuake", `vkquake`, "io.github.Novum.vkQuake"),
		qport("FTEQW", `fteqw|fteqw64|fteqw-sdl2|fteqw-gl|fteqw-glsdl2`, "info.triptohell.fteqw"), // Flatpak ID: guess
		qport("DarkPlaces", `darkplaces|darkplaces-sdl|darkplaces-glx`, ""),
	},
	home: []string{".ironwail", ".quakespasm", ".vkquake", ".local/share/vkQuake", ".local/share/ironwail",
		"quake", "Quake", "Games/quake", "Games/Quake", "Games/gog/quake", "Games/gog/Quake",
		"Games/Heroic/Quake", "GOG Games/Quake", "Documents/games/quake"},
	steam:          []string{"Quake", "Quake/rerelease"},
	flatpakSubdirs: []string{"", "data", "data/ironwail", "data/vkQuake", ".ironwail", ".quakespasm", ".vkquake"},
	args: func(_ Port, l Launch) []string {
		args := []string{"-basedir", l.BaseDir}
		if l.Gamedir != "" {
			args = append(args, "-game", l.Gamedir)
			if f := (BaseGame{ID: l.BaseGame}).Flag(); f != "" {
				args = append(args, f)
			}
		}
		args = append(args, l.Settings...)
		args = append(args, strings.Fields(l.Extra)...)
		if m := strings.TrimSpace(l.StartMap); m != "" && l.Gamedir != "" {
			args = append(args, "+map", m)
		}
		return args
	},
}

var (
	q2Folders = map[string]string{"quake2": "baseq2", "q2xatrix": "xatrix", "q2rogue": "rogue"}
	hlFolders = map[string]string{"halflife": "valve", "opfor": "gearbox", "bshift": "bshift"}
)

// Quake2 is Quake II (baseq2, mission packs xatrix and rogue). Yamagi Quake II is preferred: it
// is the most actively developed port and runs the original game code and the mission packs.
var Quake2 = Spec{
	ID: "quake2", Title: "Quake II", BaseFolder: "baseq2", IdentFile: "pak0.pak",
	Folders: q2Folders,
	ports: []knownPort{
		qport("Yamagi Quake II", `yquake2|quake2|yamagi[-_. ]?quake[-_. ]?(2|ii)`, "org.yamagi.YamagiQ2"),
		qport("Q2PRO", `q2pro`, ""),
		qport("KMQuake2", `kmquake2|kmq2`, ""),
		qport(VkQuake2, `vkquake2`, ""), // also a program named quake2: see portName
	},
	home: []string{".yq2", "quake2", "Quake2", "Quake 2", "Games/quake2", "Games/Quake2", "Games/Quake 2",
		"Games/gog/quake2", "GOG Games/Quake II", "Documents/games/quake2"},
	steam:          []string{"Quake 2", "Quake 2/rerelease"},
	flatpakSubdirs: []string{"", "data", ".yq2"},
	args: func(p Port, l Launch) []string {
		var args []string
		if p.IsVkQuake2() {
			args = vkQuake2Args(p, l.BaseDir)
		} else if strings.HasPrefix(strings.ToLower(p.Name), "yamagi") {
			args = append(args, "-datadir", l.BaseDir)
		} else {
			args = append(args, "+set", "basedir", l.BaseDir)
		}
		game := l.Gamedir
		if game == "" {
			// No mod: a mission pack runs from its own folder.
			if f := q2Folders[l.BaseGame]; f != "" && f != "baseq2" {
				game = f
			}
		}
		if game != "" {
			args = append(args, "+set", "game", game)
		}
		args = append(args, l.Settings...)
		args = append(args, strings.Fields(l.Extra)...)
		if m := strings.TrimSpace(l.StartMap); m != "" && l.Gamedir != "" {
			args = append(args, "+map", m)
		}
		return args
	},
}

// HalfLife is Half-Life (valve, expansions gearbox and bshift). Steam's native Linux build is
// started through Steam (steam -applaunch 70); Xash3D FWGS runs from the game folder.
var HalfLife = Spec{
	ID: "halflife", Title: "Half-Life", BaseFolder: "valve", IdentFile: "halflife.wad",
	Folders: hlFolders,
	ports: []knownPort{
		{Name: SteamHalfLife}, // added by FindPorts when Steam and the game are present
		qport("Xash3D FWGS", `xash3d|xash3d-fwgs|xash`, "su.xash.Engine"), // Flatpak ID: guess
	},
	home:  []string{"Games/Half-Life", "Games/half-life", "Half-Life", "GOG Games/Half-Life", ".xash3d"},
	steam: []string{"Half-Life"},
	args: func(p Port, l Launch) []string {
		var args []string
		if p.Name == SteamHalfLife {
			args = append(args, "-applaunch", "70")
		}
		game := l.Gamedir
		if game == "" {
			if f := hlFolders[l.BaseGame]; f != "" && f != "valve" {
				game = f
			}
		}
		if game != "" {
			args = append(args, "-game", game)
		}
		args = append(args, l.Settings...)
		args = append(args, strings.Fields(l.Extra)...)
		if m := strings.TrimSpace(l.StartMap); m != "" && l.Gamedir != "" {
			args = append(args, "+map", m)
		}
		return args
	},
}

// SteamHalfLife is the port entry for Half-Life run through Steam.
const SteamHalfLife = "Half-Life (Steam)"

// steamLibraries are the steamapps/common folders below home and on SD cards.
func steamLibraries(home string) []string {
	out := []string{
		filepath.Join(home, ".local/share/Steam/steamapps/common"),
		filepath.Join(home, ".steam/steam/steamapps/common"),
		filepath.Join(home, ".var/app/com.valvesoftware.Steam/.local/share/Steam/steamapps/common"),
	}
	for _, pat := range []string{"/run/media/*/steamapps/common", "/run/media/*/*/steamapps/common"} {
		m, _ := filepath.Glob(pat)
		out = append(out, m...)
	}
	return out
}

// Folder returns the usual folder of a base game slug ("" or the family's own id: the base
// folder, e.g. id1).
func (s *Spec) Folder(slug string) string {
	slug = strings.ToLower(slug)
	if f, ok := s.Folders[slug]; ok {
		return f
	}
	if slug == "" || slug == s.ID {
		return s.BaseFolder
	}
	return slug
}

// Reserved lists the base game folders of this game, which a mod may never use.
func (s *Spec) Reserved() []string {
	var out []string
	for _, f := range s.Folders {
		out = append(out, f)
	}
	if s.ID == "halflife" {
		out = append(out, "valve_hd", "valve_addon", "valve_downloads", "platform", "reslists")
	}
	return out
}

// BuildPorts lists the Build engine ports (package build has the rest of Build's support). Order
// is the overall preference; each base game has its own order in package build.
var BuildPorts = Spec{
	ID: "build", Title: "Build",
	ports: []knownPort{
		qport("EDuke32", `eduke32`, "com.eduke32.EDuke32"), // Flatpak ID: guess
		qport("Raze", `raze`, "org.zdoom.Raze"),
		qport("NBlood", `nblood`, ""),
		qport("Notblood", `notblood`, ""),
		qport("VoidSW", `voidsw`, ""),
		qport("Rednukem", `rednukem`, ""),
	},
}

// SteamLibraries are the steamapps/common folders below home and on SD cards.
func SteamLibraries(home string) []string { return steamLibraries(home) }
