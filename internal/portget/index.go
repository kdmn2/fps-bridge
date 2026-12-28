// Package portget offers the source ports built by Compilation Center (github.com/kdmn2/myappimages)
// and downloads them, fetching only what changed since the version that is here.
package portget

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

const repo = "https://github.com/kdmn2/myappimages"

// IndexURL is the list of everything built. GitHub serves a copy up to five minutes old.
var IndexURL = "https://raw.githubusercontent.com/kdmn2/myappimages/main/index.json"

// FilesAt is where every file of the list must be.
var FilesAt = repo + "/releases/download/"

// File is an AppImage in the list.
type File struct {
	Name        string // the program's, without version: "yquake2", "Nugget-Doom"
	Version     string
	Published   time.Time
	Size        int64
	SHA256      string
	URL         string
	ZsyncURL    string // "" when there is none
	ZsyncSHA256 string
}

type index struct {
	Schema int `json:"schema"`
	Apps   []struct {
		ID        string    `json:"id"`
		Version   string    `json:"version"`
		Published time.Time `json:"published"`
		Files     []struct {
			Name   string `json:"name"`
			Kind   string `json:"kind"`
			Size   int64  `json:"size"`
			SHA256 string `json:"sha256"`
			URL    string `json:"url"`
		} `json:"files"`
	} `json:"apps"`
}

var (
	plainName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	hexSum    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

const appImageEnd = "-x86_64.AppImage"

// List fetches the AppImages on offer.
func List(ctx context.Context) ([]File, error) {
	resp, err := get(ctx, IndexURL, nil)
	if err != nil {
		return nil, fmt.Errorf("the list of ports: %w", err)
	}
	defer resp.Body.Close()
	var in index
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&in); err != nil {
		return nil, fmt.Errorf("the list of ports: %w", err)
	}
	if in.Schema != 1 {
		return nil, fmt.Errorf("the list of ports has a newer format (%d); update the bridge", in.Schema)
	}
	var out []File
	for _, a := range in.Apps {
		sums := map[string]string{} // of the .zsync files, by address
		for _, f := range a.Files {
			if f.Kind == "zsync" {
				sums[f.URL] = f.SHA256
			}
		}
		for _, f := range a.Files {
			name, ok := strings.CutSuffix(f.Name, "-"+a.Version+appImageEnd)
			if f.Kind != "appimage" || !ok || !plainName.MatchString(name) || !hexSum.MatchString(f.SHA256) ||
				f.Size <= 0 || f.Size > maxFile || !strings.HasPrefix(f.URL, FilesAt) {
				continue
			}
			of := File{Name: name, Version: a.Version, Published: a.Published, Size: f.Size, SHA256: f.SHA256, URL: f.URL}
			if z := f.URL + ".zsync"; hexSum.MatchString(sums[z]) {
				of.ZsyncURL, of.ZsyncSHA256 = z, sums[z]
			}
			out = append(out, of)
		}
	}
	return out, nil
}
