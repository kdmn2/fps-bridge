package runner

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Presets as the bridge wrote them, read back for starting a map without DoomRunner's format.

// PresetFiles returns a preset's IWAD and its files in load order.
func PresetFiles(preset map[string]any) (iwad string, files []string) {
	var maps, mods []string
	add := func(to *[]string, v any) {
		switch v := v.(type) {
		case string:
			*to = append(*to, v)
		case map[string]any:
			if on, ok := v["checked"].(bool); (!ok || on) && str(v, "path") != "" {
				*to = append(*to, str(v, "path"))
			}
		}
	}
	list, _ := preset["selected_mappacks"].([]any)
	for _, v := range list {
		add(&maps, v)
	}
	list, _ = preset["mods"].([]any)
	for _, v := range list {
		add(&mods, v)
	}
	if after, _ := preset["load_maps_after_mods"].(bool); after {
		return str(preset, "selected_IWAD"), append(mods, maps...)
	}
	return str(preset, "selected_IWAD"), append(maps, mods...)
}

// PresetName is a preset's title.
func PresetName(preset map[string]any) string { return str(preset, "name") }

type seenFile struct {
	size  int64
	at    time.Time
	needs bool
}

var (
	seenMu sync.Mutex
	seen   = map[string]seenFile{}

	seenHexen = map[string]seenFile{}

	otherNamespace = regexp.MustCompile(`(?i)namespace\s*=\s*"(zdoom|zdoomtranslated|hexen|vavoom|eternity)"`)
	hexenNamespace = regexp.MustCompile(`(?i)namespace\s*=\s*"hexen"`)
)

// NeedsZDoom reports whether a map's files use what only ZDoom and its descendants have: ZScript,
// DECORATE without a DeHackEd patch for the other ports, scripts of a map, or its own map format.
// Only tables of contents are read, and each file once. engine is the game's (IWADGame): scripts are
// a part of Hexen itself.
func NeedsZDoom(files []string, engine string) bool {
	hexen := engine == EngineHexen
	seen := seen
	if hexen {
		seen = seenHexen
	}
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		seenMu.Lock()
		s, ok := seen[f]
		seenMu.Unlock()
		if !ok || s.size != st.Size() || !s.at.Equal(st.ModTime()) {
			s = seenFile{st.Size(), st.ModTime(), needsZDoom(f, st.Size(), hexen)}
			seenMu.Lock()
			seen[f] = s
			seenMu.Unlock()
		}
		if s.needs {
			return true
		}
	}
	return false
}

func needsZDoom(file string, size int64, hexen bool) bool {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".wad":
		f, err := os.Open(file)
		if err != nil {
			return false
		}
		defer f.Close()
		return wadNeeds(f, size, hexen)
	case ".pk3", ".zip", ".pkz", ".ipk3":
		z, err := zip.OpenReader(file)
		if err != nil {
			return false
		}
		defer z.Close()
		decorate, dehacked := false, false
		for _, e := range z.File {
			n := strings.ToLower(strings.TrimPrefix(e.Name, "./"))
			if strings.HasPrefix(n, "maps/") && path.Ext(n) == ".wad" && e.UncompressedSize64 < 64<<20 {
				if r, err := e.Open(); err == nil {
					b, _ := io.ReadAll(io.LimitReader(r, 64<<20))
					r.Close()
					if wadNeeds(bytes.NewReader(b), int64(len(b)), hexen) {
						return true
					}
				}
			}
			if strings.Contains(n, "/") {
				continue
			}
			switch strings.TrimSuffix(n, path.Ext(n)) {
			case "zscript":
				return true
			case "decorate":
				decorate = true
			case "dehacked":
				dehacked = true
			}
			dehacked = dehacked || path.Ext(n) == ".deh" || path.Ext(n) == ".bex"
		}
		return decorate && !dehacked
	}
	return false
}

func wadNeeds(r io.ReaderAt, size int64, hexen bool) bool {
	dir := wadDir(r, size)
	n := int64(len(dir) / 16)
	decorate, dehacked := false, false
	for i := int64(0); i < n; i++ {
		e := dir[16*i : 16*i+16]
		length := binary.LittleEndian.Uint32(e[4:])
		switch strings.ToUpper(string(bytes.TrimRight(e[8:], "\x00"))) {
		case "ZSCRIPT":
			return true
		case "DECORATE":
			decorate = true
		case "DEHACKED":
			dehacked = true
		case "BEHAVIOR":
			if length > 32 && !hexen { // less is the empty one every such map has
				return true
			}
		case "TEXTMAP":
			b := make([]byte, min(length, 1024))
			if _, err := r.ReadAt(b, int64(binary.LittleEndian.Uint32(e))); err == nil && otherNamespace.Match(b) && !(hexen && hexenNamespace.Match(b)) {
				return true
			}
		}
	}
	return decorate && !dehacked
}
