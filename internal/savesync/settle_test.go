package savesync

import (
	"context"
	"path/filepath"
	"testing"

	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

func conflicts(t *testing.T, d Deps, n int) []Conflict {
	t.Helper()
	p, err := Check(context.Background(), d)
	if err != nil || len(p.Items) != n {
		t.Fatalf("%d conflicts wanted: %+v %v", n, p, err)
	}
	return p.Items
}

func settle(t *testing.T, d Deps, id string, useServer bool) {
	t.Helper()
	if err := Settle(context.Background(), d, id, useServer); err != nil {
		t.Fatal(err)
	}
	mustSync(t, d)
}

// Two files met for the first time, with the conflict copy written: either side can win.
func TestSettleFile(t *testing.T) {
	for _, useServer := range []bool{false, true} {
		srv := newFake()
		d, root := setup(t, "steamdeck")
		d.API = srv
		ini := filepath.Join(root, "uzdoom", "uzdoom.ini")
		key := "steamdeck|engine/uzdoom|uzdoom.ini"
		srv.files[key] = &fakeFile{[]byte("server"), 3}
		write(t, ini, "here")
		if res, _ := Sync(context.Background(), d); res.Conflicts != 1 {
			t.Fatalf("%+v", res)
		}
		c := conflicts(t, d, 1)[0]
		if c.Title != "uzdoom" || c.What != "settings (uzdoom.ini)" || c.Here.IsZero() || c.Server.IsZero() {
			t.Fatalf("%+v", c)
		}
		settle(t, d, c.ID, useServer)
		want := map[bool]string{false: "here", true: "server"}[useServer]
		if read(t, ini) != want || string(srv.files[key].data) != want {
			t.Fatalf("useServer %v: here %q, server %q", useServer, read(t, ini), srv.files[key].data)
		}
		conflicts(t, d, 0)
		if m, _ := filepath.Glob(filepath.Join(root, "uzdoom", "*.conflict-*")); len(m) != 0 {
			t.Fatalf("left behind: %v", m)
		}
		if m, _ := filepath.Glob(filepath.Join(root, "uzdoom", "*.before-pull-*")); useServer && (len(m) != 1 || read(t, m[0]) != "here") {
			t.Fatalf("this device's version was not kept: %v", m)
		}
		if Settle(context.Background(), d, "engine/uzdoom|nope.ini", true) == nil {
			t.Fatal("an unknown save must fail")
		}
	}
}

// A Quake II slot is settled whole, its other files included, and other slots are left alone.
func TestSettleQuake2Slot(t *testing.T) {
	for _, useServer := range []bool{false, true} {
		srv := newFake()
		d, root := setup(t, "steamdeck")
		d.API = srv
		home := filepath.Join(root, "home")
		t.Setenv("HOME", home)
		t.Setenv("XDG_DATA_HOME", "")
		base := filepath.Join(root, "q2")
		write(t, filepath.Join(base, "ship", "pak0.pak"), "x")
		d.State.Quake = map[string]state.QuakePackage{"p": {Game: "quake2", Title: "Slaughtership", BaseDir: base, Gamedir: "ship"}}
		d.Cfg.Settings("quake2").Ports = []quake.Port{{Name: "Yamagi Quake II", Path: fakePort(t, root, "yquake2")}}
		save := filepath.Join(home, ".yq2", "ship", "save")
		remote := func(p string) string { return "steamdeck|package/p|quake2/" + p }
		srv.files[remote("save0/server.ssv")] = &fakeFile{[]byte("S server"), 1}
		srv.files[remote("save0/game.ssv")] = &fakeFile{[]byte("S game"), 1}
		mustSync(t, d)
		// Played on both devices; here game.ssv is unchanged and a level was added.
		srv.files[remote("save0/server.ssv")] = &fakeFile{[]byte("S2 server"), 2}
		srv.files[remote("save0/game.ssv")] = &fakeFile{[]byte("S2 game"), 2}
		srv.files[remote("save1/server.ssv")] = &fakeFile{[]byte("slot 1"), 1}
		write(t, filepath.Join(save, "save0", "server.ssv"), "H server")
		write(t, filepath.Join(save, "save0", "lvl.sav"), "H level")
		write(t, filepath.Join(save, "save1", "server.ssv"), "H slot 1")
		if _, err := Sync(context.Background(), d); err != nil { // must not touch half of a slot
			t.Fatal(err)
		}
		if read(t, filepath.Join(save, "save0", "game.ssv")) != "S game" || srv.files[remote("save0/lvl.sav")] != nil {
			t.Fatal("a waiting slot was synced in part")
		}
		var id string
		for _, c := range conflicts(t, d, 2) {
			if c.What == "autosave" && c.Title == "Slaughtership" {
				id = c.ID
			}
		}
		if err := Settle(context.Background(), d, id, useServer); err != nil {
			t.Fatal(err)
		}
		if _, err := Sync(context.Background(), d); err != nil {
			t.Fatal(err)
		}
		server, game := "H server", "S game"
		if useServer {
			server, game = "S2 server", "S2 game"
			gone(t, filepath.Join(save, "save0", "lvl.sav"))
		}
		if read(t, filepath.Join(save, "save0", "server.ssv")) != server || read(t, filepath.Join(save, "save0", "game.ssv")) != game ||
			string(srv.files[remote("save0/server.ssv")].data) != server || string(srv.files[remote("save0/game.ssv")].data) != game {
			t.Fatalf("useServer %v: the slot is mixed", useServer)
		}
		if c := conflicts(t, d, 1)[0]; c.What != "save 1" || read(t, filepath.Join(save, "save1", "server.ssv")) != "H slot 1" {
			t.Fatalf("the other slot was touched: %+v", c)
		}
	}
}
