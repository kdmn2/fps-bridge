package quake

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func touch(t *testing.T, p, body string, mode os.FileMode) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func TestScanPorts(t *testing.T) {
	home := t.TempDir()
	touch(t, filepath.Join(home, "Apps", "Ironwail-0.8.0-linux-x86_64.AppImage"), "x", 0o755)
	touch(t, filepath.Join(home, "Apps", "ironwail.cfg"), "x", 0o755) // data file, everything executable
	touch(t, filepath.Join(home, "Games", "qs", "quakespasm"), "x", 0o755)
	touch(t, filepath.Join(home, "Games", "qs", "quakespasm-spiked-linux64"), "x", 0o755)
	touch(t, filepath.Join(home, "Games", "dp", "darkplaces-sdl"), "x", 0o644) // not executable
	bin := filepath.Join(home, "bin")
	touch(t, filepath.Join(bin, "fteqw64"), "x", 0o755)
	fp := filepath.Join(home, "flatpak")
	os.MkdirAll(filepath.Join(fp, "io.github.Novum.vkQuake", "current", "active"), 0o755)

	var got []string
	for _, p := range ScanPorts(home, []string{bin}, []string{fp}) {
		got = append(got, p.Label()+"="+filepath.Base(p.Path)+p.Flatpak)
	}
	want := "Ironwail (AppImage)=Ironwail-0.8.0-linux-x86_64.AppImage,Quakespasm-Spiked=quakespasm-spiked-linux64,Quakespasm=quakespasm,FTEQW=fteqw64,vkQuake (Flatpak)=.io.github.Novum.vkQuake"
	if strings.Join(got, ",") != want {
		t.Fatalf("got  %s\nwant %s", strings.Join(got, ","), want)
	}
}

func TestFindBaseDirs(t *testing.T) {
	home := t.TempDir()
	touch(t, filepath.Join(home, ".ironwail", "id1", "pak0.pak"), "p", 0o644)
	touch(t, filepath.Join(home, ".local/share/Steam/steamapps/common/Quake", "Id1", "PAK0.PAK"), "p", 0o644) // old Steam case
	touch(t, filepath.Join(home, ".local/share/Steam/steamapps/common/Quake/rerelease", "id1", "pak0.pak"), "p", 0o644)
	touch(t, filepath.Join(home, ".var/app/io.github.andrei_drexler.ironwail/data/ironwail", "id1", "pak0.pak"), "p", 0o644)
	touch(t, filepath.Join(home, "Games", "somewhere", "q1", "id1", "pak0.pak"), "p", 0o644)
	os.MkdirAll(filepath.Join(home, ".quakespasm", "id1"), 0o755) // no pak0.pak
	got := FindBaseDirs(home)
	var rel []string
	for _, g := range got {
		r, _ := filepath.Rel(home, g)
		rel = append(rel, r)
	}
	want := ".ironwail,.local/share/Steam/steamapps/common/Quake,.local/share/Steam/steamapps/common/Quake/rerelease,.var/app/io.github.andrei_drexler.ironwail/data/ironwail,Games/somewhere/q1"
	if strings.Join(rel, ",") != want {
		t.Fatalf("got  %s\nwant %s", strings.Join(rel, ","), want)
	}
}

func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func TestBaseGames(t *testing.T) {
	base := t.TempDir()
	touch(t, filepath.Join(base, "id1", "pak0.pak"), "QUAKE", 0o644)
	touch(t, filepath.Join(base, "HIPNOTIC", "PAK0.PAK"), "SOA", 0o644)
	x := &BaseGames{BaseDir: base}
	if g, err := x.Find("hipnotic", "Scourge of Armagon", []string{strings.ToUpper(hash("SOA"))}); err != nil || g.Folder != "HIPNOTIC" || g.Flag() != "-hipnotic" {
		t.Fatalf("%+v %v", g, err)
	}
	if g, err := x.Find("quake", "Quake", []string{hash("QUAKE")}); err != nil || g.Folder != "id1" || g.Flag() != "" {
		t.Fatalf("%+v %v", g, err)
	}
	if _, err := x.Find("rogue", "Dissolution of Eternity", []string{hash("DOE")}); err == nil ||
		!strings.Contains(err.Error(), "has no rogue/pak0.pak") {
		t.Fatalf("missing base game: %v", err)
	}
	// Another version of the file: the warning gives its hash to add on the server.
	_, err := x.Find("quake", "Quake", []string{hash("REMASTER")})
	if err == nil || !strings.Contains(err.Error(), hash("QUAKE")) || !strings.Contains(err.Error(), "the pak0.pak in "+filepath.Join(base, "id1")) {
		t.Fatalf("other version: %v", err)
	}
	// No trusted hashes: the slug's folder only needs a pak0.pak.
	if g, err := x.Find("quake", "", nil); err != nil || g.Folder != "id1" {
		t.Fatalf("%+v %v", g, err)
	}
	if _, err := x.Find("rogue", "", nil); err == nil {
		t.Fatal("rogue found without a rogue folder")
	}
}

func TestLaunchArgs(t *testing.T) {
	l := Launch{BaseDir: "/q", Gamedir: "ad", BaseGame: "rogue", StartMap: "start", Extra: "-width 1280  +skill 2"}
	if got := strings.Join(l.Args(), " "); got != "-basedir /q -game ad -rogue -width 1280 +skill 2 +map start" {
		t.Fatal(got)
	}
	l = Launch{BaseDir: "/q", Gamedir: "copper", BaseGame: "quake"}
	if got := strings.Join(l.Args(), " "); got != "-basedir /q -game copper" {
		t.Fatal(got)
	}
	cmd, err := l.Command(Port{Name: "Ironwail", Flatpak: "io.github.andrei_drexler.ironwail"})
	if err != nil || strings.Join(cmd.Args, " ") != "flatpak run --filesystem=/q io.github.andrei_drexler.ironwail -basedir /q -game copper" {
		t.Fatalf("%v %v", cmd, err)
	}
	if _, err := l.Command(Port{Name: "x", Path: "/does/not/exist"}); err == nil {
		t.Fatal("missing program accepted")
	}
}

func TestLocateCouchQuake(t *testing.T) {
	home := t.TempDir()
	touch(t, filepath.Join(home, "Apps", "couch-quake.png"), "x", 0o755)
	if got := LocateCouchQuake(home, nil); got != "" {
		t.Fatalf("found %s", got)
	}
	touch(t, filepath.Join(home, "Games", "CouchQuake", "CouchQuake"), "x", 0o755)
	if got := LocateCouchQuake(home, nil); filepath.Base(got) != "CouchQuake" {
		t.Fatalf("got %q", got)
	}
	bin := filepath.Join(t.TempDir(), "bin")
	touch(t, filepath.Join(bin, "couch-quake"), "x", 0o755)
	if got := LocateCouchQuake(t.TempDir(), []string{bin}); got != filepath.Join(bin, "couch-quake") {
		t.Fatalf("got %q", got)
	}
}

func TestPortMatches(t *testing.T) {
	p := Port{Name: "Ironwail", Flatpak: IronwailFlatpak}
	for _, id := range []string{"ironwail", "Ironwail (Flatpak)", IronwailFlatpak} {
		if !p.Matches(id) {
			t.Fatalf("%q did not match", id)
		}
	}
	if p.Matches("") || p.Matches("vkquake") || !p.IsIronwail() {
		t.Fatal("bad match")
	}
	if !(Port{Name: "x", Path: "/a/b/vkquake.AppImage"}).Matches("vkquake.appimage") {
		t.Fatal("program name not matched")
	}
}
