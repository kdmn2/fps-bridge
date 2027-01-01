package ctl

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
	"fps-bridge/internal/playlog"
)

func TestPicturesAndPlayTimes(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/screenshots/ss_1/thumb", "/api/v1/screenshots/ss_2/thumb":
			hits++
			io.WriteString(w, "webp")
		case "/saves/v1/plays":
			io.WriteString(w, `{"items":[{"packageId":"a","family":"quake2","plays":3,"seconds":600,"lastPlayedAt":"2026-12-21T10:00:00Z","lastDeviceId":"deck"},
				{"packageId":"b","family":"quake2","plays":1,"seconds":60,"lastPlayedAt":"2026-12-22T10:00:00Z","lastDeviceId":"deck"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New(filepath.Join(t.TempDir(), "c.json"), &config.Config{ServerURL: srv.URL, Token: "t", SavesToken: "s", DeviceID: "laptop"})
	ctx := context.Background()
	lib := func(id string) []LibraryCollection {
		return []LibraryCollection{{Items: []LibraryItem{
			{ID: "a", Downloaded: true, Picture: &bmm.ScreenshotRef{ScreenshotID: id, Variant: "thumb"}},
			{ID: "b", Picture: &bmm.ScreenshotRef{ScreenshotID: "ss_9", Variant: "thumb"}}, // not on this device
			{ID: "c", Downloaded: true},
		}}}
	}
	os.MkdirAll(config.DataDir(), 0o755)
	if !c.UpdatePictures(ctx, lib("ss_1")) || c.UpdatePictures(ctx, lib("ss_1")) || hits != 1 || filepath.Base(pictures()["a"]) != "a.ss_1.webp" || pictures()["b"] != "" {
		t.Fatalf("pictures: %d %q", hits, pictures()["a"])
	}
	if !c.UpdatePictures(ctx, lib("ss_2")) || filepath.Base(pictures()["a"]) != "a.ss_2.webp" {
		t.Fatalf("a new main image: %q", pictures()["a"])
	}

	if err := c.UpdatePlayTotals(ctx); err != nil {
		t.Fatal(err)
	}
	l := playlog.Open(config.DataDir())
	l.Run(exec.Command("/bin/true"), playlog.Play{Game: "quake2", PackageID: "a"}, true, io.Discard)
	ts := playTotals()
	if a := ts["quake2|a"]; a.Plays != 4 || a.Seconds != 600 || time.Since(a.Last) > time.Minute {
		t.Fatalf("a = %+v", a)
	}
	if b := ts["quake2|b"]; b.Seconds != 60 {
		t.Fatalf("b = %+v", b)
	}
	items := []PlayItem{{ID: "", Last: time.Now()}, {ID: "b", Last: ts["quake2|b"].Last}, {ID: "a", Last: ts["quake2|a"].Last}, {ID: "c"}}
	if got := Continue(items); got == nil || got.ID != "a" {
		t.Fatalf("continue = %+v", got)
	}
	if Continue(items[3:]) != nil {
		t.Fatal("nothing played")
	}
}
