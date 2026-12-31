package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func touchExe(t *testing.T, p string, mode os.FileMode) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte("x"), mode); err != nil {
		t.Fatal(err)
	}
}

func TestScanAndAddPorts(t *testing.T) {
	home := t.TempDir()
	touchExe(t, filepath.Join(home, "Apps/gzdoom/gzdoom"), 0o755)
	touchExe(t, filepath.Join(home, "Apps/woof/Woof-14.0.AppImage"), 0o755)
	touchExe(t, filepath.Join(home, "Apps/uzdoom/uzdoom"), 0o644)           // not executable
	touchExe(t, filepath.Join(home, "Apps/dsda-doom/dsda-doom.wad"), 0o755) // wrong name
	touchExe(t, filepath.Join(home, "Apps/a/b/c/d/nugget-doom"), 0o755)     // too deep
	touchExe(t, filepath.Join(home, "Apps/Helion/Helion"), 0o755)
	touchExe(t, filepath.Join(home, "Apps/Helion/Helion.dll"), 0o755) // not the launcher
	pathDir := t.TempDir()
	touchExe(t, filepath.Join(pathDir, "dsda-doom"), 0o755)

	found := ScanPorts(home, []string{pathDir})
	names := map[string]string{}
	for _, f := range found {
		names[f.Name] = f.Family
	}
	if len(names) != 4 || names["helion"] != "PrBoom" || names["gzdoom"] != "ZDoom" || names["woof-doom"] != "MBF" || names["dsda-doom"] != "PrBoom" {
		t.Fatalf("found = %+v", found)
	}

}

func TestGuessFamilyAndIDs(t *testing.T) {
	for name, want := range map[string]string{"uzdoom": "ZDoom", "Woof-14.0.AppImage": "MBF", "crispy-doom": "ChocolateDoom", "dsda-doom": "PrBoom", "edge-classic": "EDGE", "mystery": ""} {
		if got := GuessFamily(name); got != want {
			t.Errorf("GuessFamily(%q) = %q, want %q", name, got, want)
		}
	}
	if EngineID("UZDoom") != EngineID("uzdoom") || len(EngineID("x")) != 8 {
		t.Fatal("EngineID")
	}
}

func TestNewDocOptions(t *testing.T) {
	d := NewDoc(filepath.Join(t.TempDir(), "o.json"))
	d.SetEngines([]Engine{{Name: "uzdoom", Path: "/p", Family: "ZDoom"}})
	d.root["presets"] = []any{map[string]any{"separator": true, "name": "--- G ---"}, map[string]any{"name": "A", "additional_args": "-x"}}
	d.SetOption("video_options", "resolution_x", 640, []string{"G"})
	if v := obj(d.root, "video_options"); v["resolution_x"] != 640 {
		t.Fatalf("global option not set: %v", v)
	}
	d.root["options_storage"] = map[string]any{"video_opts": 2}
	d.SetOption("video_options", "resolution_y", 480, []string{"G"})
	p := d.root["presets"].([]any)[1].(map[string]any)
	if p["video_options"].(map[string]any)["resolution_y"] != 480 {
		t.Fatalf("per-preset option not set: %v", p)
	}
	d.AddPresetArgs([]string{"G"}, "-y", map[string]string{"A": "1"})
	if p["additional_args"] != "-x -y" || p["env_vars"].(map[string]any)["A"] != "1" {
		t.Fatalf("args/env: %v", p)
	}
	if err := d.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(d.Path); err != nil {
		t.Fatal(err)
	}
}

func TestPortSaveDirs(t *testing.T) {
	root := filepath.Join(t.TempDir(), "saves")
	dirFor := func(pkg, port string) string { return filepath.Join(root, pkg, port) }
	marked := map[string]any{"name": "A", BridgePackageKey: "p1", "alternative_paths": map[string]any{"save_dir": "/x"}}
	legacy := map[string]any{"name": "L", "alternative_paths": map[string]any{"save_dir": filepath.Join(root, "p2", "old")}}
	other := map[string]any{"name": "B", "alternative_paths": map[string]any{"save_dir": "/elsewhere"}}
	d := NewDoc("")
	d.root["presets"] = []any{map[string]any{"separator": true, "name": "--- G ---"}, marked, legacy, other}
	get := func(p map[string]any) string { return p["alternative_paths"].(map[string]any)["save_dir"].(string) }
	d.PortSaveDirs("uzdoom", dirFor, root, []string{"G"})
	if get(marked) != filepath.Join(root, "p1", "uzdoom") || get(legacy) != filepath.Join(root, "p2", "uzdoom") {
		t.Fatalf("got %s %s", get(marked), get(legacy))
	}
	d.PortSaveDirs("dsda-doom", dirFor, root, []string{"G"}) // switching port gives the same layout
	if get(marked) != filepath.Join(root, "p1", "dsda-doom") || get(legacy) != filepath.Join(root, "p2", "dsda-doom") {
		t.Fatalf("got %s %s", get(marked), get(legacy))
	}
	if st, err := os.Stat(get(marked)); err != nil || !st.IsDir() {
		t.Fatal("folder not created")
	}
	if get(other) != "/elsewhere" {
		t.Fatal("foreign save dir changed")
	}
}

func TestWithSaveDirArgReplacesEarlierSwitch(t *testing.T) {
	got := withSaveDirArg(`-fast -savedir "/old dir" -x`, "/new dir")
	if got != `-fast  -x -savedir "/new dir"` && got != `-fast -x -savedir "/new dir"` {
		t.Fatalf("got %q", got)
	}
	if got := withSaveDirArg("", "/s"); got != `-savedir "/s"` {
		t.Fatalf("got %q", got)
	}
}

func TestHelionGetsSavedirSwitchAndNoSaveDirKey(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "o.json")
	os.WriteFile(p, []byte(`{"presets":[{"separator":true,"name":"--- Deck ---"},
	  {"name":"A","bridge_package":"pk1","alternative_paths":{"save_dir":"/x","screenshot_dir":"/y"}}]}`), 0o644)
	doc, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	doc.PortSaveDirs("Helion", func(pkg, port string) string { return filepath.Join(dir, pkg, port) }, "", []string{"--- Deck ---"})
	doc.OwnedPresets([]string{"--- Deck ---"}, func(pr map[string]any) {
		ap := pr["alternative_paths"].(map[string]any)
		if _, ok := ap["save_dir"]; ok {
			t.Error("save_dir must not be set for Helion")
		}
		if _, ok := ap["screenshot_dir"]; ok {
			t.Error("screenshot_dir must not be set for Helion")
		}
		if got := pr["additional_args"].(string); !strings.Contains(got, `-savedir "`+filepath.Join(dir, "pk1", "Helion")+`"`) {
			t.Errorf("args %q", got)
		}
	})
}

func TestHelionFolder(t *testing.T) {
	conf := filepath.Join(t.TempDir(), ".config")
	for _, n := range []string{"helion", "Helion"} {
		if got := SettingsDir(filepath.Join(conf, n)); got != filepath.Join(conf, "Helion") {
			t.Error(got)
		}
	}
	os.MkdirAll(filepath.Join(conf, "helion"), 0o755)
	if got := SettingsDir(filepath.Join(conf, "Helion")); got != filepath.Join(conf, "helion") {
		t.Error(got)
	}
	if got := SettingsDir("/x/uzdoom"); got != "/x/uzdoom" {
		t.Error(got)
	}
}
