package portset

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/savesync"
	"fps-bridge/internal/state"
)

// Beside defaults.cfg (every mod) a port's folder holds the settings of this device's screen and
// hardware, and what a single mod does differently. All of it is this device's own and backed up.
const (
	deviceFile  = "device.cfg"
	mapsFolder  = "maps"
	changedFile = "changed.json"
	ownMark     = "// your own lines, run last"
)

var bindSetLine = regexp.MustCompile(`^bind\s+("[^"]*"|\S+)\s+(?:"([^"]*)"|(\S.*))$`)

// lines are the settings of a config in order: later ones win.
type lines []string

func parseSet(l string) (name, value string, ok bool) {
	if bindLine.MatchString(l) {
		return "", "", false
	}
	m := setLine.FindStringSubmatch(l)
	if m == nil {
		return "", "", false
	}
	return m[1], strings.Trim(m[2], `"`), true
}

func parseBind(l string) (key, cmd string, ok bool) {
	m := bindSetLine.FindStringSubmatch(l)
	if m == nil {
		return "", "", false
	}
	return normalKey(strings.Trim(m[1], `"`)), m[2] + m[3], true
}

// normalKey writes a key the way ports write it themselves: letters small, names big.
func normalKey(k string) string {
	if len(k) == 1 {
		return strings.ToLower(k)
	}
	return strings.ToUpper(k)
}

func (ls lines) vars() map[string]string {
	out := map[string]string{}
	for _, l := range ls {
		if n, v, ok := parseSet(l); ok {
			out[n] = v
		}
	}
	return out
}

func (ls lines) binds() map[string]string {
	out := map[string]string{}
	for _, l := range ls {
		if l == "unbindall" {
			out = map[string]string{}
		} else if k, c, ok := parseBind(l); ok {
			out[k] = c
		}
	}
	return out
}

func (ls lines) unbinds() bool {
	for _, l := range ls {
		if l == "unbindall" {
			return true
		}
	}
	return false
}

// set changes or adds a variable.
func (ls lines) set(name, value string) lines {
	line := fmt.Sprintf("set %s \"%s\"", name, value)
	out, done := lines{}, false
	for _, l := range ls {
		if n, _, ok := parseSet(l); ok && n == name {
			if !done {
				out, done = append(out, line), true
			}
			continue
		}
		out = append(out, l)
	}
	if !done {
		out = append(out, line)
	}
	return out
}

// bind changes or adds a key; an empty command frees it, whatever the mod's own config says.
func (ls lines) bind(key, cmd string) lines {
	line := fmt.Sprintf("bind %s \"%s\"", key, cmd)
	out, done := lines{}, false
	for _, l := range ls {
		if k, _, ok := parseBind(l); ok && k == key {
			if !done {
				out, done = append(out, line), true
			}
			continue
		}
		out = append(out, l)
	}
	if !done {
		out = append(out, line)
	}
	return out
}

// without drops a variable or a key.
func (ls lines) without(name, key string) lines {
	var out lines
	for _, l := range ls {
		if n, _, ok := parseSet(l); ok && name != "" && n == name {
			continue
		}
		if k, _, ok := parseBind(l); ok && key != "" && k == key {
			continue
		}
		out = append(out, l)
	}
	return out
}

// kept is a port's settings as stored.
type kept struct {
	from   string
	shared lines  // for every mod
	own    string // the player's own lines, as typed; run last
	device lines  // of this device
}

// deviceVar reports whether a variable belongs to one device.
func deviceVar(p quake.Port, name string) bool {
	if s := SchemeFor(p).Setting(name); s != nil {
		return s.Device
	}
	return savesync.PerDevice.MatchString(name)
}

func load(p quake.Port) kept {
	dir := Dir(config.Slug(p.Name))
	var k kept
	if b, err := os.ReadFile(filepath.Join(dir, FileName)); err == nil {
		text := strings.ReplaceAll(string(b), "\r", "")
		text, own, _ := strings.Cut(text, ownMark+"\n")
		k.own = strings.TrimRight(own, "\n")
		for _, l := range strings.Split(text, "\n") {
			if s, ok := strings.CutPrefix(l, "// from: "); ok {
				k.from = strings.TrimSpace(s)
			}
		}
		for _, l := range Filter(text) { // the file may come from another device
			if n, _, ok := parseSet(l); !ok || !deviceVar(p, n) {
				k.shared = append(k.shared, l)
			}
		}
	}
	k.device = readLoose(filepath.Join(dir, deviceFile))
	return k
}

