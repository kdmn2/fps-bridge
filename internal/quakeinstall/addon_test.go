package quakeinstall

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAddonFiles(t *testing.T) {
	dir := t.TempDir()
	maps := writeZip(t, dir, "maps.zip", member{name: "MAPS/ad_roj1.bsp", body: "B"}, member{name: "maps/ad_roj1.lit", body: "L"},
		member{name: "readme.txt", body: "r"}, member{name: "shot.jpg", body: "j"})
	if got, err := AddonFiles([]Source{{Zip: maps, Name: "maps.zip"}}); err != nil || strings.Join(got, ",") != "maps/ad_roj1.bsp,maps/ad_roj1.lit" {
		t.Fatalf("%v %v", got, err)
	}
	loose := writeZip(t, dir, "loose.zip", member{name: "x.bsp", body: "X"})
	if got, err := AddonFiles([]Source{{Zip: loose, Name: "loose.zip", InstallDir: "maps"}}); err != nil || strings.Join(got, ",") != "maps/x.bsp" {
		t.Fatalf("loose: %v %v", got, err)
	}
	for name, ms := range map[string][]member{
		"progs": {{name: "maps/a.bsp", body: "a"}, {name: "progs.dat", body: "p"}},
		"sound": {{name: "maps/a.bsp", body: "a"}, {name: "sound/a.wav", body: "w"}},
		"deep":  {{name: "maps/sub/a.bsp", body: "a"}},
		"none":  {{name: "readme.txt", body: "r"}},
	} {
		z := writeZip(t, dir, name+".zip", ms...)
		if _, err := AddonFiles([]Source{{Zip: z, Name: name}}); !errors.Is(err, ErrNotAddon) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAddonInstallUpdateRemove(t *testing.T) {
	base := t.TempDir()
	dl := t.TempDir()
	ad := writeZip(t, dl, "ad.zip", member{name: "progs.dat", body: "AD"}, member{name: "maps/start.bsp", body: "AD-START"})
	if _, err := Install(base, "ad", []Source{{Zip: ad, Name: "ad.zip"}}, Options{PackageID: "pkg_ad", ReleaseID: "r1"}); err != nil {
		t.Fatal(err)
	}
	gamedir := filepath.Join(base, "ad")
	os.WriteFile(filepath.Join(gamedir, "s0.sav"), []byte("SAVE"), 0o644)

	v1 := writeZip(t, dl, "roj1.zip", member{name: "maps/ad_roj1.bsp", body: "ROJ1"}, member{name: "maps/ad_roj1.lit", body: "LIT"}, member{name: "readme.txt", body: "r"})
	o := AddonOptions{PackageID: "pkg_roj", ReleaseID: "a1", BasePackageID: "pkg_ad"}
	files, err := InstallAddon(base, "ad", []Source{{Zip: v1, Name: "roj1.zip"}}, o)
	if err != nil || strings.Join(files, ",") != "maps/ad_roj1.bsp,maps/ad_roj1.lit" {
		t.Fatalf("%v %v", files, err)
	}
	if readFile(t, filepath.Join(gamedir, "maps", "ad_roj1.bsp")) != "ROJ1" || readFile(t, filepath.Join(gamedir, "maps", "start.bsp")) != "AD-START" {
		t.Fatal("add-on not beside the mod")
	}
	if _, err := os.Stat(filepath.Join(gamedir, "readme.txt")); err == nil {
		t.Fatal("readme installed")
	}
	if got, rel, ok := AddonInstalled(base, "ad", "pkg_roj"); !ok || rel != "a1" || len(got) != 2 {
		t.Fatalf("installed %v %q %v", got, rel, ok)
	}
	if owner, _, _ := Owner(base, "ad"); owner != "pkg_ad" {
		t.Fatal("the mod's marker changed")
	}

	// The base mod is updated: the add-on's files and the save stay.
	ad2 := writeZip(t, dl, "ad2.zip", member{name: "progs.dat", body: "AD2"}, member{name: "maps/start.bsp", body: "AD-START2"})
	if _, err := Install(base, "ad", []Source{{Zip: ad2, Name: "ad2.zip"}}, Options{PackageID: "pkg_ad", ReleaseID: "r2"}); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(gamedir, "maps", "ad_roj1.bsp")) != "ROJ1" || readFile(t, filepath.Join(gamedir, "progs.dat")) != "AD2" {
		t.Fatal("base update lost the add-on")
	}
	if _, _, ok := AddonInstalled(base, "ad", "pkg_roj"); !ok {
		t.Fatal("add-on marker lost on base update")
	}

	// A new release of the add-on drops the file it no longer has.
	v2 := writeZip(t, dl, "roj2.zip", member{name: "maps/ad_roj1.bsp", body: "ROJ1-v2"})
	if _, err := InstallAddon(base, "ad", []Source{{Zip: v2, Name: "roj2.zip"}}, AddonOptions{PackageID: "pkg_roj", ReleaseID: "a2", BasePackageID: "pkg_ad"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(gamedir, "maps", "ad_roj1.lit")); err == nil {
		t.Fatal("old add-on file kept")
	}

	// Another add-on with a map of the mod's name, or of the first add-on's, clashes.
	clash := writeZip(t, dl, "clash.zip", member{name: "maps/start.bsp", body: "MINE"})
	if _, err := InstallAddon(base, "ad", []Source{{Zip: clash, Name: "clash.zip"}}, AddonOptions{PackageID: "pkg_x", BasePackageID: "pkg_ad"}); !errors.Is(err, ErrAddonClash) {
		t.Fatalf("clash with the mod: %v", err)
	}
	clash2 := writeZip(t, dl, "clash2.zip", member{name: "maps/AD_ROJ1.BSP", body: "MINE"})
	if _, err := InstallAddon(base, "ad", []Source{{Zip: clash2, Name: "clash2.zip"}}, AddonOptions{PackageID: "pkg_x", BasePackageID: "pkg_ad"}); !errors.Is(err, ErrAddonClash) {
		t.Fatalf("clash with an add-on: %v", err)
	}
	if readFile(t, filepath.Join(gamedir, "maps", "start.bsp")) != "AD-START2" {
		t.Fatal("clash wrote")
	}
	// The folder of another package is refused.
	if _, err := InstallAddon(base, "ad", []Source{{Zip: v2, Name: "roj2.zip"}}, AddonOptions{PackageID: "pkg_roj", BasePackageID: "pkg_other"}); err == nil {
		t.Fatal("installed into another package's folder")
	}

	// Removing the add-on leaves the mod and the save.
	if err := RemoveAddon(base, "ad", "pkg_roj"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(gamedir, "maps", "ad_roj1.bsp")); err == nil {
		t.Fatal("add-on file left")
	}
	if readFile(t, filepath.Join(gamedir, "maps", "start.bsp")) != "AD-START2" || readFile(t, filepath.Join(gamedir, "s0.sav")) != "SAVE" {
		t.Fatal("removal touched the mod or the save")
	}
	if _, _, ok := AddonInstalled(base, "ad", "pkg_roj"); ok {
		t.Fatal("marker left")
	}
	if err := RemoveAddon(base, "ad", "pkg_roj"); err != nil {
		t.Fatalf("second removal: %v", err)
	}
}
