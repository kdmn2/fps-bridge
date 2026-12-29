// Package ctl holds the screen-independent logic shared by the window and the web page:
// settings, listing collections and running a sync in the background.
package ctl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
	"fps-bridge/internal/couchdoom"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/portlaunch"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/savesync"
	"fps-bridge/internal/standalone"
	"fps-bridge/internal/state"
	"fps-bridge/internal/syncer"
)

// Job is a snapshot of the current or last sync.
type Job struct {
	Running  bool     `json:"running"`
	Finished bool     `json:"finished"`
	Log      []string `json:"log"`
	Done     int64    `json:"done"`
	Total    int64    `json:"total"`
	Error    string   `json:"error,omitempty"`
	Synced   int      `json:"synced"`
	Skipped  int      `json:"skipped"`
	Summary  string   `json:"summary,omitempty"` // what a saves sync did, in words
	// Ask is what the running sync waits to be told (see Answer), nil when it waits for nothing.
	Ask *syncer.BaseQuestion `json:"ask,omitempty"`
}

type Controller struct {
	CfgPath  string
	OnChange func() // called (without locks held) when the job changes; may be nil

	mu     sync.Mutex
	cfg    config.Config
	job    Job
	cancel context.CancelFunc
	answer chan bool // the open question's (job.Ask)
}

func New(cfgPath string, cfg *config.Config) *Controller {
	return &Controller{CfgPath: cfgPath, cfg: *cfg}
}

func (c *Controller) changed() {
	if c.OnChange != nil {
		c.OnChange()
	}
}

// Config returns a copy of the current settings.
func (c *Controller) Config() config.Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Update applies fn to the settings, fills defaults and saves them.
func (c *Controller) Update(fn func(*config.Config)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	next := c.cfg.Clone()
	fn(&next)
	next.ApplyDefaults()
	if err := next.Save(c.CfgPath); err != nil {
		return err
	}
	c.cfg = next
	return nil
}

// Game returns the mode shown: a game family (config.GameDoom, config.GameQuake, ...).
func (c *Controller) Game() string { return config.ParseGame(c.Config().Game) }

// SetGame switches to a game's mode and remembers the choice.
func (c *Controller) SetGame(game string) error {
	return c.Update(func(n *config.Config) { n.Game = config.ParseGame(game) })
}

// Collections lists the server's collections for the current mode, each with the packages of
// that game that can be downloaded.
func (c *Controller) Collections(ctx context.Context) ([]bmm.Collection, error) {
	cfg := c.Config()
	if cfg.ServerURL == "" || cfg.Token == "" {
		return nil, errors.New("set the server URL and token in Settings first")
	}
	cl := bmm.New(cfg.ServerURL, cfg.Token)
	cols, err := cl.Collections(ctx)
	if err != nil {
		return nil, err
	}
	// Count only packages of this game that have a published release, since the others cannot be
	// downloaded here.
	released, err := cl.ReleasedPackageIDs(ctx, "")
	if err != nil {
		return cols, nil
	}
	return filterCollections(cols, released, config.ParseGame(cfg.Game)), nil
}

// filterCollections keeps each collection's packages of game (by family) and drops collections
// that only hold other games' packages. A collection the server files under another game is
// dropped; an empty one is listed for its own game (Doom when the server does not say).
func filterCollections(cols []bmm.Collection, released map[string]string, game string) []bmm.Collection {
	out := cols[:0:0]
	for _, col := range cols {
		if col.Family != "" && col.Family != game {
			continue
		}
		home := col.Family
		if home == "" {
			home = config.GameDoom
		}
		kept := col.PackageIDs[:0:0]
		other := 0
		for _, id := range col.PackageIDs {
			switch f, ok := released[id]; {
			case !ok:
			case f == game:
				kept = append(kept, id)
			default:
				other++
			}
		}
		if len(kept) == 0 && (other > 0 || game != home) {
			continue
		}
		col.PackageIDs = kept
		out = append(out, col)
	}
	return out
}

// Selected returns the collection IDs chosen at the last sync of the current mode.
func (c *Controller) Selected() []string {
	st, err := state.Load(config.DataDir())
	if err != nil {
		return nil
	}
	return st.SelectedFor(c.Game())
}

// Job returns a snapshot of the sync state.
func (c *Controller) Job() Job {
	c.mu.Lock()
	defer c.mu.Unlock()
	j := c.job
	j.Log = append([]string(nil), c.job.Log...)
	return j
}

