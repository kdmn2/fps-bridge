# fps-bridge

Go companion app (Gio window, local web page and headless commands) for the Steam Deck / Legion Go S.
It is the **client** in a set of three repos:

| Repo | Path on srubuntu | Role |
| --- | --- | --- |
| boomer-map-manager | `~/Projects/doom-wad-manager` | Server: admin UI, read-only launcher API `/api/v1`, writable saves API `/saves/v1` |
| **fps-bridge** (this) | `~/Projects/doom-bridge` | Client: pulls collections, starts Doom maps, unpacks Quake / Quake II / Half-Life mods, downloads Build ZIPs, runs ports, syncs saves |
| quake-mods-server | `~/Projects/quake-mods-site` | **Frozen** (2026-12-18). Replaced by BMM's Quake support plus this bridge. Do not integrate with it |

```
boomer-map-manager --/api/v1 (read-only, bearer)--> fps-bridge --> Doom WADs / Quake gamedirs / ports
                 <--/saves/v1 (read/write, own token)--
```

## The contract with the server

The server repo owns the interface. Read its docs before changing client code that talks to it:

- `~/Projects/doom-wad-manager/docs/API.md` (+ `openapi.yaml`): routes, manifests, sync, Quake manifests.
- `~/Projects/doom-wad-manager/docs/SAVES_API.md`: saves API.
- Server code: `boomer-map-manager/internal/httpapi`, `internal/savesapi`, `internal/manifest`, `internal/quakelayout`.

Client side, in this repo:
- `internal/bmm`: HTTP client (`client.go` for `/api/v1`, `saves.go` for `/saves/v1`).
- `internal/runner/iwadgame.go`: which game an IWAD is and which ports play it (Heretic, Hexen, Strife, Chex Quest, ...).
  Add-ons that are games (Deathkings, Strife: Veteran Edition; `Needs`) take a second IWAD: UZDoom finds it only through
  `DOOMWADDIR` (not beside the first one), DSDA-Doom gets the original as the IWAD and the add-on as `-file`.
- Games played without a map: ids `game_<slug>` in choices and Play, `games` = all of them, `State.DoomGames`; saves in
  the scope `engine/doom-<slug>`; plays are not reported to the server (no package there).
- `internal/syncer`: Doom and Quake sync (`quake.go`, `iwads.go`).
- `internal/quakeinstall`, `internal/unpack`: unpacking Quake ZIPs into `<base folder>/<gamedir>` (archiveRoot, `installDir: "maps"`, safety checks, install marker).
- `internal/savesync`: saves sync; `internal/portlaunch`, `internal/runner`, `internal/quake`: finding and running ports. `internal/couchdoom` only takes out what bridges up to v0.29 wrote for couch-doom (`ctl.ForgetCouchDoom`, once at the start).

If a change needs something the server does not provide yet, change the server and its docs first (same branch name in both repos, e.g. `quake-support`), then the client. Do not invent fields the docs do not define. Unknown `installDir` values must fail, not guess.

## Build and test

```bash
scripts/check.sh                          # gofmt, vet (+ Windows vet of the window), tests, race, device scenarios
scripts/build-linux.sh ./cmd/fps-bridge   # runs check.sh, then Docker builds dist/fps-bridge for SteamOS (glibc 2.34+)
```

`internal/scenario` holds whole-device checks against a fake server (sync like the window does, read the
settings back from disk, every package playable). A feature that changes where files land or which
settings a sync saves gets a scenario there.

Go 1.26. Releases: `scripts/release.sh vX.Y.Z` (needs `gh` and Docker), which publishes the binary and the AppImage that the in-app updater uses. Ask before releasing.

## Test against the real setup

- Server: `http://192.168.64.188:8082` (`boomer-map-manager-lan` container on srubuntu, this machine).
- Legion Go S (SteamOS, user `deck`): `ssh deck@192.168.64.44`. Binary `~/doom-bridge` (installed before the rename; self-update keeps the file name), config `~/.config/fps-bridge/config.json` (moved from `~/.config/doom-bridge` on the first start of fps-bridge) (holds the API token, never print or commit it), state `~/.local/share/fps-bridge/state.json`, couch-doom state at `~/Documents/doom/CouchDoom/state`.
- The user's engine list contains oddities (a stray `helium` AppImage, an engine named `uzdooom`); never fall back silently when picking an engine or port.

## Safety rules that must hold

