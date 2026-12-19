package build

import (
	"testing"

	"fps-bridge/internal/quake"
)

// The map lists are real packages from the Deck.
func TestMainMap(t *testing.T) {
	meltdown := []string{"Abattoir/abattoir1.map", "Abattoir/abattoir2.map", "Axtion/AXTION.MAP", "Sewer/sewer.map", "Sweeney/sweeney.map"}
	cases := []struct {
		name  string
		maps  []string
		names []string
		want  string
	}{
		{"one map, in a folder", []string{"penthouse/ppakpent.map"}, []string{"Penthouse Paradise"}, "penthouse/ppakpent.map"},
		{"main map beside a bonus folder", []string{"Boom!Op/Bonus/bonus boom.map", "Boom!Op/boom!op.map"}, []string{"boom!op", "boom!op.zip"}, "Boom!Op/boom!op.map"},
		{"named after the ZIP only", []string{"a.map", "WARTHUGZ.map"}, []string{"W.A.R.T.H.U.G.Z.: Duke vs P.I.G.", "warthugz.zip"}, "WARTHUGZ.map"},
		{"map pack: the menu", meltdown, []string{"L.A. MELTDOWN", "meltdown.zip"}, ""},
		{"no maps", nil, []string{"bobby"}, ""},
	}
	for _, tc := range cases {
		if got := MainMap(tc.maps, tc.names...); got != tc.want {
			t.Errorf("%s: MainMap = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// EDuke32 gets the main map by its path inside the package's ZIP, after the groups.
func TestEDuke32StartsMainMap(t *testing.T) {
	l := Launch{Game: GameBySlug("duke3d"), DataDir: "/data", Groups: []string{"/lib/boom!op.zip"},
		Map: MainMap([]string{"Boom!Op/Bonus/bonus boom.map", "Boom!Op/boom!op.map"}, "boom!op", "boom!op.zip")}
	args := l.Args(quake.Port{Name: "EDuke32"})
	want := []string{"-nosetup", "-j", "/data", "-g", "/lib/boom!op.zip", "-map", "Boom!Op/boom!op.map"}
	if len(args) != len(want) {
		t.Fatalf("args = %q, want %q", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("args = %q, want %q", args, want)
		}
	}
}
