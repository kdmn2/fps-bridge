// Package update checks GitHub Releases for a newer fps-bridge and replaces the running binary.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fps-bridge/internal/fsutil"
)

// Version is the running build's version ("v1.2.3"); set at build time with
// -ldflags "-X fps-bridge/internal/update.Version=v1.2.3". "dev" disables update checks.
var Version = "dev"

const (
	// AssetName is the release asset holding the Linux x86-64 binary.
	AssetName = "fps-bridge-linux-amd64"
	// AppImageAssetName is the release asset holding the same build as an AppImage.
	AppImageAssetName = "fps-bridge-x86_64.AppImage"
	// fileURL is latest.json of the latest release (written by scripts/release.sh). Unlike the API
	// it does not count towards GitHub's limit of 60 requests an hour for everyone behind the same
	// address, which other programs at home can use up.
	fileURL = "https://github.com/kdmn2/fps-bridge/releases/latest/download/latest.json"
	apiURL  = "https://api.github.com/repos/kdmn2/fps-bridge/releases/latest"
)

// appImagePath is the AppImage file this process was started from ("" when run as a plain binary).
// Inside an AppImage the executable sits on a read-only mount, so updates replace the file itself.
func appImagePath() string {
	p := os.Getenv("APPIMAGE")
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	return p
}

// assetName is the release asset this running copy updates itself from.
func assetName() string {
	if appImagePath() != "" {
		return AppImageAssetName
	}
	return AssetName
}

// target is the file an update replaces.
func target() (string, error) {
	if p := appImagePath(); p != "" {
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// Release describes a published version newer than the running one.
type Release struct {
	Tag    string
	URL    string // download URL of the binary
	SHA256 string // hex digest to verify the download against
	Size   int64
}

type ghRelease struct {
	Tag    string `json:"tag_name"`
	Draft  bool   `json:"draft"`
	Pre    bool   `json:"prerelease"`
	Assets []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"` // "sha256:<hex>"
	} `json:"assets"`
}

// Check returns the latest release if it is newer than current, or nil if not.
func Check(ctx context.Context, current string) (*Release, error) {
	return check(ctx, http.DefaultClient, fileURL, apiURL, current)
}

// check asks for latest.json, and the API when that fails (a release without one). Both have the
// API's form.
func check(ctx context.Context, hc *http.Client, file, api, current string) (*Release, error) {
	rel, err := checkAt(ctx, hc, file, current)
	if err == nil {
		return rel, nil
	}
	return checkAt(ctx, hc, api, current)
}

func checkAt(ctx context.Context, hc *http.Client, url, current string) (*Release, error) {
	if _, ok := parse(current); !ok {
		return nil, nil // dev build
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0" {
		msg := "GitHub answers no more requests from your connection for now"
		if at, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			msg += "; try again after " + time.Unix(at, 0).Format("15:04")
		}
		return nil, errors.New(msg)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var r ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return nil, err
	}
	if r.Draft || r.Pre || !newer(r.Tag, current) {
		return nil, nil
	}
	for _, a := range r.Assets {
		if a.Name != assetName() {
			continue
		}
		sum := strings.TrimPrefix(a.Digest, "sha256:")
		if len(sum) != 64 {
			return nil, errors.New("update check: release asset has no sha256 digest")
		}
		return &Release{Tag: r.Tag, URL: a.URL, SHA256: strings.ToLower(sum), Size: a.Size}, nil
	}
	return nil, nil
}

// Apply downloads rel, verifies it and atomically replaces the running executable.
// progress (may be nil) receives bytes downloaded so far.
func Apply(ctx context.Context, rel *Release, progress func(int64)) error {
	exe, err := target()
	if err != nil {
		return err
	}
	return apply(ctx, http.DefaultClient, rel, exe, progress)
}

func apply(ctx context.Context, hc *http.Client, rel *Release, exe string, progress func(int64)) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, rel.URL, nil)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download: %s", resp.Status)
	}
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".fps-bridge-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	h := sha256.New()
	var n int64
	buf := make([]byte, 64<<10)
	for {
		k, rerr := resp.Body.Read(buf)
		if k > 0 {
			h.Write(buf[:k])
			if _, err := tmp.Write(buf[:k]); err != nil {
				tmp.Close()
				return err
			}
			n += int64(k)
			if progress != nil {
				progress(n)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			tmp.Close()
			return rerr
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != rel.SHA256 {
		return fmt.Errorf("download corrupt: sha256 %s, expected %s", got, rel.SHA256)
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), exe) // atomic; the running process keeps its old inode
}

// Restart replaces the current process with the (updated) executable and the same arguments.
func Restart() error {
	if p := appImagePath(); p != "" {
		return fsutil.Replace(p, append([]string{p}, os.Args[1:]...), os.Environ())
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return fsutil.Replace(exe, os.Args, os.Environ())
}

// newer reports whether tag is a higher version than current.
func newer(tag, current string) bool {
	a, ok1 := parse(tag)
	b, ok2 := parse(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func parse(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