func (k kept) used() bool { return len(k.shared) > 0 || len(Loose(k.own)) > 0 }

func (k kept) save(p quake.Port) error {
	dir := Dir(config.Slug(p.Name))
	text := "// none\n"
	if k.used() || strings.TrimSpace(k.own) != "" {
		text = fmt.Sprintf("// %s settings for every mod, kept by FPS Bridge\n", p.Name)
		if k.from != "" {
			text += "// from: " + k.from + "\n"
		}
		for _, l := range plain(p, k.shared) { // bridges up to v0.17 hand the file on as it is
			text += l + "\n"
		}
		if strings.TrimSpace(k.own) != "" {
			text += ownMark + "\n" + k.own + "\n"
		}
	}
	if text != "// none\n" || fsutil.Exists(filepath.Join(dir, FileName)) {
		if err := writeChanged(filepath.Join(dir, FileName), text); err != nil {
			return err
		}
	}
	return writeLines(filepath.Join(dir, deviceFile), k.device)
}

func writeChanged(file, text string) error {
	if old, err := os.ReadFile(file); err == nil && string(old) == text {
		return nil
	}
	return fsutil.WriteFileAtomic(file, []byte(text), 0o644)
}

func writeLines(file string, ls lines) error {
	if len(ls) == 0 {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return writeChanged(file, "// kept by FPS Bridge, on this device only\n"+strings.Join(ls, "\n")+"\n")
}

func readLoose(file string) lines {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	return Loose(string(b))
}

// Loose keeps the settings and key bindings of text, those of one device included: for what the
// player typed and for files that never leave this device. Commands are left out as in Filter.
func Loose(text string) lines {
	var out lines
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		if loose(l) {
			out = append(out, l)
		}
	}
	return out
}

func loose(l string) bool {
	if l == "" || strings.HasPrefix(l, "//") || len(l) > 512 {
		return false
	}
	if bindLine.MatchString(l) {
		return true
	}
	m := setLine.FindStringSubmatch(l)
	return m != nil && !notSettings.MatchString(m[1])
}

// Ignored lists the lines of text the bridge does not pass on.
func Ignored(text string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "//") && !loose(l) {
			out = append(out, l)
		}
	}
	return out
}

func mapFile(p quake.Port, gamedir string) string {
	return filepath.Join(Dir(config.Slug(p.Name)), mapsFolder, fsutil.SafeName(strings.ToLower(gamedir))+".cfg")
}

// plan is everything the bridge has the port use for the mod in gamedir ("" = the base game).
func plan(p quake.Port, gamedir string) lines {
	k := load(p)
	all := append(append(lines{}, k.shared...), k.device...)
	if gamedir != "" {
		all = append(all, readLoose(mapFile(p, gamedir))...)
	}
	return append(all, Loose(k.own)...)
}

// hasSet reports whether p knows the command set. Quake's ports do not all have it (Ironwail does
// not); there a setting's name is a command.
func hasSet(p quake.Port) bool {
	for _, n := range quake.Quake2.PortNames() {
		if config.Slug(n) == config.Slug(p.Name) {
			return true
		}
	}
	return false
}

// plain writes settings the way p understands them.
func plain(p quake.Port, ls lines) lines {
	if hasSet(p) {
		return ls
	}
	out := make(lines, 0, len(ls))
	for _, l := range ls {
		if n, v, ok := parseSet(l); ok {
			l = fmt.Sprintf("%s \"%s\"", n, v)
		}
		out = append(out, l)
	}
	return out
}

// deviceVars are the settings of this device among ls, for a port the bridge knows.
func deviceVars(p quake.Port, ls lines) map[string]string {
	out := map[string]string{}
	if SchemeFor(p) == nil {
		return out
	}
	for n, v := range ls.vars() {
		if deviceVar(p, n) {
			out[n] = v
		}
	}
	return out
}

