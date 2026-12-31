package ctl

import (
	"fps-bridge/internal/config"
	"fps-bridge/internal/playlog"
	"fps-bridge/internal/state"
)

// PlayOf describes what "play --game <game> --mod <mod>" starts, for the play record.
func PlayOf(st *state.State, game, mod string) playlog.Play {
	p := playlog.Play{Game: game, Title: mod}
	if mod == "" {
		p.Title = config.GameTitle(game)
		return p
	}
	if game == config.GameDoom {
		if m, err := FindDoomMod(st, mod); err == nil {
			p.PackageID, p.ReleaseID, p.Title = m.PackageID, m.ReleaseID, m.Title
		}
		return p
	}
	if game == config.GameBuild {
		if m, err := FindBuildMod(st, mod); err == nil {
			p.PackageID, p.ReleaseID, p.Title = m.PackageID, m.ReleaseID, m.Title
		}
		return p
	}
	for id, q := range st.Quake {
		if q.GameOf() != game {
			continue
		}
		if m, err := FindGameMod(st, game, q.BaseDir, mod); err == nil && m.PackageID == id {
			p.PackageID, p.ReleaseID, p.Title = id, m.ReleaseID, m.Title
			break
		}
	}
	return p
}
