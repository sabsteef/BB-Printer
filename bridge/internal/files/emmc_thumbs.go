package files

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"bbprinter/internal/threemf"
)

// The printer cannot list, read or download eMMC model files (notes/2026-11-30-port6000-file-tunnel.md), so the
// plate previews are kept from the upload: <data>/emmc/thumbs/<md5>-<plate>.png, 0600. The md5 comes from the
// upload, never from a user name, so no request can steer the path.
const (
	maxEMMCThumbPlates = 16
	maxEMMCThumbBytes  = 4 << 20
)

var md5Re = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (s *Service) emmcThumbDir() string {
	return filepath.Join(filepath.Dir(s.emmcRecs.path), "thumbs")
}

func emmcThumbName(md5 string, plate int) string { return fmt.Sprintf("%s-%d.png", md5, plate) }

// saveEMMCThumbs stores the previews of every plate of an uploaded file. Failures only cost the preview.
func (s *Service) saveEMMCThumbs(f *os.File, size int64, md5 string, meta threemf.Meta) {
	if !md5Re.MatchString(md5) {
		return
	}
	dir := s.emmcThumbDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		s.log.Warn("could not keep eMMC previews", "err", err)
		return
	}
	for i, p := range meta.Plates {
		if i >= maxEMMCThumbPlates {
			break
		}
		png, err := threemf.Thumbnail(f, size, s.limits, p.Index, false)
		if err != nil {
			continue // a plate without a preview
		}
		if err := os.WriteFile(filepath.Join(dir, emmcThumbName(md5, p.Index)), png, 0o600); err != nil {
			s.log.Warn("could not keep an eMMC preview", "plate", p.Index, "err", err)
		}
	}
	s.pruneEMMCThumbs()
}

// pruneEMMCThumbs removes previews of files that fell off the record.
func (s *Service) pruneEMMCThumbs() {
	keep := map[string]bool{}
	for _, r := range s.emmcRecs.all() {
		keep[r.MD5] = true
	}
	entries, err := os.ReadDir(s.emmcThumbDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		md5, _, ok := strings.Cut(e.Name(), "-")
		if !ok || !keep[md5] {
			_ = os.Remove(filepath.Join(s.emmcThumbDir(), e.Name()))
		}
	}
}

// emmcThumbnail returns a kept preview, ErrNotFound when the file or plate has none.
func (s *Service) emmcThumbnail(dir Dir, name string, plate int) ([]byte, error) {
	if dir != DirRoot {
		return nil, ErrNotFound
	}
	r, ok := s.emmcRecs.get(name)
	if !ok || !md5Re.MatchString(r.MD5) {
		return nil, ErrNotFound
	}
	png, err := readCapped(filepath.Join(s.emmcThumbDir(), emmcThumbName(r.MD5, plate)), maxEMMCThumbBytes)
	if err != nil {
		return nil, ErrNotFound
	}
	return png, nil
}
