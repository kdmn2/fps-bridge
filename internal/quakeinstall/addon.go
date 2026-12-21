package quakeinstall

// Add-ons: a package of maps only (a map made for Arcane Dimensions) is installed into the
// folder of the mod it needs, beside that mod's own files, instead of getting a folder holding a
// copy of the mod. The mod's marker stays as it is; each add-on has its own marker there,
// .fps-bridge-addon-<package>.json, listing its files. An add-on never replaces a file it did
// not install: a file of the mod, of another add-on or of the player is a clash, and the caller
// installs the package the usual way instead.

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"fps-bridge/internal/fsutil"
)

// AddonMarkerPrefix starts the name of an add-on's marker in its base mod's folder.
const AddonMarkerPrefix = ".fps-bridge-addon-"

// ErrNotAddon reports a package that is not maps only.
var ErrNotAddon = errors.New("not a maps-only package")

// ErrAddonClash reports an add-on file that would replace a file the add-on did not install.
var ErrAddonClash = errors.New("an add-on file is already in the mod's folder")

// AddonOptions describe who installs an add-on and into whose folder.
type AddonOptions struct {
	PackageID     string
	ReleaseID     string
	BasePackageID string // the package that owns the folder
}

type addonMarker struct {
	PackageID     string   `json:"packageId"`
	ReleaseID     string   `json:"releaseId"`
	BasePackageID string   `json:"basePackageId"`
	Files         []string `json:"files"`
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// AddonMarkerName is the name of packageID's add-on marker.
func AddonMarkerName(packageID string) string {
	return AddonMarkerPrefix + unsafeChars.ReplaceAllString(packageID, "_") + ".json"
}

func isAddonMarker(rel string) bool {
	return !strings.Contains(rel, "/") && strings.HasPrefix(rel, AddonMarkerPrefix) && strings.HasSuffix(rel, ".json")
}

// addonMapExts are the files an add-on may hold in maps/.
var addonMapExts = map[string]bool{".bsp": true, ".lit": true, ".ent": true, ".vis": true}

// addonDocExts are files left out of an add-on (readmes, screenshots); anything else makes the
// package more than maps.
var addonDocExts = map[string]bool{".txt": true, ".md": true, ".diz": true, ".nfo": true, ".rtf": true,
	".pdf": true, ".htm": true, ".html": true, ".jpg": true, ".jpeg": true, ".png": true, ".gif": true}

// addonMember is one zip member an add-on installs.
type addonMember struct {
	src  int // index in srcs
	name string
	rel  string // maps/<file>
}

// addonMembers lists what srcs would install as an add-on, later sources winning, or
// ErrNotAddon.
func addonMembers(srcs []Source) ([]addonMember, error) {
	byLow := map[string]addonMember{}
	bsp := false
	for i, s := range srcs {
		if !installDirs[s.InstallDir] {
			return nil, fmt.Errorf("%s: unknown install folder %q", s.Name, s.InstallDir)
		}
		err := eachMember(s, func(f *zip.File, rel string) error {
			ext := strings.ToLower(path.Ext(rel))
			dir, file := path.Split(rel)
			if strings.EqualFold(dir, "maps/") && addonMapExts[ext] {
				rel = "maps/" + file
				byLow[strings.ToLower(rel)] = addonMember{src: i, name: f.Name, rel: rel}
				bsp = bsp || ext == ".bsp"
				return nil
			}
			if addonDocExts[ext] {
				return nil
			}
			return fmt.Errorf("%w: %s has %s", ErrNotAddon, s.Name, rel)
		})
		if err != nil {
			return nil, err
		}
	}
	if !bsp {
		return nil, fmt.Errorf("%w: no map", ErrNotAddon)
	}
	out := make([]addonMember, 0, len(byLow))
	for _, m := range byLow {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return out, nil
}

// AddonFiles lists, without writing anything, the files srcs would install as an add-on
// (maps/<file>, sorted), or ErrNotAddon when they hold more than maps and readmes.
func AddonFiles(srcs []Source) ([]string, error) {
	ms, err := addonMembers(srcs)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.rel
	}
	return out, nil
}

// eachMember calls fn with each regular file of s under its archive root, its path relative to
// the gamedir (InstallDir applied). Unsafe names are refused as Install refuses them.
func eachMember(s Source, fn func(f *zip.File, rel string) error) error {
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
	for _, f := range zr.File {
		name, err := entryPath(f.Name)
		if err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
		mode := f.Mode()
		if mode&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: %s is a symbolic link, refused", s.Name, f.Name)
		}
		if mode.IsDir() || strings.HasSuffix(name, "/") || strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		if !mode.IsRegular() {
			return fmt.Errorf("%s: %s is not a regular file, refused", s.Name, f.Name)
		}
		rel := name
		if root != "" {
			if !hasPrefixFold(name, root+"/") {
				continue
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
		if err := fn(f, rel); err != nil {
			return err
		}
	}
	return nil
}

func readAddonMarker(target, packageID string) (*addonMarker, error) {
	data, err := os.ReadFile(filepath.Join(target, AddonMarkerName(packageID)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m addonMarker
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s: unreadable add-on marker: %w", target, err)
	}
	if m.PackageID != packageID {
		return nil, fmt.Errorf("%s: add-on marker names another package (%s)", target, m.PackageID)
	}
	return &m, nil
}

// AddonInstalled returns the files and release of packageID's add-on install in
// basedir/gamedir; ok is false when there is none.
func AddonInstalled(basedir, gamedir, packageID string) (files []string, releaseID string, ok bool) {
	if ValidGamedir(gamedir) != nil {
		return nil, "", false
	}
	m, err := readAddonMarker(filepath.Join(basedir, gamedir), packageID)
	if err != nil || m == nil {
		return nil, "", false
	}
	return m.Files, m.ReleaseID, true
}

// InstallAddon installs srcs, a maps-only package, into basedir/gamedir, the folder the base
// mod (o.BasePackageID) was installed into, and returns the files it installed. A file there it
// did not install before is a clash (ErrAddonClash): nothing is written then. Files of its
// previous install that the new one does not have are removed.
func InstallAddon(basedir, gamedir string, srcs []Source, o AddonOptions) ([]string, error) {
	if err := ValidGamedir(gamedir); err != nil {
		return nil, err
	}
	if o.PackageID == "" || o.BasePackageID == "" {
		return nil, errors.New("no package id")
	}
	target := filepath.Join(basedir, gamedir)
	base, exists, err := readMarker(target)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("%s is not installed", target)
	}
	if base.PackageID != o.BasePackageID {
		return nil, fmt.Errorf("%s belongs to another package (%s)", target, base.PackageID)
	}
	ms, err := addonMembers(srcs)
	if err != nil {
		return nil, err
	}
	prior, err := readAddonMarker(target, o.PackageID)
	if err != nil {
		return nil, err
	}
	mine := map[string]bool{}
	if prior != nil {
		for _, f := range prior.Files {
			mine[strings.ToLower(f)] = true
		}
	}
	rels := make([]string, len(ms))
	for i, m := range ms {
		rels[i] = m.rel
	}
	if f, clash := addonClash(target, rels, mine); clash {
		return nil, fmt.Errorf("%w: %s", ErrAddonClash, f)
	}

	stage, err := os.MkdirTemp(basedir, "."+gamedir+".addon-stage-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	budget := MaxTotal
	for i, s := range srcs {
		zr, err := zip.OpenReader(s.Zip)
		if err != nil {
			return nil, fmt.Errorf("%s: not a readable zip: %w", s.Name, err)
		}
		for _, m := range ms {
			if m.src != i {
				continue
			}
			for _, f := range zr.File {
				if f.Name != m.name {
					continue
				}
				if f.UncompressedSize64 > uint64(budget) {
					zr.Close()
					return nil, fmt.Errorf("%s: unpacked files would exceed %d bytes", s.Name, MaxTotal)
				}
				budget -= int64(f.UncompressedSize64)
				if err := writeMember(f, filepath.Join(stage, filepath.FromSlash(m.rel))); err != nil {
					zr.Close()
					return nil, fmt.Errorf("%s: %s: %w", s.Name, f.Name, err)
				}
				break
			}
		}
		zr.Close()
	}

	files := make([]string, len(ms))
	keep := map[string]bool{}
	for i, m := range ms {
		files[i] = m.rel
		keep[strings.ToLower(m.rel)] = true
	}
	if prior != nil {
		for _, f := range prior.Files {
			if n, err := entryPath(f); err == nil && !keep[strings.ToLower(n)] && !isMarker(n) && !isAddonMarker(n) {
				os.Remove(filepath.Join(target, filepath.FromSlash(path.Clean(n))))
			}
		}
	}
	if err := os.MkdirAll(filepath.Join(target, "maps"), 0o755); err != nil {
		return nil, err
	}
	for _, rel := range files {
		if err := os.Rename(filepath.Join(stage, filepath.FromSlash(rel)), filepath.Join(target, filepath.FromSlash(rel))); err != nil {
			return nil, err
		}
	}
	data, _ := json.MarshalIndent(addonMarker{PackageID: o.PackageID, ReleaseID: o.ReleaseID, BasePackageID: o.BasePackageID, Files: files}, "", "  ")
	if err := fsutil.WriteFileAtomic(filepath.Join(target, AddonMarkerName(o.PackageID)), data, 0o644); err != nil {
		return nil, err
	}
	return files, nil
}

// RemoveAddon deletes the files packageID installed as an add-on in basedir/gamedir and its
// marker. Nothing else in the folder is touched; a missing folder or marker is fine.
func RemoveAddon(basedir, gamedir, packageID string) error {
	if err := ValidGamedir(gamedir); err != nil {
		return err
	}
	target := filepath.Join(basedir, gamedir)
	m, err := readAddonMarker(target, packageID)
	if err != nil || m == nil {
		return err
	}
	for _, f := range m.Files {
		n, err := entryPath(f)
		if err != nil || isMarker(n) || isAddonMarker(n) {
			continue
		}
		os.Remove(filepath.Join(target, filepath.FromSlash(path.Clean(n))))
	}
	return os.Remove(filepath.Join(target, AddonMarkerName(packageID)))
}

// addonClash returns the first of files (maps/<file>) already in target that is not in mine
// (lower-case names the add-on installed before).
func addonClash(target string, files []string, mine map[string]bool) (string, bool) {
	there := map[string]bool{}
	if ents, err := os.ReadDir(target); err == nil {
		for _, e := range ents { // maps, and a MAPS folder beside it some ports also read
			if e.IsDir() && strings.EqualFold(e.Name(), "maps") {
				sub, _ := os.ReadDir(filepath.Join(target, e.Name()))
				for _, s := range sub {
					there["maps/"+strings.ToLower(s.Name())] = true
				}
			}
		}
	}
	for _, f := range files {
		low := strings.ToLower(f)
		if there[low] && !mine[low] {
			return f, true
		}
	}
	return "", false
}

// AddonClashes reports whether installing files (from AddonFiles) as packageID's add-on into
// basedir/gamedir would clash with a file it did not install.
func AddonClashes(basedir, gamedir, packageID string, files []string) bool {
	if ValidGamedir(gamedir) != nil {
		return true
	}
	target := filepath.Join(basedir, gamedir)
	mine := map[string]bool{}
	if m, err := readAddonMarker(target, packageID); err == nil && m != nil {
		for _, f := range m.Files {
			mine[strings.ToLower(f)] = true
		}
	}
	_, clash := addonClash(target, files, mine)
	return clash
}
