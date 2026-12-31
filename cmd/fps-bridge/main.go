// Command fps-bridge syncs chosen Boomer Map Manager collections onto this machine and
// registers them as DoomRunnerPlus presets, which couch-doom then lists.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
	"fps-bridge/internal/couchdoom"
	"fps-bridge/internal/ctl"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/gui"
	"fps-bridge/internal/gyro"
	"fps-bridge/internal/playlog"
	"fps-bridge/internal/portset"
	"fps-bridge/internal/savesync"
	"fps-bridge/internal/state"
	"fps-bridge/internal/syncer"
	"fps-bridge/internal/ui"
)

func main() {
	for _, m := range config.MigrateLegacyDirs() {
		fmt.Fprintln(os.Stderr, "moved", m)
	}
	cfgPath := flag.String("config", config.DefaultPath(), "path of the config file")
	noOpen := flag.Bool("no-open", false, "with the web command: do not open the browser")
	game := flag.String("game", "doom", "with sync, saves and play: doom, quake, quake2, halflife or build")
	mapName := flag.String("map", "", "with --game build play: the map inside the package to start")
	mod := flag.String("mod", "", "with play: the map or mod to start (package id, title or gamedir)")
	portID := flag.String("port", "", "with play: the port to use (name, Flatpak id or program)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: fps-bridge [flags] [web|sync|saves|play|ports]\n\n  (no command)  open the window (use this in Game Mode)\n  web           serve the same screen as a local web page for a desktop browser\n  sync          headless: sync the collections chosen last time\n  saves         headless: sync saved games with the server and back up settings files\n  saves pull <device>   copy another device's saves here\n  saves settings [<device>]   copy another device's settings files here; without a\n                name bring this device's own back from its backup\n  play --mod <package id|title> [--port <port>]\n                sync saves, run a Doom port on the map, sync saves again;\n                without --mod: the same with couch-doom\n  --game quake sync         sync the Quake collections chosen last time\n  --game quake saves        sync only Quake saves (plain saves syncs both games)\n  --game quake play [--mod <gamedir|package id>] [--port <port>]\n                            sync Quake saves, run the port on the mod (without --mod:\n                            couch-quake if found, else the port), sync saves again\n  --game quake2|halflife sync|saves|play   the same for Quake II and Half-Life\n                            (Half-Life through Steam or Xash3D FWGS)\n  --game build sync|saves|play [--mod <package>] [--map <map>] [--port <port>]\n                            Duke Nukem 3D, Blood, Shadow Warrior, Redneck Rampage...\n                            (the best port for the package's game: EDuke32, Raze, NBlood...)\n  ports                    list the source ports that can be downloaded\n  ports get <name>...      download them, or bring them up to date\n  ports update             bring every downloaded port up to date\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	// Flags may also follow the command (fps-bridge sync --game quake).
	var words []string
	for args := flag.Args(); len(args) > 0; {
		if strings.HasPrefix(args[0], "-") && args[0] != "-" && args[0] != "--" {
			if err := flag.CommandLine.Parse(args); err != nil {
				os.Exit(2)
			}
			args = flag.Args()
			continue
		}
		words, args = append(words, args[0]), args[1:]
	}
	flag.CommandLine.Parse(append([]string{"--"}, words...))
	if g := *game; config.ParseGame(g) != g || syncer.ForGame(g) == nil {
		fmt.Fprintf(os.Stderr, "--game must be doom, quake, quake2, halflife or build, not %q\n", g)
		os.Exit(2)
	}
	savesGame := "" // plain "saves" syncs both games' files
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "game" {
			savesGame = *game
		}
	})
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if flag.Arg(0) == "sync" && flag.NArg() == 1 {
		os.Exit(headless(cfg, *cfgPath, *game))
	}
	if flag.Arg(0) == "saves" {
		os.Exit(headlessSaves(cfg, flag.Arg(1), flag.Arg(2), savesGame))
	}
	if flag.Arg(0) == "ports" {
		os.Exit(ports(ctl.New(*cfgPath, cfg), flag.Args()[1:]))
	}
	if flag.Arg(0) == "play" && *game == config.GameBuild && flag.NArg() <= 2 {
		m := *mod
		if m == "" {
			m = flag.Arg(1)
		}
		os.Exit(playBuild(cfg, m, *portID, *mapName))
	}
	if flag.Arg(0) == "play" && *game != config.GameDoom && flag.NArg() <= 2 {
		m := *mod
		if m == "" {
			m = flag.Arg(1) // also accepted as a word: play --game quake ad
		}
		os.Exit(playQuake(cfg, *game, m, *portID))
	}
	if flag.Arg(0) == "play" && flag.NArg() <= 2 {
		m := *mod
		if m == "" {
			m = flag.Arg(1)
		}
		if m != "" {
			os.Exit(playDoom(cfg, m, *portID))
		}
		os.Exit(play(cfg))
	}
	if flag.NArg() == 0 {
		gui.Run(ctl.New(*cfgPath, cfg))
		return
	}
	if flag.Arg(0) != "web" || flag.NArg() > 1 {
		flag.Usage()
		os.Exit(2)
	}
	go gyro.RecoverWhenDone(config.DataDir(), func(err error) { log.Print("the controller could not be put back: ", err) })
	srv := &ui.Server{Ctl: ctl.New(*cfgPath, cfg)}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		log.Fatalf("listen on %s: %v", cfg.Listen, err)
	}
	url := "http://" + ln.Addr().String() + "/"
	fmt.Println("FPS Bridge is running at", url, "(Ctrl+C to quit)")
	if !*noOpen {
		go func() { time.Sleep(300 * time.Millisecond); _ = exec.Command("xdg-open", url).Start() }()
	}
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt)
		<-sig
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		hs.Shutdown(ctx)
	}()
	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func headless(cfg *config.Config, cfgPath, game string) int {
	st, err := state.Load(config.DataDir())
	if err != nil {
		fmt.Fprintln(os.Stderr, "state:", err)
		return 1
	}
	selected, sync := st.SelectedFor(game), syncer.ForGame(game)
	selected = append(selected, sentHere(cfg, st, game)...)
	if len(selected) == 0 {
		fmt.Fprintf(os.Stderr, "no %s collections chosen yet; start fps-bridge and pick some first\n", game)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	res, err := sync(ctx, syncer.Deps{
		Cfg: cfg, Client: bmm.New(cfg.ServerURL, cfg.Token), State: st,
		Log: func(m string) { fmt.Println(m) },
		LocateCouchDoom: func() (string, string) {
			return couchdoom.Locate(fsutil.Home(), filepath.SplitList(os.Getenv("PATH")))
		},
	}, selected)
	if res != nil && (res.BaseDir != "" || len(res.DataDirs) > 0) {
		if res.BaseDir != "" {
			cfg.Settings(game).BaseDir = res.BaseDir
		}
		cfg.SetDataDirs(game, res.DataDirs)
		if serr := cfg.Save(cfgPath); serr != nil {
			fmt.Fprintln(os.Stderr, "could not save the base folder:", serr)
		} else if res.BaseDir != "" {
			fmt.Println("Base folder set to", res.BaseDir)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	fmt.Printf("Done: %d synced, %d skipped\n", res.Synced, res.Skipped)
	sentHere(cfg, st, game) // tells the server which sent packages are here now
	return 0
}

// sentHere are the packages of game sent to this device from the server's pages and not here yet.
func sentHere(cfg *config.Config, st *state.State, game string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sent, err := ctl.SentPackages(ctx, *cfg, st)
	if err != nil || len(sent) == 0 {
		return nil
	}
	cl := bmm.New(cfg.ServerURL, cfg.Token)
	var ids []string
	for _, s := range sent {
		if p, err := cl.Package(ctx, s.PackageID); err == nil && bmm.GameFamily(p.Family) == game {
			fmt.Println("Sent from the server:", s.Title)
			ids = append(ids, s.PackageID)
		}
	}
	return ids
}

func headlessSaves(cfg *config.Config, sub, device, game string) int {
	if cfg.ServerURL == "" || cfg.SavesToken == "" {
		fmt.Fprintln(os.Stderr, "set server_url and saves_token in the config first")
		return 1
	}
	if sub != "" && sub != "settings" && (sub != "pull" || device == "") {
		fmt.Fprintln(os.Stderr, "usage: fps-bridge saves [pull <device> | settings [<device>]]")
		return 2
	}
	if p := ctl.RunningPort(*cfg); p != "" {
		fmt.Fprintf(os.Stderr, "%s is running; close it before syncing saves\n", p)
		return 1
	}
	st, err := state.Load(config.DataDir())
	if err != nil {
		fmt.Fprintln(os.Stderr, "state:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	deps := savesync.Deps{Game: game, Cfg: cfg, API: bmm.NewSaves(cfg.ServerURL, cfg.SavesToken), State: st, Log: func(m string) { fmt.Println(m) }}
	var res *savesync.Result
	switch sub {
	case "pull":
		res, err = savesync.Pull(ctx, deps, device, false)
	case "settings":
		if device == "" {
			device = cfg.DeviceID
		}
		res, err = savesync.Pull(ctx, deps, device, true)
	default:
		res, err = savesync.Sync(ctx, deps)
	}
	if err == nil {
		err = st.Save()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	for _, w := range res.Warnings {
		fmt.Println("Warning:", w)
	}
	fmt.Printf("Saves: %d uploaded, %d downloaded, %d conflict(s), %d unchanged\n", res.Uploaded, res.Downloaded, res.Conflicts, res.Unchanged)
	return 0
}

// playQuake syncs a gamedir game's saves, runs the port on an installed mod (or couch-quake, or
// the plain game), waits for it, and syncs saves again. It needs no server for the launch itself.
func playQuake(cfg *config.Config, game, mod, portID string) int {
	st, err := state.Load(config.DataDir())
	if err != nil {
		fmt.Fprintln(os.Stderr, "state:", err)
		return 1
	}
	rec := ctl.PlayOf(st, game, mod)
	cmd, name, err := ctl.GamePlayCommand(*cfg, st, game, mod, portID, fsutil.Home(), filepath.SplitList(os.Getenv("PATH")))
	if err == nil {
		err = ctl.PrepareGamePlay(*cfg, st, game, mod, portID)
	}
	if err != nil {
		return notStarted(rec, err)
	}
	rec.Port = name
	fmt.Println("Starting", strings.Join(cmd.Args, " "))
	var watch *portset.Watch
	wantGyro := false
	defer func() {
		if err := watch.Ended(); err != nil {
			fmt.Fprintln(os.Stderr, "settings changed in the game:", err)
		}
	}()
	return runBetweenSaves(cfg, rec, func() (*exec.Cmd, error) {
		// The sync before the start may have brought settings from another device.
		if err := ctl.PrepareGamePlay(*cfg, st, game, mod, portID); err != nil {
			return nil, err
		}
		c, name, err := ctl.GamePlayCommand(*cfg, st, game, mod, portID, fsutil.Home(), filepath.SplitList(os.Getenv("PATH")))
		if name != "couch-quake" {
			watch = ctl.WatchSettings(*cfg, st, game, mod, portID)
			wantGyro = ctl.WantsGyro(*cfg, st, game, mod, portID)
		}
		return c, err
	}, game, &wantGyro)
}

// playBuild syncs Build saves, runs the best port on a downloaded package, waits, and syncs again.
func playBuild(cfg *config.Config, mod, portID, mapName string) int {
	st, err := state.Load(config.DataDir())
	if err != nil {
		fmt.Fprintln(os.Stderr, "state:", err)
		return 1
	}
	rec := ctl.PlayOf(st, config.GameBuild, mod)
	cmd, name, err := ctl.BuildPlayCommand(*cfg, st, mod, portID, mapName, fsutil.Home())
	if err != nil {
		return notStarted(rec, err)
	}
	rec.Port = name
	// The ports share one save folder across mods: the package gets its own saves while it plays.
	swap := ctl.BuildSaveSwap(*cfg, st, mod, name, fsutil.Home())
	fmt.Println("Starting", strings.Join(cmd.Args, " "))
	syncSaves := func() int {
		if cfg.ServerURL == "" || cfg.SavesToken == "" {
			fmt.Println("Saves sync is not set up; skipped")
			return 0
		}
		return headlessSaves(cfg, "", "", config.GameBuild)
	}
	defer report(cfg)
	return ctl.RunBetweenSavesWith(name, ctl.Recorded(*cfg, rec, func() (*exec.Cmd, error) { return cmd, nil }, nil), syncSaves, swap, os.Stderr)
}

// playDoom syncs Doom saves, runs a port on a downloaded map, waits for it, and syncs saves again.
func playDoom(cfg *config.Config, mod, portID string) int {
	st, err := state.Load(config.DataDir())
	if err != nil {
		fmt.Fprintln(os.Stderr, "state:", err)
		return 1
	}
	rec := ctl.PlayOf(st, config.GameDoom, mod)
	command := func() (*exec.Cmd, error) {
		cmd, name, err := ctl.DoomPlayCommand(*cfg, st, mod, portID)
		if err == nil {
			rec.Port, err = name, ctl.PrepareDoomPlay(*cfg, st, mod, portID)
		}
		return cmd, err
	}
	cmd, err := command()
	if err != nil {
		return notStarted(rec, err)
	}
	fmt.Println("Starting", strings.Join(cmd.Args, " "))
	wantGyro := ctl.WantsGyro(*cfg, st, config.GameDoom, mod, portID)
	return runBetweenSaves(cfg, rec, command, config.GameDoom, &wantGyro)
}

// play runs couch-doom between two saves syncs. A failed sync (offline, say) never keeps the
// player from playing; the exit code then reports it.
func play(cfg *config.Config) int {
	exe, err := couchdoom.Program(cfg.CouchDoomPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "couch-doom:", err)
		return 1
	}
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	return runBetweenSaves(cfg, playlog.Play{Game: config.GameDoom, Title: ctl.CouchDoom, Port: ctl.CouchDoom}, func() (*exec.Cmd, error) { return cmd, nil }, "", nil)
}

// runBetweenSaves syncs saves (of game; "" = both), runs cmd, and syncs saves again.
func runBetweenSaves(cfg *config.Config, rec playlog.Play, cmd func() (*exec.Cmd, error), game string, wantGyro *bool) int {
	syncSaves := func() int {
		if cfg.ServerURL == "" || cfg.SavesToken == "" {
			fmt.Println("Saves sync is not set up; skipped")
			return 0
		}
		return headlessSaves(cfg, "", "", game)
	}
	defer report(cfg)
	return ctl.RunBetweenSavesWith(rec.Port, ctl.Recorded(*cfg, rec, cmd, wantGyro), syncSaves, nil, os.Stderr)
}

// report tells the server how the last games went. It is sent again after the next game, or when
// the window starts, if it does not get through.
func report(cfg *config.Config) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	ctl.ReportPlays(ctx, *cfg)
}

// notStarted records a game that could not be started at all.
func notStarted(rec playlog.Play, err error) int {
	fmt.Fprintln(os.Stderr, err)
	playlog.Open(config.DataDir()).NotStarted(rec, err)
	return 1
}
