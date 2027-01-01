<p align="center"><img src="assets/logo.png" alt="fps-bridge logo" width="96" height="96"></p>

# fps-bridge

Small companion app for the Steam Deck. It pulls the collections you choose from a
[Boomer Map Manager](https://github.com/kdmn2/boomer-map-manager) server, starts each map with the right
source port and keeps the saves in sync. [couch-doom](https://github.com/KrisEnigma/couch-doom) is optional:
when it is there, it lists the Doom maps too.

```
Boomer Map Manager  --/api/v1 (read-only)-->  fps-bridge  --starts-->  source ports
                                                  |                    (couch-doom presets, if it is here)
                                                  +--downloads--> ~/Games/fps-bridge/releases/<id>/
```

## Renamed from doom-bridge

This app was called doom-bridge up to v0.9.0. On its first start, fps-bridge moves
`~/.config/doom-bridge` to `~/.config/fps-bridge` and `~/.local/share/doom-bridge` to
`~/.local/share/fps-bridge` (unless the new folders already exist). Downloads stay in
`~/Games/doom-bridge` if that folder exists. Quake gamedirs installed under the old name (marker
`.doom-bridge-install.json`) are still recognised; the next sync writes the new marker
`.fps-bridge-install.json`. `DOOM_BRIDGE_SCALE` still works as a fallback for `FPS_BRIDGE_SCALE`.
The couch-doom presets file keeps its name, `launchers/doom-bridge.json`, so couch-doom and your
own presets in it are not disturbed. Releases also carry the binary and AppImage under the old
asset names, so copies installed before the rename still update.

## Use

```bash
scripts/build-linux.sh ./cmd/fps-bridge   # needs Docker; builds dist/fps-bridge for SteamOS (glibc 2.34+)
./fps-bridge          # opens the window (add it to Steam as a non-Steam game for Game Mode)
./fps-bridge web      # same screen as a local web page for a desktop browser
./fps-bridge sync     # headless: re-sync the collections chosen last time
./fps-bridge play     # headless: sync saves, run couch-doom, sync saves again
```

First run: the window opens on **Saves and server**; enter the server URL and the read-only API
token there. Then look at your games under **Source ports**.

Settings live in `~/.config/fps-bridge/config.json` (mode 0600, holds the token); sync
state in `~/.local/share/fps-bridge/state.json`.

## The window: one library for every game

The window (and `fps-bridge web`) shows one library across Doom, Quake, Quake II, Half-Life and the Build
games. It has four sections along the top: **Play**, **Get maps**, **Source ports**, and **Saves and
server**. A row of chips filters Play and Get maps to one game; the window wears the colour of the game in view. Every collection and Play entry carries a game badge (D, Q, Q2, HL, B).

- **Base game files**: when the server stores a game's own files (the owner unticked "sold
  commercially" on its game page and uploaded them, such as `id1/pak0.pak`), a sync of that game
  downloads them onto a device that does not have the game: into the game's base folder, or, when
  none is set or found, into `<library>/base/<game>`, which then becomes the base folder. It only
  adds missing files: a game the device already has is left alone. One exception, and only when you
  say so: when the device's own file (such as `PAK0.PAK`) is a version the maps do not accept and the
  server has one they do, the sync asks. "Download it" puts the server's file in its place, checked by
  SHA-256, and keeps yours beside it as `PAK0.PAK.old`; "Keep mine" changes nothing and skips those
  maps. `fps-bridge sync` in a terminal never asks and never replaces a file.
- **Whole game folders and music**: the server can also hold a ZIP with a base game's folder (Half-Life's `valve`,
  Quake's `id1` with its music). A device without the game gets it unpacked, without the saves and `config.cfg` in
  it, and it is usable only once all of it is there. A game this device already has only ever gets the ZIP's music
  files, when it has none, and only after you say yes in the window. "No music" is remembered; "Ask me again about
  the server's music" is on the game's page under Source ports.
- **Collections** (Get maps): tick the ones to keep on this device. A collection may hold packages of several games;
  each game gets the collections that hold its packages. ▸ (or Right on the controller; Left closes it)
  lists a collection's packages: tick single ones instead of the whole collection. A ticked
  collection also takes packages added to it later; single picks stay as they are. Unticking one
  package of a ticked collection keeps the others ticked one by one. Packages that are in no
  collection on the server are listed under **Other**. Each package row says whether it is on this
  device.
- **Play**: every synced Doom map, every installed Quake / Quake II / Half-Life mod and Build package, couch-quake
  (or plain Quake), and couch-doom if it is here. Each entry says which port starts it, or why it cannot start. Play syncs saves before
  and after and reopens the window when the game closes.
- **Sync all games** (or **Sync <game>** while filtered) runs each game's sync in turn; a game that cannot sync
  (no game folder set, say) is reported and the others still run.

**Source ports** lists the games; the open one shows its page and, below its name, its ports. A game's page
shows or hides the game (hidden games are left out of the library and of syncs), its game folder (found
folders are offered, and one without the game in it says so; choose another with **…** or type it) and which port starts its maps.
Build has a data folder per base game instead and lists each game's port order. Doom keeps its couch-doom
launcher settings there. Everything saves as it is changed; a text when its field is left.

**Controller, touch, mouse and keyboard** all work. Touch targets are whole rows and big buttons. With a
controller (read from `/dev/input/js*`; in Game Mode the Steam Input virtual pad is used and the physical one
ignored) or the keyboard:

| Controller | Keyboard | Does |
| --- | --- | --- |
| D-pad, left stick | arrow keys | move the focus (shown as a ring; it hides at the next tap) |
| A | Return, Space | press the focused control |
| B | Escape | back |
| Y | | reset a setting, clear a key |
| LB / RB | Page Up / Page Down | previous / next section |
| LT / RT | | previous / next game filter, or tab of a port's settings |
| X | | sync |
| Start | | source ports |

Text fields take the Steam keyboard (Steam + X in Game Mode).

**…** beside a folder or a program opens the device's folders in the window (Game Mode has no file dialog): places
at the left (home, Steam's games, SD cards and other drives), folders at the right, and a line saying whether the
open folder holds the game. A opens, Y goes up, X uses the folder, B cancels. A chosen port program is added at once.

## Headless commands per game

Headless commands take `--game doom|quake|quake2|halflife|build`; the default is Doom, so existing scripts
keep working:

```bash
./fps-bridge sync --game quake                  # re-sync the Quake collections chosen last time
./fps-bridge saves --game quake                 # sync only Quake saves (plain "saves" syncs every game)
./fps-bridge play --game quake --mod ad         # sync Quake saves, run the port on gamedir "ad", wait, sync again
./fps-bridge play --game quake2 --mod zaero     # Quake II (Yamagi Quake II, Q2PRO, KMQuake2, vkQuake2)
./fps-bridge play --game halflife --mod they    # Half-Life (Steam, or Xash3D FWGS)
./fps-bridge play --game build --mod <package> [--map <map>]   # Build: the best port for the package's game
#   without --map: the map the server names (layout.startMap), else the package's main map when clear, else the menu
```

A Half-Life mod that comes without a `liblist.gam` (single maps mostly) gets one right before it starts:
Xash3D says "Couldn't find game directory" without it. It goes when the mod is removed.
Steam's Half-Life has 32-bit game libraries, so use `xash3d-fwgs-i386.AppImage`: the bridge says so before it
starts the 64-bit one, and prefers the 32-bit one when it finds ports.
Quake II mods without a start map on the server start at the first level found in their own files.
vkQuake2 runs with its own folder as `cddir` and gets `pakN.pak` links for a mod's oddly named paks
(it reads pak0 to pak9 only). It starts with vsync on, because without it vkQuake2 1.5.10 crashes on
Mesa drivers (Intel, AMD); its saves are kept apart from the other ports', which cannot read them.
The AppImage under "Ports to download" starts from a folder of the bridge's own
(`~/.local/share/fps-bridge/vkquake2`, only links) and uses your Quake II folder as `basedir`.

### What a game printed, and settings for every mod

Every game started from the bridge is recorded in the data folder (`plays.json`, output of the last
dozen in `logs/`). When one fails, the window shows why, with the command and the output. With a
saves token the server gets the same report, sends packages chosen on its pages to this device, and
adds up play times over all devices (the server's `docs/SAVES_API.md`, §3.6-3.9).

Under **Source ports**, a port's page holds settings for every mod (`internal/portset`). Yamagi Quake II and
Ironwail have tabs of their own for mouse and gamepad, keys and buttons, picture and sound; every Quake, Quake II and
Half-Life port has **Config file** for your own lines and **Copy from last map played**. Kept in
`port-settings/<port>/`:

- `defaults.cfg`: for every mod (your own lines last);
- `device.cfg`: what belongs to this device's screen and hardware, never copied to another device;
- `maps/<gamedir>.cfg`: what one map does differently.

All of it is this device's own and backed up (see Saves sync).

At each start they are written to `fps-bridge.cfg` in the mod's folder and run with `+exec`; Yamagi gets the
device's settings as `+set` arguments too, since the renderer is chosen before any config of ours runs. Quake's ports get `name "value"` lines, because
Ironwail has no `set` command. Only
settings and key bindings are passed on, never commands. The base game played without a mod gets the device's
settings only.

### Gyro on a SteamOS handheld

Steam gives games a virtual Xbox controller without motion sensors. Where the built-in controls are run by
InputPlumber (SteamOS on the Legion Go S), **Enable gyro** on a port's first tab presents them as a PlayStation
DualSense while the game runs, and puts them back afterwards (`internal/gyro`). It is off by default, kept per port in
`config.json` (`"gyro": true`), and offered for Ironwail, vkQuake, Yamagi Quake II, Xash3D, Nugget Doom and Helion, not
for their Flatpaks. Sensitivity and calibration are the port's own settings. If the switch fails, the game starts without gyro
and the window says why; if the bridge is killed during a game, its next start puts the controls back.

After a game the bridge compares the config the port wrote with what it was given. When you changed something
in the game's own menu, Play asks whether it is for every map, only for that one, or to be undone.

A package can name its source port on the server; the bridge uses it when it is here, else the usual
one with a note.

## Doom

The bridge starts Doom maps itself; couch-doom is not needed. Which port a map gets, in this order: the one asked for
(`--port`), the one its package names on the server, the port chosen on Doom's page under Source ports (Automatic takes
UZDoom, Nugget Doom, Helion, GZDoom, Woof!, DSDA-Doom, then any other). A map with ZScript, DECORATE, ACS or a ZDoom map
format goes to UZDoom or its kind when the chosen port is another one, with a note. The launch settings (prefix, pistol
start and so on) are left out for a port that has no such switch.

**UZDoom, Nugget Doom and Helion have settings pages** with tabs for controls, buttons, picture, sound and game. Unlike
Quake's ports these have one settings file for every map, so the bridge changes that file in place and shows what the
game's own menu saved. It refuses while the port runs, keeps the file as it was before its first change, and "Put its file
back as it was" restores it. Your own lines go into the file at every start (UZDoom runs them instead).

Nugget Doom and Helion can aim by tilting; "Enable gyro" uses a handheld's built-in controls for it (see above). Nugget
Doom comes with tilting off, so the switch also turns "Aim by tilting" on and sets the tilt button to Pause. UZDoom has
no gyro.

`fps-bridge play --game doom --mod <package id or title> [--port nugget-doom]` starts one map.

## Quake

The same server also holds Quake mods (packages whose `family` is `quake`).

`--mod` takes an installed mod's gamedir, package id or title; `--port` a configured Quake port's name,
label, Flatpak ID or program. Flags may come before or after the command. `play` needs no server: the
gamedir, base game and start map of each installed mod are kept in the state file. couch-quake is looked for
where couch-doom is (`~/Apps`, `~/Applications`, `~/Games`, `~/Documents`, `~/Downloads`, `~/.local/bin`,
`~/Desktop`, PATH) as `couch-quake`, `CouchQuake` or an AppImage of either. `fps-bridge play` without
`--game` (or with `--game doom` and no `--mod`) still runs couch-doom as before. For a Steam shortcut, use the launch option
`play --game quake --mod <gamedir>`.

**Settings → Quake** keeps its own values: the Quake **game folder** (the folder holding
`id1/pak0.pak`), the **source port** Play uses, and extra arguments.

- Base folders are looked for in `~/.ironwail`, `~/.quakespasm`, `~/.vkquake`, `~/.local/share/vkQuake`,
  the ports' Flatpak data folders (`~/.var/app/<id>/...`), Steam (`steamapps/common/Quake` and its
  `rerelease` folder, also on the SD card) and usual GOG/Heroic folders below `~` and `~/Games`. Pick one or
  type a path.
- **Find Quake ports** looks for Ironwail (preferred), Quakespasm-Spiked, Quakespasm, vkQuake, FTEQW and
  DarkPlaces as programs or AppImages in `~/Apps`, `~/Games`, `~/Documents/games`, `~/Downloads`,
  `~/.local/bin` and PATH, and for the Flatpaks `io.github.andrei_drexler.ironwail`, `io.github.Novum.vkQuake`
  (plus guessed IDs for Quakespasm and FTEQW). A Flatpak is started with `flatpak run
  --filesystem=<base folder>`.

**What a Quake sync does**

1. Lists the chosen collections' Quake packages (other games' packages in the same collection are left to their own sync,
   and vice versa) and reads each latest release's manifest.
2. Finds the base game the release names (`quake`, `hipnotic` or `rogue`) by the SHA-256 of
   `<base folder>/*/pak0.pak`; without trusted hashes the slug's folder (`quake` → `id1`) only needs a
   `pak0.pak`. A `pak0.pak` of another version is replaced only after asking (see "Base game files").
3. Downloads the release's zips (verified, resumable) into `<library>/releases/<releaseId>/` and unpacks them,
   in load order, into **one folder, `<base folder>/<gamedir>`**: only the entries under each zip's
   archive root, with that prefix stripped, later files overwriting earlier ones. An entry marked
   `"installDir": "maps"` (a zip of loose `.bsp` files) goes into `<gamedir>/maps/` instead; any other
   `installDir` value makes the package fail rather than guess. Dependencies such as Copper
   or Arcane Dimensions come first, so the mod wins.
4. Unpacking rejects absolute paths, `..`, drive letters, symlinks and over-large archives, works in a hidden
   staging folder beside the target and swaps it in. A `.doom-bridge-install.json` marker in the gamedir
   records the package and the files it installed. A re-sync replaces those files and keeps everything the
   game wrote there (saves, `config.cfg`, screenshots).
5. A gamedir that exists without the marker is never touched (the package is skipped with a warning), and
   nothing is ever unpacked into `id1`, `hipnotic` or `rogue`.
6. **Map add-ons share their mod's folder.** A package whose only dependency is a mod with a folder of its own
   (a map made for Arcane Dimensions) and whose own files are maps only (`maps/*.bsp`, `.lit`, `.ent`, `.vis`;
   readmes and pictures are left out) goes into that mod's folder (`ad/maps/`) instead of a folder holding a
   copy of the mod. Play starts it with `-game ad +map <its map>` (the server's start map, else its only map).
   - The mod is installed as a package of its own, at the release the add-on was made for, and is pulled in
     ("needed by …" in the log) when it is not ticked itself. A ticked mod at another release sends the add-on
     into a folder of its own, as before.
   - Each add-on has its own marker there, `.fps-bridge-addon-<package>.json`, listing its files; the mod's
     marker stays as it is. An add-on never replaces a file it did not install: a map named like one of the
     mod's, another add-on's or the player's files sends it into a folder of its own instead.
   - Updating the mod keeps the add-ons' maps. Removing an add-on deletes only its files; the mod goes after
     its add-ons, and only when nothing ticked still needs it.
   - The add-on shares the mod's saves: they sync as the mod's.
   - A package installed earlier in a folder of its own moves into the mod's folder on the next sync; the old
     folder goes, except what the game wrote there.

Unticking a collection keeps its mods installed unless "also remove mods no longer selected" is ticked; then
the installed files and the downloads go, while saves and configs stay in the folder. No couch-doom presets are
written for Quake: couch-quake (and any port's mod menu) lists the gamedirs of the base folder.

The **Play** list shows the installed mods, plus couch-quake (or plain Quake when couch-quake is
not found). Each entry runs the same flow as `play --game quake`, then reopens the window. A mod starts with `-basedir <base folder> -game <gamedir>`, plus `-hipnotic` / `-rogue` for
mission-pack mods, the extra arguments, and `+map <startMap>` when the release names one.

**Saves**: saves sync also covers Quake, per installed package and port, like Doom's per package and port:
the top-level `*.sav` files go to the package's scope as `<port>/<file>` (for example
`package/<id>`, `ironwail/s0.sav`). Each configured Quake port gets its folder (the chosen port first). For most
ports that is the gamedir. Newer Ironwail builds use `~/.ironwail/<gamedir>` instead and show only the saves there,
so the bridge looks into the installed program to see which kind it is, and when that changes (after an update, say)
it moves the Ironwail saves it synced to the folder the new build reads. For an Ironwail it cannot tell, the first of
`~/.ironwail/<gamedir>`, `~/.var/app/io.github.andrei_drexler.ironwail/.ironwail/<gamedir>`,
`~/.var/app/io.github.andrei_drexler.ironwail/data/ironwail/<gamedir>` and the gamedir that holds `*.sav`
files is used (else an existing user folder, else the gamedir). A folder is only mapped for one port. With no
Quake port configured the gamedir is synced as `quake/<file>`. Saves are not synced while a configured Quake
port runs.

**Saves that changed on two devices**: nothing is overwritten. **Saves and server** lists them first (and Play offers
**Choose which to keep**), each with when either side was saved and two buttons. **Keep this device's** sends it to the
server, which keeps its own as an older version; **Use the server's** brings that one here and keeps this device's
beside it as `<name>.before-pull-<time>`. The files of a Quake II save slot are settled together, and none of them is
synced until then. The browser page has the same under Settings, Saves.

## Updates

On start the window checks the latest GitHub release of `kdmn2/fps-bridge` (its `latest.json`, which does not count
towards the GitHub API's hourly limit; else the API); if it is newer than the running build it shows a banner with
**Update** / **Later**. **Saves and server** shows the version, how the last check went and a button to check again. Update downloads the
`fps-bridge-linux-amd64` asset, verifies its SHA-256 against the release's digest, replaces the
binary in place and restarts. A copy started from the AppImage (`fps-bridge-x86_64.AppImage`, attached
to every release for double-click use) updates the AppImage file itself from the matching asset.
Builds without a version (`dev`, the default) never check.
Publish a version with `scripts/release.sh v1.2.3` (needs `gh` and Docker; the repo must be public).

## couch-doom and saves

- fps-bridge looks for the couch-doom program (in `~/Apps`, `~/Games`, `~/Documents`,
  `~/.local/bin`, PATH) and, if found, shows **Open couch-doom**, which runs it and returns afterwards; it hands the window over to
  afterwards. A downloaded couch-doom build reads `descriptions.json` from a `state/` folder beside its
  program, so that folder is used automatically; a sync warns if the configured folder differs.
- Each package gets its own save folder per source port, `<library>/saves/<package id>/<port>` by default. The **Saves folder** setting moves it, e.g. `~/Documents/games/doom/saves/<package>/<port>`: `~` is your home folder, `<package>` the package id and `<port>` the source port; a folder without placeholders gets `<package>/<port>` appended (set per
  preset as DoomRunner's save folder), so maps no longer overwrite each other's saves and ports, whose
  save formats are incompatible, do not mix theirs. Untick the option in Settings to
  keep the old shared folder. Existing saves are not moved.

## Saves sync

Needs the server's saves API (set `BMM_SAVES_TOKEN_FILE` there; the token is shown on its API page).
Put the token and this device's name in Settings, then use **Sync saves** or `fps-bridge saves`.

- **Saves are shared, settings are each device's own, and both are backed up** (since v0.23). Each package's save folder
  (per source port) goes to the space every device shares; settings files go to this device's space on the server, with
  the last 20 older versions of each, and never reach another device by themselves.
- Settings files are: a Doom or Build port's `*.ini` / `*.cfg`; what a Quake, Quake II or Half-Life port writes per mod
  and for the base game (`ironwail.cfg`, `vkQuake.cfg`, `config.cfg`, ...); and the settings made in the bridge. The
  bridge's own `config.json` is left out: it holds the access tokens.
- **Copy its settings now** (or `fps-bridge saves settings <device>`) copies another device's settings here. In Quake,
  Quake II and Half-Life the screen and hardware lines stay this device's; Doom and Build files are copied whole.
  `shared` as the name takes what bridges up to v0.22 kept there.
- **Bring this device's settings back from the backup** (or `fps-bridge saves settings`) also writes into base game
  folders, which a sync does not. A device set up anew under its old name gets the rest back at its first sync.
- **One shared save space** (the default): every device syncs with the server's `shared` space, so
  the next device you play on picks up your latest saves without a Pull. Tick "Keep this device's
  saves apart" in Settings to use this device's own space (its device name) instead, as before.
  Switching spaces never overwrites anything: files that match are adopted, files that differ get
  a `.conflict-` copy.
- In the per-device space, files are stored per device. A change on one side is copied to the other; **nothing is deleted** on
  the server, and a file removed here stays on the server and is not downloaded again.
- If a file changed on both sides, your file is kept and the server's copy is saved beside it as
  `<name>.conflict-<device>-<time>`. Delete that copy to keep your file (it is then uploaded), or
  replace your file with it to take the server's.
- **Pull** (or `fps-bridge saves pull <device>`) copies another device's saves here; your own differing
  files are kept as `<name>.before-pull-<time>`.
- Close the game before syncing; the bridge does not check whether a port is running.

## Ports to download

A game's page under **Source ports** lists the ports built by Compilation Center
([kdmn2/myappimages](https://github.com/kdmn2/myappimages), its `index.json`) that the bridge can start. **Get** puts
one into `~/Applications/fps-bridge` under a name that stays the same and makes the bridge use it; a program of the
same port found elsewhere stays where it is, and its settings (gyro, being the chosen port) go with the port. **Update**
appears when a newer build is there, also when the version is the same but the file is not. Nothing is updated by itself.

An update downloads only what changed: the build's `.zsync` file says which blocks are already in the old version or in
the other downloaded ports. The result must match the list's SHA-256 before it takes the old one's place.

Without the window: `fps-bridge ports`, `fps-bridge ports get ironwail yquake2`, `fps-bridge ports update`.

## Source ports and couch-doom launchers

fps-bridge no longer uses DoomRunnerPlus. It keeps its own presets file,
`<download folder>/launchers/doom-bridge.json` (DoomRunner's format, which couch-doom reads), plus one
file per source port, `<download folder>/launchers/<port>.json`, in which the synced presets launch with
that port. All of them are listed in the `[added_launchers]` section of couch-doom's `state/settings.ini`
(other lines are kept, `settings.ini.bridge-bak` holds the previous version), so **Choose launcher** in
couch-doom shows one row per port; couch-doom labels each "DoomRunner" and the file name under it says which
port. They are rebuilt at every sync. Close couch-doom first; it rewrites its settings on exit.

- **Source ports** screen (Settings): scan this device, add a program by path, choose its family, tick which
  ports get their own couch-doom launcher (unticked ports' `.json` files are deleted; **Apply now** does it
  immediately), and give it extra arguments, environment variables and a compatibility mode. Only
  programs that exist and are executable are listed and used; scanning also drops entries that are gone
  and ignores data files (`.ini`, `.pk3`, ...) on file systems that mark everything executable.
- **IWAD folder** setting: the folder with DOOM2.WAD and friends (empty: `<library>/iwads`).
- **Launch settings** screen: launch prefix (for example `gamemoderun`), extra arguments and
  environment, resolution and display, frame-rate counter, pistol start, fast/respawning monsters,
  cheats, and audio switches. Empty or unticked means "keep what is already there". couch-doom
  ignores gamescope, fullscreen and vsync.
- **One-time import** copies ports, IWAD folder and presets from a DoomRunnerPlus `options.json` (it must
  store absolute paths). Your own presets stay in the file; fps-bridge only manages the presets it syncs.

## What a sync does

1. Reads the chosen collections and each package's latest release (the one an admin selected
   on the server; packages without one are skipped with a warning).
2. Fetches the release manifest and downloads every file in the server's load order into
   `<library>/releases/<releaseId>/`. Files resume, and are checked for size and SHA-256 before
   they appear under their final name.
3. Uses the engine named in Settings (blank: a ZDoom-family port that looks like a Doom port, else the first ZDoom-family one) 
4. Finds the IWAD the map needs by SHA-256 in the IWAD folder. When it is not there and the server
   stores it (its game page, games not marked as sold), it is downloaded into that folder (never over a
   file of the same name; then into `<library>/iwads/<game>`). A map that names no game gets `DOOM2.WAD`.
   A map for Heretic, Hexen, Strife or another game on Doom's engine is only installed with that game's IWAD, and
   starts in a port that plays it: UZDoom plays all of them, DSDA-Doom also Heretic and Hexen.
   Deathkings of the Dark Citadel and Strife: Veteran Edition also bring the IWAD of Hexen or Strife, which they need.
   **Games** in Get maps lists the Doom-engine games the server has an IWAD of: a chosen one shows in Play and starts
   without a map. Unticking it takes it out of Play; its IWAD and saves stay.
5. Replaces only the presets under its own separators in `doom-bridge.json` (one `--- <collection name> ---` group per synced collection; a package in several collections goes under the first one selected; a package picked on its own goes under the first collection holding it on the server, or `--- Other ---`)
   (unknown keys elsewhere in the file are preserved; the three newest backups are kept as
   `doom-bridge.json.bridge-*.bak`). A package that fails transiently keeps its previous preset.
6. Writes title, author and description for each map into couch-doom's `descriptions.json`
   (other entries in that file are left alone).

Unticking a collection removes its presets on the next sync; downloaded files are removed only
if you tick "also delete downloaded files".

A release already installed is not checked again by default: Doom files are re-hashed on every
sync, but a Build package or Quake-family mod whose release has not changed is trusted while its
files are there. **Settings → Server and tokens → "Check installed files on every sync"** (off by
default) hashes the Build ZIPs and downloads again whatever differs, installs Quake, Quake II and
Half-Life mods again from their checked ZIPs (files you added to the mod folder are kept), and
checks unpacked Doom WADs by CRC as well as size. Slower, most of all with big Quake mods.

## Layout

`internal/bmm` API client, `internal/fetch` verified downloads, `internal/runner` options.json
editing, `internal/couchdoom` descriptions.json, `internal/syncer` the orchestration,
`internal/ui` the local page, `internal/quake` Quake port and base-folder detection and launch arguments,
`internal/quakeinstall` safe zip unpacking into gamedirs. Tests use a fake server: `scripts/check.sh` runs them all (also before every build), including the device scenarios in `internal/scenario`.

## Playing with automatic saves sync

In the window, **Open couch-doom** runs couch-doom and returns to FPS Bridge when you close it;
the new window checks the saves again (and syncs them, if "Sync saves automatically" is ticked).

Without the window, `fps-bridge play` syncs the saves, runs couch-doom, and syncs again after it
closes. A failed sync never blocks the game. To start it from Steam, add `fps-bridge` as a
non-Steam game with the launch option `play`, or use a script:

```sh
#!/bin/sh
# doom-play.sh: change the path to where fps-bridge lives
exec "$HOME/Applications/fps-bridge-x86_64.AppImage" play
```

Closing the game through Steam's "Exit game" stops the whole script, so the second sync does not
run then; quit from couch-doom's menu instead.

## Interface size

The window's text and controls follow its size: 1280x800 (the Deck) is the reference, larger
screens get proportionally larger controls. Adjust with "Interface size in %" in Settings, or set
`FPS_BRIDGE_SCALE` to a fixed factor. In Game Mode on an external screen, also set the game's
resolution in Steam to "Native", otherwise Steam upscales a 1280x800 picture.

## Not yet verified

- The new window (one library, game filter, per-game settings, controller navigation) was type-checked but
  not run: the development machine cannot build the X11 window. Controller input in Game Mode (Steam Input's
  virtual pad on `/dev/input/js*`) is untested.
- Quake II, Half-Life and Build are tested only against a fake server; Raze's `-gamegrp`, the EDuke32 and
  Xash3D Flatpak IDs and the Build save folders are educated guesses.

- Quake support is tested only against a fake server: the server side (package `family`, manifest `quake` and
  `archiveRoot`) was not deployed when it was written. Ironwail's per-user save folder (`~/.ironwail/<gamedir>`)
  and its Flatpak equivalents, the Flatpak data folders, and the Quakespasm and FTEQW Flatpak IDs are educated
  guesses.

- Against a live server and couch-doom on a Deck. The preset format is tested against a real
  DoomRunnerPlus 2.0.5 `options.json` from a Deck (`internal/runner/testdata`).
- couch-doom's `state/` location for a packaged Linux build (set it in Settings).

### Safer, automatic saves sync

- Saves are not synced while a configured source port is running (GUI and `fps-bridge saves`); close the game first.
- Settings has "Sync saves automatically when FPS Bridge opens". Closing couch-doom brings the bridge back, which is when your latest saves go up.
- The main screen lists the devices on the server with their file counts and last upload time, to help choosing a device to pull from.
