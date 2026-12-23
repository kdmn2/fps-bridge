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
	Unit            string // shown after a slider's value
	Default         string // the port's own
	Options         []Option
	Device          bool // of one screen or machine: never synced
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
}

// SchemeFor is p's scheme, nil for a port whose settings the bridge only passes on.
func SchemeFor(p quake.Port) *Scheme {
	if config.Slug(p.Name) == "yamagi-quake-ii" {
		return &yamagi
	}
	return nil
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

// IsPadKey reports whether a port's key name is a gamepad button (Yamagi Quake II's names).
func IsPadKey(key string) bool {
	for _, p := range []string{"BTN_", "STICK_", "SHOULDR_", "DP_", "TRIG_", "PADDL_", "TOUCHPAD", "JOY"} {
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
	"HOME": "Home", "END": "End", "PGUP": "Page up", "PGDN": "Page down", "SEMICOLON": ";", "QUOTE": "'",
	"[": "[", "]": "]",
	"BTN_SOUTH": "A", "BTN_EAST": "B", "BTN_WEST": "X", "BTN_NORTH": "Y", "BTN_BACK": "View", "BTN_GUIDE": "Guide",
	"SHOULDR_LEFT": "LB", "SHOULDR_RIGHT": "RB", "TRIG_LEFT": "LT", "TRIG_RIGHT": "RT", "STICK_LEFT": "Left stick in", "STICK_RIGHT": "Right stick in",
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
