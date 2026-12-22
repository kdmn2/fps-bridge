package bmm

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"time"
)

// maxPicture bounds one picture; thumbnails are a few dozen KiB.
const maxPicture = 8 << 20

// Picture downloads one size of a picture (WebP).
func (c *Client) Picture(ctx context.Context, ref ScreenshotRef) ([]byte, error) {
	resp, cancel, err := c.do(ctx, 30*time.Second, func(ctx context.Context) (*http.Request, error) {
		return c.newRequest(ctx, "/screenshots/"+url.PathEscape(ref.ScreenshotID)+"/"+url.PathEscape(ref.Variant), nil)
	})
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxPicture))
}
