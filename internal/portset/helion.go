package portset

// helion has the names, values and defaults of Helion 1.0.0.0-165 (19b5498b: Core/Util/Configs and the
// file it writes at its first end).
//
// Left out: window.colormode, whose Palette drew everything in shades of red with software OpenGL
// (2026-12-31; not known on a real graphics chip).
//
// The bridge never writes an empty [keys]: Helion takes its default keys only when it finds none, and
// would then have just the menu key.
var helion = Scheme{
	direct:    &layout{file: "config.ini", ini: true, helion: true, keys: helionNames, bindings: helionKeys},
	StickHelp: "The left stick moves. Helion's own menu can change that: Options, Key Bindings.",
	OwnHelp:   "One setting per line, as in its settings file. Put into it at every start.",
	OwnHint:   "hud.crosshairscale 1.5",
	Tabs: []Tab{
		{"Mouse and gamepad", []Setting{
			{Var: "mouse.sensitivity", section: helionMain, Name: "Mouse sensitivity", Note: "How far the view turns when you move the mouse", Min: 0.1, Max: 5, Step: 0.1, Default: "1"},
			{Var: "mouse.pitch", section: helionMain, Name: "Mouse, up and down", Note: "As a share of the mouse sensitivity", Max: 2, Step: 0.05, Percent: true, Default: "1"},
			{Var: "mouse.look", section: helionMain, Name: "Look up and down with the mouse", Note: "Off is how Doom was played", Kind: Switch, Default: "1"},
			{Var: "mouse.inverty", section: helionMain, Name: "Turn up and down around", Note: "Mouse forward looks down", Kind: Switch, Default: "0"},
			{Var: "game.alwaysrun", section: helionMain, Name: "Always run", Note: "The run button then makes you walk", Kind: Switch, Default: "1"},
			{Var: "controller.gamecontrollerturnscale", section: helionMain, Name: "Stick, side to side", Note: "How fast the stick turns you", Min: 0.1, Max: 3, Step: 0.1, Default: "1"},
			{Var: "controller.gamecontrollerpitchscale", section: helionMain, Name: "Stick, up and down", Min: 0.1, Max: 3, Step: 0.1, Default: "0.5"},
			{Var: "controller.gamecontrollerdeadzone", section: helionMain, Name: "Stick dead zone", Note: "Raise it if the view drifts on its own", Min: 0.1, Max: 0.9, Step: 0.05, Percent: true, Default: "0.2", Device: true},
			{Var: "controller.enablerumble", section: helionMain, Name: "Rumble", Kind: Switch, Default: "1"},
			{Var: "controller.gyroaimonbydefault", section: helionMain, Name: "Aim by tilting", Note: "With motion sensors, such as a DualSense's; the tilt button turns it around", Kind: Switch, Default: "1"},
			{Var: "controller.gyroaimhorizontalsensitivity", section: helionMain, Name: "Tilting, side to side", Max: 10, Step: 0.5, Default: "3"},
			{Var: "controller.gyroaimverticalsensitivity", section: helionMain, Name: "Tilting, up and down", Max: 10, Step: 0.5, Default: "3"},
			{Var: "controller.gyroaimturnaxis", section: helionMain, Name: "Turn by", Note: "Turning the controller like a wheel lying flat, or leaning it", Kind: Choice, Default: "Yaw",
				Options: []Option{{"Turning", "Yaw"}, {"Leaning", "Roll"}}},
		}},
		{"Picture", []Setting{
			{Var: "render.fieldofview", section: helionMain, Name: "Field of view", Note: "Wider shows more", Min: 60, Max: 120, Step: 1, Unit: "°", Default: "90"},
			{Var: "hud.statusbarlayout", section: helionMain, Name: "Status bar", Note: "The full bar, only the numbers, or nothing", Kind: Choice, Default: "Minimal",
				Options: []Option{{"Bar", "Full"}, {"Numbers", "Minimal"}, {"Detailed", "Detailed"}, {"Nothing", "Hidden"}}},
			{Var: "hud.crosshair", section: helionMain, Name: "Crosshair", Kind: Switch, Default: "1"},
			{Var: "hud.crosshairtype", section: helionMain, Name: "Crosshair shape", Kind: Choice, Default: "Cross1",
				Options: []Option{{"Cross 1", "Cross1"}, {"Cross 2", "Cross2"}, {"Cross 3", "Cross3"}, {"Dot", "Dot"}}},
			{Var: "render.filter.texture", section: helionMain, Name: "Textures", Note: "Sharp keeps the pixels, smooth blurs them", Kind: Choice, Default: "Nearest",
				Options: []Option{{"Sharp", "Nearest"}, {"Smooth", "Trilinear"}}},
			{Var: "render.lightmode", section: helionMain, Name: "Light", Note: "How it changes with distance", Kind: Choice, Default: "Smooth",
				Options: []Option{{"In steps", "Banded"}, {"Smooth", "Smooth"}}},
			{Var: "render.gammacorrection", section: helionMain, Name: "Brightness", Note: "Lift it if dark corners are unreadable", Min: 1, Max: 4, Step: 0.1, Default: "1", Device: true},
			{Var: "window.virtual.enable", section: helionMain, Name: "Lower resolution", Note: "Draws fewer pixels, which saves battery", Kind: Switch, Default: "0", Device: true},
			{Var: "window.virtual.dimension", section: helionMain, Name: "How low", Note: "With Lower resolution on", Kind: Choice, Default: "800 x 600", Device: true,
				Options: []Option{{"640×400", "640 x 400"}, {"800×600", "800 x 600"}, {"960×600", "960 x 600"}, {"1280×800", "1280 x 800"}}},
			{Var: "render.vsync", section: helionMain, Name: "Vertical sync", Note: "Stops tearing and limits frames to the screen", Kind: Choice, Default: "On", Device: true,
				Options: []Option{{"Off", "Off"}, {"On", "On"}, {"Adaptive", "Adaptive"}}},
			{Var: "render.maxfps", section: helionMain, Name: "Most frames per second", Note: "Fewer cost less battery", Kind: Choice, Default: "0", Device: true,
				Options: []Option{{"No limit", "0"}, {"60", "60"}, {"90", "90"}, {"144", "144"}}},
			{Var: "render.healthbar.enable", section: helionMain, Name: "Health bars over monsters", Kind: Switch, Default: "0"},
		}},
		{"Sound", []Setting{
			{Var: "audio.soundvolume", section: helionMain, Name: "Effects volume", Note: "Weapons, monsters and doors", Max: 2, Step: 0.05, Percent: true, Default: "1"},
			{Var: "audio.musicvolume", section: helionMain, Name: "Music volume", Note: "Of MIDI music, as in most maps", Max: 2, Step: 0.05, Percent: true, Default: "1"},
			{Var: "audio.zmusicvolume", section: helionMain, Name: "Music volume, other", Note: "Of recorded music, and with the OPL3 instruments", Max: 2, Step: 0.05, Percent: true, Default: "1"},
			{Var: "audio.synthesizer", section: helionMain, Name: "Instruments", Note: "Sampled ones, or the sound card of 1993", Kind: Choice, Default: "FluidSynth",
				Options: []Option{{"Sampled", "FluidSynth"}, {"OPL3", "OPL3"}}},
			{Var: "audio.randomizepitch", section: helionMain, Name: "Vary the pitch of sounds", Note: "As in the first versions of Doom", Kind: Choice, Default: "None",
				Options: []Option{{"Off", "None"}, {"Monsters", "Monster"}, {"All", "All"}}},
			{Var: "audio.enablesecretsound", section: helionMain, Name: "Sound for a secret", Kind: Switch, Default: "1"},
		}},
		{"Game", []Setting{
			{Var: "game.autoaim", section: helionMain, Name: "Aim up and down for me", Note: "Helps when you do not look up and down yourself", Kind: Switch, Default: "1"},
			{Var: "game.autosave", section: helionMain, Name: "Save by itself", Note: "At the start of every level", Kind: Switch, Default: "1"},
			{Var: "game.loadlatestondeath", section: helionMain, Name: "After dying", Note: "Go on from the last save, or start the level again", Kind: Choice, Default: "1",
				Options: []Option{{"Last save", "1"}, {"Level start", "0"}}},
			{Var: "weapons.switchpreference", section: helionMain, Name: "Weapons picked up", Note: "Whether to switch to them", Kind: Choice, Default: "Always",
				Options: []Option{{"Always", "Always"}, {"Better", "Preference"}, {"Never", "Never"}}},
			{Var: "hud.viewbob", section: helionMain, Name: "View bobbing", Note: "How much the view sways while you walk", Max: 1, Step: 0.05, Percent: true, Default: "1"},
			{Var: "hud.weaponbob", section: helionMain, Name: "Weapon bobbing", Max: 1, Step: 0.05, Percent: true, Default: "1"},
			{Var: "hud.showstats", section: helionMain, Name: "Monsters, secrets and time", Note: "Shows the count while you play", Kind: Switch, Default: "0"},
			{Var: "game.marksecrets", section: helionMain, Name: "Secrets on the map", Note: "Shows where they are", Kind: Switch, Default: "0"},
			{Var: "game.transitiontype", section: helionMain, Name: "Between levels", Kind: Choice, Default: "Melt",
				Options: []Option{{"Melt", "Melt"}, {"Fade", "Fade"}, {"Nothing", "None"}}},
		}},
	},
	Move: []Action{
		{Cmd: "Forward", Name: "Forward", Stick: true}, {Cmd: "Backward", Name: "Back", Stick: true},
		{Cmd: "Left", Name: "Step left", Stick: true}, {Cmd: "Right", Name: "Step right", Stick: true},
		{Cmd: "Use", Name: "Open or use"}, {Cmd: "Jump", Name: "Jump"}, {Cmd: "Crouch", Name: "Crouch"}, {Cmd: "Run", Name: "Run or walk"},
		{Cmd: "GyroButton", Name: "Tilt button", Pad: true}, {Cmd: "CenterView", Name: "Look straight ahead"}, {Cmd: "Automap", Name: "Map"},
		{Cmd: "QuickSave", Name: "Quick save"}, {Cmd: "QuickLoad", Name: "Quick load"},
	},
	Fight: []Action{
		{Cmd: "Attack", Name: "Fire"}, {Cmd: "NextWeapon", Name: "Next weapon"}, {Cmd: "PreviousWeapon", Name: "Previous weapon"},
		{Cmd: "WeaponSlot1", Name: "Fist or chainsaw"}, {Cmd: "WeaponSlot2", Name: "Pistol"}, {Cmd: "WeaponSlot3", Name: "Shotguns"},
		{Cmd: "WeaponSlot4", Name: "Chaingun"}, {Cmd: "WeaponSlot5", Name: "Rocket launcher"}, {Cmd: "WeaponSlot6", Name: "Plasma rifle"},
		{Cmd: "WeaponSlot7", Name: "BFG 9000"},
	},
}
