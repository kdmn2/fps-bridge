// Package playlog remembers the games started from the bridge: which, with which port and command,
// for how long, whether they ended with an error, and what they printed. The window shows the
// output of a game that failed; the Play list its last time and play time; and the server gets a
// report per game (docs/SAVES_API.md, "Plays").
package playlog

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"fps-bridge/internal/fsutil"
)

const (
	keepPlays = 400
	keepLogs  = 12
	// maxOutput is how much of a game's output is kept: the start (what it found) and the end.
	maxHead, maxTail = 32 << 10, 96 << 10
)

// Play is one game started from the bridge.
type Play struct {
	ID        string    `json:"id"`
	Game      string    `json:"game"`
	PackageID string    `json:"package,omitempty"` // "" = the game itself
	ReleaseID string    `json:"release,omitempty"`
	Title     string    `json:"title"`
	Port      string    `json:"port"`
	Command   []string  `json:"command"`
	Dir       string    `json:"dir,omitempty"`
	Started   time.Time `json:"started"`
	Seconds   int       `json:"seconds"`
	Failed    bool      `json:"failed,omitempty"`
	Detail    string    `json:"detail,omitempty"` // why it failed, one line
	Seen      bool      `json:"seen,omitempty"`   // the failure was dismissed in the window
	Reported  bool      `json:"reported,omitempty"`
	Note      string    `json:"note,omitempty"` // to tell the player once, about a game that did start
}

// Log is the record kept in dir (the bridge's data folder).
type Log struct{ dir string }

// Open returns the record in dir; nothing is read yet.
func Open(dir string) *Log { return &Log{dir: dir} }

func (l *Log) file() string { return filepath.Join(l.dir, "plays.json") }
func (l *Log) outputFile(id string) string {
	return filepath.Join(l.dir, "logs", fsutil.SafeName(id)+".log")
}

// Plays are the remembered plays, oldest first. An unreadable record counts as empty.
func (l *Log) Plays() []Play {
	b, err := os.ReadFile(l.file())
	if err != nil {
		return nil
	}
	var out []Play
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

func (l *Log) save(ps []Play) error {
	if len(ps) > keepPlays {
		ps = ps[len(ps)-keepPlays:]
	}
	b, err := json.MarshalIndent(ps, "", " ")
	if err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(l.file(), b, 0o644); err != nil {
		return err
	}
	l.pruneLogs(ps)
	return nil
}

func (l *Log) pruneLogs(ps []Play) {
	keep := map[string]bool{}
	for i := len(ps) - 1; i >= 0 && len(keep) < keepLogs; i-- {
		keep[filepath.Base(l.outputFile(ps[i].ID))] = true
	}
	es, _ := os.ReadDir(filepath.Join(l.dir, "logs"))
	for _, e := range es {
		if strings.HasSuffix(e.Name(), ".log") && !keep[e.Name()] {
			os.Remove(filepath.Join(l.dir, "logs", e.Name()))
		}
	}
}

// Mark changes the plays with these ids.
func (l *Log) Mark(ids []string, fn func(*Play)) error {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	ps := l.Plays()
	for i := range ps {
		if want[ps[i].ID] {
			fn(&ps[i])
		}
	}
	return l.save(ps)
}

// Output is what a play printed, "" when it is no longer kept.
func (l *Log) Output(id string) string {
	b, _ := os.ReadFile(l.outputFile(id))
	return string(b)
}

// Failure is the last play when it failed, was not dismissed and ended less than a day ago.
func (l *Log) Failure() *Play {
	ps := l.Plays()
	if len(ps) == 0 {
		return nil
	}
	p := ps[len(ps)-1]
	if !p.Failed || p.Seen || time.Since(p.Started.Add(time.Duration(p.Seconds)*time.Second)) > 24*time.Hour {
		return nil
	}
	return &p
}

// TakeNote returns what there is to tell about the last game, once.
func (l *Log) TakeNote() string {
	ps := l.Plays()
	if len(ps) == 0 || ps[len(ps)-1].Note == "" {
		return ""
	}
	p := ps[len(ps)-1]
	if l.Mark([]string{p.ID}, func(p *Play) { p.Note = "" }) != nil {
		return ""
	}
	return p.Note
}

// Total is a package's play time and last play.
type Total struct {
	Last    time.Time
	Seconds int
	Plays   int
	Failed  bool // the last one ended with an error
}

// Key is a package's key in Totals; id "" is the game itself.
func Key(game, id string) string { return game + "|" + id }

// Totals sums the plays by package (Key).
func Totals(ps []Play) map[string]Total {
	out := map[string]Total{}
	for _, p := range ps {
		k := Key(p.Game, p.PackageID)
		t := out[k]
		t.Plays++
		t.Seconds += p.Seconds
		if !p.Started.Before(t.Last) {
			t.Last, t.Failed = p.Started, p.Failed
		}
		out[k] = t
	}
	return out
}

// Run starts cmd, waits for it and records it as p. What it prints goes to out as well as into the
// record; capture false (Steam, which stays running behind the command) leaves its output alone.
func (l *Log) Run(cmd *exec.Cmd, p Play, capture bool, out io.Writer, started ...func(*os.Process)) error {
	p.ID, p.Command, p.Dir, p.Started = newID(), cmd.Args, cmd.Dir, time.Now()
	text := &trimmed{}
	w := io.MultiWriter(out, text)
	if p.Note != "" {
		fmt.Fprintln(w, "fps-bridge:", p.Note)
	}
	err := run(cmd, capture, w, started)
	p.Seconds = int(time.Since(p.Started).Round(time.Second) / time.Second)
	output := clean(text.String())
	if err != nil {
		p.Failed, p.Detail = true, Reason(err, output)
	}
	if output != "" {
		os.MkdirAll(filepath.Join(l.dir, "logs"), 0o755)
		os.WriteFile(l.outputFile(p.ID), []byte(output), 0o644)
	}
	l.save(append(l.Plays(), p)) // a record that cannot be written never fails the game
	return err
}

// NotStarted records a game that could not be started, with the reason.
func (l *Log) NotStarted(p Play, err error) {
	p.ID, p.Started, p.Failed, p.Detail = newID(), time.Now(), true, cutLine(err.Error())
	l.save(append(l.Plays(), p))
}

func run(cmd *exec.Cmd, capture bool, w io.Writer, started []func(*os.Process)) error {
	start := func() error {
		err := cmd.Start()
		for _, fn := range started {
			if err == nil {
				fn(cmd.Process)
			}
		}
		return err
	}
	startWait := func() error {
		if err := start(); err != nil {
			return err
		}
		return cmd.Wait()
	}
	if !capture {
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return startWait()
	}
	master, tty, err := openPTY()
	if err != nil {
		cmd.Stdout, cmd.Stderr = w, w
		cmd.WaitDelay = 2 * time.Second // something the game left running must not hold us up
		return startWait()
	}
	defer master.Close()
	cmd.Stdout, cmd.Stderr = tty, tty
	if err := start(); err != nil {
		tty.Close()
		return err
	}
	tty.Close()
	done := make(chan struct{})
	go func() {
		io.Copy(w, master) // ends with an error when the last writer closes the terminal
		close(done)
	}()
	err = cmd.Wait()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		master.Close()
		<-done
	}
	return err
}

