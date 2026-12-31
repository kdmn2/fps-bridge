package portset

import (
	"fps-bridge/internal/config"
	"fps-bridge/internal/quake"
)

// Kind is how a setting is shown.
type Kind int

const (
	Slider Kind = iota
	Switch      // "0" or "1"
	Choice
)

// Option is one value of a Choice.
type Option struct{ Label, Value string }

// Setting is one of a port's variables, in the player's words.
type Setting struct {
	Var, Name, Note string
	Kind            Kind
	Min, Max, Step  float64
	Percent         bool   // 0.7 is shown as 70%
	Flip            bool   // the lowest value is the most: shown as a share of the way there
	Unit            string // shown after a slider's value
	Default         string // the port's own
	Options         []Option
	Device          bool // of one screen or machine: never copied to another device

	section string // of UZDoom's settings file
}

// Action is something a key or a button does.
type Action struct {
	Cmd, Name string
	Stick     bool // done with a stick on a gamepad, not with a button
	Pad       bool // only makes sense on a gamepad
}

// Tab is a group of settings.
type Tab struct {
	Title    string
	Settings []Setting
}

// Scheme is what the bridge knows about a port's settings.
type Scheme struct {
	Tabs        []Tab
	Move, Fight []Action
	Pad         map[string]string // gamepad buttons this port names differently from Yamagi Quake II; "" for one it cannot bind

	StickHelp        string // where to choose which stick moves, "" = under the setting Sticks
	OwnHelp, OwnHint string // about the player's own lines, for the ports with one settings file

	// tilt is what a port that comes with tilting off needs to aim that way as soon as it has a gyro:
	// first the setting that switches it on, then others with the values they get.
	tilt [][2]string

	direct *layout // the port's one settings file, nil for the ports with one per mod
}

// SchemeFor is p's scheme, nil for a port whose settings the bridge only passes on.
func SchemeFor(p quake.Port) *Scheme {
	switch key := config.Slug(p.Name); {
	case key == "yamagi-quake-ii":
		return &yamagi
	case key == "uzdoom":
		return &uzdoom
	case key == "nugget-doom":
		return &nugget
	case key == "helion":
		return &helion
	case p.IsIronwail():
		return &ironwail
	}
	return nil
}

// PadKey is the port's name for a gamepad button (package gamepad uses Yamagi Quake II's), "" for
// one it cannot bind.
func (s *Scheme) PadKey(key string) string {
	if k, ok := s.Pad[key]; ok {
		return k
	}
	return key
}

// Setting finds a variable of the scheme, nil when it is not one of them.
func (s *Scheme) Setting(name string) *Setting {
	if s == nil {
		return nil
	}
	for i := range s.Tabs {
		for j := range s.Tabs[i].Settings {
			if s.Tabs[i].Settings[j].Var == name {
				return &s.Tabs[i].Settings[j]
			}
		}
	}
	return nil
}

// ActionName is what a command is called ("Fire" for +attack), or the command itself.
func (s *Scheme) ActionName(cmd string) string {
	if s != nil {
		for _, as := range [][]Action{s.Move, s.Fight} {
			for _, a := range as {
				if a.Cmd == cmd {
					return a.Name
				}
			}
		}
	}
	return cmd
}

