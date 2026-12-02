package camera

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Snapshot fetches one JPEG frame from go2rtc. It reads at most max+1 bytes, so a caller can tell
// that a frame was too large without holding it.
func Snapshot(ctx context.Context, base *url.URL, max int64) ([]byte, error) {
	target, ok := targetFor(base, &url.URL{Path: Prefix + "frame.jpeg"})
	if !ok {
		return nil, errors.New("camera: no frame route")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("camera: frame request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("camera: frame request answered HTTP %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/jpeg") {
		return nil, errors.New("camera: frame is not a JPEG")
	}
	return io.ReadAll(io.LimitReader(resp.Body, max+1))
}
