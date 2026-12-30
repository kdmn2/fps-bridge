package quake

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestXash64WithSteamsLibraries(t *testing.T) {
	const elf64, elf32 = "\x7fELF\x02\x01", "\x7fELF\x01\x01"
	home := t.TempDir()
	apps := filepath.Join(home, "Downloads")
	p64 := program(t, filepath.Join(apps, "xash3d-fwgs-amd64.appimage"), elf64)
	base := filepath.Join(home, "Half-Life")
	touchFile(t, filepath.Join(base, "valve", "cl_dlls", "client.so"))
	run := func(path, baseGame string) error {
		_, err := (Launch{Spec: &HalfLife, BaseDir: base, Gamedir: "backrooms", BaseGame: baseGame}).Command(Port{Name: "Xash3D FWGS", Path: path})
		return err
	}
	if ps := HalfLife.ScanPorts(home, nil, nil); len(ps) != 1 || ps[0].Path != p64 {
		t.Fatalf("only the 64-bit one: %+v", ps)
	}
	if err := run(p64, "halflife"); err == nil || !strings.Contains(err.Error(), "i386") {
		t.Fatalf("64-bit with Steam's libraries: %v", err)
	}
	p32 := program(t, filepath.Join(apps, "xash3d-fwgs-i386.AppImage"), elf32)
	if ps := HalfLife.ScanPorts(home, nil, nil); len(ps) != 1 || ps[0] != (Port{Name: "Xash3D FWGS", Path: p32}) {
		t.Fatalf("both: %+v", ps)
	}
	for _, ok := range []string{
		p32,
		program(t, filepath.Join(home, "bin", "xash3d"), elf64),                      // a distribution's, with libraries of its own
		program(t, filepath.Join(home, "x", "xash3d-amd64.AppImage"), "#!/bin/sh\n"), // a script
	} {
		if err := run(ok, "halflife"); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	// 64-bit libraries in the expansion's folder, then in the mod's.
	touchFile(t, filepath.Join(base, "gearbox", "cl_dlls", "client_amd64.so"))
	if err := run(p64, "opfor"); err != nil {
		t.Error(err)
	}
	if err := run(p64, "halflife"); err == nil {
		t.Error("the expansion's libraries do not count for Half-Life")
	}
	touchFile(t, filepath.Join(base, "backrooms", "cl_dlls", "client_amd64.so"))
	if err := run(p64, "halflife"); err != nil {
		t.Error(err)
	}
}