func (c *Controller) mutate(fn func(*Job)) {
	c.mu.Lock()
	fn(&c.job)
	c.mu.Unlock()
	c.changed()
}

// askBase puts a question of the running sync into the job and waits for Answer. A cancelled sync
// answers no.
func (c *Controller) askBase(ctx context.Context, q syncer.BaseQuestion) bool {
	ch := make(chan bool, 1)
	c.mu.Lock()
	c.answer, c.job.Ask = ch, &q
	c.mu.Unlock()
	c.changed()
	yes := false
	select {
	case yes = <-ch:
	case <-ctx.Done():
	}
	c.mu.Lock()
	c.answer, c.job.Ask = nil, nil
	c.mu.Unlock()
	c.changed()
	return yes
}

// Answer answers the question the running sync asks (Job.Ask); it reports false when none is open.
func (c *Controller) Answer(yes bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.answer == nil {
		return false
	}
	c.answer <- yes
	c.answer, c.job.Ask = nil, nil
	return true
}

// Cancel stops a running sync.
func (c *Controller) Cancel() {
	c.mu.Lock()
	if c.cancel != nil {
		c.cancel()
	}
	c.mu.Unlock()
}

// Start begins a sync in the background; it fails if one is already running.
func (c *Controller) Start(selected []string, deleteFiles bool) error {
	c.mu.Lock()
	if c.job.Running {
		c.mu.Unlock()
		return errors.New("a sync is already running")
	}
	st, err := state.Load(config.DataDir())
	if err != nil {
		c.mu.Unlock()
		return err
	}
	cfg := c.cfg
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.job = Job{Running: true}
	c.mu.Unlock()
	c.changed()

	go func() {
		defer cancel()
		deps := syncer.Deps{
			Cfg: &cfg, Client: bmm.New(cfg.ServerURL, cfg.Token), State: st, DeleteFiles: deleteFiles,
			LocateCouchDoom: func() (string, string) {
				return couchdoom.Locate(fsutil.Home(), filepath.SplitList(os.Getenv("PATH")))
			},
			Log:      func(m string) { c.mutate(func(j *Job) { j.Log = append(j.Log, m) }) },
			Progress: func(n int64) { c.mutate(func(j *Job) { j.Done += n }) },
			Total:    func(n int64) { c.mutate(func(j *Job) { j.Total = n }) },
		}
		sync := syncer.ForGame(config.ParseGame(cfg.Game))
		if sync == nil {
			sync = syncer.Sync
		}
		res, err := sync(ctx, deps, selected)
		c.mutate(func(j *Job) {
			j.Running, j.Finished = false, true
			if res != nil {
				j.Synced, j.Skipped = res.Synced, res.Skipped
			}
			if err != nil {
				j.Error = err.Error()
			}
			j.Log = append(j.Log, finishLine(res, err))
		})
	}()
	return nil
}

// finishLine is the last line of a sync's log, so the log never ends on a step that only looks
// unfinished (a sync with nothing new to fetch logs little else).
func finishLine(res *syncer.Result, err error) string {
	var synced, skipped int
	if res != nil {
		synced, skipped = res.Synced, res.Skipped
	}
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Sprintf("Cancelled after %d synced, %d skipped.", synced, skipped)
	case err != nil:
		return "Stopped: " + err.Error()
	case skipped == 0:
		return fmt.Sprintf("Done: %d synced, all up to date.", synced)
	}
	return fmt.Sprintf("Done: %d synced, %d skipped (see the warnings above).", synced, skipped)
}

// SaveDevices lists the devices that have saves on the server.
func (c *Controller) SaveDevices(ctx context.Context) ([]bmm.SaveDevice, error) {
	cfg := c.Config()
	if cfg.ServerURL == "" || cfg.SavesToken == "" {
		return nil, errors.New("set the server URL and the saves token in Settings first")
	}
	return bmm.NewSaves(cfg.ServerURL, cfg.SavesToken).Devices(ctx)
}

