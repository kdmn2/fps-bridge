package gui

import (
	"testing"

	"gioui.org/io/key"

	"fps-bridge/internal/portset"
	"fps-bridge/internal/quake"
)

func TestQuakeKey(t *testing.T) {
	for n, want := range map[key.Name]string{"A": "a", "1": "1", key.NameShift: "SHIFT", key.NameSpace: "SPACE", key.NameReturn: "ENTER",
		key.NameF11: "F11", "F": "f", ";": "SEMICOLON", "`": "", "[": "[", key.NameUpArrow: "UPARROW", key.NameSuper: ""} {
		if got := quakeKey(n); got != want {
			t.Errorf("%q: got %q, want %q", n, got, want)
		}
	}
}

func TestGridStep(t *testing.T) {
	for _, c := range []struct {
		i    int
		a    action
		want int
		ok   bool
	}{{0, actRight, 1, true}, {3, actRight, 0, false}, {4, actLeft, 0, false}, {5, actUp, 1, true}, {1, actUp, 0, false}, {9, actDown, 0, false}, {4, actDown, 8, true}} {
		if got, ok := gridStep(c.i, 10, 4, c.a); ok != c.ok || ok && got != c.want {
			t.Errorf("%d %v: got %d %v", c.i, c.a, got, ok)
		}
	}
}

func TestSettingValues(t *testing.T) {
	s := portset.SchemeFor(quake.Port{Name: "Yamagi Quake II"})
	for _, c := range [][3]string{{"sensitivity", "3.000000", "3"}, {"s_volume", "0.7", "70%"}, {"fov", "100", "100°"}, {"crosshair", "2", "Dot"},
		{"cl_run", "1", "On"}, {"joy_layout", "2", "2"}, {"joy_right_deadzone", "0.16", "16%"}} {
		if got := shown(s.Setting(c[0]), c[1]); got != c[2] {
			t.Errorf("%s %s: got %q, want %q", c[0], c[1], got, c[2])
		}
	}
	z := s.Setting("s_volume")
	if got := number(z, snap(z, 0.7+0.05)); got != "0.75" {
		t.Errorf("one step up: %q", got)
	}
	if got := number(z, snap(z, 1.3)); got != "1.00" {
		t.Errorf("past the end: %q", got)
	}
	for _, tab := range s.Tabs { // every default must be a value the row can show
		for _, x := range tab.Settings {
			if x.Kind != portset.Choice {
				continue
			}
			found := false
			for _, o := range x.Options {
				found = found || portset.Same(o.Value, x.Default)
			}
			if !found {
				t.Errorf("%s: default %q is no option", x.Var, x.Default)
			}
		}
	}
}
