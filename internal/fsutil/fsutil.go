// Package fsutil holds small file helpers shared by the other packages.
package fsutil

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// WriteFileAtomic writes data to a temp file in the same directory and renames it into place.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// SafeName reduces a server-supplied file name to one safe path component.
func SafeName(name string) string {
	name = strings.NewReplacer("/", "_", "\\", "_", "\x00", "").Replace(name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "_"
	}
	return name
}

// PortsFolder is where the bridge puts the source ports it downloads, below the home folder.
// Searches for ports look there first.
const PortsFolder = "Applications/fps-bridge"

// Home returns the user's home directory, or "." if unknown.
func Home() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return "."
}

// Self is the program to start for another copy of this one: the AppImage when it runs from one.
func Self() (string, error) {
	if p := os.Getenv("APPIMAGE"); p != "" {
		return filepath.Abs(p)
	}
	return os.Executable()
}

// Exists reports whether path exists.
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Expand is path with a leading "~" replaced by the home directory.
func Expand(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		return filepath.Join(Home(), path[1:])
	}
	return path
}

// FindFold returns the entry of dir whose name matches name ignoring case, or "". Original Steam
// and CD installs use names such as Id1/PAK0.PAK.
func FindFold(dir, name string) string {
	if dir == "" {
		return ""
	}
	if p := filepath.Join(dir, name); Exists(p) {
		return p
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.EqualFold(e.Name(), name) {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

// GlobEscape makes path stand for itself in a filepath.Glob pattern.
func GlobEscape(path string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(path)
}

// Walk calls fn for every non-directory below root, descending at most depth levels. Unreadable
// entries are skipped.
func Walk(root string, depth int, fn func(path string)) {
	base := strings.Count(filepath.Clean(root), string(filepath.Separator))
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if strings.Count(p, string(filepath.Separator))-base >= depth {
				return fs.SkipDir
			}
			return nil
		}
		fn(p)
		return nil
	})
}