// Args are the arguments that give the mod in gamedir ("" = the base game) the kept settings.
// The mod's folder holds the file they name once Apply has run.
func Args(p quake.Port, gamedir string) []string {
	ls := plan(p, gamedir)
	var out []string
	// Yamagi reads the renderer and friends before any config the bridge can name: as arguments they
	// are in time. The base game, whose folder is not touched, gets nothing else. Ironwail takes them
	// from the config too, and reads only 255 characters of arguments, the start map's at the end.
	if hasSet(p) || gamedir == "" {
		vars := deviceVars(p, ls)
		names := make([]string, 0, len(vars))
		for n := range vars {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if hasSet(p) {
				out = append(out, "+set", n, vars[n])
			} else if v := vars[n]; v != "" && !strings.ContainsAny(v[:1], "+-") {
				out = append(out, "+"+n, v)
			}
		}
	}
	if len(ls) > 0 && gamedir != "" {
		out = append(out, "+exec", RunFile)
	}
	return out
}

// Editor reads and changes a port's settings. Every change is stored at once.
type Editor struct {
	Port   quake.Port
	Scheme *Scheme

	cfg   *config.Config
	st    *state.State
	game  string
	home  string
	kept  kept
	last  lines  // the config the port wrote last, whichever mod it was
	title string // that mod

	direct *direct // a port with one settings file for every map, else nil
	seen   *seen   // the lines above, read; nil after a change
}

// seen holds the settings and keys in an Editor's lines: a page asks for dozens in every frame.
type seen struct {
	own, shared, device, last map[string]string // variables
	binds                     map[string]string // key -> command, of all of them
}

func (e *Editor) look() *seen {
	if e.seen == nil {
		own := Loose(e.kept.own)
		s := &seen{own: own.vars(), shared: e.kept.shared.vars(), device: e.kept.device.vars(), last: e.last.vars(), binds: map[string]string{}}
		if !e.kept.shared.unbinds() {
			s.binds = e.last.binds()
		}
		maps.Copy(s.binds, e.kept.shared.binds())
		maps.Copy(s.binds, own.binds())
		e.seen = s
	}
	return e.seen
}

func (e *Editor) save() error {
	e.seen = nil
	return e.kept.save(e.Port)
}

// Edit opens the settings of p.
func Edit(cfg *config.Config, st *state.State, game string, p quake.Port, home string) *Editor {
	if game == config.GameDoom {
		e := &Editor{Port: p, Scheme: SchemeFor(p), cfg: cfg, st: st, game: game, home: home}
		if e.direct = openDirect(cfg, p); e.direct == nil {
			e.Scheme = nil
		}
		return e
	}
	e := &Editor{Port: p, Scheme: SchemeFor(p), cfg: cfg, st: st, game: game, home: home, kept: load(p)}
	if src, err := newest(cfg, st, game, p, home); err == nil {
		if b, err := os.ReadFile(src.path); err == nil {
			e.last, e.title = Loose(string(b)), src.title
		}
	}
	return e
}

// Used says whether the port gets settings from the bridge; From where they were copied from.
func (e *Editor) Used() bool   { return e.direct != nil || e.kept.used() }
func (e *Editor) From() string { return e.kept.from }

// HasLast reports whether the port has written a config yet.
func (e *Editor) HasLast() bool {
	if e.direct != nil {
		return e.direct.hasKeys()
	}
	return len(e.last) > 0
}

// Value is what a setting is now: the player's choice, else what the port last used, else its
// default.
func (e *Editor) Value(s *Setting) string {
	if e.direct != nil {
		if v, ok := e.direct.value(s); ok {
			return v
		}
		return s.Default
	}
	now := e.look()
	mine := now.shared
	if s.Device {
		mine = now.device
	}
	for _, vars := range []map[string]string{now.own, mine, now.last} {
		if v, ok := vars[s.Var]; ok {
			return v
		}
	}
	return s.Default
}

// Changed reports whether a setting differs from the port's default.
func (e *Editor) Changed(s *Setting) bool { return !Same(e.Value(s), s.Default) }

