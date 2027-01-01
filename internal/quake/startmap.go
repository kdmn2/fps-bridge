package quake

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
)

// maxEntities bounds the entity text read from one map.
const maxEntities = 4 << 20

// Quake2StartMap finds the first level of a Quake II mod installed in gd, from its loose maps and
// those in its paks: Quake II's "New Game" always starts the original campaign, so a map pack
// without a start map is not reachable from the menu. The first level is the one map that has a
// single-player start of its own and that no other map leads to; coming back from a later level
// names a spawn point ("resist$ps1") and does not count. "" when that is not clear.
// Reading takes a while with big paks, so the answer is kept for as long as the files are the same.
func Quake2StartMap(gd string) string {
	loose, _ := os.ReadDir(filepath.Join(gd, "maps"))
	paks, _ := os.ReadDir(gd)
	var files strings.Builder
	for _, e := range append(slices.Clone(paks), loose...) {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".pak", ".bsp":
			if i, err := e.Info(); err == nil {
				fmt.Fprintln(&files, e.Name(), i.Size(), i.ModTime().UnixNano())
			}
		}
	}
	startMu.Lock()
	defer startMu.Unlock()
	if s, ok := startSeen[gd]; ok && s.files == files.String() {
		return s.start
	}
	s := startMap(gd, loose, paks)
	startSeen[gd] = seenStart{files.String(), s}
	return s
}

type seenStart struct{ files, start string }

var (
	startMu   sync.Mutex
	startSeen = map[string]seenStart{} // by mod folder
)

func startMap(gd string, loose, paks []os.DirEntry) string {
	maps := map[string]string{} // name -> entity text
	for _, e := range paks {    // in name order, later paks win as in the game
		if strings.EqualFold(filepath.Ext(e.Name()), ".pak") {
			readPakMaps(filepath.Join(gd, e.Name()), maps)
		}
	}
	for _, e := range loose {
		if n, ok := mapName("maps/" + e.Name()); ok {
			if f, err := os.Open(filepath.Join(gd, "maps", e.Name())); err == nil {
				if st, err := f.Stat(); err == nil {
					maps[n] = bspEntities(io.NewSectionReader(f, 0, st.Size()))
				}
				f.Close()
			}
		}
	}
	return firstLevel(maps)
}

// mapName is the map a file is ("maps/slot1.bsp" -> slot1); maps in subfolders and names that are
// not plain (they go on a command line) are not taken.
func mapName(file string) (string, bool) {
	file = strings.ToLower(strings.ReplaceAll(file, `\`, "/"))
	n, ok := strings.CutSuffix(strings.TrimPrefix(file, "maps/"), ".bsp")
	return n, ok && path.Dir(file) == "maps" && plainMap.MatchString(n)
}

var plainMap = regexp.MustCompile(`^[a-z0-9_][a-z0-9_.-]*$`)

func readPakMaps(file string, maps map[string]string) {
	f, err := os.Open(file)
	if err != nil {
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return
	}
	var h [12]byte
	if _, err := f.ReadAt(h[:], 0); err != nil || string(h[:4]) != "PACK" {
		return
	}
	off, size := int64(binary.LittleEndian.Uint32(h[4:])), int64(binary.LittleEndian.Uint32(h[8:]))
	if off+size > st.Size() || size > 64*65536 {
		return
	}
	dir := make([]byte, size)
	if _, err := f.ReadAt(dir, off); err != nil {
		return
	}
	for ; len(dir) >= 64; dir = dir[64:] {
		name, _, _ := strings.Cut(string(dir[:56]), "\x00")
		n, ok := mapName(name)
		if !ok {
			continue
		}
		o, l := int64(binary.LittleEndian.Uint32(dir[56:])), int64(binary.LittleEndian.Uint32(dir[60:]))
		if o+l <= st.Size() {
			maps[n] = bspEntities(io.NewSectionReader(f, o, l))
		}
	}
}

// bspEntities reads a Quake II map's entity text (its first lump), "" when it is not one.
func bspEntities(r *io.SectionReader) string {
	var h [16]byte
	if _, err := r.ReadAt(h[:], 0); err != nil || string(h[1:4]) != "BSP" {
		return ""
	}
	off, size := int64(binary.LittleEndian.Uint32(h[8:])), int64(binary.LittleEndian.Uint32(h[12:]))
	if size > maxEntities || off+size > r.Size() {
		return ""
	}
	b := make([]byte, size)
	if _, err := r.ReadAt(b, off); err != nil {
		return ""
	}
	return string(b)
}

var (
	entityBlock = regexp.MustCompile(`\{[^{}]*\}`)
	entityKey   = regexp.MustCompile(`"([^"]*)"\s+"([^"]*)"`)
)

func firstLevel(maps map[string]string) string {
	if len(maps) == 1 {
		for n := range maps {
			return n
		}
	}
	reached := map[string]bool{}
	var starts []string
	for name, text := range maps {
		start := false
		for _, block := range entityBlock.FindAllString(text, -1) {
			e := map[string]string{}
			for _, kv := range entityKey.FindAllStringSubmatch(block, -1) {
				e[strings.ToLower(kv[1])] = kv[2]
			}
			switch strings.ToLower(e["classname"]) {
			case "info_player_start":
				start = start || e["targetname"] == ""
			case "target_changelevel":
				// "*unit2.cin+base2$start": end of a unit, a film, then the map and its spawn point.
				to := strings.ToLower(e["map"])
				to = strings.TrimPrefix(to[strings.LastIndex(to, "+")+1:], "*")
				if !strings.Contains(to, "$") && to != name {
					reached[to] = true
				}
			}
		}
		if start {
			starts = append(starts, name)
		}
	}
	var first []string
	for _, n := range starts {
		if !reached[n] {
			first = append(first, n)
		}
	}
	sort.Strings(first)
	if len(first) == 1 {
		return first[0]
	}
	return ""
}
