package playlog

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sh(script string) *exec.Cmd { return exec.Command("/bin/sh", "-c", script) }

func TestRunRecordsAFailure(t *testing.T) {
	l := Open(t.TempDir())
	var term bytes.Buffer
	err := l.Run(sh(`[ -t 1 ] && echo terminal; printf '\033[31mERROR: failed to load game DLL\033[0m\n'; echo "couldn't exec default.cfg"; kill -SEGV $$`),
		Play{Game: "quake2", PackageID: "pkg_a", Title: "NailBomb", Port: "Yamagi Quake II"}, true, &term)
	if err == nil {
		t.Fatal("a crash is not an error")
	}
	p := l.Failure()
	if p == nil || !strings.Contains(p.Detail, "ERROR: failed to load game DLL (segmentation fault") || p.Title != "NailBomb" || len(p.Command) != 3 {
		t.Fatalf("failure = %+v", p)
	}
	out := l.Output(p.ID)
	if !strings.HasPrefix(out, "terminal\nERROR: failed") || strings.Contains(out, "\x1b") || !strings.Contains(term.String(), "failed to load") {
		t.Fatalf("output %q terminal %q", out, term.String())
	}
	if err := l.Mark([]string{p.ID}, func(p *Play) { p.Seen = true }); err != nil || l.Failure() != nil {
		t.Fatalf("dismissed failure still shown: %v", err)
	}
	// A game that ends well after it: nothing to show.
	if err := l.Run(sh("exit 0"), Play{Game: "quake2", PackageID: "pkg_a"}, true, &term); err != nil || l.Failure() != nil {
		t.Fatalf("%v %+v", err, l.Failure())
	}
	tot := Totals(l.Plays())["quake2|pkg_a"]
	if tot.Plays != 2 || tot.Failed || len(l.Unreported()) != 2 {
		t.Fatalf("totals %+v", tot)
	}
}

func TestRunDoesNotWaitForWhatAGameLeavesBehind(t *testing.T) {
	l := Open(t.TempDir())
	start := time.Now()
	if err := l.Run(sh("echo hi; sleep 30 &"), Play{Game: "build"}, true, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("waited %s", d)
	}
}

func TestRecordStaysSmall(t *testing.T) {
	dir := t.TempDir()
	l := Open(dir)
	if err := l.Run(sh(`echo first; i=0; while [ $i -lt 9000 ]; do echo "line $i of a very talkative source port, again and again"; i=$((i+1)); done; echo last; exit 3`), Play{Game: "quake"}, true, &bytes.Buffer{}); err == nil {
		t.Fatal("exit 3")
	}
	p := l.Failure()
	out := l.Output(p.ID)
	if len(out) > maxHead+2*maxTail+100 || !strings.HasPrefix(out, "first") || !strings.HasSuffix(out, "last") || p.Detail != "it ended with exit status 3" {
		t.Fatalf("kept %d bytes, detail %q", len(out), p.Detail)
	}
	for i := 0; i < keepLogs+3; i++ {
		l.Run(sh("echo x"), Play{Game: "quake"}, true, &bytes.Buffer{})
	}
	if es, _ := os.ReadDir(filepath.Join(dir, "logs")); len(es) != keepLogs {
		t.Fatalf("%d logs kept", len(es))
	}
	os.WriteFile(filepath.Join(dir, "plays.json"), []byte("{broken"), 0o644)
	if l.Plays() != nil || l.Failure() != nil {
		t.Fatal("broken record")
	}
}

func TestReason(t *testing.T) {
	err := sh("exit 1").Run()
	for want, out := range map[string]string{
		"Received signal 11, exiting... (exit status 1)":     "ALSA lib error\nSLAUGHTERSHIP 1\nReceived signal 11, exiting...\n",
		"ERROR: can't find maps/supstat.bsp (exit status 1)": "x\n**** ERROR: can't find maps/supstat.bsp ****\ncouldn't exec config.cfg\n",
		"it ended with exit status 1":                        "all fine\n",
	} {
		if got := Reason(err, out); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
