package savesync

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

const (
	gamedirBuild = "\x7fELF .ironwail"
	userDirBuild = "\x7fELF .ironwail Couldn't determine userspace directory"
)

// ironwailDevice has Ironwail and vkQuake and one mod; its Ironwail is the given build.
func ironwailDevice(t *testing.T, srv *fakeServer, build string) (d Deps, port, gd, user string) {
	d, root := setup(t, "steamdeck")
	d.API = srv
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	base := filepath.Join(root, "quake")
	d.State.Quake = map[string]state.QuakePackage{"q1": {Title: "Minak", BaseDir: base, Gamedir: "ad_tower"}}
	port = fakePort(t, root, "ironwail")
	write(t, port, build)
	d.Cfg.Quake.Ports = []quake.Port{{Name: "vkQuake", Path: fakePort(t, root, "vkquake")}, {Name: "Ironwail", Path: port}}
	d.Cfg.Quake.Port = "Ironwail"
	gd = filepath.Join(base, "ad_tower")
	write(t, filepath.Join(gd, "maps", "ad_tower.bsp"), "map")
	return d, port, gd, filepath.Join(home, ".ironwail", "ad_tower")
}

func mustSync(t *testing.T, d Deps) *Result {
	t.Helper()
	res, err := Sync(context.Background(), d)
	if err != nil || len(res.Warnings) > 0 {
		t.Fatalf("%v %+v", err, res)
	}
	return res
}

func gone(t *testing.T, path string) {
	t.Helper()
	if fsutil.Exists(path) {
		t.Fatalf("%s is still there", path)
	}
}

// A device whose Ironwail never ran yet gets the saves of another device where that build reads them.
func TestIronwailUserDirBuildFreshDevice(t *testing.T) {
	srv := newFake()
	srv.files["steamdeck|package/q1|ironwail/s0.sav"] = &fakeFile{[]byte("laptop"), 1}
	d, _, gd, user := ironwailDevice(t, srv, userDirBuild)
	mustSync(t, d)
	if read(t, filepath.Join(user, "s0.sav")) != "laptop" {
		t.Fatal("not in the user folder")
	}
	gone(t, filepath.Join(gd, "s0.sav"))
}

// Changing builds takes the saves along both ways, and vkQuake's stay vkQuake's.
func TestIronwailSavesFollowTheBuild(t *testing.T) {
	srv := newFake()
	srv.files["steamdeck|package/q1|ironwail/s0.sav"] = &fakeFile{[]byte("iw0"), 1}
	srv.files["steamdeck|package/q1|ironwail/s1.sav"] = &fakeFile{[]byte("iw1"), 1}
	srv.files["steamdeck|package/q1|vkquake/s0.sav"] = &fakeFile{[]byte("vk0"), 1}
	d, port, gd, user := ironwailDevice(t, srv, gamedirBuild)
	mustSync(t, d)
	if read(t, filepath.Join(gd, "s0.sav")) != "iw0" {
		t.Fatal("the gamedir build reads the gamedir")
	}

	write(t, port, userDirBuild)
	mustSync(t, d)
	if read(t, filepath.Join(user, "s0.sav")) != "iw0" || read(t, filepath.Join(user, "s1.sav")) != "iw1" {
		t.Fatal("saves did not follow")
	}
	if read(t, filepath.Join(gd, "s0.sav")) != "vk0" {
		t.Fatal("vkQuake's save should be in the gamedir now")
	}
	gone(t, filepath.Join(gd, "s1.sav"))
	if srv.files["steamdeck|package/q1|vkquake/s1.sav"] != nil {
		t.Fatal("Ironwail's save was uploaded as vkQuake's")
	}

	// Played on in both ports: each save goes to its own place, and nothing moves.
	write(t, filepath.Join(user, "s0.sav"), "iw0 later")
	write(t, filepath.Join(gd, "s0.sav"), "vk0 later")
	mustSync(t, d)
	if string(srv.files["steamdeck|package/q1|ironwail/s0.sav"].data) != "iw0 later" || string(srv.files["steamdeck|package/q1|vkquake/s0.sav"].data) != "vk0 later" {
		t.Fatal("saves mixed up")
	}
}

// Back on a gamedir build: the newer save of the user folder replaces the stale one, which is kept.
func TestIronwailSavesBackToTheGamedir(t *testing.T) {
	srv := newFake()
	d, port, gd, user := ironwailDevice(t, srv, userDirBuild)
	d.Cfg.Quake.Ports = d.Cfg.Quake.Ports[1:] // Ironwail only
	write(t, filepath.Join(gd, "s0.sav"), "old")
	past := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(gd, "s0.sav"), past, past)
	write(t, filepath.Join(user, "s0.sav"), "new")
	mustSync(t, d)
	if read(t, filepath.Join(user, "s0.sav")) != "new" || read(t, filepath.Join(gd, "s0.sav")) != "old" {
		t.Fatal("the newer save must stay, and the old one is no other port's")
	}
	write(t, port, gamedirBuild)
	mustSync(t, d)
	if read(t, filepath.Join(gd, "s0.sav")) != "new" {
		t.Fatal("not brought back")
	}
	if m, _ := filepath.Glob(filepath.Join(gd, "s0.before-pull-*.sav")); len(m) != 1 || read(t, m[0]) != "old" {
		t.Fatalf("the old save was not kept: %v", m)
	}
	if string(srv.files["steamdeck|package/q1|ironwail/s0.sav"].data) != "new" {
		t.Fatal("server has the wrong save")
	}
}

// A save in the gamedir that was never synced as Ironwail's may be vkQuake's: it stays.
func TestIronwailLeavesUnknownSaves(t *testing.T) {
	srv := newFake()
	d, _, gd, user := ironwailDevice(t, srv, userDirBuild)
	write(t, filepath.Join(gd, "s0.sav"), "whose?")
	mustSync(t, d)
	gone(t, filepath.Join(user, "s0.sav"))
	if read(t, filepath.Join(gd, "s0.sav")) != "whose?" {
		t.Fatal("touched")
	}
}
