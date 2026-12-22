package gui

import (
	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/portset"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

// portSettingsRows offer to use the port's settings (controls, sound, look) in every mod.
func (u *ui) portSettingsRows(g string) []setRow {
	cfg := u.c.Config()
	p := cfg.GamePort(g)
	if gs := u.gameSet(g); gs.port != "" { // the one just picked, before Save
		ports := cfg.For(g).Ports
		for i := range ports {
			if ports[i].Label() == gs.port {
				p = &ports[i]
			}
		}
	}
	if p == nil {
		return nil
	}
	port := *p
	from, kept := portset.Kept(port)
	rows := []setRow{u.rowLabel("The same "+port.Name+" settings in every mod", u.theme.fg, 17)}
	take := "Use my last " + port.Name + " settings in every mod"
	if kept {
		rows = append(rows, u.rowLabel("On. From "+from+". They are applied at every start. Changed something in a mod? Press Update to keep it, or it is undone at the next start.", green, 14))
		take = "Update them from the last mod I played"
	} else {
		rows = append(rows, u.rowLabel("Start any mod, set up controls, sound and look in its menu, quit, and press the button. New and old mods then start with those settings, on your other devices too. Resolution and screen size stay each device's own.", muted, 14))
	}
	rows = append(rows, u.rowButton("b:take:"+g, take, func() { u.takePortSettings(g, port) }))
	if kept {
		rows = append(rows, u.rowButton("b:drop:"+g, "Stop using them", func() {
			if err := portset.Drop(port); err != nil {
				u.setStatus = "Could not change them: " + err.Error()
				return
			}
			u.setStatus = "Off. Each mod keeps the settings it has now."
			u.sendPortSettings()
		}))
	}
	return rows
}

func (u *ui) takePortSettings(g string, p quake.Port) {
	cfg := u.c.Config()
	st, err := state.Load(config.DataDir())
	if err == nil {
		var from string
		if from, err = portset.Take(&cfg, st, g, p, fsutil.Home()); err == nil {
			u.setStatus = "Every mod now starts with your settings from " + from + "."
			u.sendPortSettings()
			return
		}
	}
	u.setStatus = "Not changed: " + err.Error()
}

// sendPortSettings syncs saves in the background, which carries the settings to other devices.
func (u *ui) sendPortSettings() {
	if cfg := u.c.Config(); cfg.ServerURL != "" && cfg.SavesToken != "" && !u.c.Job().Running {
		u.c.StartSaves("")
	}
}
