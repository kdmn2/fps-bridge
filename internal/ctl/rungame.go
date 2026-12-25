package ctl

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"fps-bridge/internal/config"
	"fps-bridge/internal/gyro"
	"fps-bridge/internal/playlog"
	"fps-bridge/internal/quake"
)

// Recorded starts what command returns and keeps what it prints, so the window can show why a game failed. Steam
// goes on running behind its command, and couch-doom draws on the terminal it is started from:
// their output is left alone.
//
// wantGyro, read after command has run, asks for the built-in controls' gyro; nil = never.
func Recorded(cfg config.Config, rec playlog.Play, command func() (*exec.Cmd, error), wantGyro *bool) func() error {
	capture := rec.Port != quake.SteamHalfLife && rec.Game != config.GameDoom
	return func() error {
		l := playlog.Open(config.DataDir())
		cmd, err := command()
		if err != nil {
			l.NotStarted(rec, err)
			return err
		}
		cmd.Stdin = os.Stdin
		want, other := wantGyro != nil && *wantGyro, ""
		var stop chan os.Signal
		if want {
			other = RunningPort(cfg)
			// Steam's "Exit game" ends this process too: it must live on to put the controls back.
			stop = make(chan os.Signal, 2)
			signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
			defer signal.Stop(stop)
		}
		s, err := gyro.Begin(config.DataDir(), want, other, stop)
		// Before the saves are synced: that may take a while.
		defer func() {
			if err := s.End(); err != nil {
				fmt.Fprintln(os.Stderr, "the controller could not be put back; it is tried again when FPS Bridge starts:", err)
			}
		}()
		if err != nil {
			return err // stopped while waiting: nothing to record
		}
		rec.Note, cmd.Env = s.Note, s.Env(cmd.Env)
		return l.Run(cmd, rec, capture, os.Stdout, func(p *os.Process) {
			s.Playing(p.Pid)
			if want {
				go passOn(stop, p)
			}
		})
	}
}

// passOn asks the game to end when this process is asked to, and ends it when asked again.
func passOn(stop <-chan os.Signal, p *os.Process) {
	for how := syscall.SIGTERM; ; how = syscall.SIGKILL {
		if _, ok := <-stop; !ok {
			return
		}
		// An AppImage may run the game as a child that never hears of a signal to the first process.
		for _, pid := range family(p.Pid) {
			if c, err := os.FindProcess(pid); err == nil {
				_ = c.Signal(how)
			}
		}
		if p.Signal(how) != nil {
			return // it has ended
		}
	}
}

// family lists the processes below pid. Those in a session of their own are left out: the
// AppImage's file system is one, and the game still reads from it while it ends.
func family(pid int) []int {
	type proc struct{ parent, session string }
	all := map[string]proc{}
	files, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		s := string(b)
		if w := strings.Fields(s[strings.LastIndexByte(s, ')')+1:]); len(w) > 3 {
			all[filepath.Base(filepath.Dir(f))] = proc{w[1], w[3]} // state, parent, group, session
		}
	}
	var out []int
	root := strconv.Itoa(pid)
	for next := []string{root}; len(next) > 0; next = next[1:] {
		for id, p := range all {
			if p.parent == next[0] && p.session == all[root].session {
				n, _ := strconv.Atoi(id)
				out, next = append(out, n), append(next, id)
			}
		}
	}
	return out
}
