// Package makerworld resolves a MakerWorld model link and imports one of its 3MF profiles into the
// printer's storage. It uses unofficial endpoints (see notes/2026-11-30-makerworld-import.md).
package makerworld

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Errors the API layer maps to stable codes.
var (
	ErrBadURL        = errors.New("makerworld: not a MakerWorld model link")
	ErrNoToken       = errors.New("makerworld: no access token set")
	ErrTokenRejected = errors.New("makerworld: access token rejected")
	ErrNotFound      = errors.New("makerworld: not found")
	ErrUpstream      = errors.New("makerworld: service unavailable")
	ErrRateLimited   = errors.New("makerworld: rate limited by upstream")
	ErrBusy          = errors.New("makerworld: an import is already running")
	ErrTooLarge      = errors.New("makerworld: file too large")
	ErrBadFile       = errors.New("makerworld: downloaded file is not a usable 3MF")
	ErrInvalid       = errors.New("makerworld: invalid request")
)

const maxID = 1 << 40

var (
	pageHosts   = map[string]bool{"makerworld.com": true, "www.makerworld.com": true}
	modelSeg    = regexp.MustCompile(`^(\d{1,15})(?:-.*)?$`)
	profileFrag = regexp.MustCompile(`^profileId-(\d{1,15})$`)
)

// ParseModelURL extracts the model id and, when the link carries "#profileId-N", the profile id
// (0 when absent). Only https links on makerworld.com are accepted.
func ParseModelURL(raw string) (modelID, profileID int64, err error) {
	if len(raw) > 2048 {
		return 0, 0, ErrBadURL
	}
	u, perr := url.Parse(strings.TrimSpace(raw))
	if perr != nil || u.Scheme != "https" || u.User != nil || !pageHosts[strings.ToLower(u.Hostname())] || (u.Port() != "" && u.Port() != "443") {
		return 0, 0, ErrBadURL
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i, s := range segs {
		if s != "models" || i+1 >= len(segs) {
			continue
		}
		m := modelSeg.FindStringSubmatch(segs[i+1])
		if m == nil {
			break
		}
		id, _ := strconv.ParseInt(m[1], 10, 64)
		if id <= 0 || id > maxID {
			break
		}
		if f := profileFrag.FindStringSubmatch(u.Fragment); f != nil {
			profileID, _ = strconv.ParseInt(f[1], 10, 64)
		}
		return id, profileID, nil
	}
	return 0, 0, fmt.Errorf("%w", ErrBadURL)
}
