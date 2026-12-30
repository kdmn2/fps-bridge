package quakeinstall

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"fps-bridge/internal/quake"
)

type member struct {
	name, body string
	mode       fs.FileMode // 0 = regular file
}

func writeZip(t *testing.T, dir, name string, ms ...member) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, m := range ms {
		h := &zip.FileHeader{Name: m.name, Method: zip.Deflate}
		if m.mode != 0 {
			h.SetMode(m.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(m.body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// tree lists the files below dir as "path=content", without the marker.
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == Marker {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		b, _ := os.ReadFile(p)
		out = append(out, filepath.ToSlash(rel)+"="+string(b))
		return nil
	})
	sort.Strings(out)
	return out
}

func TestInstall(t *testing.T) {
	type zipSpec struct {
		root, installDir string
		members          []member
	}
	cases := []struct {
		name    string
		zips    []zipSpec
		want    []string // files in the gamedir
		wantErr string
	}{
		{
			name: "wrapper folder as root",
			zips: []zipSpec{{root: "ad", members: []member{
				{name: "ad/", mode: fs.ModeDir | 0o755},
				{name: "ad/pak0.pak", body: "AD"},
				{name: "ad/maps/start.bsp", body: "START"},
				{name: "readme.txt", body: "outside the root"},
			}}},
			want: []string{"maps/start.bsp=START", "pak0.pak=AD"},
		},
		{
			name: "zip root",
			zips: []zipSpec{{root: "", members: []member{
				{name: "pak0.pak", body: "MOD"},
				{name: "progs.dat", body: "QC"},
				{name: "__MACOSX/._pak0.pak", body: "junk"},
			}}},
			want: []string{"pak0.pak=MOD", "progs.dat=QC"},
		},
		{
			name: "root matched without regard to case, backslashes accepted",
			zips: []zipSpec{{root: "Copper/", members: []member{
				{name: `copper\pak0.pak`, body: "CU"},
			}}},
			want: []string{"pak0.pak=CU"},
		},
		{
			name: "dependency then mod: the mod overwrites",
			zips: []zipSpec{
				{root: "copper", members: []member{
					{name: "copper/progs.dat", body: "COPPER"},
					{name: "copper/gfx/conback.lmp", body: "CU-BACK"},
					{name: "copper/Maps/e1m1.bsp", body: "CU-E1M1"},
				}},
				{root: "", members: []member{
					{name: "progs.dat", body: "MOD"},
					{name: "maps/e1m1.bsp", body: "MOD-E1M1"}, // same file, other case
					{name: "maps/mymap.bsp", body: "MINE"},
				}},
			},
			want: []string{"gfx/conback.lmp=CU-BACK", "maps/e1m1.bsp=MOD-E1M1", "maps/mymap.bsp=MINE", "progs.dat=MOD"},
		},
		{
			name: "loose maps into maps/",
			zips: []zipSpec{{installDir: "maps", members: []member{
				{name: "basetohell.bsp", body: "BSP"},
				{name: "basetohell.lit", body: "LIT"},
				{name: "readme.txt", body: "README"},
			}}},
			want: []string{"maps/basetohell.bsp=BSP", "maps/basetohell.lit=LIT", "maps/readme.txt=README"},
		},
		{
			name: "mod, then loose maps with an archive root on top",
			zips: []zipSpec{
				{members: []member{{name: "progs.dat", body: "QC"}, {name: "maps/e1m1.bsp", body: "OLD"}}},
				{root: "id1/maps", installDir: "maps", members: []member{
					{name: "id1/maps/E1M1.bsp", body: "NEW"},
					{name: "id1/maps/sub/x.bsp", body: "X"},
					{name: "other/skip.bsp", body: "skipped"},
				}},
			},
			want: []string{"maps/E1M1.bsp=NEW", "maps/sub/x.bsp=X", "progs.dat=QC"},
		},
		{name: "unknown install folder", zips: []zipSpec{{installDir: "gfx", members: []member{{name: "a.lmp", body: "x"}}}}, wantErr: "unknown install folder"},
		{name: "install folder escaping", zips: []zipSpec{{installDir: "../maps", members: []member{{name: "a.bsp", body: "x"}}}}, wantErr: "unknown install folder"},
		{name: "dot-dot under maps", zips: []zipSpec{{installDir: "maps", members: []member{{name: "../../evil.bsp", body: "x"}}}}, wantErr: "unsafe path"},
		{name: "dot-dot", zips: []zipSpec{{members: []member{{name: "../evil.cfg", body: "x"}}}}, wantErr: "unsafe path"},
		{name: "dot-dot inside root", zips: []zipSpec{{root: "ad", members: []member{{name: "ad/../../evil", body: "x"}}}}, wantErr: "unsafe path"},
		{name: "backslash dot-dot", zips: []zipSpec{{members: []member{{name: `maps\..\..\evil`, body: "x"}}}}, wantErr: "unsafe path"},
		{name: "absolute", zips: []zipSpec{{members: []member{{name: "/etc/evil", body: "x"}}}}, wantErr: "unsafe path"},
		{name: "drive letter", zips: []zipSpec{{members: []member{{name: "C:/evil", body: "x"}}}}, wantErr: "unsafe path"},
		{name: "symlink", zips: []zipSpec{{members: []member{{name: "link", body: "/etc/passwd", mode: fs.ModeSymlink | 0o777}}}}, wantErr: "symbolic link"},
		{name: "root not in zip", zips: []zipSpec{{root: "nothere", members: []member{{name: "pak0.pak", body: "x"}}}}, wantErr: "no files under"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			base := filepath.Join(tmp, "quake")
			os.MkdirAll(filepath.Join(base, "id1"), 0o755)
			var srcs []Source
			for i, z := range tc.zips {
				name := string(rune('a'+i)) + ".zip"
				srcs = append(srcs, Source{Zip: writeZip(t, tmp, name, z.members...), Name: name, Root: z.root, InstallDir: z.installDir})
			}
			files, err := Install(base, "mymod", srcs, Options{PackageID: "p1", ReleaseID: "r1"})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				if _, serr := os.Stat(filepath.Join(base, "mymod")); serr == nil {
					t.Fatal("gamedir created despite the error")
				}
				if _, serr := os.Stat(filepath.Join(tmp, "evil")); serr == nil {
					t.Fatal("file written outside the base folder")
				}
				ents, _ := os.ReadDir(base)
				if len(ents) != 1 {
					t.Fatalf("leftovers in base folder: %v", ents)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := tree(t, filepath.Join(base, "mymod"))
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
			if len(files) != len(tc.want) {
				t.Fatalf("files = %v", files)
			}
			if owner, ok, err := Owner(base, "mymod"); err != nil || !ok || owner != "p1" {
				t.Fatalf("owner = %q %v %v", owner, ok, err)
			}
		})
	}
}

func TestReinstallKeepsSavesAndRemoveKeepsThem(t *testing.T) {
	tmp := t.TempDir()
	base := filepath.Join(tmp, "quake")
	os.MkdirAll(base, 0o755)
	v1 := writeZip(t, tmp, "v1.zip", member{name: "pak0.pak", body: "V1"}, member{name: "maps/old.bsp", body: "OLD"})
	if _, err := Install(base, "mod", []Source{{Zip: v1, Name: "v1.zip"}}, Options{PackageID: "p"}); err != nil {
		t.Fatal(err)
	}
	gd := filepath.Join(base, "mod")
	os.WriteFile(filepath.Join(gd, "s0.sav"), []byte("SAVE"), 0o644)
	os.WriteFile(filepath.Join(gd, "config.cfg"), []byte("CFG"), 0o644)

	v2 := writeZip(t, tmp, "v2.zip", member{name: "pak0.pak", body: "V2"}, member{name: "config.cfg", body: "SHIPPED"})
	files, err := Install(base, "mod", []Source{{Zip: v2, Name: "v2.zip"}}, Options{PackageID: "p"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"config.cfg=CFG", "pak0.pak=V2", "s0.sav=SAVE"} // old.bsp gone, the player's config kept
	if got := tree(t, gd); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("after reinstall: %v", got)
	}
	if strings.Join(files, ",") != "pak0.pak" {
		t.Fatalf("installed files = %v", files)
	}

	if _, err := Install(base, "mod", []Source{{Zip: v2, Name: "v2.zip"}}, Options{PackageID: "other"}); err == nil {
		t.Fatal("another package took over the gamedir")
	}

	kept, err := Remove(base, "mod", "p")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(kept, ",") != "config.cfg,s0.sav" {
		t.Fatalf("kept = %v", kept)
	}
	if _, err := os.Stat(filepath.Join(gd, "pak0.pak")); err == nil {
		t.Fatal("installed file not removed")
	}
	// The folder still belongs to the bridge, so the package can come back.
	if _, err := Install(base, "mod", []Source{{Zip: v2, Name: "v2.zip"}}, Options{PackageID: "p"}); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(gd, "s0.sav"))
	os.Remove(filepath.Join(gd, "config.cfg"))
	if _, err := Remove(base, "mod", "p"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(gd); err == nil {
		t.Fatal("empty gamedir left behind")
	}
}

func TestRefusesForeignAndReservedFolders(t *testing.T) {
	tmp := t.TempDir()
	base := filepath.Join(tmp, "quake")
	os.MkdirAll(filepath.Join(base, "ad"), 0o755)
	os.WriteFile(filepath.Join(base, "ad", "pak0.pak"), []byte("MINE"), 0o644)
	z := writeZip(t, tmp, "m.zip", member{name: "pak0.pak", body: "BRIDGE"})
	if _, err := Install(base, "ad", []Source{{Zip: z, Name: "m.zip"}}, Options{PackageID: "p"}); err == nil || !strings.Contains(err.Error(), "not created by the bridge") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(base, "ad", "pak0.pak")); string(b) != "MINE" {
		t.Fatal("foreign gamedir was changed")
	}
	if _, err := Remove(base, "ad", "p"); err == nil {
		t.Fatal("removed a foreign gamedir")
	}
	for _, g := range []string{"id1", "ID1", "hipnotic", "rogue", "..", ".", "a/b", "", ".hidden"} {
		if _, err := Install(base, g, []Source{{Zip: z, Name: "m.zip"}}, Options{PackageID: "p"}); err == nil {
			t.Fatalf("installed into %q", g)
		}
	}
	if _, err := Install(base, "quake2", []Source{{Zip: z, Name: "m.zip"}}, Options{PackageID: "p", Reserved: []string{"quake2"}}); err == nil {
		t.Fatal("installed into an extra reserved folder")
	}
}

func TestSizeCap(t *testing.T) {
	old := MaxTotal
	MaxTotal = 10
	defer func() { MaxTotal = old }()
	tmp := t.TempDir()
	z := writeZip(t, tmp, "big.zip", member{name: "a", body: "123456"}, member{name: "b", body: "123456"})
	if _, err := Install(tmp, "mod", []Source{{Zip: z, Name: "big.zip"}}, Options{PackageID: "p"}); err == nil || !strings.Contains(err.Error(), "exceed") {
		t.Fatalf("err = %v", err)
	}
}

// A gamedir installed before the rename carries the old marker: it still counts as ours, and the next
// install replaces the old marker with the new one.
func TestLegacyMarkerIsAdopted(t *testing.T) {
	tmp := t.TempDir()
	base := filepath.Join(tmp, "quake")
	gd := filepath.Join(base, "mod")
	os.MkdirAll(gd, 0o755)
	os.WriteFile(filepath.Join(gd, LegacyMarker), []byte(`{"packageId":"p","releaseId":"r0","files":["pak0.pak"]}`), 0o644)
	os.WriteFile(filepath.Join(gd, "pak0.pak"), []byte("V0"), 0o644)
	os.WriteFile(filepath.Join(gd, "s0.sav"), []byte("SAVE"), 0o644)

	if id, ok, err := Owner(base, "mod"); err != nil || !ok || id != "p" {
		t.Fatalf("Owner = %q %v %v", id, ok, err)
	}
	v1 := writeZip(t, tmp, "v1.zip", member{name: "pak0.pak", body: "V1"})
	if _, err := Install(base, "mod", []Source{{Zip: v1, Name: "v1.zip"}}, Options{PackageID: "p"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(gd, LegacyMarker)); err == nil {
		t.Fatal("old marker still there")
	}
	if _, err := os.Stat(filepath.Join(gd, Marker)); err != nil {
		t.Fatal("new marker missing")
	}
	want := "pak0.pak=V1,s0.sav=SAVE"
	if got := strings.Join(tree(t, gd), ","); got != want {
		t.Fatalf("tree = %s, want %s", got, want)
	}
}

// The numbered links vkQuake2 needs (quake.NumberPaks) go with their paks, so removing a mod
// leaves no folder behind.
func TestRemoveTakesNumberedPakLinks(t *testing.T) {
	tmp := t.TempDir()
	base := filepath.Join(tmp, "quake [2]")
	os.MkdirAll(base, 0o755)
	z := writeZip(t, tmp, "zer0.zip", member{name: "Zer0.pak", body: "PAK"})
	if _, err := Install(base, "zer0", []Source{{Zip: z, Name: "zer0.zip"}}, Options{PackageID: "p"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("zer0.pak", filepath.Join(base, "zer0", "pak0.pak")); err != nil {
		t.Fatal(err)
	}
	if kept, err := Remove(base, "zer0", "p"); err != nil || len(kept) != 0 {
		t.Fatalf("kept %v %v", kept, err)
	}
	if _, err := os.Stat(filepath.Join(base, "zer0")); err == nil {
		t.Fatal("folder left behind")
	}
}

// Stroggos Supply Station ships supstat/Pak9.pak: engines on Linux only find pak9.pak. Installing
// again repairs a copy made by an older bridge, also with a link the player made to help.
func TestPaksGetTheNameTheEngineFinds(t *testing.T) {
	tmp := t.TempDir()
	base := filepath.Join(tmp, "q2")
	gd := filepath.Join(base, "supstat")
	os.MkdirAll(gd, 0o755)
	z := writeZip(t, tmp, "sup.zip", member{name: "supstat/Pak9.pak", body: "PAK"}, member{name: "supstat/Extra.pak", body: "X"},
		member{name: "supstat/docs/Pak1.pak", body: "D"})
	src := []Source{{Zip: z, Name: "sup.zip", Root: "supstat"}}

	os.WriteFile(filepath.Join(gd, "Pak9.pak"), []byte("PAK"), 0o644)
	os.WriteFile(filepath.Join(gd, "config.cfg"), []byte("MINE"), 0o644)
	os.WriteFile(filepath.Join(gd, Marker), []byte(`{"packageId":"p","package_id":"p","files":["Pak9.pak"]}`), 0o644)
	if err := os.Symlink("Pak9.pak", filepath.Join(gd, "pak9.pak")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		files, err := Install(base, "supstat", src, Options{PackageID: "p"})
		if err != nil || strings.Join(files, ",") != "Extra.pak,docs/Pak1.pak,pak9.pak" {
			t.Fatalf("installed %v %v", files, err)
		}
		if st, err := os.Lstat(filepath.Join(gd, "pak9.pak")); err != nil || !st.Mode().IsRegular() {
			t.Fatalf("pak9.pak: %v %v", st, err)
		}
		if readFile(t, filepath.Join(gd, "pak9.pak")) != "PAK" || readFile(t, filepath.Join(gd, "config.cfg")) != "MINE" {
			t.Fatal("contents")
		}
		if _, err := os.Lstat(filepath.Join(gd, "Pak9.pak")); err == nil {
			t.Fatal("old name left behind")
		}
	}
}

// The liblist.gam the bridge writes for a map without one goes with the mod, and gives way to a
// release that has its own.
func TestOurLiblistIsNotThePlayers(t *testing.T) {
	base := t.TempDir()
	o := Options{PackageID: "p", ReleaseID: "1"}
	bsp := member{name: "Backrooms/valve/maps/backrooms.bsp", body: "map"}
	src := func(ms ...member) []Source {
		return []Source{{Zip: writeZip(t, t.TempDir(), "b.zip", ms...), Name: "b.zip", Root: "Backrooms/valve"}}
	}
	mod := filepath.Join(base, "backrooms")
	install := func(ms ...member) {
		t.Helper()
		if _, err := Install(base, "backrooms", src(ms...), o); err != nil {
			t.Fatal(err)
		}
		if err := quake.WriteLiblist(mod, "Backrooms", "halflife", "backrooms"); err != nil {
			t.Fatal(err)
		}
	}
	install(bsp)
	if !quake.IsOurLiblist(filepath.Join(mod, quake.Liblist)) {
		t.Fatal("no liblist.gam written")
	}
	install(bsp, member{name: "Backrooms/valve/liblist.gam", body: "theirs"})
	if got := strings.Join(tree(t, mod), " "); got != "liblist.gam=theirs maps/backrooms.bsp=map" {
		t.Fatalf("after the update: %s", got)
	}
	install(bsp)
	if kept, err := Remove(base, "backrooms", "p"); err != nil || len(kept) != 0 {
		t.Fatalf("removed: %v %v", kept, err)
	}
	if _, err := os.Stat(mod); !os.IsNotExist(err) {
		t.Fatal("the folder stayed")
	}
}
