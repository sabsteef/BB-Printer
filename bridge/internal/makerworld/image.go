package makerworld

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
)

const maxImageBytes = 8 << 20

// Allowed resize widths for the CDN's image processing (x-oss-process); DefaultImageWidth applies when none is asked.
const DefaultImageWidth = 600

var imageWidths = map[int]bool{200: true, 400: true, 600: true, 800: true, 1200: true}

// ValidImageWidth reports whether w is an allowed resize width. 0 means default.
func ValidImageWidth(w int) bool { return w == 0 || imageWidths[w] }

// imageTypes are the formats the proxy passes on. SVG is refused: it can carry script.
var imageTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true, "image/gif": true, "image/avif": true, "image/heic": true, "image/heif": true}

// Image is a proxied picture.
type Image struct {
	Type string
	Data []byte
}

// Image fetches a picture from an allowed image host without credentials. Anything else is refused.
// The picture is resized by the CDN to width w (0 = DefaultImageWidth); the upstream URL is rebuilt here.
func (s *Service) Image(ctx context.Context, raw string, w int) (Image, error) {
	if !ValidImageWidth(w) {
		return Image{}, ErrInvalid
	}
	if w == 0 {
		w = DefaultImageWidth
	}
	if len(raw) == 0 || len(raw) > 2048 {
		return Image{}, ErrInvalid
	}
	u, err := url.Parse(raw)
	if err != nil || s.c.checkIn(u, s.c.imageHosts) != nil || u.Fragment != "" || (u.Port() != "" && u.Port() != "443" && !s.c.insecure) {
		return Image{}, ErrInvalid
	}
	q := u.Query()
	q.Set("x-oss-process", "image/resize,w_"+strconv.Itoa(w))
	u.RawQuery = q.Encode()
	key := "img|" + u.String()
	if v, ok := s.cache.get(key); ok {
		return v.(Image), nil
	}
	ctx = context.WithValue(ctx, hostsKey{}, s.c.imageHosts)
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	resp, err := s.c.send(ctx, http.MethodGet, u.String(), nil, false)
	if err != nil {
		return Image{}, err
	}
	defer resp.Body.Close()
	if err := s.c.statusErr(resp); err != nil {
		return Image{}, err
	}
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !imageTypes[ct] {
		return Image{}, fmt.Errorf("%w: not an image", ErrBadFile)
	}
	if resp.ContentLength > maxImageBytes {
		return Image{}, ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return Image{}, fmt.Errorf("%w: read failed", ErrUpstream)
	}
	if len(data) > maxImageBytes {
		return Image{}, ErrTooLarge
	}
	if !magicMatches(ct, data) {
		return Image{}, fmt.Errorf("%w: not an image", ErrBadFile)
	}
	img := Image{Type: ct, Data: data}
	s.cache.put(key, img, len(data)+256)
	return img, nil
}

// magicMatches checks that the bytes really are the claimed image format.
func magicMatches(ct string, b []byte) bool {
	switch ct {
	case "image/jpeg":
		return len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF
	case "image/png":
		return bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n"))
	case "image/gif":
		return bytes.HasPrefix(b, []byte("GIF87a")) || bytes.HasPrefix(b, []byte("GIF89a"))
	case "image/webp":
		return len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP"
	case "image/heic", "image/heif", "image/avif":
		return len(b) >= 12 && string(b[4:8]) == "ftyp"
	}
	return false
}
