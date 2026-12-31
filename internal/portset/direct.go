package portset

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/runner"
)

// Doom's ports have one settings file for every map, unlike Quake's. For those the bridge knows it
// shows what that file says and changes it in place, line by line: everything else in it stays as it
// is, and what the player sets in the game's menu is what the bridge shows. The file as it was before
// the bridge's first change is kept in the port's folder (see Dir).

const (
	ownFile    = "own.cfg" // the player's own lines
	beforeFile = "before-" // + the settings file's name
	runFile    = "run.cfg" // what UZDoom runs at the start
)

// layout is how a port writes its settings file.
type layout struct {
	file string // its name, in the port's config folder
	ini  bool   // [sections] of name=value, keys as key=command; else Nugget Doom: name value, keys as action key, key
	keys map[string]string

	bindings string // ini: the section with the keys
	// Helion: name = value, True and False, and key = ["command", "command"].
	helion bool
}

// console reports whether the port runs a file of commands at the start (UZDoom).
func (l *layout) console() bool { return l.ini && !l.helion }

// direct is such a file, opened.
type direct struct {
	layout
	port  quake.Port
	path  string
	lines []string
	vals  map[string]string // "section|name", all small letters
	own   string
	found bool
}

const (
	iniGlobal = "GlobalSettings"
	iniPlayer = "Doom.Player"
	iniGame   = "Doom.ConsoleVariables"
	iniKeys   = "Doom.Bindings"

	helionMain = "engine"
	helionKeys = "keys"
)