// yamagi has the names, values and defaults of Yamagi Quake II 8.70 (doc/040_cvarlist.md, its
// Cvar_Get calls and its menus).
var yamagi = Scheme{
	Tabs: []Tab{
		{"Mouse and gamepad", []Setting{
			{Var: "sensitivity", Name: "Mouse sensitivity", Note: "How far the view turns when you move the mouse", Min: 0.5, Max: 12, Step: 0.5, Default: "3"},
			{Var: "m_filter", Name: "Smooth mouse", Note: "Averages movement; feels softer but slower", Kind: Switch, Default: "0"},
			{Var: "cl_run", Name: "Always run", Note: "The run button then makes you walk", Kind: Switch, Default: "0"},
			{Var: "joy_sensitivity", Name: "Stick speed", Note: "For looking around with the stick", Min: 1, Max: 6, Step: 1, Default: "3"},
			{Var: "joy_layout", Name: "Sticks", Note: "Which stick moves and which one aims", Kind: Choice, Default: "0",
				Options: []Option{{"Standard", "0"}, {"Swapped", "1"}, {"Flick", "4"}}},
			{Var: "joy_right_deadzone", Name: "Right stick dead zone", Note: "Raise it if the view drifts on its own", Max: 0.4, Step: 0.01, Percent: true, Default: "0.16", Device: true},
			{Var: "gyro_mode", Name: "Aim by tilting", Note: "Hold: only while the tilt button is down; Pause: except then", Kind: Choice, Default: "2",
				Options: []Option{{"Off", "0"}, {"Hold", "1"}, {"Pause", "2"}, {"Always", "3"}}},
		}},
		{"Picture", []Setting{
			{Var: "fov", Name: "Field of view", Note: "Wider shows more; widescreen is corrected for you", Min: 75, Max: 120, Step: 1, Unit: "°", Default: "90"},
			{Var: "crosshair", Name: "Crosshair", Kind: Choice, Default: "0",
				Options: []Option{{"Off", "0"}, {"Cross", "1"}, {"Dot", "2"}, {"Angle", "3"}}},
			{Var: "vid_gamma", Name: "Brightness", Note: "Lift it if dark corners are unreadable", Min: 0.5, Max: 3, Step: 0.1, Default: "1.0", Device: true},
			{Var: "vid_renderer", Name: "Renderer", Note: "OpenGL 3 is the usual choice; Vulkan needs its own file", Kind: Choice, Default: "gl3", Device: true,
				Options: []Option{{"OpenGL 3", "gl3"}, {"Vulkan", "vk"}, {"OpenGL 1", "gl1"}}},
			{Var: "r_vsync", Name: "Vertical sync", Note: "Stops tearing and limits frames to the screen", Kind: Switch, Default: "1", Device: true},
			{Var: "r_msaa_samples", Name: "Smooth edges", Note: "More samples cost more battery", Kind: Choice, Default: "0", Device: true,
				Options: []Option{{"Off", "0"}, {"2×", "2"}, {"4×", "4"}, {"8×", "8"}}},
			{Var: "r_hudscale", Name: "HUD size", Note: "Automatic follows the screen", Kind: Choice, Default: "-1", Device: true,
				Options: []Option{{"Automatic", "-1"}, {"2×", "2"}, {"3×", "3"}, {"4×", "4"}}},
		}},
		{"Sound", []Setting{
			{Var: "s_volume", Name: "Effects volume", Note: "Weapons, monsters and doors", Max: 1, Step: 0.05, Percent: true, Default: "0.7"},
			{Var: "ogg_enable", Name: "Music", Note: "Needs music files in the Quake II folder", Kind: Switch, Default: "1"},
			{Var: "ogg_volume", Name: "Music volume", Max: 1, Step: 0.05, Percent: true, Default: "0.7"},
			{Var: "ogg_shuffle", Name: "After a track ends", Note: "What plays next", Kind: Choice, Default: "0",
				Options: []Option{{"Repeat", "0"}, {"Stop", "1"}, {"Next", "2"}, {"Random", "3"}}},
			{Var: "s_underwater", Name: "Muffle sound under water", Kind: Switch, Default: "1"},
			{Var: "s_openal", Name: "3D sound", Note: "Surround and headphone positioning", Kind: Switch, Default: "1", Device: true},
		}},
	},
	Move: []Action{
		{Cmd: "+forward", Name: "Forward", Stick: true}, {Cmd: "+back", Name: "Back", Stick: true},
		{Cmd: "+moveleft", Name: "Step left", Stick: true}, {Cmd: "+moveright", Name: "Step right", Stick: true},
		{Cmd: "+moveup", Name: "Jump or swim up"}, {Cmd: "+movedown", Name: "Crouch or dive"},
		{Cmd: "+speed", Name: "Run or walk"}, {Cmd: "+gyroaction", Name: "Tilt button", Pad: true},
		{Cmd: "centerview", Name: "Look straight ahead"}, {Cmd: "cmd help", Name: "Mission computer"},
		{Cmd: "inven", Name: "Inventory"}, {Cmd: "invprev", Name: "Previous item"},
		{Cmd: "invnext", Name: "Next item"}, {Cmd: "invuse", Name: "Use item"},
	},
	Fight: []Action{
		{Cmd: "+attack", Name: "Fire"}, {Cmd: "weapnext", Name: "Next weapon"}, {Cmd: "weapprev", Name: "Previous weapon"},
		{Cmd: "use Blaster", Name: "Blaster"}, {Cmd: "use Shotgun", Name: "Shotgun"}, {Cmd: "use Super Shotgun", Name: "Super shotgun"},
		{Cmd: "use Machinegun", Name: "Machinegun"}, {Cmd: "use Chaingun", Name: "Chaingun"}, {Cmd: "use Grenade Launcher", Name: "Grenade launcher"},
		{Cmd: "use Rocket Launcher", Name: "Rocket launcher"}, {Cmd: "use HyperBlaster", Name: "HyperBlaster"}, {Cmd: "use Railgun", Name: "Railgun"},
		{Cmd: "use BFG10K", Name: "BFG10K"}, {Cmd: "use Grenades", Name: "Hand grenades"},
	},
}

