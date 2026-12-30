// Package quakeinstall unpacks Quake mod zips into a gamedir of a Quake base folder.
//
// The zips of one package are unpacked in load order into a staging folder beside the target,
// later files overwriting earlier ones, and the staging folder is then swapped in. Files the
// game wrote into the gamedir (saves, config.cfg, screenshots) are carried over. A marker file
// in the gamedir records which package owns it and which files it installed; a gamedir without
// one was not created by the bridge and is never touched.
package quakeinstall

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
)

// Marker is the file in each gamedir the bridge created.
const Marker = ".fps-bridge-install.json"

// LegacyMarker is the marker name used before the rename from doom-bridge. It is still read, and
// replaced by Marker the next time the bridge writes the gamedir.
const LegacyMarker = ".doom-bridge-install.json"

// (settingsFile is written at every start, see package portset: neither the player's nor the mod's.)
func isMarker(rel string) bool { return rel == Marker || rel == LegacyMarker || rel == settingsFile }

const settingsFile = "fps-bridge.cfg"

// MaxTotal caps the unpacked size of one package (all of its zips together).
var MaxTotal int64 = 16 << 30

// Reserved names the base games' folders; mods are never unpacked into them.
var Reserved = []string{"id1", "hipnotic", "rogue"}

// Source is one zip of a package, in load order.
type Source struct {
	Zip  string // path of the downloaded zip
	Name string // shown in errors
	Root string // folder inside the zip that holds the gamedir's contents; "" = the zip's root
	// InstallDir is the folder of the gamedir the files go into: "" for the gamedir itself, or
	// "maps" for a zip of loose .bsp files. Any other value is refused.
	InstallDir string
}

// installDirs are the InstallDir values the installer knows.
var installDirs = map[string]bool{"": true, "maps": true}

// Options describe who installs.
type Options struct {
	PackageID string
	ReleaseID string
	Reserved  []string // more folder names that must not be used (e.g. the base game's folder)
}

type marker struct {
	PackageID string   `json:"packageId"`
	ReleaseID string   `json:"releaseId"`
	Files     []string `json:"files"`
}

var gamedirRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]{0,63}$`)

// ValidGamedir reports why name cannot be used as a gamedir, or nil.
func ValidGamedir(name string, reserved ...string) error {
	if !gamedirRE.MatchString(name) || strings.Contains(name, "..") {
		return fmt.Errorf("gamedir %q is not a plain folder name", name)
	}
	for _, r := range append(append([]string{}, Reserved...), reserved...) {
		if r != "" && strings.EqualFold(name, r) {
			return fmt.Errorf("gamedir %q is a base game's folder; mods are never unpacked there", name)
		}
	}
	return nil
}

// Owner returns the package that installed basedir/gamedir. ok is false when the folder does not
// exist; an error means it exists but the bridge did not create it (or it is unreadable).
func Owner(basedir, gamedir string) (packageID string, ok bool, err error) {
	m, exists, err := readMarker(filepath.Join(basedir, gamedir))
	if err != nil || !exists {
		return "", exists, err
	}
	return m.PackageID, true, nil
}

func readMarker(target string) (*marker, bool, error) {
	st, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	if !st.IsDir() {
		return nil, true, fmt.Errorf("%s exists and is not a folder; it was not created by the bridge", target)
	}
	data, err := os.ReadFile(filepath.Join(target, Marker))
	if errors.Is(err, os.ErrNotExist) {
		data, err = os.ReadFile(filepath.Join(target, LegacyMarker))
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, true, fmt.Errorf("%s already exists and was not created by the bridge; rename or remove it to let the bridge install there", target)
	}
	if err != nil {
		return nil, true, err
	}
	var m marker
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, true, fmt.Errorf("%s: unreadable bridge marker: %w", target, err)
	}
	return &m, true, nil
}

// Install unpacks srcs into basedir/gamedir and returns the files it installed (slash-separated,
// relative to the gamedir, sorted). Files of a previous install by the same package are replaced;
// other files in the folder are kept.
func Install(basedir, gamedir string, srcs []Source, o Options) ([]string, error) {
	if err := ValidGamedir(gamedir, o.Reserved...); err != nil {
		return nil, err
	}
	if o.PackageID == "" {
		return nil, errors.New("no package id")
	}
	if st, err := os.Stat(basedir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("base folder %s not found", basedir)
	}
	target := filepath.Join(basedir, gamedir)
	prior, exists, err := readMarker(target)
	if err != nil {
		return nil, err
	}
	if exists && prior.PackageID != o.PackageID {
		return nil, fmt.Errorf("%s belongs to another package (%s)", target, prior.PackageID)
	}

	stage, err := os.MkdirTemp(basedir, "."+gamedir+".bridge-stage-")
	if err != nil {
		return nil, err
	}
	done := false
	defer func() {
		if !done {
			os.RemoveAll(stage)
		}
	}()

	for _, s := range srcs {
		if !installDirs[s.InstallDir] {
			return nil, fmt.Errorf("%s: unknown install folder %q; refusing to guess where its files go", s.Name, s.InstallDir)
		}
	}
	installed := map[string]string{} // lower-case path -> path as written
	budget := MaxTotal
	for _, s := range srcs {
		if err := extractZip(s, stage, &budget, installed); err != nil {
			return nil, err
		}
	}
	files := make([]string, 0, len(installed))
	for _, rel := range installed {
		files = append(files, rel)
	}
	sort.Strings(files)

	// Carry over what the game wrote into the old folder. A file the bridge did not install is
	// the player's, even if the new release ships a file of that name.
	var moved []string
	rollback := func() {
		for _, rel := range moved {
			from := filepath.Join(stage, filepath.FromSlash(rel))
			to := filepath.Join(target, filepath.FromSlash(rel))
			os.MkdirAll(filepath.Dir(to), 0o755)
			os.Rename(from, to)
		}
	}
	if exists {
		ours := map[string]bool{}
		for _, f := range prior.Files {
			ours[f] = true
		}
		var keep []string
		filepath.WalkDir(target, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, rerr := filepath.Rel(target, p)
			if rerr != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if !isMarker(rel) && !ours[rel] && !helperLink(p, d, rel, ours) && !(rel == quake.Liblist && quake.IsOurLiblist(p)) {
				keep = append(keep, rel)
			}
			return nil
		})
		for _, rel := range keep {
			if prev, ok := installed[strings.ToLower(rel)]; ok {
				os.Remove(filepath.Join(stage, filepath.FromSlash(prev)))
				delete(installed, strings.ToLower(rel))
			}
			to := filepath.Join(stage, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
				rollback()
				return nil, err
			}
			if err := os.Rename(filepath.Join(target, filepath.FromSlash(rel)), to); err != nil {
				rollback()
				return nil, fmt.Errorf("keeping %s: %w", rel, err)
			}
			moved = append(moved, rel)
		}
		files = files[:0]
		for _, rel := range installed {
			files = append(files, rel)
		}
		sort.Strings(files)
	}

	data, _ := json.MarshalIndent(marker{PackageID: o.PackageID, ReleaseID: o.ReleaseID, Files: files}, "", "  ")
	if err := os.WriteFile(filepath.Join(stage, Marker), data, 0o644); err != nil {
		rollback()
		return nil, err
	}

	if exists {
		old := stage + ".old"
		if err := os.Rename(target, old); err != nil {
			rollback()
			return nil, err
		}
		if err := os.Rename(stage, target); err != nil {
			os.Rename(old, target)
			rollback()
			return nil, err
		}
		os.RemoveAll(old)
	} else if err := os.Rename(stage, target); err != nil {
		return nil, err
	}
	done = true
	return files, nil
}

var driveRE = regexp.MustCompile(`^[A-Za-z]:`)

// entryPath checks a zip member's name and returns it slash-separated and cleaned.
func entryPath(name string) (string, error) {
	n := strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(n, "/") || driveRE.MatchString(n) || strings.ContainsRune(n, 0) {
		return "", fmt.Errorf("unsafe path %q", name)
	}
	for _, seg := range strings.Split(n, "/") {
		if seg == ".." {
			return "", fmt.Errorf("unsafe path %q", name)
		}
	}
	return n, nil
}

var numberedPak = regexp.MustCompile(`(?i)^pak[0-9]+\.pak$`)

// EngineName is the name a mod's file is installed under. The engines ask for "pak9.pak" in lower
// case, which Linux tells from the "Pak9.pak" of a mod made on Windows (Yamagi Quake II then skips
// it as a numbered pak and as any other one): such paks get the name the engine looks for.
func EngineName(rel string) string {
	if numberedPak.MatchString(rel) {
		return strings.ToLower(rel)
	}
	return rel
}

// helperLink reports a link in a mod's folder that only gives one of its paks another name: made
// by the bridge (quake.NumberPaks) or by hand to get around the pak's name. It is not the player's
// data: an install makes such names itself, and the link would be left pointing at nothing.
func helperLink(p string, d fs.DirEntry, rel string, ours map[string]bool) bool {
	if d.Type()&fs.ModeSymlink == 0 || !numberedPak.MatchString(rel) {
		return false
	}
	to, err := os.Readlink(p)
	return err == nil && ours[filepath.ToSlash(filepath.Clean(to))]
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// Unpack writes the files below s.Root of a ZIP into dir, an empty folder, with the same checks as
// an install (no path out of dir, no links, MaxTotal) and returns them, slash-separated, sorted.
func Unpack(s Source, dir string) ([]string, error) {
	installed, budget := map[string]string{}, MaxTotal
	if err := extractZip(s, dir, &budget, installed); err != nil {
		return nil, err
	}
	files := make([]string, 0, len(installed))
	for _, rel := range installed {
		files = append(files, rel)
	}
	sort.Strings(files)
	return files, nil
}

func extractZip(s Source, stage string, budget *int64, installed map[string]string) error {
	zr, err := zip.OpenReader(s.Zip)
	if err != nil {
		return fmt.Errorf("%s: not a readable zip: %w", s.Name, err)
	}
	defer zr.Close()
	root := strings.Trim(strings.ReplaceAll(s.Root, `\`, "/"), "/")
	if root != "" {
		if _, err := entryPath(root); err != nil {
			return fmt.Errorf("%s: archive root: %w", s.Name, err)
		}
	}
	count := 0
	for _, f := range zr.File {
		name, err := entryPath(f.Name)
		if err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
		mode := f.Mode()
		if mode&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: %s is a symbolic link, refused", s.Name, f.Name)
		}
		if mode.IsDir() || strings.HasSuffix(name, "/") {
			continue
		}
		if !mode.IsRegular() {
			return fmt.Errorf("%s: %s is not a regular file, refused", s.Name, f.Name)
		}
		if strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		rel := name
		if root != "" {
			if !hasPrefixFold(name, root+"/") {
				continue // outside the archive root
			}
			rel = name[len(root)+1:]
		}
		rel = path.Clean(rel)
		if rel == "." || rel == "" || isMarker(rel) || isAddonMarker(rel) {
			continue
		}
		if s.InstallDir != "" {
			rel = path.Join(s.InstallDir, rel)
		}
		rel = EngineName(rel)
		if f.UncompressedSize64 > uint64(*budget) {
			return fmt.Errorf("%s: unpacked files would exceed %d bytes", s.Name, MaxTotal)
		}
		*budget -= int64(f.UncompressedSize64)
		low := strings.ToLower(rel)
		if prev, ok := installed[low]; ok && prev != rel {
			os.Remove(filepath.Join(stage, filepath.FromSlash(prev))) // same file, other case: the later one wins
		}
		dest := filepath.Join(stage, filepath.FromSlash(rel))
		if err := writeMember(f, dest); err != nil {
			return fmt.Errorf("%s: %s: %w", s.Name, f.Name, err)
		}
		installed[low] = rel
		count++
	}
	if count == 0 {
		if root != "" {
			return fmt.Errorf("%s: no files under %q in the zip", s.Name, root)
		}
		return fmt.Errorf("%s: the zip holds no files", s.Name)
	}
	return nil
}

func writeMember(f *zip.File, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(rc, int64(f.UncompressedSize64)+1)) // to EOF, so the CRC is checked
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && uint64(n) != f.UncompressedSize64 {
		err = fmt.Errorf("unpacked %d bytes, expected %d", n, f.UncompressedSize64)
	}
	return err
}

// Remove deletes the files packageID installed in basedir/gamedir. Files the game wrote there
// (saves, configs) are kept, together with the marker so a later install can take the folder
// back; they are returned. Without leftovers the folder goes entirely. A missing folder is fine.
func Remove(basedir, gamedir, packageID string) (kept []string, err error) {
	if err := ValidGamedir(gamedir); err != nil {
		return nil, err
	}
	target := filepath.Join(basedir, gamedir)
	m, exists, err := readMarker(target)
	if err != nil || !exists {
		return nil, err
	}
	if m.PackageID != packageID {
		return nil, fmt.Errorf("%s belongs to another package (%s)", target, m.PackageID)
	}
	for _, rel := range m.Files {
		n, err := entryPath(rel)
		if err != nil || isMarker(n) {
			continue
		}
		os.Remove(filepath.Join(target, filepath.FromSlash(path.Clean(n))))
	}
	if l := filepath.Join(target, quake.Liblist); quake.IsOurLiblist(l) {
		os.Remove(l)
	}
	// Links quake.NumberPaks made to paks that are gone now.
	if links, err := filepath.Glob(filepath.Join(strings.NewReplacer(`[`, `\[`, `*`, `\*`, `?`, `\?`).Replace(target), "pak[0-9].pak")); err == nil {
		for _, l := range links {
			if _, err := os.Readlink(l); err == nil && !fsutil.Exists(l) {
				os.Remove(l)
			}
		}
	}
	// Remove folders left empty, deepest first.
	var dirs []string
	filepath.WalkDir(target, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && p != target {
			dirs = append(dirs, p)
		} else if !d.IsDir() && !isMarker(d.Name()) {
			rel, _ := filepath.Rel(target, p)
			kept = append(kept, filepath.ToSlash(rel))
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		os.Remove(dirs[i]) // fails, harmlessly, when not empty
	}
	os.Remove(filepath.Join(target, LegacyMarker))
	os.Remove(filepath.Join(target, settingsFile))
	if len(kept) == 0 {
		os.Remove(filepath.Join(target, Marker))
		return nil, os.Remove(target)
	}
	sort.Strings(kept)
	data, _ := json.MarshalIndent(marker{PackageID: packageID, Files: []string{}}, "", "  ")
	return kept, fsutil.WriteFileAtomic(filepath.Join(target, Marker), data, 0o644)
}