var (
	// uzKeys and nuggetKeys are the ports' names of keys that are not the window's in other letters.
	uzKeys = map[string]string{
		"SPACE": "Space", "ENTER": "Enter", "KP_ENTER": "KP-Enter", "TAB": "Tab", "BACKSPACE": "Backspace", "CTRL": "Ctrl", "SHIFT": "Shift", "ALT": "Alt",
		"UPARROW": "UpArrow", "DOWNARROW": "DownArrow", "LEFTARROW": "LeftArrow", "RIGHTARROW": "RightArrow", "INS": "Ins", "DEL": "Del",
		"HOME": "Home", "END": "End", "PGUP": "PgUp", "PGDN": "PgDn", "SEMICOLON": ";", "=": "Equals", "[": "LeftBracket", "]": "RightBracket",
		"MOUSE1": "Mouse1", "MOUSE2": "Mouse2", "MOUSE3": "Mouse3", "MWHEELUP": "MWheelUp", "MWHEELDOWN": "MWheelDown",
		"BTN_SOUTH": "Pad_A", "BTN_EAST": "Pad_B", "BTN_WEST": "Pad_X", "BTN_NORTH": "Pad_Y", "BTN_BACK": "Pad_Back", "BTN_START": "Pad_Start", "BTN_GUIDE": "Guide",
		"SHOULDR_LEFT": "LShoulder", "SHOULDR_RIGHT": "RShoulder", "TRIG_LEFT": "LTrigger", "TRIG_RIGHT": "RTrigger", "STICK_LEFT": "LThumb", "STICK_RIGHT": "RThumb",
		"DP_UP": "DPadUp", "DP_DOWN": "DPadDown", "DP_LEFT": "DPadLeft", "DP_RIGHT": "DPadRight",
		"PADDLE_1": "Paddle_1", "PADDLE_2": "Paddle_2", "PADDLE_3": "Paddle_3", "PADDLE_4": "Paddle_4", "TOUCHPAD": "Pad_Touchpad", "MISC1": "Pad_Misc",
	}
	nuggetKeys = map[string]string{
		"SPACE": "spacebar", "INS": "insert", "PGUP": "pageup", "PGDN": "pagedown", "SEMICOLON": ";", "=": "+", ",": "<", ".": ">",
		"MWHEELUP": "wheelup", "MWHEELDOWN": "wheeldown",
		"BTN_SOUTH": "pada", "BTN_EAST": "padb", "BTN_WEST": "padx", "BTN_NORTH": "pady", "BTN_BACK": "back", "BTN_START": "start", "BTN_GUIDE": "guide",
		"SHOULDR_LEFT": "lb", "SHOULDR_RIGHT": "rb", "TRIG_LEFT": "lt", "TRIG_RIGHT": "rt", "STICK_LEFT": "ls", "STICK_RIGHT": "rs",
		"DP_UP": "padup", "DP_DOWN": "paddown", "DP_LEFT": "padleft", "DP_RIGHT": "padright",
		"PADDLE_1": "rpaddle1", "PADDLE_2": "lpaddle1", "PADDLE_3": "rpaddle2", "PADDLE_4": "lpaddle2", "TOUCHPAD": "tptouch", "TOUCHPAD_IN": "tppress", "MISC1": "misc1",
	}
	helionNames = map[string]string{
		"SPACE": "Space", "ENTER": "Enter", "TAB": "Tab", "BACKSPACE": "Backspace", "CTRL": "ControlLeft", "SHIFT": "ShiftLeft", "ALT": "AltLeft",
		"UPARROW": "Up", "DOWNARROW": "Down", "LEFTARROW": "Left", "RIGHTARROW": "Right", "INS": "Insert", "DEL": "Delete",
		"HOME": "Home", "END": "End", "PGUP": "PageUp", "PGDN": "PageDown", "SEMICOLON": "Semicolon", "=": "Equals", "-": "Minus",
		"[": "BracketLeft", "]": "BracketRight", "\\": "Backslash", "'": "Apostrophe", ",": "Comma", ".": "Period", "/": "Slash",
		"0": "Zero", "1": "One", "2": "Two", "3": "Three", "4": "Four", "5": "Five", "6": "Six", "7": "Seven", "8": "Eight", "9": "Nine",
		"MOUSE1": "MouseLeft", "MOUSE2": "MouseRight", "MOUSE3": "MouseMiddle", "MOUSE4": "MouseCustom4", "MOUSE5": "MouseCustom5",
		"MWHEELUP": "MouseWheelUp", "MWHEELDOWN": "MouseWheelDown",
		"BTN_SOUTH": "ButtonA", "BTN_EAST": "ButtonB", "BTN_WEST": "ButtonX", "BTN_NORTH": "ButtonY", "BTN_BACK": "ButtonBack", "BTN_START": "ButtonStart", "BTN_GUIDE": "ButtonGuide",
		"SHOULDR_LEFT": "ButtonLeftShoulder", "SHOULDR_RIGHT": "ButtonRightShoulder", "TRIG_LEFT": "LeftTriggerPlus", "TRIG_RIGHT": "RightTriggerPlus",
		"STICK_LEFT": "ButtonLeftStick", "STICK_RIGHT": "ButtonRightStick",
		"DP_UP": "DPadUp", "DP_DOWN": "DPadDown", "DP_LEFT": "DPadLeft", "DP_RIGHT": "DPadRight",
		"PADDLE_1": "ButtonPaddle1", "PADDLE_2": "ButtonPaddle2", "PADDLE_3": "ButtonPaddle3", "PADDLE_4": "ButtonPaddle4", "TOUCHPAD": "ButtonTouchpad", "MISC1": "ButtonMisc1",
	}
	// helionRight are the right-hand keys Helion tells apart from the left ones; the window does not.
	helionRight = map[string]string{"CTRL": "ControlRight", "SHIFT": "ShiftRight", "ALT": "AltRight"}
	helionPlain = regexp.MustCompile(`^([A-Z]|F[1-9]|F1[0-2])$`)
	// otherPads are the buttons of controllers without a known layout, and the sticks as buttons:
	// not shown, and left as they are.
	otherPads = regexp.MustCompile(`(?i)^(joy\d+|pov\d.*|axis\d.*|[lr]stick.*|[lr]s(up|down|left|right)|misc[2-6]|(left|right)[xy](plus|minus))$`)
	// elsewhere are Nugget Doom's actions outside the game itself, whose keys are used there as well.
	elsewhere = regexp.MustCompile(`^input_(map_|chat|menu_|netgame|msgreview|demo_|fc_)`)

	// mapOnly are Helion's commands of the map view, on keys that do something else in the game.
	mapOnly = regexp.MustCompile(`(?i)^automap.`)

	ownBind = regexp.MustCompile(`(?i)^bind\s+("[^"]*"|\S+)\s+\S.*$`)
	ownSet  = regexp.MustCompile(`^(?:set\s+)?([A-Za-z_][\w.]*)\s+(\S.*)$`)
)

// errNoFile is the answer to a key chosen before the port has written its keys down.
var errNoFile = errors.New("start any map once and quit it first: the port then writes down the keys it came with")

