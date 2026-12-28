package portget

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/md4"
)

// makeZsync is what zsyncmake writes.
func makeZsync(data []byte, bs, seq, weak, sum int) []byte {
	var out bytes.Buffer
	fmt.Fprintf(&out, "zsync: 0.6.2\nFilename: x\nBlocksize: %d\nLength: %d\nHash-Lengths: %d,%d,%d\nURL: x\nSHA-1: 0\n\n", bs, len(data), seq, weak, sum)
	for p := 0; p < len(data); p += bs {
		b := make([]byte, bs)
		copy(b, data[p:])
		var w [4]byte
		binary.BigEndian.PutUint32(w[:], roll(b).sum())
		out.Write(w[4-weak:])
		h := md4.New()
		h.Write(b)
		out.Write(h.Sum(nil)[:sum])
	}
	return out.Bytes()
}

func noise(seed uint64, n int) []byte {
	r := rand.New(rand.NewPCG(seed, 1))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// server serves files and counts the bytes sent of the program itself.
type server struct {
	*httptest.Server
	files  map[string][]byte
	sent   atomic.Int64
	ranges atomic.Int64
	broken atomic.Bool // parts come back wrong
}

func newServer(t *testing.T) *server {
	s := &server{files: map[string][]byte{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := s.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if rg := r.Header.Get("Range"); strings.Contains(rg, ",") {
			w.WriteHeader(http.StatusNotImplemented) // as GitHub's file server
			return
		} else if rg != "" {
			s.ranges.Add(1)
			if s.broken.Load() {
				data = make([]byte, len(data))
			}
		}
		cw := &countWriter{ResponseWriter: w}
		http.ServeContent(cw, r, "", time.Time{}, bytes.NewReader(data))
		if !strings.HasSuffix(r.URL.Path, ".zsync") {
			s.sent.Add(cw.n)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

type countWriter struct {
	http.ResponseWriter
	n int64
}

func (c *countWriter) Write(b []byte) (int, error) {
	c.n += int64(len(b))
	return c.ResponseWriter.Write(b)
}

func (s *server) offer(data []byte) File {
	z := makeZsync(data, 2048, 2, 2, 5)
	s.files["/p"], s.files["/p.zsync"] = data, z
	return File{Name: "p", Size: int64(len(data)), SHA256: sum(data), URL: s.URL + "/p", ZsyncURL: s.URL + "/p.zsync", ZsyncSHA256: sum(z)}
}

func TestOnlyWhatChangedIsDownloaded(t *testing.T) {
	old := noise(1, 3_000_001)
	// A part replaced by a longer one (all behind it moves), zeros, and another end.
	data := append(append(append([]byte{}, old[:1_000_000]...), noise(2, 70_123)...), old[1_050_000:2_900_000]...)
	data = append(append(data, make([]byte, 20_000)...), noise(3, 777)...)
	s := newServer(t)
	f := s.offer(data)
	dir := t.TempDir()
	dest := filepath.Join(dir, "p.AppImage")
	if err := os.WriteFile(dest, old, 0o755); err != nil {
		t.Fatal(err)
	}
	var last, total int64
	st, err := Download(context.Background(), f, dest, []string{dest, filepath.Join(dir, "gone")}, func(d, n int64) { last, total = max(last, d), n })
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, data) {
		t.Fatal("the file differs")
	}
	if s.sent.Load() > 130_000 || st.Fetched > 150_000 {
		t.Errorf("sent %d, counted %d of %d", s.sent.Load(), st.Fetched, len(data))
	}
	if last != total || total != st.Fetched {
		t.Errorf("progress ended at %d of %d, fetched %d", last, total, st.Fetched)
	}
	if info, _ := os.Stat(dest); info.Mode().Perm()&0o100 == 0 {
		t.Error("not executable")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".port-*")); len(left) > 0 {
		t.Error("left behind:", left)
	}
}

func TestSameFileNeedsNoParts(t *testing.T) {
	for _, h := range [][3]int{{2, 2, 5}, {1, 4, 16}, {2, 3, 4}, {1, 3, 8}} {
		data := noise(4, 500_003)
		z, err := parseZsync(makeZsync(data, 2048, h[0], h[1], h[2]))
		if err != nil {
			t.Fatal(err)
		}
		have := make([]bool, len(z.weak))
		if err := z.find(data, have, func(int, []byte) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if m := z.missing(have, 0); len(m) > 0 {
			t.Errorf("%v: missing %v", h, m)
		}
	}
}

func TestPlainDownload(t *testing.T) {
	data := noise(5, 400_000)
	for name, tc := range map[string]struct {
		seed   []byte
		change func(*server, *File)
	}{
		"nothing here":       {nil, nil},
		"nothing in common":  {noise(6, 400_000), nil},
		"no zsync file":      {data[:390_000], func(_ *server, f *File) { f.ZsyncURL = "" }},
		"zsync file wrong":   {data[:300_000], func(s *server, _ *File) { s.files["/p.zsync"] = []byte("no") }},
		"zsync file missing": {data[:300_000], func(s *server, _ *File) { delete(s.files, "/p.zsync") }},
		"wrong parts":        {data[:300_000], func(s *server, _ *File) { s.broken.Store(true) }},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			f := s.offer(data)
			if tc.change != nil {
				tc.change(s, &f)
			}
			dest := filepath.Join(t.TempDir(), "sub", "p.AppImage")
			var seeds []string
			if tc.seed != nil {
				seeds = []string{filepath.Join(t.TempDir(), "old")}
				if err := os.WriteFile(seeds[0], tc.seed, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Download(context.Background(), f, dest, seeds, nil); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(dest); !bytes.Equal(got, data) {
				t.Error("the file differs")
			}
		})
	}
}

func TestAFailureKeepsTheOldFile(t *testing.T) {
	s := newServer(t)
	data := noise(7, 100_000)
	dest := filepath.Join(t.TempDir(), "p.AppImage")
	if err := os.WriteFile(dest, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := s.offer(data)
	s.files["/p"] = noise(8, 100_000) // built again under the same name
	if _, err := Download(context.Background(), f, dest, []string{dest}, nil); !errors.Is(err, ErrReplaced) {
		t.Errorf("another file: %v", err)
	}
	delete(s.files, "/p")
	if _, err := Download(context.Background(), f, dest, []string{dest}, nil); !errors.Is(err, ErrReplaced) {
		t.Errorf("no file: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Download(ctx, f, dest, []string{dest}, nil); err == nil {
		t.Error("cancelled, yet no error")
	}
	if got, _ := os.ReadFile(dest); string(got) != "old" {
		t.Error("the old file is gone")
	}
}

func TestBadZsync(t *testing.T) {
	good := makeZsync(noise(9, 10_000), 2048, 2, 2, 5)
	for _, b := range [][]byte{nil, good[:len(good)-1], bytes.Replace(good, []byte("2048"), []byte("2047"), 1),
		bytes.Replace(good, []byte("2,2,5"), []byte("9,2,5"), 1), bytes.Replace(good, []byte("10000"), []byte("99999999999999"), 1)} {
		if _, err := parseZsync(b); err == nil {
			t.Errorf("accepted %.80q", b)
		}
	}
}

func TestList(t *testing.T) {
	s := newServer(t)
	old, oldAt := IndexURL, FilesAt
	IndexURL, FilesAt = s.URL+"/index.json", s.URL+"/dl/"
	defer func() { IndexURL, FilesAt = old, oldAt }()
	h := strings.Repeat("a", 64)
	file := func(name, kind, url string) map[string]any {
		return map[string]any{"name": name, "kind": kind, "size": 5, "sha256": h, "url": url}
	}
	put := func(schema int) {
		s.files["/index.json"], _ = json.Marshal(map[string]any{"schema": schema, "apps": []any{map[string]any{
			"id": "nblood", "version": "r1", "published": "2026-12-27T19:25:53Z", "files": []any{
				file("NBlood-r1-x86_64.AppImage", "appimage", s.URL+"/dl/a"),
				file("NBlood-r1-x86_64.AppImage.zsync", "zsync", s.URL+"/dl/a.zsync"),
				file("Rednukem-r1-x86_64.AppImage", "appimage", s.URL+"/dl/b"),
				file("NBlood-r1-aarch64.AppImage", "appimage", s.URL+"/dl/c"),
				file("../evil-r1-x86_64.AppImage", "appimage", s.URL+"/dl/d"),
				file("Else-r1-x86_64.AppImage", "appimage", "https://example.com/e"),
				file("SHA256SUMS", "checksums", s.URL+"/dl/f"),
			}}}})
	}
	put(1)
	fs, err := List(context.Background())
	if err != nil || len(fs) != 2 || fs[0].Name != "NBlood" || fs[0].ZsyncURL != s.URL+"/dl/a.zsync" || fs[1].Name != "Rednukem" || fs[1].ZsyncURL != "" {
		t.Errorf("%+v, %v", fs, err)
	}
	put(2)
	if _, err := List(context.Background()); err == nil {
		t.Error("an unknown format was read")
	}
}