// ironwail has the names, values and menu texts of Ironwail 0.8.2 (its cvar_t tables, menu.c and
// keys.c). The defaults are those of the default.cfg it comes with, which differ from the program's
// own for the brightness, the contrast and the HUD.
var ironwail = Scheme{
	Tabs: []Tab{
		{"Mouse and gamepad", []Setting{
			{Var: "sensitivity", Name: "Mouse sensitivity", Note: "How far the view turns when you move the mouse", Min: 1, Max: 11, Step: 0.5, Default: "3"},
			{Var: "m_pitch", Name: "Invert mouse", Note: "Push the mouse away to look down", Kind: Choice, Default: "0.022",
				Options: []Option{{"Off", "0.022"}, {"On", "-0.022"}}},
			{Var: "cl_alwaysrun", Name: "Always run", Note: "The run button then makes you walk", Kind: Switch, Default: "1"},
			{Var: "joy_sensitivity_yaw", Name: "Stick speed, sideways", Note: "For looking around with the stick", Min: 60, Max: 720, Step: 10, Default: "240"},
			{Var: "joy_sensitivity_pitch", Name: "Stick speed, up and down", Min: 60, Max: 720, Step: 10, Default: "130"},
			{Var: "joy_invert", Name: "Invert stick", Note: "Push the stick away to look down", Kind: Switch, Default: "0"},
			{Var: "joy_swapmovelook", Name: "Sticks", Note: "Which stick moves and which one aims", Kind: Choice, Default: "0",
				Options: []Option{{"Standard", "0"}, {"Swapped", "1"}}},
			{Var: "joy_flick", Name: "Flick stick", Note: "The aiming stick turns you to where you push it", Kind: Switch, Default: "0"},
			{Var: "joy_deadzone_look", Name: "Aiming stick dead zone", Note: "Raise it if the view drifts on its own", Max: 0.75, Step: 0.025, Percent: true, Default: "0.175", Device: true},
			{Var: "joy_rumble", Name: "Vibration", Max: 1, Step: 0.1, Percent: true, Default: "0.3"},
			{Var: "gyro_enable", Name: "Aim by tilting", Note: "Needs a gamepad with motion sensors", Kind: Switch, Default: "1"},
			{Var: "gyro_mode", Name: "Tilt button", Note: "What holding it does to the tilting", Kind: Choice, Default: "2",
				Options: []Option{{"Nothing", "0"}, {"Allows", "1"}, {"Pauses", "2"}, {"Reverses", "3"}}},
		}},
		{"Picture", []Setting{
			{Var: "fov", Name: "Field of view", Note: "Wider shows more; widescreen is corrected for you", Min: 50, Max: 130, Step: 5, Unit: "°", Default: "90"},
			{Var: "crosshair", Name: "Crosshair", Kind: Choice, Default: "0", Options: []Option{{"Off", "0"}, {"Cross", "1"}, {"Dot", "2"}}},
			{Var: "hudstyle", Name: "HUD", Note: "Where health and ammo are shown; QW is as in QuakeWorld", Kind: Choice, Default: "2",
				Options: []Option{{"Classic", "0"}, {"Centre", "1"}, {"Corners", "2"}, {"QW", "3"}}},
			{Var: "viewsize", Name: "HUD detail", Kind: Choice, Default: "110", Options: []Option{{"Full", "100"}, {"Small", "110"}, {"Off", "120"}}},
			{Var: "gl_texturemode", Name: "Textures", Note: "Sharp pixels as in the original, or smoothed", Kind: Choice, Default: "GL_NEAREST_MIPMAP_LINEAR",
				Options: []Option{{"Sharp", "GL_NEAREST_MIPMAP_LINEAR"}, {"Smooth", "GL_LINEAR_MIPMAP_LINEAR"}}},
			{Var: "r_softemu", Name: "256 colours", Note: "Looks like Quake without a graphics card", Kind: Choice, Default: "0",
				Options: []Option{{"Off", "0"}, {"Subtle", "1"}, {"Medium", "2"}, {"Raw", "3"}}},
			{Var: "v_gunkick", Name: "Weapon kick", Note: "How the view jumps when you fire", Kind: Choice, Default: "2",
				Options: []Option{{"Off", "0"}, {"Classic", "1"}, {"Smooth", "2"}}},
			{Var: "gl_cshiftpercent", Name: "Screen flashes", Note: "Colours for damage, pickups and water", Max: 100, Step: 10, Unit: "%", Default: "100"},
			{Var: "gamma", Name: "Brightness", Note: "Lift it if dark corners are unreadable", Min: 0.5, Max: 1, Step: 0.05, Flip: true, Default: "0.95", Device: true},
			{Var: "contrast", Name: "Contrast", Min: 1, Max: 2, Step: 0.1, Default: "1.2", Device: true},
			{Var: "vid_vsync", Name: "Vertical sync", Note: "Stops tearing and limits frames to the screen", Kind: Switch, Default: "0", Device: true},
			{Var: "host_maxfps", Name: "Frame limit", Note: "Fewer frames save battery", Kind: Choice, Default: "250", Device: true,
				Options: []Option{{"60", "60"}, {"120", "120"}, {"250", "250"}, {"None", "0"}}},
			{Var: "vid_fsaa", Name: "Smooth edges", Note: "More samples cost more battery", Kind: Choice, Default: "0", Device: true,
				Options: []Option{{"Off", "0"}, {"2×", "2"}, {"4×", "4"}, {"8×", "8"}}},
			{Var: "r_scale", Name: "Pixel size", Note: "Bigger pixels look older and save battery", Kind: Choice, Default: "1", Device: true,
				Options: []Option{{"1×", "1"}, {"2×", "2"}, {"3×", "3"}, {"4×", "4"}}},
		}},
		{"Sound", []Setting{
			{Var: "volume", Name: "Effects volume", Note: "Weapons, monsters and doors", Max: 1, Step: 0.05, Percent: true, Default: "0.7"},
			{Var: "bgm_extmusic", Name: "Music", Note: "Needs music files in the Quake folder", Kind: Switch, Default: "1"},
			{Var: "bgmvolume", Name: "Music volume", Max: 1, Step: 0.05, Percent: true, Default: "1"},
			{Var: "snd_waterfx", Name: "Muffle sound under water", Kind: Switch, Default: "1"},
		}},
	},
	Move: []Action{
		{Cmd: "+forward", Name: "Forward", Stick: true}, {Cmd: "+back", Name: "Back", Stick: true},
		{Cmd: "+moveleft", Name: "Step left", Stick: true}, {Cmd: "+moveright", Name: "Step right", Stick: true},
		{Cmd: "+jump", Name: "Jump or swim up"}, {Cmd: "+movedown", Name: "Swim down"},
		{Cmd: "+speed", Name: "Run or walk"}, {Cmd: "+gyroaction", Name: "Tilt button", Pad: true},
		{Cmd: "+zoom", Name: "Zoom while held"}, {Cmd: "zoom_in", Name: "Zoom in or out"},
		{Cmd: "+showscores", Name: "Kills and secrets"},
		{Cmd: "echo Quicksaving...; wait; save quick", Name: "Quick save"},
		{Cmd: "echo Quickloading...; wait; load quick", Name: "Quick load"},
	},
	Fight: []Action{
		{Cmd: "+attack", Name: "Fire"}, {Cmd: "impulse 10", Name: "Next weapon"}, {Cmd: "impulse 12", Name: "Previous weapon"},
		{Cmd: "impulse 1", Name: "Axe"}, {Cmd: "impulse 2", Name: "Shotgun"}, {Cmd: "impulse 3", Name: "Super shotgun"},
		{Cmd: "impulse 4", Name: "Nailgun"}, {Cmd: "impulse 5", Name: "Super nailgun"}, {Cmd: "impulse 6", Name: "Grenade launcher"},
		{Cmd: "impulse 7", Name: "Rocket launcher"}, {Cmd: "impulse 8", Name: "Thunderbolt"},
		{Cmd: "impulse 225", Name: "Laser cannon (Hipnotic)"}, {Cmd: "impulse 226", Name: "Mjolnir (Hipnotic)"},
	},
	Pad: map[string]string{
		"BTN_SOUTH": "ABUTTON", "BTN_EAST": "BBUTTON", "BTN_WEST": "XBUTTON", "BTN_NORTH": "YBUTTON",
		"BTN_BACK": "", "BTN_GUIDE": "", // View is always Tab
		"SHOULDR_LEFT": "LSHOULDER", "SHOULDR_RIGHT": "RSHOULDER", "TRIG_LEFT": "LTRIGGER", "TRIG_RIGHT": "RTRIGGER",
		"STICK_LEFT": "LTHUMB", "STICK_RIGHT": "RTHUMB",
		"DP_UP": "DPAD_UP", "DP_DOWN": "DPAD_DOWN", "DP_LEFT": "DPAD_LEFT", "DP_RIGHT": "DPAD_RIGHT",
	},
}