- Never write into `id1`, `hipnotic` or `rogue`; base game files come only from the server's `/api/v1/basegames`, only when that base game is missing, never replacing a file. Exception (the user's choice, 2026-12-28): an identifying file no trusted hash matches is replaced by a trusted one the server offers after the player says yes (`syncer/baseswap.go`, `Deps.AskBase`, `ctl.Job.Ask`/`Answer`, `gui/question.go`); the old file stays as `<name>.old`. Exception (the user's wish, 2026-12-30): music from a server ZIP (`archives`, `syncer/basezip.go`) goes into the `music` folder of a base game that has no music, only after a yes; nothing is replaced. A no is kept in `State.NoMusic`.
- Never touch a gamedir that has no `.fps-bridge-install.json` (or legacy `.doom-bridge-install.json`) marker, and never write into a base game folder (id1, baseq2, valve, ...; see `quake.Spec.Reserved`).
- Exception (the user's choice, 2026-12-22): save sync (`savesync.baseGameSaveTargets`) reads and writes save files of the base games played without a mod: Quake's top-level `*.sav` in an installed base folder (or Ironwail's user folder), Quake II's and Half-Life's save folder; since v0.23 it also reads the ports' settings files there for the backup, and writes them only when the player asks (`target.ask`: Settle, Pull); `savesync.MoveIronwailSaves` also moves Ironwail's own synced saves between the gamedir and `~/.ironwail/<gamedir>` when the installed build uses the other one (`quake.Port.IronwailUserDir`). Nothing else in a base game folder, and no base game folder is created.
- Saves go to the shared space, settings files (`savesync/settings.go`, `configTargets`) always to the device's own (`State.Configs`, `ConfigsSpace`); a settings file reaches another device only through `Pull(..., configs)`, without its screen lines (`foreign`).
- Games: `internal/quake/spec.go` (Quake, Quake II, Half-Life: folders, ports, arguments) and `internal/build` (Build games: data files, ZIP inspection, port arguments). Design: the server's `docs/GAMES.md`.
- A re-sync keeps the files a game wrote (saves, `config.cfg`, screenshots); saves are never deleted on the server.

## Window and port settings (since v0.18.0)

The new window (sections along the top, `internal/gui/shell.go`, `play.go`, `games.go`, `portpage.go`, `style.go`) and
the settings editor (`internal/portset`: `scheme.go` knows a port's variables, `editor.go` stores and applies them).
To support another port, add a `Scheme` with names and defaults checked against its source. Schemes so far: Yamagi
Quake II 8.70, Ironwail 0.8.2 (no `set` command, reads only 255 characters of arguments, its own gamepad button names), UZDoom 5.1.0-pre, Nugget Doom 6.1.0 and Helion 1.0.0.0-165 (`doom.go`, `helion.go`). Fonts in
`internal/gui/fonts` are under the SIL OFL.

Doom's three ports have one settings file for every map, so `portset/direct.go` changes that file in place (`Editor.Direct`),
never while the port runs, with one copy of the original in `port-settings/<port>/before-<file>`. UZDoom: ini, own lines through
`+exec run.cfg`. Nugget Doom: exits on an unknown switch, so own lines are put into its cfg. Helion: takes an unknown switch
for a file, has a byte-order mark, lists of commands per key (the AutoMap ones share keys and must stay) and its folder is
`~/.config/Helion` unless `~/.config/helion` exists (`runner.SettingsDir`; never create the latter).

Doom maps start through `ctl.DoomPlayCommand` (`internal/ctl/doom.go`), from the IWAD and files in the state; the presets
of bridges up to v0.29 are read once (`state/presets.go`); `portlaunch.Doom.Command` has each family's arguments, `runner.NeedsZDoom` finds maps for ZDoom's kind.

The port of every Play entry comes from `ctl.portOf` (`internal/ctl/mapport.go`): chosen, the server's, first played, the game's. All games
go through it; the record is `map-ports.json` (`state/mapports.go`), a file of its own because a sync writes
the state as it read it. `RememberPort` notes the first port after a play that worked; `--port` is never noted.

A press is handled while the window is being laid out, so it can change the page, port or list that the rest of the same
frame still draws. `internal/gui/fuzz_test.go` presses at random (several things per frame, ports vanishing, any window size);
`build-linux.sh` runs it before every build. Longer, in a container with the X11 libraries:
`FUZZ_FRAMES=60000 FUZZ_SEED=7 go test -race -run RandomPresses ./internal/gui`.

Every path field has a "…" button (`rowPath`, `pathEditor`) for the browser in `internal/gui/browse.go`, which covers the window while
`u.browsing` is set. Folders are read beside the window (a card or network folder may hang) and a late answer is dropped.
Tests set `topDir` so that random presses never leave their own folder.

The controller is read from `/dev/input/js*`, which every program gets at once: `gamepad.Away` drops presses while the window is not in
front (`ui.focusChanged`). Without it a press in another Steam game started a map behind that game (2026-12-29).

## Gyro (InputPlumber)

`internal/gyro` switches the built-in controls to `ds5` around a game; `ctl.Recorded` (`internal/ctl/rungame.go`) is the only
caller, for every game the bridge starts. `gyro.json` in the data folder is the record for putting them back, `games.lock` is held shared by
every running game. The window is replaced by `play` while a game runs, so it never sees the DualSense. `gyro.ports` are
the ports that can. Nugget Doom and Helion were added at the user's wish (2026-12-31), checked by their source only; Nugget Doom logs
nothing about the sensor. It comes with tilting off, so the switch turns that on too (`Editor.StartTilting`). Woof and Nightdive's
DOOM + DOOM II have gyro code as well, UZDoom has none.
AppImages from `kdmn2/myappimages` bring their own SDL; Ironwail's 2.0.20 has no DualSense gyro, so games with gyro get
`SDL_DYNAMIC_API=/usr/lib/libSDL2-2.0.so.0` (checked on the Deck: 250 Hz with it, "Gyro sensor not found" without).

## Downloading ports (`internal/portget`, `internal/ctl/getports.go`, `internal/gui/getports.go`)

The list is `index.json` of `kdmn2/myappimages` (schema 1; the user's Compilation Center writes it). A build is offered when
its file name without `-<version>-x86_64.AppImage` is a port the bridge knows (`quake.Spec.KnownPort`, `runner.KnownPort`),
so a new app there needs no change here (`vkQuake2` is kept off Quake's list by `portName`; its AppImage runs from
`Launch.LinkDir`, see `linksVkQuake2`); others (yquake2remaster, PCExhumed, SurrealEngine) are not listed. A release keeps only
its newest files, and the raw list may be 5 minutes old: a 404 or a wrong SHA-256 means "look again" (`ErrReplaced`).
zsync is done in Go: GitHub's file server answers several ranges in one request with 501, so each part is its own request.
`ports.json` in the data folder remembers version and SHA-256 of what was downloaded.
