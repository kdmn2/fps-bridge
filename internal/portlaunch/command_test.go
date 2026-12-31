package portlaunch

import (
	"slices"
	"strings"
	"testing"

	"fps-bridge/internal/config"
)

func TestDoomCommand(t *testing.T) {
	cfg := config.Config{Launch: config.Launch{Prefix: "gamemoderun", Args: `-skill 4 "a b"`, Env: "A=1 B=2", ResX: 1280, ResY: 800, Monitor: 1,
		PistolStart: true, FastMonsters: true, Respawn: true, Cheats: true, ShowFPS: true, NoSFX: true, NoSound: true}}
	d := Doom{IWAD: "/i/DOOM2.WAD", Files: []string{"/m/a.wad", "/m/p.deh", "/m/b.pk3", "/m/q.BEX"}, SaveDir: "/s/x y", Extra: []string{"+exec", "/r"}}
	for _, c := range []struct{ name, family, want string }{
		{"uzdoom", "ZDoom", "gamemoderun|/p/x|-iwad|/i/DOOM2.WAD|-file|/m/a.wad|/m/b.pk3|-deh|/m/p.deh|/m/q.BEX|-savedir|/s/x y|-width|1280|-height|800|-fast|-respawn|-nosfx|-nosound|+compatmode|2|+sv_pistolstart|1|+sv_cheats|1|+vid_fps|1|+vid_adapter|1|+exec|/r|-skill|4|a b|-z"},
		// Nugget Doom ends with an error on a switch it does not know: no +anything, no -width.
		{"nugget-doom", "MBF", "gamemoderun|/p/x|-iwad|/i/DOOM2.WAD|-file|/m/a.wad|/m/b.pk3|-deh|/m/p.deh|/m/q.BEX|-save|/s/x y|-pistolstart|-fast|-respawn|-nosfx|-nosound|-complevel|2|+exec|/r|-skill|4|a b|-z"},
		// Helion would load what follows an unknown switch.
		{"helion", "PrBoom", "gamemoderun|/p/x|-iwad|/i/DOOM2.WAD|-file|/m/a.wad|/m/b.pk3|-deh|/m/p.deh|/m/q.BEX|-savedir|/s/x y|-pistolstart|-fast|+exec|/r|-skill|4|a b|-z"},
	} {
		cmd, err := d.Command(cfg, config.Port{Name: c.name, Family: c.family, Path: "/p/x", Compat: "2", Args: "-z", Env: "B=3"})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(cmd.Args, "|"); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
		if n := len(cmd.Env); n < 2 || !slices.Equal(cmd.Env[n-2:], []string{"A=1", "B=3"}) {
			t.Errorf("env %v", cmd.Env)
		}
	}
	if _, err := (Doom{}).Command(cfg, config.Port{Path: "/p/x"}); err == nil {
		t.Error("started without an IWAD")
	}
}
