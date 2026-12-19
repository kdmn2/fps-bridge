package build

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"fps-bridge/internal/fsutil"
)

// saveLocs are where each Build port writes saves (docs/GAMES.md on the server). The ports keep
// one save folder for every mod: EDuke32, Rednukem and NBlood/Notblood write saves beside their
// config, Raze into savegames/<game>/ (the whole folder is used).
var saveLocs = map[string]struct {
	dirs []string
	exts []string // nil: every entry of the folder
}{
	"eduke32":  {[]string{".config/eduke32", ".eduke32"}, []string{".esv"}},
	"rednukem": {[]string{".config/rednukem", ".rednukem"}, []string{".esv"}},
	"nblood":   {[]string{".config/nblood", ".nblood"}, []string{".sav"}},
	"notblood": {[]string{".config/notblood", ".notblood"}, []string{".sav"}},
	"raze":     {[]string{".config/raze/savegames", ".var/app/org.zdoom.Raze/.config/raze/savegames"}, nil},
	"voidsw":   {[]string{".voidsw", ".config/voidsw"}, []string{".sav"}},
}

// SaveLocation returns the folder a port (by its slug: eduke32, raze, ...) saves into below
// home, the first of its usual folders that exists (else the first), and which top-level files
// are saves (nil: the whole folder). ok is false for a port with no known save folder.
func SaveLocation(portSlug, home string) (dir string, exts []string, ok bool) {
	l, ok := saveLocs[portSlug]
	if !ok {
		return "", nil, false
	}
	dir = filepath.Join(home, l.dirs[0])
	for _, d := range l.dirs {
		if fsutil.Exists(filepath.Join(home, d)) {
			dir = filepath.Join(home, d)
			break
		}
	}
	return dir, l.exts, true
}

// swapMarker is written into the port's save folder while a package's saves are swapped in, so a
// crash between BeginSaveSwap and EndSaveSwap is undone at the next start.
const swapMarker = ".fps-bridge-saves.json"

type swapState struct {
	Owner string   `json:"owner"` // the package's own save folder
	Hold  string   `json:"hold"`  // where the saves found in the port folder wait meanwhile
	Exts  []string `json:"exts,omitempty"`
}

// SwapActive reports whether a package's saves are swapped into portDir right now.
func SwapActive(portDir string) bool { return fsutil.Exists(filepath.Join(portDir, swapMarker)) }

// BeginSaveSwap gives one package the port's save folder: the saves already there (the base
// game's, or anything else) are moved to hold, and the package's saves from owner are moved in.
// EndSaveSwap moves them back. Nothing is ever overwritten: a name already taken gets a
// " (fps-bridge N)" copy instead. A swap left over from a crash is ended first.
func BeginSaveSwap(portDir string, exts []string, owner, hold string) error {
	if err := EndSaveSwap(portDir); err != nil {
		return fmt.Errorf("finishing the previous save swap: %w", err)
	}
	if err := os.MkdirAll(portDir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(swapState{Owner: owner, Hold: hold, Exts: exts})
	if err != nil {
		return err
	}
	// The marker goes first: if anything below fails half way, EndSaveSwap still knows where
	// every file belongs.
	if err := os.WriteFile(filepath.Join(portDir, swapMarker), data, 0o644); err != nil {
		return err
	}
	if err := moveSaves(portDir, hold, exts); err != nil {
		return err
	}
	return moveSaves(owner, portDir, exts)
}

// EndSaveSwap ends a swap BeginSaveSwap started in portDir, if any: the port folder's saves go
// back to the package's folder and the held ones return.
func EndSaveSwap(portDir string) error {
	data, err := os.ReadFile(filepath.Join(portDir, swapMarker))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var s swapState
	if err := json.Unmarshal(data, &s); err != nil || s.Owner == "" || s.Hold == "" {
		return fmt.Errorf("unreadable %s in %s; move the saves by hand and delete it", swapMarker, portDir)
	}
	if err := moveSaves(portDir, s.Owner, s.Exts); err != nil {
		return err
	}
	if err := moveSaves(s.Hold, portDir, s.Exts); err != nil {
		return err
	}
	return os.Remove(filepath.Join(portDir, swapMarker))
}

// moveSaves moves the save entries of src (top-level files with exts; every entry when exts is
// nil) into dst. A missing src has nothing to move.
func moveSaves(src, dst string, exts []string) error {
	ents, err := os.ReadDir(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range ents {
		name := e.Name()
		if name == swapMarker {
			continue
		}
		if exts != nil && (e.IsDir() || !hasExt(name, exts)) {
			continue
		}
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		if err := moveEntry(filepath.Join(src, name), filepath.Join(dst, name)); err != nil {
			return err
		}
	}
	return nil
}

func hasExt(name string, exts []string) bool {
	low := strings.ToLower(name)
	for _, x := range exts {
		if strings.HasSuffix(low, x) {
			return true
		}
	}
	return false
}

// moveEntry moves a file or folder without overwriting: folders are merged, a file whose name is
// taken by the same bytes is dropped, one taken by other bytes gets a numbered copy.
func moveEntry(src, dst string) error {
	si, err := os.Lstat(src)
	if err != nil {
		return err
	}
	di, err := os.Lstat(dst)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := os.Rename(src, dst); err == nil {
			return nil
		}
		return copyThenRemove(src, dst, si) // another file system
	case err != nil:
		return err
	case si.IsDir() && di.IsDir():
		ents, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range ents {
			if err := moveEntry(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return os.Remove(src)
	case !si.IsDir() && !di.IsDir() && sameFile(src, dst):
		return os.Remove(src)
	default:
		return moveEntry(src, freeName(dst))
	}
}

func freeName(p string) string {
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 1; ; i++ {
		c := fmt.Sprintf("%s (fps-bridge %d)%s", base, i, ext)
		if _, err := os.Lstat(c); errors.Is(err, os.ErrNotExist) {
			return c
		}
	}
}

func sameFile(a, b string) bool {
	x, err1 := os.ReadFile(a)
	y, err2 := os.ReadFile(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

func copyThenRemove(src, dst string, si os.FileInfo) error {
	if si.IsDir() {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		ents, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range ents {
			if err := moveEntry(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return os.Remove(src)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		in.Close()
		return err
	}
	_, err = io.Copy(out, in)
	in.Close()
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dst)
		return err
	}
	_ = os.Chtimes(dst, si.ModTime(), si.ModTime())
	return os.Remove(src)
}
