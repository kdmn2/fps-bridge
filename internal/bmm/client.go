// Package bmm is a minimal read-only client for the Boomer Map Manager /api/v1.
package bmm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	Base  string
	Token string
	HTTP  *http.Client
	// OnWait, if set, is told when a request is being retried after a 429, so it can be shown.
	OnWait func(msg string)
}

const (
	maxRetries = 8
	maxWait    = 90 * time.Second
)

var minWait = time.Second // shortest pause before a retry; lowered by tests

// do sends the request, retrying when the server answers 429 (rate limited) after the delay it
// indicates in Retry-After (falling back to exponential backoff). mk builds a fresh request for
// the attempt's context. timeout (0 = none) bounds each attempt including reading the body; the
// caller must call the returned cancel when done with the response. Waiting between attempts
// is not counted against the timeout.
func (c *Client) do(ctx context.Context, timeout time.Duration, mk func(context.Context) (*http.Request, error)) (*http.Response, context.CancelFunc, error) {
	for attempt := 0; ; attempt++ {
		var actx context.Context
		var cancel context.CancelFunc
		if timeout > 0 {
			actx, cancel = context.WithTimeout(ctx, timeout)
		} else {
			actx, cancel = context.WithCancel(ctx)
		}
		req, err := mk(actx)
		if err != nil {
			cancel()
			return nil, nil, err
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			cancel()
			return nil, nil, err
		}
		if resp.StatusCode != http.StatusTooManyRequests || attempt >= maxRetries {
			return resp, cancel, nil
		}
		wait := retryAfter(resp.Header.Get("Retry-After"), attempt)
		io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
		resp.Body.Close()
		cancel()
		if c.OnWait != nil {
			c.OnWait(fmt.Sprintf("Server is rate limiting; waiting %ds before retrying", int((wait+time.Second-1)/time.Second)))
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
}

func retryAfter(h string, attempt int) time.Duration {
	wait := time.Duration(1<<min(attempt, 6)) * time.Second // 1s, 2s, 4s, ...
	if n, err := strconv.ParseFloat(strings.TrimSpace(h), 64); err == nil && n >= 0 {
		wait = time.Duration(n * float64(time.Second))
	} else if t, err := http.ParseTime(h); err == nil {
		wait = time.Until(t)
	}
	return min(max(wait, minWait), maxWait)
}

func New(base, token string) *Client {
	return &Client{Base: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{Timeout: 0}}
}

// APIError is a non-2xx answer from the server.
type APIError struct {
	Status int
	Code   string
	Detail string
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("server answered %d %s: %s", e.Status, e.Code, e.Detail)
	}
	return fmt.Sprintf("server answered %d %s", e.Status, e.Detail)
}

type Collection struct {
	CollectionID string `json:"collectionId"`
	// Family is the game the collection belongs to; servers before 2026-12-19 leave it out
	// ("" = unknown, treated as Doom where a game is needed).
	Family      string   `json:"family,omitempty"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	PackageIDs  []string `json:"packageIds"`
}

type Package struct {
	PackageID       string   `json:"packageId"`
	Family          string   `json:"family"` // game family; empty from older servers, see GameFamily
	Title           string   `json:"title"`
	Authors         []string `json:"authors"`
	Summary         string   `json:"summary"`
	Description     string   `json:"description"`
	Categories      []string `json:"categories"` // taxonomy IDs
	Tags            []string `json:"tags"`       // taxonomy IDs
	Games           []string `json:"games"`
	Ports           []string `json:"ports"`
	LatestReleaseID *string  `json:"latestReleaseId"`
	// BaseGame is the base game the latest release needs (its manifest's iwad.gameId: quake,
	// q2xatrix, duke3d, doom2, ...); empty from older servers or when it names none.
	BaseGame string `json:"baseGame,omitempty"`
	// Version is the package's version as the server's admin sets it ("1.0" unless changed);
	// empty from older servers, which only have release versions.
	Version string `json:"version,omitempty"`
	// PreferredPort is the source port the server's admin chose for the package, as a port key
	// (config.Slug of the port's name); "" for none and from older servers.
	PreferredPort string `json:"preferredPort,omitempty"`
	// Thumbnail is the package's main picture, nil without one.
	Thumbnail *ScreenshotRef `json:"thumbnail,omitempty"`
	Releases  []struct {
		ReleaseID string `json:"releaseId"`
		Version   string `json:"version"`
	} `json:"releases"` // published releases, newest first
}

// ScreenshotRef names one size of a picture (see Client.Screenshot).
type ScreenshotRef struct {
	ScreenshotID string `json:"screenshotId"`
	Variant      string `json:"variant"`
}

type Iwad struct {
	GameID        string   `json:"gameId"`
	Title         string   `json:"title"`
	Commercial    bool     `json:"commercial"`
	TrustedSha256 []string `json:"trustedSha256"`
	FileID        string   `json:"fileId"`
	Size          int64    `json:"size"`
	Sha256        string   `json:"sha256"`
	// Family, BaseDir and IdentFile describe base games of the newer families (servers from
	// before them leave these empty): the base game's folder inside the game's base folder
	// (baseq2, valve) and the file TrustedSha256 refers to (pak0.pak, DUKE3D.GRP).
	Family    string `json:"family,omitempty"`
	BaseDir   string `json:"baseDir,omitempty"`
	IdentFile string `json:"identFile,omitempty"`
}

type LoadEntry struct {
	Position  int    `json:"position"`
	ReleaseID string `json:"releaseId"`
	FileID    string `json:"fileId"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	Size      int64  `json:"size"`
	Sha256    string `json:"sha256"`
	// ArchiveRoot is, for Quake, the folder inside the zip whose contents make up the gamedir
	// ("" = the zip's root). Nil for Doom.
	ArchiveRoot *string `json:"archiveRoot"`
	// InstallDir is, for Quake, the folder of the gamedir the entry's files go into: "maps" for a
	// zip of loose .bsp files; "" (absent) for the gamedir itself.
	InstallDir string `json:"installDir,omitempty"`
}

// Game families a package or manifest can belong to (the server's docs/GAMES.md).
const (
	FamilyDoom     = "doom"
	FamilyQuake    = "quake"
	FamilyQuake2   = "quake2"
	FamilyHalfLife = "halflife"
	FamilyBuild    = "build"
)

// KnownFamilies are the families this bridge can install.
var KnownFamilies = []string{FamilyDoom, FamilyQuake, FamilyQuake2, FamilyHalfLife, FamilyBuild}

// GameFamily normalises a family field: servers from before Quake support send none, which
// means Doom. A family this bridge does not know yields "", so its packages are skipped rather
// than installed as something else.
func GameFamily(f string) string {
	f = strings.ToLower(strings.TrimSpace(f))
	if f == "" {
		return FamilyDoom
	}
	for _, k := range KnownFamilies {
		if f == k {
			return k
		}
	}
	return ""
}

// IsGameDirFamily reports a family whose mods are unpacked into a mod folder.
func IsGameDirFamily(f string) bool {
	return f == FamilyQuake || f == FamilyQuake2 || f == FamilyHalfLife
}

// Layout says how a release installs (servers from before it send none; see GameDir).
type Layout struct {
	Model    string `json:"model"` // "loadorder" or "gamedir"
	GameDir  string `json:"gamedir,omitempty"`
	StartMap string `json:"startMap,omitempty"`
}

// QuakeInfo is the Quake part of a manifest.
type QuakeInfo struct {
	Gamedir  string `json:"gamedir"`
	StartMap string `json:"startMap"` // may be empty
}

type Manifest struct {
	RootReleaseID string      `json:"rootReleaseId"`
	Family        string      `json:"family"` // see GameFamily
	Layout        *Layout     `json:"layout"` // absent from older servers
	Quake         *QuakeInfo  `json:"quake"`  // present only for Quake
	Iwad          *Iwad       `json:"iwad"`   // for gamedir families: the base game
	LoadOrder     []LoadEntry `json:"loadOrder"`
}

// GameDir returns the mod folder a gamedir-family manifest installs into, from the layout block
// or, from older servers, the quake block; nil when there is none.
func (m *Manifest) GameDir() *QuakeInfo {
	if m.Layout != nil && m.Layout.Model == "gamedir" && m.Layout.GameDir != "" {
		return &QuakeInfo{Gamedir: m.Layout.GameDir, StartMap: m.Layout.StartMap}
	}
	return m.Quake
}

func (c *Client) newRequest(ctx context.Context, path string, q url.Values) (*http.Request, error) {
	u := c.Base + "/api/v1" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func apiError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	e := &APIError{Status: resp.StatusCode, Detail: strings.TrimSpace(http.StatusText(resp.StatusCode))}
	var p struct{ Code, Detail string }
	if json.Unmarshal(body, &p) == nil && p.Code != "" {
		e.Code, e.Detail = p.Code, p.Detail
	}
	if resp.StatusCode == http.StatusUnauthorized {
		e.Detail = "token rejected or missing"
	}
	return e
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	resp, cancel, err := c.do(ctx, 60*time.Second, func(ctx context.Context) (*http.Request, error) {
		return c.newRequest(ctx, path, q)
	})
	if err != nil {
		return err
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return apiError(resp)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

// Collections lists every collection with its package IDs.
func (c *Client) Collections(ctx context.Context) ([]Collection, error) {
	for attempt := 0; attempt < 3; attempt++ {
		var all []Collection
		cursor := ""
		stale := false
		for {
			q := url.Values{"limit": {"200"}}
			if cursor != "" {
				q.Set("cursor", cursor)
			}
			var page struct {
				Items      []Collection `json:"items"`
				NextCursor *string      `json:"nextCursor"`
			}
			if err := c.get(ctx, "/collections", q, &page); err != nil {
				if ae, ok := err.(*APIError); ok && ae.Code == "cursor_stale" {
					stale = true
					break
				}
				return nil, err
			}
			all = append(all, page.Items...)
			if page.NextCursor == nil || *page.NextCursor == "" {
				return all, nil
			}
			cursor = *page.NextCursor
		}
		if !stale {
			break
		}
	}
	return nil, fmt.Errorf("catalog kept changing while listing collections; try again")
}

// ReleasedPackageIDs returns the IDs of packages that have at least one published release, i.e.
// the ones that can actually be downloaded, mapped to their family (see GameFamily). A non-empty
// family limits the list to that family; the filter is also applied here, since older servers
// ignore the query parameter.
func (c *Client) ReleasedPackageIDs(ctx context.Context, family string) (map[string]string, error) {
	pkgs, err := c.ReleasedPackages(ctx, family)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(pkgs))
	for id, p := range pkgs {
		out[id] = p.Family
	}
	return out, nil
}

// ReleasedPackage is what the package list tells about one downloadable package.
type ReleasedPackage struct {
	Family   string // see GameFamily
	BaseGame string // "" from older servers
	Title    string
	Picture  *ScreenshotRef // nil without one
}

// ReleasedPackages is ReleasedPackageIDs with each package's base game.
func (c *Client) ReleasedPackages(ctx context.Context, family string) (map[string]ReleasedPackage, error) {
	for attempt := 0; attempt < 3; attempt++ {
		out := map[string]ReleasedPackage{}
		cursor := ""
		stale := false
		for {
			q := url.Values{"limit": {"200"}}
			if family != "" {
				q.Set("family", family)
			}
			if cursor != "" {
				q.Set("cursor", cursor)
			}
			var page struct {
				Items      []Package `json:"items"`
				NextCursor *string   `json:"nextCursor"`
			}
			if err := c.get(ctx, "/packages", q, &page); err != nil {
				if ae, ok := err.(*APIError); ok && ae.Code == "cursor_stale" {
					stale = true
					break
				}
				return nil, err
			}
			for _, p := range page.Items {
				f := GameFamily(p.Family)
				if family != "" && f != family {
					continue
				}
				if p.LatestReleaseID != nil && *p.LatestReleaseID != "" {
					out[p.PackageID] = ReleasedPackage{Family: f, BaseGame: p.BaseGame, Title: p.Title, Picture: p.Thumbnail}
				}
			}
			if page.NextCursor == nil || *page.NextCursor == "" {
				return out, nil
			}
			cursor = *page.NextCursor
		}
		if !stale {
			break
		}
	}
	return nil, fmt.Errorf("catalog kept changing while listing packages; try again")
}

func (c *Client) Package(ctx context.Context, id string) (*Package, error) {
	var p Package
	if err := c.get(ctx, "/packages/"+url.PathEscape(id), nil, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Named is one taxonomy entry.
type Named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Taxonomy maps category, tag, game and port IDs to display names.
type Taxonomy struct {
	Categories []Named `json:"categories"`
	Tags       []Named `json:"tags"`
	Games      []Named `json:"games"`
	Ports      []Named `json:"ports"`
}

// Release is the part of a release's detail the bridge shows to the player.
type Release struct {
	ReleaseID string `json:"releaseId"`
	PackageID string `json:"packageId"`
	Version   string `json:"version"`
	Notes     string `json:"notes"`
}

func (c *Client) Taxonomy(ctx context.Context) (*Taxonomy, error) {
	var t Taxonomy
	if err := c.get(ctx, "/taxonomy", nil, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

func (c *Client) Release(ctx context.Context, id string) (*Release, error) {
	var r Release
	if err := c.get(ctx, "/releases/"+url.PathEscape(id), nil, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *Client) Manifest(ctx context.Context, releaseID string) (*Manifest, error) {
	var m Manifest
	if err := c.get(ctx, "/releases/"+url.PathEscape(releaseID)+"/manifest", nil, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// OpenFile starts a download of fileID at offset; the caller closes the body.
// The returned bool is true when the server honoured the offset (206).
func (c *Client) OpenFile(ctx context.Context, fileID string, offset int64) (io.ReadCloser, bool, error) {
	resp, cancel, err := c.do(ctx, 0, func(ctx context.Context) (*http.Request, error) {
		req, err := c.newRequest(ctx, "/files/"+url.PathEscape(fileID), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Del("Accept")
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		return req, nil
	})
	if err != nil {
		return nil, false, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return &cancelCloser{resp.Body, cancel}, false, nil
	case http.StatusPartialContent:
		return &cancelCloser{resp.Body, cancel}, true, nil
	}
	defer cancel()
	defer resp.Body.Close()
	return nil, false, apiError(resp)
}

// cancelCloser releases the request context when the body is closed.
type cancelCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelCloser) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// BaseGame is a base game the server offers files of (the owner marked it as not sold
// commercially): GET /api/v1/basegames.
type BaseGame struct {
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Family    string `json:"family"`
	BaseDir   string `json:"baseDir"`
	IdentFile string `json:"identFile"`
	// Requires is the game whose IWAD this one needs too (Deathkings: hexen); "" also from servers
	// before 2026-12-31.
	Requires string         `json:"requires"`
	Files    []BaseGameFile `json:"files"`
	// Archives are ZIPs with the game's folder or its music; none from servers before 2026-12-30.
	Archives []BaseGameArchive `json:"archives"`
}

// BaseGameArchive is a ZIP whose contents below Root (letter case ignored) go into InstallDir, a
// folder of the game's install folder ("" = that folder itself).
type BaseGameArchive struct {
	FileID     string   `json:"fileId"`
	Name       string   `json:"name"`
	Size       int64    `json:"size"`
	Sha256     string   `json:"sha256"`
	Root       string   `json:"root"`
	InstallDir string   `json:"installDir"`
	Complete   bool     `json:"complete"` // holds the game's IdentFile
	Music      []string `json:"music"`    // relative to the install folder (id1/music/track02.ogg)
}

// BaseGameFile is one downloadable file of a base game; Path is relative to the game's install
// folder ("id1/pak0.pak").
type BaseGameFile struct {
	FileID string `json:"fileId"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Sha256 string `json:"sha256"`
}

// BaseGames lists the base games whose files the server offers. Servers before 2026-12-19 have no
// such route: nil, no error.
func (c *Client) BaseGames(ctx context.Context) ([]BaseGame, error) {
	var page struct {
		Items []BaseGame `json:"items"`
	}
	if err := c.get(ctx, "/basegames", nil, &page); err != nil {
		if ae, ok := err.(*APIError); ok && ae.Status == 404 {
			return nil, nil
		}
		return nil, err
	}
	return page.Items, nil
}
