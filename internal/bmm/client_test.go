package bmm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRetriesOn429(t *testing.T) {
	minWait = time.Millisecond
	defer func() { minWait = time.Second }()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"code":"rate_limited","detail":"Request budget exceeded"}`))
			return
		}
		w.Write([]byte(`{"categories":[],"tags":[],"games":[],"ports":[]}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")
	var waits int
	c.OnWait = func(string) { waits++ }
	if _, err := c.Taxonomy(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 || waits != 2 {
		t.Fatalf("calls=%d waits=%d", calls.Load(), waits)
	}
}

func TestGivesUpAfterRetries(t *testing.T) {
	minWait = time.Millisecond
	defer func() { minWait = time.Second }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")
	start := time.Now()
	_, err := c.Taxonomy(context.Background())
	if ae, ok := err.(*APIError); !ok || ae.Status != 429 {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 20*time.Second {
		t.Fatal("too slow")
	}
}

func TestRetryAfterParsing(t *testing.T) {
	if d := retryAfter("", 0); d != time.Second {
		t.Fatal(d)
	}
	if d := retryAfter("5", 0); d != 5*time.Second {
		t.Fatal(d)
	}
	if d := retryAfter("", 2); d != 4*time.Second {
		t.Fatal(d)
	}
	if d := retryAfter("9999", 0); d != maxWait {
		t.Fatal(d)
	}
}

func TestDecodesFamilyFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/releases/rq/manifest":
			w.Write([]byte(`{"rootReleaseId":"rq","family":"quake","quake":{"gamedir":"ad","startMap":"start"},
				"iwad":{"gameId":"quake","commercial":true,"trustedSha256":["aa"]},
				"loadOrder":[{"position":0,"releaseId":"rq","fileId":"f","name":"ad.zip","role":"mod","size":1,"sha256":"x","archiveRoot":"ad"}]}`))
		case "/api/v1/releases/rd/manifest": // an older server: no family at all
			w.Write([]byte(`{"rootReleaseId":"rd","loadOrder":[{"position":0,"name":"a.wad","role":"pwad"}]}`))
		case "/api/v1/packages":
			if r.URL.Query().Get("family") != "quake" {
				t.Errorf("family filter not sent: %s", r.URL.RawQuery)
			}
			// The filter is re-applied locally, so an old server ignoring it is harmless.
			w.Write([]byte(`{"items":[{"packageId":"q","family":"quake","latestReleaseId":"r1","baseGame":"hipnotic"},
				{"packageId":"d","latestReleaseId":"r2"},{"packageId":"n","family":"quake","latestReleaseId":null}],"nextCursor":null}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")
	m, err := c.Manifest(context.Background(), "rq")
	if err != nil {
		t.Fatal(err)
	}
	if GameFamily(m.Family) != FamilyQuake || m.Quake == nil || m.Quake.Gamedir != "ad" || m.Quake.StartMap != "start" ||
		m.LoadOrder[0].ArchiveRoot == nil || *m.LoadOrder[0].ArchiveRoot != "ad" {
		t.Fatalf("quake manifest decoded as %+v", m)
	}
	m, err = c.Manifest(context.Background(), "rd")
	if err != nil {
		t.Fatal(err)
	}
	if GameFamily(m.Family) != FamilyDoom || m.Quake != nil || m.LoadOrder[0].ArchiveRoot != nil {
		t.Fatalf("doom manifest decoded as %+v", m)
	}
	ids, err := c.ReleasedPackageIDs(context.Background(), FamilyQuake)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids["q"] != FamilyQuake {
		t.Fatalf("ids = %v", ids)
	}
	pkgs, err := c.ReleasedPackages(context.Background(), FamilyQuake)
	if err != nil {
		t.Fatal(err)
	}
	if pkgs["q"] != (ReleasedPackage{Family: FamilyQuake, BaseGame: "hipnotic", Title: pkgs["q"].Title}) {
		t.Fatalf("packages = %v", pkgs)
	}
}
