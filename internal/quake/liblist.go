package quake

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fps-bridge/internal/fsutil"
)

// Liblist describes a Half-Life mod: its name, start map and game library.
const Liblist = "liblist.gam"

const liblistHead = "// Written by FPS Bridge: the mod came without this file.\n"

// WriteLiblist gives a mod's folder a liblist.gam when it has none, as with single maps: Xash3D
// takes a folder for a game only with that file (or gameinfo.txt) in it, spelled in lower case, and
// says "Couldn't find game directory" otherwise. baseGame's folder is searched for what the mod
// lacks, and its game library is used. The mod's own files are left alone. Only call it on a
// folder the bridge installed; quakeinstall removes the file with the mod.
func WriteLiblist(dir, title, baseGame, startMap string) error {
	target := filepath.Join(dir, Liblist)
	if fsutil.Exists(filepath.Join(dir, "gameinfo.txt")) || fsutil.Exists(target) && !IsOurLiblist(target) {
		return nil
	}
	text := liblistHead
	if own := otherSpelling(dir, Liblist); own != "" {
		data, err := os.ReadFile(own)
		if err != nil {
			return err
		}
		text += string(data)
	} else {
		plain := strings.NewReplacer(`"`, "'", "\n", " ", "\r", " ")
		text += fmt.Sprintf("game \"%s\"\n", plain.Replace(title))
		if startMap != "" {
			text += fmt.Sprintf("startmap \"%s\"\n", plain.Replace(startMap))
		}
		lib := "hl"
		switch baseGame {
		case "opfor", "bshift":
			lib = baseGame
			text += fmt.Sprintf("fallback_dir \"%s\"\n", hlFolders[baseGame])
		}
		text += fmt.Sprintf("gamedll \"dlls\\%s.dll\"\ngamedll_linux \"dlls/%s.so\"\n", lib, lib)
	}
	if was, err := os.ReadFile(target); err == nil && string(was) == text {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return fsutil.WriteFileAtomic(target, []byte(text), 0o644)
}

// otherSpelling is the file of dir called name in other letters (LibList.gam), "" for none.
func otherSpelling(dir, name string) string {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != name && strings.EqualFold(e.Name(), name) && !e.IsDir() {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

// IsOurLiblist reports whether the file at p was written by WriteLiblist.
func IsOurLiblist(p string) bool {
	data, err := os.ReadFile(p)
	return err == nil && bytes.HasPrefix(data, []byte(liblistHead))
}