func newID() string {
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// trimmed keeps the start and the end of what is written to it.
type trimmed struct {
	mu   sync.Mutex
	head []byte
	tail []byte
	cut  bool
}

func (t *trimmed) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(p)
	if room := maxHead - len(t.head); room > 0 {
		k := min(room, len(p))
		t.head = append(t.head, p[:k]...)
		p = p[k:]
	}
	t.tail = append(t.tail, p...)
	if len(t.tail) > 2*maxTail {
		t.tail = append([]byte(nil), t.tail[len(t.tail)-maxTail:]...)
		t.cut = true
	}
	return n, nil
}

func (t *trimmed) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cut {
		return string(t.head) + "\n[…]\n" + string(t.tail)
	}
	return string(t.head) + string(t.tail)
}

var escapes = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)

// clean makes terminal output readable text: no colours, control characters or Quake's own
// high-bit letters.
func clean(s string) string {
	s = strings.ReplaceAll(escapes.ReplaceAllString(s, ""), "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == '\r':
			return '\n'
		case r < 0x20 || r == 0x7f || r == 0xfffd:
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	return strings.TrimSpace(s)
}

var (
	errorLine = regexp.MustCompile(`(?i)\b(error|fatal|failed|can't|cannot|couldn't|could not|unable|missing|segmentation|signal \d+|exception|abort(ed)?)\b`)
	// Lines that look like errors on every start, with a game that runs well.
	harmless = regexp.MustCompile(`(?i)couldn't exec|cdaudio|cdrom|alsa lib|default\.cfg|config\.cfg|autoexec|gamecontrollerdb|xdg_runtime_dir`)
)

// Reason explains a failure in one line: the last line of the output that reads like an error,
// else how the program ended.
func Reason(err error, output string) string {
	how := err.Error()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		how = strings.TrimSuffix(strings.TrimPrefix(ee.ProcessState.String(), "signal: "), " (core dumped)")
	}
	lines := strings.Split(output, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.Trim(strings.TrimSpace(lines[i]), "*-= ")
		if errorLine.MatchString(t) && !harmless.MatchString(t) {
			return cutLine(t) + " (" + how + ")"
		}
	}
	return "it ended with " + how
}

func cutLine(s string) string {
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}

// Unreported are the finished plays of packages the server has not been told about, oldest first. Games
// played on their own (syncer.GameChoice) are no packages there.
func (l *Log) Unreported() []Play {
	var out []Play
	for _, p := range l.Plays() {
		if !p.Reported && p.PackageID != "" && !strings.HasPrefix(p.PackageID, "game_") {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Started.Before(out[j].Started) })
	return out
}