// CheckSaves reports, without changing anything, what a saves sync would do. It returns ok=false
// when saves sync is not set up.
func (c *Controller) CheckSaves(ctx context.Context) (p savesync.Pending, ok bool, err error) {
	c.mu.Lock()
	cfg := c.cfg
	c.mu.Unlock()
	if cfg.ServerURL == "" || cfg.SavesToken == "" {
		return p, false, nil
	}
	st, err := state.Load(config.DataDir())
	if err != nil {
		return p, true, err
	}
	p, err = savesync.Check(ctx, savesync.Deps{Cfg: &cfg, API: bmm.NewSaves(cfg.ServerURL, cfg.SavesToken), State: st})
	return p, true, err
}

// RunningPort returns the name of a configured source port that is running right now, or "".
// Saves are not synced while one is, because its files may be half written.
func RunningPort(cfg config.Config) string {
	gamePorts := append([]quake.Port{}, cfg.Quake.Ports...)
	for _, g := range cfg.Games {
		if g != nil {
			gamePorts = append(gamePorts, g.Ports...)
		}
	}
	for _, p := range gamePorts {
		if n := p.ProcessName(); n != "" && runner.ProcessRunning(n) {
			return p.Name
		}
	}
	for _, p := range cfg.Ports {
		name := strings.ToLower(filepath.Base(p.Path))
		if name == "." || name == "" {
			continue
		}
		if len(name) > 15 { // the kernel truncates process names to 15 characters
			name = name[:15]
		}
		if runner.ProcessRunning(name) {
			return p.Name
		}
	}
	return ""
}

// StartSaves syncs saves and backs up the settings files in the background. With pullFrom set
// it copies that other device's saves here instead. It shares the job log with Start.
func (c *Controller) StartSaves(pullFrom string) error {
	if pullFrom == "" {
		return c.startSaves(savesync.Sync, savesSummary)
	}
	return c.startSaves(func(ctx context.Context, d savesync.Deps) (*savesync.Result, error) {
		return savesync.Pull(ctx, d, pullFrom, false)
	}, func(r *savesync.Result) string { return copySummary("saves", pullFrom, r) })
}

// CopySettings copies the settings files of the device from here, or with "" brings back this
// device's own from its backup.
func (c *Controller) CopySettings(from string) error {
	name := from
	if from == "" {
		from, name = c.Config().DeviceID, "the backup"
	}
	return c.startSaves(func(ctx context.Context, d savesync.Deps) (*savesync.Result, error) {
		return savesync.Pull(ctx, d, from, true)
	}, func(r *savesync.Result) string { return copySummary("settings", name, r) })
}

// copySummary is the status line after copying what ("saves", "settings") from a device.
func copySummary(what, from string, r *savesync.Result) string {
	switch {
	case r.Downloaded > 0:
		s := fmt.Sprintf("Copied %d files of %s from %s; yours are kept beside them.", r.Downloaded, what, from)
		if r.Downloaded == 1 {
			s = fmt.Sprintf("Copied 1 file of %s from %s; yours is kept beside it.", what, from)
		}
		return s
	case len(r.Warnings) > 0:
		return "Nothing was copied (see the log)."
	case r.Unchanged > 0:
		return fmt.Sprintf("The %s from %s are the same as here.", what, from)
	}
	return fmt.Sprintf("Found no %s from %s for the maps and ports on this device.", what, from)
}

// SettleSave settles a save that changed on both sides (savesync.Conflict.ID) and syncs: with
// useServer the server's version comes here, else this device's goes to the server.
func (c *Controller) SettleSave(id string, useServer bool) error {
	return c.startSaves(func(ctx context.Context, d savesync.Deps) (*savesync.Result, error) {
		if err := savesync.Settle(ctx, d, id, useServer); err != nil {
			return nil, fmt.Errorf("the save was not settled: %w", err)
		}
		return savesync.Sync(ctx, d)
	}, savesSummary)
}