// IsPadKey reports whether a port's key name is a gamepad button.
func IsPadKey(key string) bool {
	for _, p := range []string{"BTN_", "STICK_", "SHOULDR_", "DP_", "TRIG_", "PADDL", "TOUCHPAD", "JOY", // Yamagi Quake II
		"LTHUMB", "RTHUMB", "LSHOULDER", "RSHOULDER", "DPAD_", "ABUTTON", "BBUTTON", "XBUTTON", "YBUTTON", "LTRIGGER", "RTRIGGER", "MISC1"} { // Ironwail
		if len(key) >= len(p) && key[:len(p)] == p {
			return true
		}
	}
	return false
}

var keyLabels = map[string]string{
	"MOUSE1": "Left mouse", "MOUSE2": "Right mouse", "MOUSE3": "Middle mouse", "MOUSE4": "Mouse 4", "MOUSE5": "Mouse 5",
	"MWHEELUP": "Wheel up", "MWHEELDOWN": "Wheel down",
	"SPACE": "Space", "ENTER": "Enter", "TAB": "Tab", "BACKSPACE": "Backspace", "CTRL": "Ctrl", "SHIFT": "Shift", "ALT": "Alt",
	"UPARROW": "Up", "DOWNARROW": "Down", "LEFTARROW": "Left", "RIGHTARROW": "Right", "INS": "Insert", "DEL": "Delete",
	"HOME": "Home", "END": "End", "PGUP": "Page up", "PGDN": "Page down", "SEMICOLON": ";", "QUOTE": "'", ",": "Comma", ".": "Period",
	"[": "[", "]": "]",
	"BTN_SOUTH": "A", "BTN_EAST": "B", "BTN_WEST": "X", "BTN_NORTH": "Y", "BTN_BACK": "View", "BTN_GUIDE": "Guide", "BTN_START": "Menu",
	"PADDLE_1": "Paddle 1", "PADDLE_2": "Paddle 2", "PADDLE_3": "Paddle 3", "PADDLE_4": "Paddle 4", "TOUCHPAD": "Touchpad", "TOUCHPAD_IN": "Touchpad press", "MISC1": "Extra button",
	"SHOULDR_LEFT": "LB", "SHOULDR_RIGHT": "RB", "TRIG_LEFT": "LT", "TRIG_RIGHT": "RT", "STICK_LEFT": "Left stick in", "STICK_RIGHT": "Right stick in",
	"ABUTTON": "A", "BBUTTON": "B", "XBUTTON": "X", "YBUTTON": "Y", "LSHOULDER": "LB", "RSHOULDER": "RB", "LTRIGGER": "LT", "RTRIGGER": "RT",
	"LTHUMB": "Left stick in", "RTHUMB": "Right stick in",
	"DPAD_UP": "D-pad up", "DPAD_DOWN": "D-pad down", "DPAD_LEFT": "D-pad left", "DPAD_RIGHT": "D-pad right",
	"DP_UP": "D-pad up", "DP_DOWN": "D-pad down", "DP_LEFT": "D-pad left", "DP_RIGHT": "D-pad right",
}

// KeyLabel is a key's name as printed on it.
func KeyLabel(key string) string {
	if l, ok := keyLabels[key]; ok {
		return l
	}
	if len(key) == 1 && key[0] >= 'a' && key[0] <= 'z' {
		return string(key[0] - 'a' + 'A')
	}
	return key
}
