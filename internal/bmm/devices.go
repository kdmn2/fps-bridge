package bmm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Devices and plays: the server's docs/SAVES_API.md §3.6–3.8. Servers from before them answer 404,
// which these methods report as ErrNoDevices.

// ErrNoDevices means the server does not know devices yet.
var ErrNoDevices = errors.New("the server does not take device reports yet")

// SentPackage is a package the server's admin sent to this device.
type SentPackage struct {
	PackageID string `json:"packageId"`
	Title     string `json:"title"`
}

// PlayReport is one game played on this device.
type PlayReport struct {
	ID        string `json:"id"`
	Family    string `json:"family"`
	PackageID string `json:"packageId"`
	ReleaseID string `json:"releaseId,omitempty"`
	Port      string `json:"port"`
	StartedAt string `json:"startedAt"`
	Seconds   int    `json:"seconds"`
	Failed    bool   `json:"failed"`
	Detail    string `json:"detail,omitempty"`
}

// PlayTotal is a package's play time over every device.
type PlayTotal struct {
	PackageID    string    `json:"packageId"`
	Family       string    `json:"family"`
	Plays        int       `json:"plays"`
	Seconds      int       `json:"seconds"`
	LastPlayedAt time.Time `json:"lastPlayedAt"`
	LastDeviceID string    `json:"lastDeviceId"`
	LastFailed   bool      `json:"lastFailed"`
}

func (c *SavesClient) call(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	resp, err := c.do(ctx, method, c.Base+"/saves/v1/"+path, body, map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrNoDevices
	case resp.StatusCode/100 != 2:
		return savesError(resp)
	case out == nil:
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

// CheckIn tells the server this device is there and returns the packages sent to it.
func (c *SavesClient) CheckIn(ctx context.Context, device, version string) ([]SentPackage, error) {
	var out struct{ Installs []SentPackage }
	err := c.call(ctx, http.MethodPut, "devices/"+url.PathEscape(device), map[string]string{"bridgeVersion": version}, &out)
	return out.Installs, err
}

// Installed tells the server a sent package is on this device.
func (c *SavesClient) Installed(ctx context.Context, device, packageID string) error {
	return c.call(ctx, http.MethodDelete, "devices/"+url.PathEscape(device)+"/installs/"+url.PathEscape(packageID), nil, nil)
}

// ReportPlays sends games played; sending one again is harmless.
func (c *SavesClient) ReportPlays(ctx context.Context, device string, plays []PlayReport) error {
	return c.call(ctx, http.MethodPost, "devices/"+url.PathEscape(device)+"/plays", map[string]any{"plays": plays}, nil)
}

// PlayTotals returns the play time of every package on any device.
func (c *SavesClient) PlayTotals(ctx context.Context) ([]PlayTotal, error) {
	var out struct{ Items []PlayTotal }
	err := c.call(ctx, http.MethodGet, "plays", nil, &out)
	return out.Items, err
}
