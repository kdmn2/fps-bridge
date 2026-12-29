package ctl

import (
	"testing"

	"fps-bridge/internal/savesync"
)

func TestSavesSummary(t *testing.T) {
	for want, r := range map[string]savesync.Result{
		"Saves: nothing new, 22 files here already on the server.":                          {Local: 22, Unchanged: 40},
		"Saves: nothing new, 1 file of saves and 5 of settings here already on the server.": {Local: 1, Settings: 5},
		"Saves: no save files found on this device.":                                        {},
		"Saves: 8 files sent to the server, 1 file fetched from the server.":                {Local: 9, Uploaded: 8, Downloaded: 1},
		"Saves: 1 file changed on both sides (choose under Saves and server).":              {Local: 2, Conflicts: 1},
		"Saves: not everything could be synced (see the log).":                              {Local: 2, Warnings: []string{"x"}},
	} {
		if got := savesSummary(&r); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
