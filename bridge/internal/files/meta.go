package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jlaffaye/ftp"

	"lanbridge/internal/ftps"
	"lanbridge/internal/threemf"
)

// FileMeta is the metadata response: the parsed 3MF plus the file name.
type FileMeta struct {
	Name string `json:"name"`
	MD5  string `json:"-"` // of the whole file; only known for the internal storage
	threemf.Meta
}

// Meta returns the parsed metadata of a 3MF on the printer. While the file is being fetched into
// the cache it returns ErrFetching; the caller retries.
func (s *Service) Meta(ctx context.Context, st Storage, dir Dir, name string) (FileMeta, error) {
	if st == StorageEMMC {
		return s.metaEMMC(dir, name)
	}
	key, err := s.ensureCached(ctx, st, dir, name)
	if err != nil {
		return FileMeta{}, err
	}
	var m threemf.Meta
	if data, err := s.cache.readMeta(key); err == nil && json.Unmarshal(data, &m) == nil {
		return FileMeta{Name: name, Meta: m}, nil
	}
	f, size, err := s.cache.open(key)
	if err != nil {
		return FileMeta{}, ErrFetching // evicted meanwhile: the next poll refetches
	}
	defer f.Close()
	if m, err = threemf.Parse(f, size, s.limits); err != nil {
		return FileMeta{}, mapParseErr(err)
	}
	return FileMeta{Name: name, Meta: m}, nil
}

// Thumbnail returns the PNG of a 1-based plate.
func (s *Service) Thumbnail(ctx context.Context, st Storage, dir Dir, name string, plate int) ([]byte, error) {
	if plate < 1 {
		return nil, fmt.Errorf("%w: plate numbers start at 1", ErrInvalid)
	}
	if st == StorageEMMC {
		return s.emmcThumbnail(dir, name, plate)
	}
	key, err := s.ensureCached(ctx, st, dir, name)
	if err != nil {
		return nil, err
	}
	f, size, err := s.cache.open(key)
	if err != nil {
		return nil, ErrFetching
	}
	defer f.Close()
	png, err := threemf.Thumbnail(f, size, s.limits, plate, false)
	switch {
	case errors.Is(err, threemf.ErrNoThumbnail):
		return nil, ErrNotFound
	case err != nil:
		return nil, mapParseErr(err)
	}
	return png, nil
}

func mapParseErr(err error) error {
	if errors.Is(err, threemf.ErrNotZip) {
		return ErrUnsupported
	}
	return fmt.Errorf("%w: %v", ErrBadArchive, err)
}

// ensureCached makes sure the 3MF is in the cache and returns its key. On a miss it starts one
// background download and returns ErrFetching until it finishes. A failed download is reported to
// the next polls for a while instead of being retried at once. To keep one client from loading the
// printer, only one fetch runs at a time (others get ErrBusy) and a key the cache evicted a short
// while ago is not fetched again until evictedHold has passed.
func (s *Service) ensureCached(ctx context.Context, st Storage, dir Dir, name string) (string, error) {
	p, err := RemotePath(dir, name)
	if err != nil {
		return "", err
	}
	if Kind(name) != "3mf" {
		return "", fmt.Errorf("%w: not a 3MF file", ErrUnsupported)
	}
	ents, err := s.listDir(ctx, st, dir)
	if err != nil {
		return "", err
	}
	e, err := findFile(ents, name)
	if err != nil {
		return "", err
	}
	key := cacheKey(st, dir, name, int64(e.Size), e.Time, s.generation(st, dir, name))
	if f, _, err := s.cache.open(key); err == nil {
		_ = f.Close()
		return key, nil
	}
	if int64(e.Size) > s.maxFile {
		return "", ErrTooLarge
	}

	recent := s.recentlyEvicted(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.fetches[key]; f != nil {
		switch {
		case f.end.IsZero():
			return "", ErrFetching
		case time.Now().Before(f.end):
			return "", f.err
		}
	}
	if recent {
		return "", fmt.Errorf("%w: file was evicted from the cache recently", ErrBusy)
	}
	if s.fetchRunning {
		return "", fmt.Errorf("%w: another file is being fetched", ErrBusy)
	}
	s.fetches[key] = &fetch{}
	s.fetchRunning = true
	s.bg.Go(func() { s.runFetch(key, p, e) })
	return "", ErrFetching
}

func (s *Service) runFetch(key, remote string, e *ftp.Entry) {
	publish, err := s.download(s.ctx, key, remote, e)
	s.mu.Lock()
	defer s.mu.Unlock()
	// Publishing under s.mu makes the cached result visible in the same step that frees the
	// fetch slot, so a client that sees the result can always start the next fetch.
	if err == nil {
		err = publish()
	}
	s.fetchRunning = false
	if err == nil {
		delete(s.fetches, key)
		return
	}
	err = s.mapErr(err)
	expiry := permanentExpiry
	if errors.Is(err, ErrUnavailable) || errors.Is(err, ErrBusy) || errors.Is(err, ErrNotConfigured) || errors.Is(err, ErrTooSlow) {
		expiry = retryableExpiry
	}
	s.fetches[key] = &fetch{err: err, end: time.Now().Add(expiry)}
	s.pruneFetchesLocked()
}

// pruneFetchesLocked drops expired failure records so the map stays small.
func (s *Service) pruneFetchesLocked() {
	now := time.Now()
	for k, f := range s.fetches {
		if !f.end.IsZero() && now.After(f.end) {
			delete(s.fetches, k)
		}
	}
}

// download copies the file into a cache temp file. The temp file's size is capped at the listed
// size, which is reserved against both the cache cap and the free space first, so concurrent temp
// files can never exceed either.
func (s *Service) download(ctx context.Context, key, remote string, e *ftp.Entry) (publish func() error, err error) {
	size := int64(e.Size)
	releaseDisk, err := s.reserveDisk(size * freeSpaceRatio)
	if err != nil {
		return nil, err
	}
	defer releaseDisk()
	releaseCache, err := s.cache.reserve(size)
	if err != nil {
		return nil, err
	}
	defer releaseCache()

	tmp, err := s.cache.newTemp()
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed into the cache
	defer tmp.Close()

	err = s.guarded(ctx, s.t.fetchTimeout, func(ctx context.Context, c ftps.Client, m *meter) error {
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := tmp.Truncate(0); err != nil {
			return err
		}
		_, err := c.Retr(ctx, remote, &capWriter{w: &meterWriter{w: tmp, m: m}, left: size})
		return err
	})
	if err != nil {
		return nil, err
	}
	info, err := tmp.Stat()
	if err != nil {
		return nil, err
	}
	m, err := threemf.Parse(tmp, info.Size(), s.limits)
	if err != nil {
		return nil, mapParseErr(err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	// The deferred cleanups (temp file removal, reservations) run before publish; the temp file
	// survives because it is renamed into a stable name here first.
	staged := tmp.Name() + ".ready"
	if err := os.Rename(tmp.Name(), staged); err != nil {
		return nil, err
	}
	return func() error {
		defer os.Remove(staged) // no-op once moved into the cache
		if err := s.cache.put(key, staged); err != nil {
			return err
		}
		return s.cache.putMeta(key, data)
	}, nil
}

// capWriter stops a download that exceeds its reserved size, whatever the listing claimed.
type capWriter struct {
	w    io.Writer
	left int64
}

func (c *capWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > c.left {
		return 0, ErrTooLarge
	}
	c.left -= int64(len(p))
	return c.w.Write(p)
}