// Same compares two values; numbers by what they are worth ("0.70" is "0.7").
func Same(a, b string) bool {
	if a == b {
		return true
	}
	x, err1 := strconv.ParseFloat(a, 64)
	y, err2 := strconv.ParseFloat(b, 64)
	return err1 == nil && err2 == nil && x-y < 1e-5 && y-x < 1e-5
}

// Set stores a setting, for every mod or for this device.
func (e *Editor) Set(s *Setting, value string) error {
	if e.direct != nil {
		return e.direct.set(s, value)
	}
	if s.Device {
		e.kept.device = e.kept.device.set(s.Var, value)
	} else {
		e.start()
		e.kept.shared = e.kept.shared.set(s.Var, value)
	}
	e.ownTo(s.Var, value)
	return e.save()
}

// StartTilting switches aiming by tilting on in a port that comes with it off. Where it is on
// already, everything stays as the player has it.
func (e *Editor) StartTilting() error {
	if e.Scheme == nil || len(e.Scheme.tilt) == 0 || !Same(e.Value(e.Scheme.Setting(e.Scheme.tilt[0][0])), "0") {
		return nil
	}
	// The switch itself comes last: when a change fails, the next try does all of them again.
	for i := len(e.Scheme.tilt) - 1; i >= 0; i-- {
		if err := e.Set(e.Scheme.Setting(e.Scheme.tilt[i][0]), e.Scheme.tilt[i][1]); err != nil {
			return err
		}
	}
	return nil
}

// ownTo keeps a line of the player's own from undoing a change made elsewhere.
func (e *Editor) ownTo(name, value string) {
	ls := strings.Split(e.kept.own, "\n")
	for i, l := range ls {
		if n, _, ok := parseSet(strings.TrimSpace(l)); ok && n == name {
			ls[i] = fmt.Sprintf("set %s \"%s\"", name, value)
		}
	}
	e.kept.own = strings.Join(ls, "\n")
}

// start begins with everything the port last used, so that "the same settings in every mod" holds
// for the keys and settings the bridge does not show too.
func (e *Editor) start() {
	if len(e.kept.shared) == 0 && len(e.last) > 0 {
		e.kept.shared, e.seen = e.shareable(e.last), nil
		e.kept.from = e.title + ", " + time.Now().Format("2 Jan 2006 15:04")
	}
}

func (e *Editor) shareable(ls lines) lines {
	var out lines
	for _, l := range Filter(strings.Join(ls, "\n")) {
		if n, _, ok := parseSet(l); !ok || !deviceVar(e.Port, n) {
			out = append(out, l)
		}
	}
	return out
}

// CopyLast takes over everything from the config the port wrote last. The player's own lines and
// this device's settings stay.
func (e *Editor) CopyLast() (from string, err error) {
	ls := e.shareable(e.last)
	if len(ls) == 0 {
		return "", ErrNoConfig
	}
	e.kept.shared, e.kept.from = ls, e.title+", "+time.Now().Format("2 Jan 2006 15:04")
	return e.title, e.save()
}

// Drop stops using all of it: each mod keeps the settings it has.
func (e *Editor) Drop() error {
	e.kept = kept{}
	return e.save()
}

