// Package unpack extracts game files from a zip that only wraps them, such as the zips
// found on idgames. A real resource archive is left alone, because engines load those
// directly: a zip with no WAD/PK3 members, or one laid out as a PK3 at its top (a namespace
// folder other than maps/, or a root lump such as DECORATE or MAPINFO), whose WADs the
// ZDoom family loads from inside it. The server mirrors this rule (boomer-map-manager
// internal/pk3 DeviceLoad) to tell admins what a device will load.
package unpack

import (
	"archive/zip"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"fps-bridge/internal/fsutil"
)

const maxMember = 4 << 30 // 4 GiB per extracted file

func isGame(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".wad", ".pk3", ".pk7", ".ipk3", ".ipk7":
		return true
	}
	return false
}

func isPatch(name string) bool {
	e := strings.ToLower(path.Ext(name))
	return e == ".deh" || e == ".bex"
}

// namespaceFolders are top-level PK3 folders the ZDoom family reads; maps/ is left out, since
// a zip holding only maps/*.wad is unpacked, which every port can use.
var namespaceFolders = map[string]bool{
	"acs": true, "colormaps": true, "filter": true, "flats": true, "graphics": true,
	"hires": true, "models": true, "music": true, "patches": true, "skins": true,
	"sounds": true, "sprites": true, "textures": true, "voxels": true,
}

// rootLumps are lump names that mark PK3 content when a file of that name (any extension)
// sits at the top of the zip.
var rootLumps = map[string]bool{
	"zscript": true, "decorate": true, "mapinfo": true, "zmapinfo": true, "umapinfo": true,
	"gameinfo": true, "sndinfo": true, "sndseq": true, "animdefs": true, "textures": true,
	"gldefs": true, "keyconf": true, "menudef": true, "language": true, "lockdefs": true,
	"cvarinfo": true, "decaldef": true, "modeldef": true, "voxeldef": true, "fontdefs": true,
	"palvers": true, "playpal": true, "colormap": true, "dmxgus": true, "genmidi": true,
	"pnames": true, "texture1": true, "texture2": true, "animated": true, "switches": true,
	"complvl": true, "dehacked": true, "x11r6rgb": true, "loadacs": true, "s_skin": true,
	"terrain": true, "reverbs": true, "skyboxes": true, "teaminfo": true, "sbarinfo": true,
	"conversat": true,
}

func junk(name string) bool {
	b := strings.ToLower(path.Base(name))
	return strings.HasPrefix(name, "__MACOSX/") || b == ".ds_store" || b == "thumbs.db" || strings.HasPrefix(b, "._")
}

// pk3Shaped reports a zip laid out as a PK3 at its top, which engines load as it is.
func pk3Shaped(files []*zip.File) bool {
	for _, f := range files {
		if junk(f.Name) {
			continue
		}
		first, _, found := strings.Cut(f.Name, "/")
		if found {
			if namespaceFolders[strings.ToLower(first)] {
				return true
			}
			continue
		}
		if rootLumps[stem(first)] {
			return true
		}
	}
	return false
}

func stem(name string) string {
	b := strings.ToLower(path.Base(name))
	return strings.TrimSuffix(b, path.Ext(b))
}

// Wrapped reports whether the zip at zipPath wraps game files, and if so extracts the
// ones to load into destDir and returns their paths in load order. The main file is the
// largest WAD/PK3 member; DEH/BEX members named like it are loaded after it. Other
// members (readmes, optional add-on WADs) are not extracted; their names are in skipped.
func Wrapped(zipPath, destDir string) (loads []string, skipped []string, wrapped bool, err error) {
	return WrappedVerify(zipPath, destDir, false)
}

// WrappedVerify is Wrapped; with verify, a file already extracted is checked against the zip
// member's CRC-32 (not only its size) and extracted again when it differs.
func WrappedVerify(zipPath, destDir string, verify bool) (loads []string, skipped []string, wrapped bool, err error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, nil, false, nil // not a readable zip: let the engine decide
	}
	defer zr.Close()
	if pk3Shaped(zr.File) {
		return nil, nil, false, nil // a PK3 in all but name: the engine loads it whole
	}

	var main *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || junk(f.Name) || !isGame(f.Name) {
			continue
		}
		if main == nil || f.UncompressedSize64 > main.UncompressedSize64 {
			main = f
		}
	}
	if main == nil {
		return nil, nil, false, nil
	}
	want := []*zip.File{main}
	for _, f := range zr.File {
		switch {
		case f == main || f.FileInfo().IsDir() || junk(f.Name):
		case isPatch(f.Name) && stem(f.Name) == stem(main.Name):
			want = append(want, f)
		case isGame(f.Name):
			skipped = append(skipped, path.Base(f.Name))
		}
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return nil, nil, true, err
	}
	seen := map[string]bool{}
	for _, f := range want {
		name := fsutil.SafeName(path.Base(f.Name))
		if seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		dest := filepath.Join(destDir, name)
		if err := extract(f, dest, verify); err != nil {
			return nil, nil, true, fmt.Errorf("%s: %w", f.Name, err)
		}
		loads = append(loads, dest)
	}
	return loads, skipped, true, nil
}

func extract(f *zip.File, dest string, verify bool) error {
	if f.UncompressedSize64 > maxMember {
		return fmt.Errorf("member too large (%d bytes)", f.UncompressedSize64)
	}
	if st, err := os.Stat(dest); err == nil && uint64(st.Size()) == f.UncompressedSize64 && (!verify || sameCRC(dest, f.CRC32)) {
		return nil // already extracted; the zip's CRC was verified when it was written
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	part := dest + ".part"
	out, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(rc, int64(f.UncompressedSize64)+1)) // reads to EOF so the CRC is checked
	cerr := out.Close()
	if err == nil {
		err = cerr
	}
	if err == nil && uint64(n) != f.UncompressedSize64 {
		err = fmt.Errorf("extracted %d bytes, expected %d", n, f.UncompressedSize64)
	}
	if err != nil {
		os.Remove(part)
		return err
	}
	return os.Rename(part, dest)
}

// sameCRC reports whether the file at p has the CRC-32 want.
func sameCRC(p string, want uint32) bool {
	fh, err := os.Open(p)
	if err != nil {
		return false
	}
	defer fh.Close()
	h := crc32.NewIEEE()
	if _, err := io.Copy(h, fh); err != nil {
		return false
	}
	return h.Sum32() == want
}
