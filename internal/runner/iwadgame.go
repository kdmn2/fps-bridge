package runner

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Which game an IWAD is, and which ports play it. Every port plays Doom; Heretic, Hexen and Strife
// are games of their own that started on Doom's engine, and a few newer games need ZDoom.

// The engines a game can need.
const (
	EngineHeretic = "heretic"
	EngineHexen   = "hexen"
	EngineStrife  = "strife"
	engineZDoom   = "zdoom" // Doom's game, but made for ZDoom and its descendants
	engineDeh     = "deh"   // Doom's game changed by a patch, which most ports know
)

// IWADGame is a game as the bridge tells it from its IWAD. The zero value is Doom, or a game it does
// not know: every port may try.
type IWADGame struct{ Title, Engine string }

var iwadGames = []struct {
	IWADGame
	lumps []string // an IWAD with all of these
	names []string // or a file of this name
}{
	{IWADGame{"REKKR", engineDeh}, nil, []string{"rekkrsa", "rekkrsl"}},
	{IWADGame{"Chex Quest 3", engineDeh}, nil, []string{"chex3v", "chex3d2"}},
	{IWADGame{"Rise of the Wool Ball", engineZDoom}, []string{"B3DED", "NUCLSKYM", "MEOWZEKI"}, nil},
	{IWADGame{"Delaweare", engineZDoom}, []string{"ROVEA0", "GRLURD01", "SQOUI01"}, nil},
	{IWADGame{"Harmony", engineZDoom}, []string{"MAP01", "0HAWK01", "0CARA3"}, nil},
	{IWADGame{"HacX 2.0", engineZDoom}, []string{"MAP01", "HACX-E"}, nil},
	{IWADGame{"HacX", engineDeh}, []string{"MAP01", "HACX-R"}, nil},
	{IWADGame{"Action Doom 2", engineZDoom}, []string{"MAP01", "AD2LIB"}, nil},
	{IWADGame{"Chex Quest 3", engineZDoom}, []string{"E1M1", "CYCLA1", "FLMBA1", "MAPINFO"}, nil},
	{IWADGame{"Chex Quest", engineDeh}, []string{"E1M1", "E4M1", "W94_1", "POSSH0M0"}, nil},
	{IWADGame{"Strife: Veteran Edition", EngineStrife}, []string{"MAP35", "I_RELB", "FXAA_F"}, nil},
	{IWADGame{"Strife", EngineStrife}, []string{"MAP33", "ENDSTRF"}, nil},
	{IWADGame{"Hexen", EngineHexen}, []string{"TITLE", "MAP01", "WINNOWR"}, nil},
	{IWADGame{"Deathkings of the Dark Citadel", EngineHexen}, []string{"TITLE", "MAP60", "CLUS1MSG"}, nil}, // after Hexen: the 2025 hexen.wad has these names too
	{IWADGame{"Blasphemer", EngineHeretic}, []string{"E1M1", "TITLE", "BLASPHEM"}, nil},
	{IWADGame{"Heretic", EngineHeretic}, []string{"E1M1", "TITLE", "MUS_E1M1"}, nil},
}

type seenIWAD struct {
	size int64
	at   time.Time
	game IWADGame
}

var seenIWADs = map[string]seenIWAD{}
var seenIWADMu sync.Mutex

// GameOfIWAD tells an IWAD's game from its table of contents, read once per file.
func GameOfIWAD(file string) IWADGame {
	st, err := os.Stat(file)
	if err != nil {
		return IWADGame{}
	}
	seenIWADMu.Lock()
	defer seenIWADMu.Unlock()
	if s, ok := seenIWADs[file]; ok && s.size == st.Size() && s.at.Equal(st.ModTime()) {
		return s.game
	}
	g := gameOfIWAD(file, st.Size())
	seenIWADs[file] = seenIWAD{st.Size(), st.ModTime(), g}
	return g
}

func gameOfIWAD(file string, size int64) IWADGame {
	ext := strings.ToLower(filepath.Ext(file))
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(file)), ext)
	if ext != ".wad" && ext != ".iwad" { // a PK3 or PK7 with a whole game
		return IWADGame{base, engineZDoom}
	}
	f, err := os.Open(file)
	if err != nil {
		return IWADGame{}
	}
	defer f.Close()
	dir := wadDir(f, size)
	lumps := map[string]bool{}
	for ; len(dir) >= 16; dir = dir[16:] {
		lumps[strings.ToUpper(strings.TrimRight(string(dir[8:16]), "\x00"))] = true
	}
	for _, g := range iwadGames {
		for _, n := range g.names {
			if n == base {
				return g.IWADGame
			}
		}
		all := len(g.lumps) > 0
		for _, l := range g.lumps {
			all = all && lumps[l]
		}
		if all {
			return g.IWADGame
		}
	}
	return IWADGame{}
}

// OwnGame reports a game with an engine of its own, which a port without it cannot even start.
func (g IWADGame) OwnGame() bool {
	return g.Engine == EngineHeretic || g.Engine == EngineHexen || g.Engine == EngineStrife
}

// Needs is the title of the game whose IWAD this one needs besides its own, "" for a whole game.
func (g IWADGame) Needs() string {
	switch g.Title {
	case "Deathkings of the Dark Citadel":
		return "Hexen"
	case "Strife: Veteran Edition":
		return "Strife"
	}
	return ""
}

// Plays reports whether a port plays the game.
func (g IWADGame) Plays(port, family string) bool {
	if g.Engine == "" || strings.EqualFold(family, "ZDoom") {
		return true
	}
	port = strings.ToLower(port)
	switch g.Engine {
	case EngineHeretic:
		return isDSDA(port) || port == "eternity"
	case EngineHexen:
		return isDSDA(port)
	case engineDeh:
		return !IsHelion(port)
	}
	return false
}

// isDSDA reports DSDA-Doom and the port made from it, the only ones outside ZDoom's family with
// both Heretic and Hexen.
func isDSDA(port string) bool {
	port = strings.ToLower(port)
	return port == "dsda-doom" || port == "nyan-doom"
}

// GameArgs are what a port has to be told to play the game, when it goes by the IWAD's file name.
func (g IWADGame) GameArgs(port string) []string {
	if isDSDA(port) && (g.Engine == EngineHeretic || g.Engine == EngineHexen) {
		return []string{"-" + g.Engine}
	}
	return nil
}

// Players names ports that play the game, for a message.
func (g IWADGame) Players() string {
	if g.Engine == EngineHeretic || g.Engine == EngineHexen {
		return "UZDoom and DSDA-Doom do"
	}
	return "UZDoom does"
}

// wadDir reads a WAD's table of contents, 16 bytes an entry; nil for no WAD.
func wadDir(r interface {
	ReadAt([]byte, int64) (int, error)
}, size int64) []byte {
	head := make([]byte, 12)
	if _, err := r.ReadAt(head, 0); err != nil || string(head[1:4]) != "WAD" {
		return nil
	}
	n, at := int64(binary.LittleEndian.Uint32(head[4:])), int64(binary.LittleEndian.Uint32(head[8:]))
	if n > 1<<20 || at+16*n > size {
		return nil
	}
	dir := make([]byte, 16*n)
	if _, err := r.ReadAt(dir, at); err != nil {
		return nil
	}
	return dir
}
