package quake

import (
	"path/filepath"
	"testing"
)

// The names Yamagi Quake II goes by: distribution packages, AppMan (yamagi-quake-ii, next to an
// icon of the same name) and its AppImage as downloaded.
func TestYamagiNames(t *testing.T) {
	for _, n := range []string{"yquake2", "quake2", "yamagi-quake2", "yamagi-quake-ii",
		"Yamagi_Quake_II-8.70-anylinux-x86_64.AppImage", "Yamagi-Quake-II.AppImage"} {
		home := t.TempDir()
		touch(t, filepath.Join(home, "Apps", "y", "icons", n), "x", 0o644)
		want := filepath.Join(home, "Apps", "y", n)
		touch(t, want, "x", 0o755)
		got := Quake2.ScanPorts(home, nil, nil)
		if len(got) != 1 || got[0].Name != "Yamagi Quake II" || got[0].Path != want {
			t.Errorf("%s: got %+v", n, got)
		}
	}
	for _, n := range []string{"yamagi-quake-iii", "quake_iii_arena.appimage", "yamagi-quake2-update-setting"} {
		if got := Quake2.portName("/x/" + n); got != "" {
			t.Errorf("%s taken for %s", n, got)
		}
	}
}
