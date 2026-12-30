package quake

import (
	"debug/elf"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// is64Bit reports whether the program at p is a 64-bit one, by its header; ok is false when it is
// not a Linux program (a script).
func is64Bit(p string) (yes, ok bool) {
	f, err := os.Open(p)
	if err != nil {
		return false, false
	}
	defer f.Close()
	h := make([]byte, 5)
	if _, err := io.ReadFull(f, h); err != nil || string(h[:4]) != elf.ELFMAG {
		return false, false
	}
	return elf.Class(h[4]) == elf.ELFCLASS64, true
}

// xashAppImage64 reports whether p is the 64-bit AppImage of Xash3D. It brings no game libraries;
// other builds may have theirs elsewhere.
func xashAppImage64(p Port) bool {
	if !strings.HasSuffix(strings.ToLower(p.Path), ".appimage") {
		return false
	}
	yes, ok := is64Bit(p.Path)
	return yes && ok
}

// XashMismatch says why the port cannot run Half-Life from baseDir with the game libraries of the
// folders in dirs (a mod's, an expansion's) or valve, nil when nothing speaks against it: Steam's Half-Life has 32-bit game libraries only
// (client.so), and a 64-bit Xash3D looks for client_amd64.so and stops without it.
func XashMismatch(p Port, baseDir string, dirs ...string) error {
	if p.Name == SteamHalfLife || baseDir == "" || os.Getenv("XASH3D_RODIR") != "" || !xashAppImage64(p) {
		return nil
	}
	has32 := false
	for _, dir := range append(dirs, "valve") {
		if dir == "" {
			continue
		}
		libs := filepath.Join(baseDir, dir, "cl_dlls")
		if fileExists(filepath.Join(libs, "client_amd64.so")) {
			return nil
		}
		has32 = has32 || fileExists(filepath.Join(libs, "client.so"))
	}
	if !has32 {
		return nil // no Linux libraries at all: another problem, which the port explains itself
	}
	return errors.New(filepath.Base(p.Path) + " is the 64-bit Xash3D, and Steam's Half-Life has 32-bit game libraries only. " +
		"Download xash3d-fwgs-i386.AppImage (github.com/FWGS/xash3d-fwgs, Releases) and find ports again, or choose Steam as the port")
}
