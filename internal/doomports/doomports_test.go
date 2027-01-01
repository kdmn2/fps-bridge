package doomports

import (
	"os"
	"path/filepath"
	"testing"

	"fps-bridge/internal/config"
	"fps-bridge/internal/runner"
)

func exe(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	os.WriteFile(p, []byte("x"), 0o755)
	return p
}

func TestAddPort(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{}
	cfg, err := AddPort(cfg, exe(t, dir, "gzdoom"))
	if err != nil || len(cfg.Ports) != 1 || cfg.Ports[0].Name != "gzdoom" || cfg.Ports[0].Family != "ZDoom" {
		t.Fatalf("%v %+v", err, cfg.Ports)
	}
	if _, err := AddPort(cfg, exe(t, dir, "gzdoom")); err == nil {
		t.Fatal("duplicate accepted")
	}
	if _, err := AddPort(cfg, filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing program accepted")
	}
	odd, _ := AddPort(config.Config{}, exe(t, dir, "mystery"))
	if odd.Ports[0].Family != "PrBoom" {
		t.Fatalf("unknown family = %q", odd.Ports[0].Family)
	}
}

func TestPruneAndScanExtensions(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{Ports: []config.Port{
		{Name: "ok", Path: exe(t, dir, "uzdoom")},
		{Name: "gone", Path: filepath.Join(dir, "nope")},
		{Name: "dir", Path: dir},
	}}
	cfg.Ports = append(cfg.Ports, config.Port{Name: "plain", Path: func() string { p := filepath.Join(dir, "plain"); os.WriteFile(p, []byte("x"), 0o644); return p }()})
	got := Prune(cfg)
	if len(got.Ports) != 1 || got.Ports[0].Name != "ok" {
		t.Fatalf("pruned = %+v", got.Ports)
	}
	// An exFAT-style folder where everything is executable must not yield data files.
	scan := t.TempDir()
	for _, n := range []string{"uzdoom", "gzdoom.ini", "gzdoom.pk3", "woof-14.0", "dsda-doom.AppImage"} {
		exe(t, scan, n)
	}
	found := runner.ScanPorts(t.TempDir(), []string{scan})
	names := map[string]bool{}
	for _, f := range found {
		names[f.Name] = true
	}
	if len(found) != 3 || !names["uzdoom"] || !names["woof-doom"] || !names["dsda-doom"] {
		t.Fatalf("found = %+v", found)
	}
}
