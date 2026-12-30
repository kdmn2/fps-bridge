package ctl

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fps-bridge/internal/config"
	"fps-bridge/internal/playlog"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

func TestDeviceTalksToTheServer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", home)
	var got []string
	var plays struct{ Plays []map[string]any }
	old := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		b, _ := io.ReadAll(r.Body)
		switch {
		case old || r.Header.Get("Authorization") != "Bearer stok":
			http.NotFound(w, r)
		case r.Method == "PUT":
			io.WriteString(w, `{"installs":[{"packageId":"pkg_here","title":"Here"},{"packageId":"pkg_new","title":"New"}]}`)
		case r.Method == "POST":
			json.Unmarshal(b, &plays)
			w.WriteHeader(204)
		default:
			w.WriteHeader(204)
		}
	}))
	defer srv.Close()
	cfg := config.Config{ServerURL: srv.URL, SavesToken: "stok", DeviceID: "laptop"}
	st := &state.State{Quake: map[string]state.QuakePackage{"pkg_here": {}}}
	ctx := context.Background()

	sent, err := SentPackages(ctx, cfg, st)
	if err != nil || len(sent) != 1 || sent[0].PackageID != "pkg_new" ||
		strings.Join(got, ",") != "PUT /saves/v1/devices/laptop,DELETE /saves/v1/devices/laptop/installs/pkg_here" {
		t.Fatalf("sent %v %v %v", sent, err, got)
	}

	l := playlog.Open(config.DataDir())
	l.Run(exec.Command("/bin/sh", "-c", "echo 'Error: no such map'; exit 1"), playlog.Play{Game: "quake2", PackageID: "pkg_here", Port: "Yamagi Quake II"}, true, io.Discard)
	l.Run(exec.Command("/bin/true"), playlog.Play{Game: "quake2"}, true, io.Discard) // no package: stays here
	old = true
	if err := ReportPlays(ctx, cfg); err == nil || len(l.Unreported()) != 1 {
		t.Fatalf("an older server: %v", err)
	}
	old = false
	if err := ReportPlays(ctx, cfg); err != nil || len(l.Unreported()) != 0 || len(plays.Plays) != 1 {
		t.Fatalf("report: %v %+v", err, plays)
	}
	if p := plays.Plays[0]; p["packageId"] != "pkg_here" || p["failed"] != true || !strings.Contains(p["detail"].(string), "no such map") {
		t.Fatalf("reported %+v", p)
	}
	if _, err := SentPackages(ctx, config.Config{ServerURL: srv.URL}, st); err != nil {
		t.Fatalf("without a saves token: %v", err)
	}
}

func TestPackagePort(t *testing.T) {
	dir := t.TempDir()
	exe := func(n string) string {
		p := filepath.Join(dir, n)
		os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755)
		return p
	}
	base := filepath.Join(dir, "q2")
	os.MkdirAll(filepath.Join(base, "zer0"), 0o755)
	cfg := config.Config{}
	cfg.Settings(config.GameQuake2).BaseDir = base
	cfg.Settings(config.GameQuake2).Ports = []quake.Port{{Name: "Yamagi Quake II", Path: exe("yquake2")}, {Name: "KMQuake2", Path: exe("kmquake2")}}
	st := &state.State{Quake: map[string]state.QuakePackage{"p": {Game: "quake2", BaseDir: base, Gamedir: "zer0", StartMap: "resist", Files: []string{"x"}, Port: "kmquake2"}}}
	name := func(portID string) string {
		t.Helper()
		_, n, err := GamePlayCommand(cfg, st, "quake2", "p", portID, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := name(""); n != "KMQuake2" {
		t.Fatalf("the package's port: %s", n)
	}
	if n := name("yquake2"); n != "Yamagi Quake II" {
		t.Fatalf("asked for: %s", n)
	}
	if note := portNote(cfg, "quake2", "kmquake2"); note != "" {
		t.Fatalf("note %q", note)
	}
	os.Remove(filepath.Join(dir, "kmquake2"))
	if n, note := name(""), portNote(cfg, "quake2", "kmquake2"); n != "Yamagi Quake II" || note != "made for KMQuake2, which is not on this device" {
		t.Fatalf("missing port: %s, %q", n, note)
	}
}

// The port keys a package can name on the server are those of the ports this bridge knows.
func TestPortKeysMatchTheServer(t *testing.T) {
	for family, keys := range map[string][]string{
		"quake":    {"ironwail", "quakespasm-spiked", "quakespasm", "vkquake", "fteqw", "darkplaces"},
		"quake2":   {"yamagi-quake-ii", "q2pro", "kmquake2", "vkquake2"},
		"halflife": {"half-life-steam", "xash3d-fwgs"},
		"build":    {"eduke32", "raze", "nblood", "notblood", "voidsw", "rednukem"},
	} {
		for _, k := range keys {
			if n := quake.PortName(family, k); n == k && config.Slug(n) != k || config.Slug(n) != k {
				t.Errorf("%s: %s -> %s", family, k, n)
			}
			if quake.PortName(family, k) == k && k != strings.ToLower(k) {
				t.Errorf("%s unknown", k)
			}
		}
	}
	if quake.PortName("quake2", "yamagi-quake-ii") != "Yamagi Quake II" || quake.PortName("halflife", "half-life-steam") != "Half-Life (Steam)" {
		t.Fatal("names")
	}
}

// Finding ports puts a 32-bit Xash3D in the place of a 64-bit one that cannot run Steam's Half-Life.
func TestScanReplacesXash64(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	t.Setenv("XDG_DATA_HOME", "")
	write := func(p, s string) string {
		p = filepath.Join(home, p)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o755)
		return p
	}
	p64 := write("Downloads/xash3d-fwgs-amd64.appimage", "\x7fELF\x02\x01")
	p32 := write("Downloads/xash3d-fwgs-i386.AppImage", "\x7fELF\x01\x01")
	write("hl/valve/cl_dlls/client.so", "x")
	cfg := &config.Config{}
	hl := cfg.Settings(config.GameHalfLife)
	hl.BaseDir, hl.Port = filepath.Join(home, "hl"), "Xash3D FWGS (AppImage)"
	hl.Ports = []quake.Port{{Name: "Xash3D FWGS", Path: p64, Gyro: true}}
	c := New(filepath.Join(home, "config.json"), cfg)
	for i, want := range []int{1, 0} {
		added, err := c.ScanGamePorts(config.GameHalfLife)
		if err != nil || len(added) != want {
			t.Fatalf("scan %d: %v %v", i, added, err)
		}
		now := c.Config()
		if ps := now.For(config.GameHalfLife).Ports; len(ps) != 1 || ps[0] != (quake.Port{Name: "Xash3D FWGS", Path: p32, Gyro: true}) {
			t.Fatalf("scan %d: %+v", i, ps)
		}
	}
}