// startSaves runs a job on the saves in the background and stores the state after it.
func (c *Controller) startSaves(run func(context.Context, savesync.Deps) (*savesync.Result, error), summary func(*savesync.Result) string) error {
	c.mu.Lock()
	if c.job.Running {
		c.mu.Unlock()
		return errors.New("a sync is already running")
	}
	cfg := c.cfg
	if cfg.ServerURL == "" || cfg.SavesToken == "" {
		c.mu.Unlock()
		return errors.New("set the server URL and the saves token in Settings first")
	}
	if p := RunningPort(cfg); p != "" {
		c.mu.Unlock()
		return fmt.Errorf("%s is running; close it before syncing saves", p)
	}
	st, err := state.Load(config.DataDir())
	if err != nil {
		c.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.job = Job{Running: true}
	c.mu.Unlock()
	c.changed()

	go func() {
		defer cancel()
		deps := savesync.Deps{
			Cfg: &cfg, API: bmm.NewSaves(cfg.ServerURL, cfg.SavesToken), State: st,
			Log: func(m string) { c.mutate(func(j *Job) { j.Log = append(j.Log, m) }) },
		}
		res, err := run(ctx, deps)
		if err == nil {
			err = st.Save()
		}
		c.mutate(func(j *Job) {
			j.Running, j.Finished = false, true
			if res != nil {
				j.Synced, j.Skipped = res.Uploaded+res.Downloaded, res.Conflicts
				for _, w := range res.Warnings {
					j.Log = append(j.Log, "Warning: "+w)
				}
				j.Log = append(j.Log, fmt.Sprintf("Saves: %d uploaded, %d downloaded, %d conflict(s), %d unchanged",
					res.Uploaded, res.Downloaded, res.Conflicts, res.Unchanged))
				j.Summary = summary(res)
			}
			if err != nil {
				j.Error = err.Error()
			}
		})
	}()
	return nil
}

// savesSummary is the status line after a saves sync. The bridge already syncs when a game closes,
// so pressing Sync saves mostly finds nothing new: it says so, rather than "0 synced".
func savesSummary(r *savesync.Result) string {
	files := func(n int) string {
		if n == 1 {
			return "1 file"
		}
		return fmt.Sprintf("%d files", n)
	}
	var parts []string
	if r.Uploaded > 0 {
		parts = append(parts, files(r.Uploaded)+" sent to the server")
	}
	if r.Downloaded > 0 {
		parts = append(parts, files(r.Downloaded)+" fetched from the server")
	}
	if r.Conflicts > 0 {
		parts = append(parts, files(r.Conflicts)+" changed on both sides (choose under Saves and server)")
	}
	switch {
	case len(parts) > 0:
		return "Saves: " + strings.Join(parts, ", ") + "."
	case len(r.Warnings) > 0:
		return "Saves: not everything could be synced (see the log)."
	case r.Settings > 0:
		return fmt.Sprintf("Saves: nothing new, %s of saves and %d of settings here already on the server.", files(r.Local), r.Settings)
	case r.Local == 0:
		return "Saves: no save files found on this device."
	}
	return "Saves: nothing new, " + files(r.Local) + " here already on the server."
}

// UpdateLauncherEntries writes the per-source-port launcher files and lists them in couch-doom,
// using the groups of the last sync. It returns the engine names written and any note.
func (c *Controller) UpdateLauncherEntries() (portlaunch.Result, error) {
	cfg := c.Config()
	doc, err := standalone.Open(cfg)
	if err != nil {
		return portlaunch.Result{}, err
	}
	st, err := state.Load(config.DataDir())
	if err != nil {
		return portlaunch.Result{}, err
	}
	owned := append(append([]string{}, st.Groups...), cfg.Section)
	// The base file is fps-bridge's own: bring its settings up to date too.
	name := ""
	if id, err := doc.PickEngine(cfg.Engine); err == nil {
		for _, e := range doc.Engines() {
			if e.ID == id {
				name = e.Name
			}
		}
	}
	standalone.Finish(doc, cfg, name, owned)
	if err := doc.Save(); err != nil {
		return portlaunch.Result{}, err
	}
	return portlaunch.Update(doc, cfg, owned)
}

// ScanPorts looks for source ports on this device and adds the new ones to the list.
func (c *Controller) ScanPorts() ([]string, error) {
	cfg, added := standalone.Scan(c.Config())
	return added, c.Update(func(n *config.Config) { n.Ports = cfg.Ports })
}

// AddPort adds a source port program by path.
func (c *Controller) AddPort(path string) error {
	cfg, err := standalone.AddPort(c.Config(), path)
	if err != nil {
		return err
	}
	return c.Update(func(n *config.Config) { n.Ports = cfg.Ports })
}

// ImportFromDoomRunner copies the ports, IWAD folder and presets of DoomRunnerPlus's options
// file into fps-bridge's own settings and presets file.
func (c *Controller) ImportFromDoomRunner() error {
	cfg, err := standalone.Import(c.Config())
	if err != nil {
		return err
	}
	return c.Update(func(n *config.Config) { n.Ports, n.IWADDir = cfg.Ports, cfg.IWADDir })
}