// Keys are the keys (or gamepad buttons) that do cmd.
func (e *Editor) Keys(cmd string, pad bool) []string {
	if e.direct != nil {
		return e.direct.shownKeys(cmd, pad)
	}
	var out []string
	for k, c := range e.look().binds {
		if strings.EqualFold(c, cmd) && IsPadKey(k) == pad && !strings.HasSuffix(k, "_ALT") {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// Bind makes key the only one that does cmd, among the keyboard's and mouse's or the gamepad's.
// It returns the command the key did before, "" for none.
func (e *Editor) Bind(cmd, key string) (was string, err error) {
	if e.direct != nil {
		return e.direct.bind(cmd, normalKey(key))
	}
	key = normalKey(key)
	was = e.look().binds[key]
	if strings.EqualFold(was, cmd) {
		was = ""
	}
	if err := e.clear(cmd, IsPadKey(key)); err != nil {
		return "", err
	}
	e.kept.shared = e.kept.shared.bind(key, cmd)
	e.dropOwnBind(key)
	return was, e.save()
}

// Clear frees every key that does cmd.
func (e *Editor) Clear(cmd string, pad bool) error {
	if e.direct != nil {
		return e.direct.edit(func() error { e.direct.clear(cmd, pad); return nil })
	}
	if err := e.clear(cmd, pad); err != nil {
		return err
	}
	return e.save()
}

func (e *Editor) clear(cmd string, pad bool) error {
	e.start()
	for _, k := range e.Keys(cmd, pad) {
		e.kept.shared = e.kept.shared.bind(k, "")
		e.dropOwnBind(k)
	}
	return nil
}

func (e *Editor) dropOwnBind(key string) {
	var out []string
	for _, l := range strings.Split(e.kept.own, "\n") {
		if k, _, ok := parseBind(strings.TrimSpace(l)); ok && k == key {
			continue
		}
		out = append(out, l)
	}
	e.kept.own = strings.Join(out, "\n")
}

// Own is the player's own text.
func (e *Editor) Own() string {
	if e.direct != nil {
		return e.direct.own
	}
	return e.kept.own
}

// Ignored lists the player's own lines the bridge does not pass on.
func (e *Editor) Ignored() []string {
	if e.direct != nil {
		return e.direct.ignored()
	}
	return Ignored(e.kept.own)
}

// SetOwn stores it as typed.
func (e *Editor) SetOwn(text string) error {
	if e.direct != nil {
		return e.direct.setOwn(text)
	}
	text = strings.TrimRight(strings.ReplaceAll(text, "\r", ""), " \n")
	if text == e.kept.own {
		return nil
	}
	e.kept.own = text
	return e.save()
}

// Written lists the kept settings that are not the player's own lines; for a port with one file, those
// that differ from its defaults.
func (e *Editor) Written() []string {
	if e.direct != nil {
		return e.direct.differing(e.Scheme)
	}
	return append(append([]string{}, e.kept.shared...), e.kept.device...)
}

// Change is something the player changed in a game's own menu.
type Change struct {
	Var  string `json:"var,omitempty"` // a variable, or
	Key  string `json:"key,omitempty"` // a key
	From string `json:"from"`
	To   string `json:"to"`
}

// Changed is what was changed during the last game, waiting for the player to say what it is for.
type Changed struct {
	Port    string    `json:"port"` // port key
	Game    string    `json:"game"`
	Gamedir string    `json:"gamedir,omitempty"` // "" = the base game
	Title   string    `json:"title"`
	At      time.Time `json:"at"`
	Changes []Change  `json:"changes"`
}

func changedPath() string { return filepath.Join(filepath.Dir(Dir("x")), changedFile) }

// LastChanged is the question still open, nil for none.
func LastChanged() *Changed {
	b, err := os.ReadFile(changedPath())
	if err != nil {
		return nil
	}
	var c Changed
	if json.Unmarshal(b, &c) != nil || len(c.Changes) == 0 {
		return nil
	}
	return &c
}

// Dismiss closes the question.
func Dismiss() error {
	if err := os.Remove(changedPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Watch notes what a mod starts with, to see afterwards what the player changed in its menu.
type Watch struct {
	port     quake.Port
	question Changed
	blank    bool // nothing to compare with
	keys     bool // binds is complete
	files    []string
	vars     map[string]string
	binds    map[string]string
	started  time.Time
}

// NewWatch looks at the mod in gamedir ("" = the base game), right before it starts.
func NewWatch(cfg *config.Config, game string, p quake.Port, gamedir, title, home string) *Watch {
	spec := quake.SpecFor(game)
	base := cfg.For(game).BaseDir
	if spec == nil || base == "" {
		return nil
	}
	w := &Watch{port: p, started: time.Now(), question: Changed{Port: config.Slug(p.Name), Game: game, Gamedir: gamedir, Title: title}}
	dir := gamedir
	if dir == "" {
		dir = spec.BaseFolder
	}
	for _, d := range savesync.ConfigFolders(p, game, home, filepath.Join(base, dir), dir) {
		w.files = append(w.files, filepath.Join(d, savesync.ConfigName(p)))
	}
	before := w.read(time.Time{})
	w.vars, w.binds = before.vars(), before.binds()
	file := plan(p, gamedir)
	if gamedir == "" { // see Args
		vars := deviceVars(p, file)
		file = nil
		for n, v := range vars {
			file = file.set(n, v)
		}
	}
	w.blank = before == nil && len(file) == 0
	w.keys = before != nil || file.unbinds()
	for n, v := range file.vars() {
		w.vars[n] = v
	}
	if file.unbinds() {
		w.binds = map[string]string{}
	}
	for k, c := range file.binds() {
		w.binds[k] = c
	}
	return w
}

// read is the config written last, when it was written after since.
func (w *Watch) read(since time.Time) lines {
	var best string
	var at time.Time
	for _, f := range w.files {
		if st, err := os.Stat(f); err == nil && st.Mode().IsRegular() && st.ModTime().After(at) {
			best, at = f, st.ModTime()
		}
	}
	if best == "" || at.Before(since) {
		return nil
	}
	return readLoose(best)
}

// Ended compares, once the game has ended, and keeps what changed for the window to ask about.
// A game that changed nothing leaves an older question as it is.
func (w *Watch) Ended() error {
	if w == nil || w.blank {
		return nil
	}
	after := w.read(w.started.Add(-2 * time.Second)) // file times may be coarse
	if after == nil {
		return nil
	}
	scheme := SchemeFor(w.port)
	var out []Change
	vars := after.vars()
	names := make([]string, 0, len(vars))
	for n := range vars {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		was, known := w.vars[n]
		s := scheme.Setting(n)
		if !known {
			if s == nil {
				continue // written for the first time
			}
			was = s.Default
		}
		if s == nil && deviceVar(w.port, n) {
			continue // sizes and drivers settle by themselves
		}
		if !Same(was, vars[n]) {
			out = append(out, Change{Var: n, From: was, To: vars[n]})
		}
	}
	if w.keys {
		binds := after.binds()
		seen := map[string]bool{}
		for k := range w.binds {
			seen[k] = true
		}
		for k := range binds {
			seen[k] = true
		}
		keys := make([]string, 0, len(seen))
		for k := range seen {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !strings.EqualFold(w.binds[k], binds[k]) {
				out = append(out, Change{Key: k, From: w.binds[k], To: binds[k]})
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	w.question.Changes, w.question.At = out, time.Now()
	b, err := json.MarshalIndent(w.question, "", " ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(changedPath(), b, 0o644)
}

// UseEverywhere gives every mod what was changed.
func (e *Editor) UseEverywhere(c *Changed) error {
	e.start()
	var own lines
	if c.Gamedir != "" {
		own = readLoose(mapFile(e.Port, c.Gamedir))
	}
	for _, ch := range c.Changes {
		switch {
		case ch.Key != "":
			e.kept.shared = e.kept.shared.bind(ch.Key, ch.To)
			e.dropOwnBind(ch.Key)
		case deviceVar(e.Port, ch.Var):
			e.kept.device = e.kept.device.set(ch.Var, ch.To)
			e.ownTo(ch.Var, ch.To)
		default:
			e.kept.shared = e.kept.shared.set(ch.Var, ch.To)
			e.ownTo(ch.Var, ch.To)
		}
		own = own.without(ch.Var, ch.Key)
	}
	if err := e.save(); err != nil {
		return err
	}
	if c.Gamedir != "" {
		if err := writeLines(mapFile(e.Port, c.Gamedir), own); err != nil {
			return err
		}
	}
	return Dismiss()
}

// OnlyHere keeps what was changed for that mod alone, on this device.
func (e *Editor) OnlyHere(c *Changed) error {
	return e.here(c, func(ch Change) string { return ch.To })
}

// Undo goes back to what the mod had before.
func (e *Editor) Undo(c *Changed) error { return e.here(c, func(ch Change) string { return ch.From }) }

func (e *Editor) here(c *Changed, value func(Change) string) error {
	if c.Gamedir != "" { // the base game keeps its own config
		ls := readLoose(mapFile(e.Port, c.Gamedir))
		for _, ch := range c.Changes {
			if ch.Key != "" {
				ls = ls.bind(ch.Key, value(ch))
			} else {
				ls = ls.set(ch.Var, value(ch))
			}
		}
		if err := writeLines(mapFile(e.Port, c.Gamedir), ls); err != nil {
			return err
		}
	}
	return Dismiss()
}
