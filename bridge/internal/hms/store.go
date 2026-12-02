package hms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultServiceURL = "https://e.bambulab.com"
	maxPackageBytes   = 64 << 20
	refreshInterval   = 24 * time.Hour
	packageZipName    = "devicehms.zip"
	versionFileName   = "devicehms.version"
)

// Store keeps the newest text package on disk and in memory.
type Store struct {
	dir        string
	serviceURL string
	client     *http.Client
	log        *slog.Logger
	// allowedHost limits where the package may be downloaded from (the metadata names the URL).
	allowedHost func(host string) bool

	mu  sync.RWMutex
	cat *Catalog
}

func NewStore(dir string, log *slog.Logger) *Store {
	return &Store{
		dir:        dir,
		serviceURL: DefaultServiceURL,
		client:     &http.Client{Timeout: 2 * time.Minute},
		log:        log,
		allowedHost: func(host string) bool {
			return strings.HasSuffix(host, ".bblmw.com") || strings.HasSuffix(host, ".bambulab.com")
		},
	}
}

// Text looks up a message text; it returns "" while no package is loaded.
func (s *Store) Text(model string, kind Kind, lang, ecode string) string {
	if cat := s.Catalog(); cat != nil {
		return cat.Text(model, kind, lang, ecode)
	}
	return ""
}

// Catalog returns the loaded package, or nil before the first successful load.
func (s *Store) Catalog() *Catalog {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cat
}

// Run loads the cached package, then refreshes now and once a day until ctx ends.
func (s *Store) Run(ctx context.Context) {
	if err := s.loadCached(); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.log.Warn("hms: cached package unusable", "err", err)
	}
	for {
		if err := s.Refresh(ctx); err != nil {
			s.log.Warn("hms: refresh failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(refreshInterval):
		}
	}
}

func (s *Store) loadCached() error {
	data, err := os.ReadFile(filepath.Join(s.dir, packageZipName))
	if err != nil {
		return err
	}
	version, _ := os.ReadFile(filepath.Join(s.dir, versionFileName))
	cat, err := Open(data, strings.TrimSpace(string(version)))
	if err != nil {
		return err
	}
	s.swap(cat)
	return nil
}

type packageInfo struct {
	Result  int    `json:"result"`
	Version int64  `json:"version"`
	URL     string `json:"url"`
}

// Refresh downloads the package when the service offers a newer version.
func (s *Store) Refresh(ctx context.Context) error {
	info, err := s.fetchInfo(ctx)
	if err != nil {
		return err
	}
	version := strconv.FormatInt(info.Version, 10)
	if cur := s.Catalog(); cur != nil && cur.Version() >= version {
		return nil
	}
	data, err := s.download(ctx, info.URL)
	if err != nil {
		return err
	}
	cat, err := Open(data, version)
	if err != nil {
		return err
	}
	if err := s.persist(data, version); err != nil {
		return err
	}
	s.swap(cat)
	s.log.Info("hms: text package updated", "version", version)
	return nil
}

func (s *Store) fetchInfo(ctx context.Context) (packageInfo, error) {
	var info packageInfo
	body, err := s.get(ctx, s.serviceURL+"/GetTextPackage.php", 1<<16)
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(body, &info); err != nil || info.Result != 0 || info.URL == "" {
		return info, errors.New("hms: unexpected package info")
	}
	return info, nil
}

func (s *Store) download(ctx context.Context, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !s.allowedHost(u.Hostname()) {
		return nil, fmt.Errorf("hms: refusing package URL host %q", u.Hostname())
	}
	return s.get(ctx, u.String(), maxPackageBytes)
}

func (s *Store) get(ctx context.Context, target string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("hms: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hms: %s returned %d", req.URL.Path, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("hms: read body: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, errors.New("hms: response too large")
	}
	return data, nil
}

func (s *Store) persist(data []byte, version string) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("hms: %w", err)
	}
	for name, content := range map[string][]byte{packageZipName: data, versionFileName: []byte(version + "\n")} {
		tmp, err := os.CreateTemp(s.dir, "."+name+"-*")
		if err != nil {
			return fmt.Errorf("hms: %w", err)
		}
		_, werr := tmp.Write(content)
		cerr := tmp.Close()
		if werr != nil || cerr != nil {
			os.Remove(tmp.Name())
			return fmt.Errorf("hms: write %s failed", name)
		}
		if err := os.Rename(tmp.Name(), filepath.Join(s.dir, name)); err != nil {
			os.Remove(tmp.Name())
			return fmt.Errorf("hms: %w", err)
		}
	}
	return nil
}

func (s *Store) swap(cat *Catalog) {
	s.mu.Lock()
	s.cat = cat
	s.mu.Unlock()
}
