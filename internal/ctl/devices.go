package ctl

import (
	"context"
	"time"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
	"fps-bridge/internal/playlog"
	"fps-bridge/internal/state"
	"fps-bridge/internal/update"
)

// This device and the server: checking in, the packages sent from the server's pages, and the
// report of games played. All of it is extra: without a saves token, offline or with an older
// server nothing happens.

func devicesAPI(cfg config.Config) *bmm.SavesClient {
	if cfg.ServerURL == "" || cfg.SavesToken == "" || cfg.DeviceID == "" {
		return nil
	}
	return bmm.NewSaves(cfg.ServerURL, cfg.SavesToken)
}

// has reports whether a package is installed on this device.
func has(st *state.State, id string) bool {
	if _, ok := st.Quake[id]; ok {
		return true
	}
	if _, ok := st.Build[id]; ok {
		return true
	}
	_, ok := st.Packages[id]
	return ok
}

// SentPackages checks in and returns the packages sent to this device that it does not have yet;
// for those it has, the server is told.
func SentPackages(ctx context.Context, cfg config.Config, st *state.State) ([]bmm.SentPackage, error) {
	api := devicesAPI(cfg)
	if api == nil {
		return nil, nil
	}
	sent, err := api.CheckIn(ctx, cfg.DeviceID, update.Version)
	if err != nil {
		return nil, err
	}
	var out []bmm.SentPackage
	for _, p := range sent {
		if has(st, p.PackageID) {
			api.Installed(ctx, cfg.DeviceID, p.PackageID) // told again at the next start if it fails
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

// SentPackages is the package-level function for the current settings.
func (c *Controller) SentPackages(ctx context.Context) ([]bmm.SentPackage, error) {
	st, err := state.Load(config.DataDir())
	if err != nil {
		return nil, err
	}
	return SentPackages(ctx, c.Config(), st)
}

// ReportPlays sends the server the plays it has not got.
func ReportPlays(ctx context.Context, cfg config.Config) error {
	api := devicesAPI(cfg)
	if api == nil {
		return nil
	}
	l := playlog.Open(config.DataDir())
	todo := l.Unreported()
	for len(todo) > 0 {
		n := min(len(todo), 50)
		var ids []string
		var rs []bmm.PlayReport
		for _, p := range todo[:n] {
			ids = append(ids, p.ID)
			rs = append(rs, bmm.PlayReport{ID: p.ID, Family: p.Game, PackageID: p.PackageID, ReleaseID: p.ReleaseID, Port: p.Port,
				StartedAt: p.Started.UTC().Format(time.RFC3339), Seconds: p.Seconds, Failed: p.Failed, Detail: p.Detail})
		}
		if err := api.ReportPlays(ctx, cfg.DeviceID, rs); err != nil {
			return err
		}
		if err := l.Mark(ids, func(p *playlog.Play) { p.Reported = true }); err != nil {
			return err
		}
		todo = todo[n:]
	}
	return nil
}

// RefuseSent tells the server not to ask for these packages again.
func (c *Controller) RefuseSent(ctx context.Context, ids []string) {
	cfg := c.Config()
	if api := devicesAPI(cfg); api != nil {
		for _, id := range ids {
			api.Installed(ctx, cfg.DeviceID, id)
		}
	}
}
