package portget

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ErrReplaced means that the file offered is no longer there: a newer build took its place.
var ErrReplaced = errors.New("a newer build has just replaced this one; look again in a few minutes")

const (
	gap      = 32 << 10 // unchanged bytes fetched again rather than asking twice
	parallel = 4
)

var client = &http.Client{Transport: func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 30 * time.Second
	return t
}()}

// Stats says how a file was put together.
type Stats struct {
	Size    int64
	Fetched int64 // bytes downloaded, the checksum list included
}

// Progress is told the bytes downloaded so far and how many there will be, one call at a time.
type Progress func(done, total int64)

// Download makes dest the file f. Parts found in the seeds (dest's old version, other ports: many
// hold the same libraries) are copied, only the rest is downloaded. dest is replaced at once and
// only by a file with the right SHA-256; a program running from the old one keeps it.
func Download(ctx context.Context, f File, dest string, seeds []string, progress Progress) (Stats, error) {
	if progress == nil {
		progress = func(int64, int64) {}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return Stats{}, err
	}
	if old, _ := filepath.Glob(filepath.Join(filepath.Dir(dest), ".port-*.part")); len(old) > 0 {
		for _, p := range old { // of a bridge closed in the middle of a download
			if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > time.Hour {
				os.Remove(p)
			}
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".port-*.part")
	if err != nil {
		return Stats{}, err
	}
	defer os.Remove(tmp.Name()) // nothing to remove after a successful rename
	defer tmp.Close()

	st := Stats{Size: f.Size}
	done := false
	if f.ZsyncURL != "" && len(seeds) > 0 {
		n, err := assemble(ctx, f, tmp, seeds, progress)
		st.Fetched = n
		if ctx.Err() != nil {
			return st, ctx.Err()
		}
		done = err == nil && check(tmp, f) == nil // anything wrong with it: the plain download decides
	}
	if !done {
		n, err := whole(ctx, f, tmp, progress)
		st.Fetched += n
		if err != nil {
			return st, err
		}
		if err := check(tmp, f); err != nil {
			return st, err
		}
	}
	if err := tmp.Chmod(0o755); err != nil {
		return st, err
	}
	if err := tmp.Sync(); err != nil {
		return st, err
	}
	if err := tmp.Close(); err != nil {
		return st, err
	}
	return st, os.Rename(tmp.Name(), dest)
}

func check(tmp *os.File, f File) error {
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(h, tmp); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		// The list is up to five minutes older than the files behind it.
		return fmt.Errorf("the download does not match its checksum: %w", ErrReplaced)
	}
	return nil
}

var errNoGain = errors.New("too little in common")

// assemble fills tmp from the seeds and downloads what they lack.
func assemble(ctx context.Context, f File, tmp *os.File, seeds []string, progress Progress) (int64, error) {
	resp, err := get(ctx, f.ZsyncURL, nil)
	if err != nil {
		return 0, err
	}
	list, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	resp.Body.Close()
	fetched := int64(len(list))
	if err != nil {
		return fetched, err
	}
	if sum := sha256.Sum256(list); hex.EncodeToString(sum[:]) != f.ZsyncSHA256 {
		return fetched, errors.New("zsync: wrong checksum")
	}
	z, err := parseZsync(list)
	if err != nil {
		return fetched, err
	}
	if z.length != f.Size {
		return fetched, errors.New("zsync: made for another file")
	}
	if err := tmp.Truncate(z.length); err != nil {
		return fetched, err
	}
	have := make([]bool, len(z.weak))
	for _, s := range seeds {
		if ctx.Err() != nil {
			return fetched, ctx.Err()
		}
		if st, err := os.Stat(s); err != nil || !st.Mode().IsRegular() || st.Size() > maxFile {
			continue
		}
		data, err := os.ReadFile(s)
		if err != nil {
			continue
		}
		err = z.find(data, have, func(i int, b []byte) error {
			off := int64(i) * int64(z.blockSize)
			_, err := tmp.WriteAt(b[:min(int64(len(b)), z.length-off)], off)
			return err
		})
		if err != nil {
			return fetched, err
		}
	}
	parts := z.missing(have, gap)
	total := fetched
	for _, p := range parts {
		total += p.to - p.from
	}
	if total > z.length*9/10 {
		return fetched, errNoGain
	}
	progress(fetched, total)
	if len(parts) == 0 {
		return fetched, nil
	}

	var mu sync.Mutex
	count := func(n int) {
		mu.Lock()
		defer mu.Unlock()
		fetched += int64(n)
		progress(fetched, total)
	}
	// The first request finds the server that has the file; the others go straight there. One part
	// per request: GitHub's file server refuses several (501).
	url, err := part(ctx, f.URL, parts[0], tmp, count)
	if err != nil {
		return fetched, err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	todo := make(chan span)
	var wg sync.WaitGroup
	for range parallel {
		wg.Go(func() {
			for p := range todo {
				if ctx.Err() != nil {
					continue
				}
				if _, err := part(ctx, url, p, tmp, count); err != nil {
					cancel(err)
				}
			}
		})
	}
	for _, p := range parts[1:] {
		todo <- p
	}
	close(todo)
	wg.Wait()
	return fetched, context.Cause(ctx)
}

// part downloads one part into its place and returns the address that served it.
func part(ctx context.Context, url string, p span, tmp *os.File, count func(int)) (string, error) {
	resp, err := get(ctx, url, &p)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	n, err := io.Copy(&counter{io.NewOffsetWriter(tmp, p.from), count}, io.LimitReader(resp.Body, p.to-p.from))
	if err == nil && n != p.to-p.from {
		err = io.ErrUnexpectedEOF
	}
	return resp.Request.URL.String(), err
}

func whole(ctx context.Context, f File, tmp *os.File, progress Progress) (int64, error) {
	if err := tmp.Truncate(0); err != nil {
		return 0, err
	}
	resp, err := get(ctx, f.URL, nil)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var done int64
	count := func(n int) { done += int64(n); progress(done, f.Size) }
	n, err := io.Copy(&counter{io.NewOffsetWriter(tmp, 0), count}, io.LimitReader(resp.Body, f.Size+1))
	return n, err
}

type counter struct {
	w     io.Writer
	count func(int)
}

func (c *counter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.count(n)
	return n, err
}

func get(ctx context.Context, url string, p *span) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	want := http.StatusOK
	if p != nil {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", p.from, p.to-1))
		want = http.StatusPartialContent
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		err = ErrReplaced
	case resp.StatusCode != want:
		err = fmt.Errorf("download: %s", resp.Status)
	case p != nil && !strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-%d/", p.from, p.to-1)):
		err = errors.New("download: the server sent another part")
	}
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp, nil
}
