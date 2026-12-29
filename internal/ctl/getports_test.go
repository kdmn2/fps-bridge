package ctl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"fps-bridge/internal/config"
	"fps-bridge/internal/portget"
	"fps-bridge/internal/quake"
)

func TestGetPort(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("PATH", filepath.Join(home, "nothing"))
	version, body := "r1", "one"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/index.json" {
			fmt.Fprint(w, body)
			return
		}
		var apps []any
		for _, n := range []string{"Nugget-Doom", "yquake2remaster", "yquake2", "vkQuake2", "ironwail", "Rednukem", "SurrealEngine"} {
			apps = append(apps, map[string]any{"id": n, "version": version, "files": []any{map[string]any{"name": n + "-" + version + "-x86_64.AppImage",
				"kind": "appimage", "size": len(body), "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(body))), "url": srv.URL + "/f/" + n}}})
		}
		json.NewEncoder(w).Encode(map[string]any{"schema": 1, "apps": apps})
	}))
	defer srv.Close()
	wasIndex, wasFiles := portget.IndexURL, portget.FilesAt
	portget.IndexURL, portget.FilesAt = srv.URL+"/index.json", srv.URL+"/f/"
	defer func() { portget.IndexURL, portget.FilesAt = wasIndex, wasFiles }()

	// Yamagi is here already, put in place by another program, with the gyro on.
	own := filepath.Join(home, "Apps", "yamagi-quake-ii")
	os.MkdirAll(filepath.Dir(own), 0o755)
	os.WriteFile(own, []byte("mine"), 0o755)
	cfg := &config.Config{}
	cfg.Settings("quake2").Ports = []quake.Port{{Name: "Yamagi Quake II", Path: own, Gyro: true}, {Name: "Yamagi Quake II", Flatpak: "org.yamagi.YamagiQ2"}}
	cfg.Settings("quake2").Port = "Yamagi Quake II"
	cfg.ApplyDefaults()
	c := New(filepath.Join(home, "config.json"), cfg)
	ctx := context.Background()
	offers := func() map[string]PortOffer {
		t.Helper()
		os, err := c.PortOffers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]PortOffer{}
		for _, o := range os {
			m[o.Game+"/"+o.Port] = o
		}
		return m
	}
	o := offers()
	if _, ok := o["quake2/vkQuake2"]; !ok || len(o) != 5 { // the bridge starts neither the remaster fork nor Unreal
		t.Errorf("offers: %v", o)
	}
	if y := o["quake2/Yamagi Quake II"]; y.Other != own || y.Have != "" || y.Update() {
		t.Errorf("Yamagi: %+v", y)
	}
	for _, x := range o {
		if _, err := c.GetPort(ctx, x, nil); err != nil {
			t.Fatal(err)
		}
	}
	now := c.Config()
	want := filepath.Join(home, "Applications", "fps-bridge", "yquake2.AppImage")
	ps := now.For("quake2").Ports
	if len(ps) != 3 || ps[0].Path != want || !ps[0].Gyro || ps[1].Flatpak == "" || ps[2].Name != quake.VkQuake2 {
		t.Errorf("Quake II's ports: %+v", ps)
	}
	if p := now.GamePort("quake2"); p == nil || p.Path != want || now.For("quake2").Port != p.Label() {
		t.Errorf("Quake II starts with %+v (%q)", p, now.For("quake2").Port)
	}
	if p := now.PortByName("nugget-doom"); p == nil || p.Family != "MBF" || p.ConfigDir != filepath.Join(home, ".local/share/nugget-doom") {
		t.Errorf("Nugget Doom: %+v", p)
	}
	if p := now.GamePort("build"); p == nil || p.Name != "Rednukem" {
		t.Errorf("Build: %+v", p)
	}
	if b, _ := os.ReadFile(own); string(b) != "mine" {
		t.Error("another program's file was changed")
	}
	// Searching the device again keeps to the downloaded one.
	if added, err := c.ScanGamePorts("quake2"); err != nil || len(added) > 0 {
		t.Errorf("a search added %v, %v", added, err)
	}
	if added, err := c.ScanPorts(); err != nil || len(added) > 0 {
		t.Errorf("a search for Doom ports added %v, %v", added, err)
	}
	for k, x := range offers() {
		if !x.Now || x.Update() || x.Other != "" {
			t.Errorf("%s after the download: %+v", k, x)
		}
	}
	// The same version built again is an update too.
	body = "two"
	x := offers()["quake/Ironwail"]
	if !x.Update() || x.Have != "r1" {
		t.Errorf("built again: %+v", x)
	}
	if _, err := c.GetPort(ctx, x, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(x.Path); string(b) != "two" {
		t.Errorf("not updated: %s", b)
	}
	os.Remove(x.Path)
	if x = offers()["quake/Ironwail"]; x.Have != "" || x.Now {
		t.Errorf("deleted by hand: %+v", x)
	}
}