// openDirect opens the settings file of p, nil for a port the bridge does not know the file of.
func openDirect(cfg *config.Config, p quake.Port) *direct {
	s := SchemeFor(p)
	if s == nil || s.direct == nil {
		return nil
	}
	dir := ""
	if own := cfg.DoomPort(p); own != nil {
		dir = own.ConfigDir
		if dir == "" {
			dir = runner.ConfigDirFor(fsutil.Home(), own.Name)
		}
	}
	if dir == "" {
		return nil
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		dir = filepath.Join(fsutil.Home(), dir[1:])
	}
	dir = runner.SettingsDir(dir)
	d := &direct{layout: *s.direct, port: p, path: filepath.Join(dir, s.direct.file)}
	if b, err := os.ReadFile(d.kept(ownFile)); err == nil {
		d.own = strings.TrimRight(strings.ReplaceAll(string(b), "\r", ""), "\n")
	}
	_ = d.read()
	return d
}

func (d *direct) kept(name string) string { return filepath.Join(Dir(config.Slug(d.port.Name)), name) }
func (d *direct) before() string          { return d.kept(beforeFile + d.file) }

// read takes the file as it is now; the game may have written it since.
func (d *direct) read() error {
	b, err := os.ReadFile(d.path)
	d.found, d.lines = err == nil, nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		d.vals = map[string]string{}
		return err
	}
	if d.found {
		d.lines = strings.Split(string(b), "\n")
	}
	d.index()
	return nil
}

// each calls fn for every setting with the number of its line.
func (d *direct) each(fn func(i int, section, name, value string)) {
	section := ""
	for i, raw := range d.lines {
		l := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff")) // Helion starts its file with this mark
		switch {
		case l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "//"):
		case d.ini && strings.HasPrefix(l, "["):
			section = strings.Trim(l, "[]")
		case d.ini:
			if n, v, ok := strings.Cut(l, "="); ok {
				fn(i, section, strings.TrimSpace(n), strings.TrimSpace(v))
			}
		case !strings.HasPrefix(l, ";") && !strings.HasPrefix(l, "["):
			if j := strings.IndexAny(l, " \t"); j > 0 {
				fn(i, "", l[:j], strings.TrimSpace(l[j:]))
			}
		}
	}
}

func spot(section, name string) string { return strings.ToLower(section + "|" + name) }

func (d *direct) index() {
	d.vals = map[string]string{}
	d.each(func(_ int, section, name, value string) { d.vals[spot(section, name)] = value })
}

// put sets a value in lines, adding it at the end of its section when it is not there.
func (d *direct) put(section, name, value string) {
	at := -1
	line := func(name string) string {
		switch {
		case d.helion:
			return name + " = " + value
		case d.ini:
			return name + "=" + value
		}
		return fmt.Sprintf("%-29s %s", name, value)
	}
	if !d.ini {
		section = ""
	}
	d.each(func(i int, s, n, _ string) {
		if spot(s, n) == spot(section, name) {
			d.lines[i], at = line(n), i // as the port spells it
		}
	})
	if at < 0 {
		end := len(d.lines)
		for end > 0 && strings.TrimSpace(d.lines[end-1]) == "" {
			end--
		}
		if d.ini {
			head := slices.IndexFunc(d.lines, func(l string) bool {
				return strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(l, "\ufeff")), "["+section+"]")
			})
			if head < 0 {
				d.lines = slices.Insert(d.lines, end, "", "["+section+"]")
				head = end + 1
			}
			for end = head + 1; end < len(d.lines) && !strings.HasPrefix(strings.TrimSpace(d.lines[end]), "["); end++ {
			}
			for end > head+1 && (strings.TrimSpace(d.lines[end-1]) == "" || strings.HasPrefix(strings.TrimSpace(d.lines[end-1]), "#")) {
				end-- // before the note that belongs to the next section
			}
		}
		d.lines = slices.Insert(d.lines, end, line(name))
	}
	d.vals[spot(section, name)] = value
}

// drop removes a value (a key of UZDoom's).
func (d *direct) drop(section, name string) {
	var gone []int
	d.each(func(i int, s, n, _ string) {
		if spot(s, n) == spot(section, name) {
			gone = append(gone, i)
		}
	})
	for i := len(gone) - 1; i >= 0; i-- {
		d.lines = slices.Delete(d.lines, gone[i], gone[i]+1)
	}
	delete(d.vals, spot(section, name))
}

// edit reads the file, has fn change it and stores it. A running port would write over the change
// when it ends, so there must be none.
func (d *direct) edit(fn func() error) error {
	// An AppImage runs the program under its own name, not the file's.
	for _, n := range []string{d.port.ProcessName(), config.Slug(d.port.Name)} {
		if n != "" && runner.ProcessRunning(n) {
			return errors.New(d.port.Name + " is running and would undo it: quit it first")
		}
	}
	if err := d.read(); err != nil {
		return err
	}
	was := strings.Join(d.lines, "\n")
	if err := fn(); err != nil {
		_ = d.read()
		return err
	}
	text := strings.Join(d.lines, "\n")
	if text == was {
		return nil
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(d.path); err == nil {
		mode = st.Mode().Perm()
	}
	if d.found && !fsutil.Exists(d.before()) {
		if err := os.MkdirAll(filepath.Dir(d.before()), 0o755); err != nil {
			return err
		}
		if err := fsutil.WriteFileAtomic(d.before(), []byte(was), 0o644); err != nil {
			return fmt.Errorf("keeping a copy of %s first: %w", d.path, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(d.path), 0o755); err != nil {
		return err
	}
	// The file itself may be a link (dotfiles kept elsewhere): change what it points to.
	path := d.path
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if err := fsutil.WriteFileAtomic(path, []byte(text), mode); err != nil {
		return err
	}
	d.found = true
	return nil
}

// Values. The window has "0" and "1" for a switch, UZDoom false and true.

func (d *direct) value(s *Setting) (string, bool) {
	if v, ok := d.ownVars()[strings.ToLower(s.Var)]; ok {
		return plainValue(v), true
	}
	section := s.section
	if !d.ini {
		section = ""
	}
	v, ok := d.vals[spot(section, s.Var)]
	return plainValue(v), ok
}

func plainValue(v string) string {
	switch v = strings.Trim(v, `"`); strings.ToLower(v) {
	case "true":
		return "1"
	case "false":
		return "0"
	}
	return v
}

func (d *direct) written(s *Setting, v string) string {
	if d.helion && s.Kind == Switch {
		return map[bool]string{true: "True", false: "False"}[!Same(v, "0")]
	}
	if d.ini && s.Kind == Switch {
		return map[bool]string{true: "true", false: "false"}[!Same(v, "0")]
	}
	return v
}

func (d *direct) set(s *Setting, v string) error {
	if err := d.edit(func() error { d.put(s.section, s.Var, d.written(s, v)); return nil }); err != nil {
		return err
	}
	// A line of the player's own would undo it at the next start.
	ls := strings.Split(d.own, "\n")
	for i, l := range ls {
		if n, _, ok := d.parseOwn(l); ok && strings.EqualFold(n, s.Var) {
			ls[i] = n + " " + d.written(s, v)
		}
	}
	return d.setOwn(strings.Join(ls, "\n"))
}

// Keys. The window's names are Yamagi Quake II's, as for the other games.

func (d *direct) toPort(key string) string {
	if n, ok := d.keys[key]; ok {
		return n
	}
	if d.ini {
		return strings.ToUpper(key)
	}
	return strings.ToLower(key)
}

func (d *direct) fromPort(name string) string {
	for _, names := range []map[string]string{d.keys, d.right()} {
		for k, n := range names {
			if strings.EqualFold(n, name) {
				return k
			}
		}
	}
	return normalKey(name)
}

func (d *direct) right() map[string]string {
	if d.helion {
		return helionRight
	}
	return nil
}

// commands are what a key does by its value in the file: one thing, or Helion's list.
func (d *direct) commands(value string) []string {
	if !d.helion {
		return []string{value}
	}
	var out []string
	_ = json.Unmarshal([]byte(value), &out)
	return out
}

func listed(cmds []string) string { return `["` + strings.Join(cmds, `", "`) + `"]` }

func same(cmd string) func(string) bool {
	return func(c string) bool { return strings.EqualFold(c, cmd) }
}

func splitKeys(v string) []string {
	var out []string
	for _, k := range strings.Split(v, ",") {
		if k = strings.TrimSpace(k); k != "" && k != "NONE" {
			out = append(out, k)
		}
	}
	return out
}

func joinKeys(ks []string) string {
	if len(ks) == 0 {
		return "NONE"
	}
	return strings.Join(ks, ", ")
}

// keysOf are the keys that do cmd, by the port's names, those the window does not show left out.
func (d *direct) keysOf(cmd string, pad bool) []string {
	var all, out []string
	if d.ini {
		for k, c := range d.vals {
			if n, ok := strings.CutPrefix(k, strings.ToLower(d.bindings)+"|"); ok && slices.ContainsFunc(d.commands(c), same(cmd)) {
				all = append(all, n)
			}
		}
	} else {
		all = splitKeys(d.vals[spot("", cmd)])
	}
	for _, k := range all {
		if !otherPads.MatchString(k) && IsPadKey(d.fromPort(k)) == pad {
			out = append(out, k)
		}
	}
	return out
}

func (d *direct) shownKeys(cmd string, pad bool) []string {
	var out []string
	for _, k := range d.keysOf(cmd, pad) {
		out = append(out, d.fromPort(k))
	}
	sort.Strings(out)
	return slices.Compact(out) // both Ctrl keys are one
}

func (d *direct) hasKeys() bool {
	if !d.ini {
		return d.vals[spot("", "input_fire")] != ""
	}
	for k := range d.vals {
		if strings.HasPrefix(k, strings.ToLower(d.bindings)+"|") {
			return true
		}
	}
	return false
}

func (d *direct) clear(cmd string, pad bool) {
	gone := d.keysOf(cmd, pad)
	if d.ini {
		for _, k := range gone {
			if rest := slices.DeleteFunc(d.commands(d.vals[spot(d.bindings, k)]), same(cmd)); len(rest) > 0 {
				d.put(d.bindings, k, listed(rest))
			} else {
				d.drop(d.bindings, k)
			}
		}
		return
	}
	if len(gone) == 0 {
		return
	}
	d.put("", cmd, joinKeys(slices.DeleteFunc(splitKeys(d.vals[spot("", cmd)]), func(k string) bool { return slices.Contains(gone, k) })))
}

func (d *direct) bind(cmd, key string) (was string, err error) {
	name := d.toPort(key)
	if _, known := d.keys[key]; d.helion && !known && !helionPlain.MatchString(name) {
		return "", errors.New("Helion cannot use that key")
	}
	err = d.edit(func() error {
		if !d.hasKeys() {
			return errNoFile // a few keys alone would leave all others without
		}
		if d.helion {
			d.clear(cmd, IsPadKey(key))
			for _, n := range []string{name, helionRight[key]} {
				if n == "" {
					continue
				}
				cmds := []string{cmd}
				for _, c := range d.commands(d.vals[spot(d.bindings, n)]) {
					if mapOnly.MatchString(c) {
						cmds = append(cmds, c)
					} else if !strings.EqualFold(c, cmd) {
						was = c
					}
				}
				d.put(d.bindings, n, listed(cmds))
			}
			return nil
		}
		if d.ini {
			if was = d.vals[spot(d.bindings, name)]; strings.EqualFold(was, cmd) {
				was = ""
			}
			d.clear(cmd, IsPadKey(key))
			d.put(d.bindings, name, cmd)
			return nil
		}
		type part struct {
			action string
			keys   []string
		}
		var lose []part
		d.each(func(_ int, _, n, v string) {
			if !strings.HasPrefix(n, "input_") || n == cmd || elsewhere.MatchString(n) {
				return
			}
			if ks := splitKeys(v); slices.Contains(ks, name) {
				lose = append(lose, part{n, slices.DeleteFunc(ks, func(k string) bool { return k == name })})
			}
		})
		for _, p := range lose {
			was = p.action
			d.put("", p.action, joinKeys(p.keys))
		}
		d.clear(cmd, IsPadKey(key))
		d.put("", cmd, joinKeys(append(splitKeys(d.vals[spot("", cmd)]), name)))
		return nil
	})
	return was, err
}

// The player's own lines: UZDoom runs them as console commands at every start, Nugget Doom and
// Helion, which run no such file, find them in their settings file.

func (d *direct) parseOwn(l string) (name, value string, ok bool) {
	l = strings.TrimSpace(l)
	if l == "" || strings.HasPrefix(l, "//") || len(l) > 512 || strings.Contains(l, ";") && d.console() {
		return "", "", false
	}
	m := ownSet.FindStringSubmatch(l)
	if m == nil || notSettings.MatchString(m[1]) || strings.Contains(m[1], ".") != d.helion {
		return "", "", false
	}
	value = strings.TrimSpace(m[2])
	if d.helion { // as in its file, too
		value = strings.TrimSpace(strings.TrimPrefix(value, "="))
	}
	return m[1], value, value != ""
}

func (d *direct) ownVars() map[string]string {
	out := map[string]string{}
	for _, l := range strings.Split(d.own, "\n") {
		if n, v, ok := d.parseOwn(l); ok {
			out[strings.ToLower(n)] = v
		}
	}
	return out
}

func (d *direct) ignored() []string {
	var out []string
	for _, l := range strings.Split(d.own, "\n") {
		l = strings.TrimSpace(l)
		if _, _, ok := d.parseOwn(l); !ok && l != "" && !strings.HasPrefix(l, "//") && !(d.console() && ownBind.MatchString(l)) {
			out = append(out, l)
		}
	}
	return out
}

func (d *direct) setOwn(text string) error {
	text = strings.TrimRight(strings.ReplaceAll(text, "\r", ""), " \n")
	if text == d.own {
		return nil
	}
	file := d.kept(ownFile)
	if text == "" {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		if err := writeChanged(file, text+"\n"); err != nil {
			return err
		}
	}
	d.own = text
	return nil
}

// script is what UZDoom runs: the player's lines without what is no setting.
func (d *direct) script() string {
	out := ""
	for _, l := range strings.Split(d.own, "\n") {
		l = strings.TrimSpace(l)
		if n, v, ok := d.parseOwn(l); ok {
			out += "set " + n + " " + v + "\n"
		} else if ownBind.MatchString(l) {
			out += l + "\n"
		}
	}
	return out
}

// ApplyDirect gives p the player's own lines, right before a start. Nothing happens for a port whose
// settings file the bridge does not know.
func ApplyDirect(cfg *config.Config, p quake.Port) error {
	d := openDirect(cfg, p)
	if d == nil {
		return nil
	}
	if d.console() {
		file, text := d.kept(runFile), d.script()
		if text == "" {
			if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		return writeChanged(file, "// Written by FPS Bridge at every start, from your own lines.\n"+text)
	}
	type line struct{ name, value string }
	var own []line
	for _, l := range strings.Split(d.own, "\n") {
		if n, v, ok := d.parseOwn(l); ok {
			own = append(own, line{n, v})
		}
	}
	if len(own) == 0 {
		return nil
	}
	return d.edit(func() error {
		for _, l := range own {
			d.put(helionMain, l.name, l.value) // Nugget Doom has no sections
		}
		return nil
	})
}

// DirectArgs are the arguments that make p use what ApplyDirect wrote.
func DirectArgs(cfg *config.Config, p quake.Port) []string {
	if d := openDirect(cfg, p); d != nil && d.console() && d.script() != "" {
		return []string{"+exec", d.kept(runFile)}
	}
	return nil
}

// Direct reports whether the settings shown are those of the port's own file, the same for every map.
func (e *Editor) Direct() bool { return e.direct != nil }

// File is that file.
func (e *Editor) File() string {
	if e.direct == nil {
		return ""
	}
	return e.direct.path
}

// Before is when the bridge first changed that file, ok false when it has not.
func (e *Editor) Before() (at time.Time, ok bool) {
	if e.direct == nil {
		return at, false
	}
	st, err := os.Stat(e.direct.before())
	if err != nil {
		return at, false
	}
	return st.ModTime(), true
}

// PutBack makes the file what it was before the bridge's first change. The player's own lines go too.
func (e *Editor) PutBack() error {
	d := e.direct
	b, err := os.ReadFile(d.before())
	if err != nil {
		return err
	}
	if err := d.edit(func() error { d.lines = strings.Split(string(b), "\n"); return nil }); err != nil {
		return err
	}
	d.index()
	if err := d.setOwn(""); err != nil {
		return err
	}
	return os.Remove(d.before())
}

// differing lists the settings on the tabs that are not at the port's default.
func (d *direct) differing(s *Scheme) []string {
	var out []string
	for i := range s.Tabs {
		for j := range s.Tabs[i].Settings {
			set := &s.Tabs[i].Settings[j]
			if v, ok := d.value(set); ok && !Same(v, set.Default) {
				out = append(out, set.Var+" "+d.written(set, v))
			}
		}
	}
	return out
}
