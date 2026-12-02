package makerworld

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"lanbridge/internal/files"
	"lanbridge/internal/threemf"
)

const (
	importTimeout = 10 * time.Minute
	keptImports   = 10
	maxTitleRunes = 200
)

// Import states.
const (
	StateDownloading = "downloading"
	StateValidating  = "validating"
	StateUploading   = "uploading" // handed to the files service; follow UploadID there
	StateFailed      = "failed"
)

// Uploader is the files service as far as the import needs it.
type Uploader interface {
	MaxUploadBytes() int64
	Upload(ctx context.Context, req files.UploadRequest) (files.UploadResult, error)
}

// Profile is one printable variant (3MF) of a model.
type Profile struct {
	InstanceID int64  `json:"instance_id"`
	ProfileID  int64  `json:"profile_id"`
	Title      string `json:"title"`
	CoverURL   string `json:"cover_url,omitempty"`
}

// Model is a resolved MakerWorld model.
type Model struct {
	ModelID           int64     `json:"model_id"`
	Title             string    `json:"title"`
	CoverURL          string    `json:"cover_url,omitempty"`
	Profiles          []Profile `json:"profiles"`
	SelectedProfileID int64     `json:"selected_profile_id,omitempty"`
}

// ImportJob is a snapshot of one import for the status endpoint.
type ImportJob struct {
	ID        string  `json:"import_id"`
	State     string  `json:"state"`
	BytesDone int64   `json:"bytes_done"`
	UploadID  string  `json:"upload_id,omitempty"`
	Storage   string  `json:"storage,omitempty"` // usb or emmc, set with UploadID
	Name      string  `json:"name,omitempty"`
	Error     *string `json:"error"`
	ErrorCode string  `json:"error_code,omitempty"`
}

type importJob struct {
	mu       sync.Mutex
	snap     ImportJob
	done     atomic.Int64
	finished time.Time
}

// Service resolves and imports MakerWorld models.
type Service struct {
	c         *client
	cache     *cache
	refreshMu sync.Mutex
	pend      *pendingTFA
	tokens    *TokenStore
	up        Uploader
	dir       string
	log       *slog.Logger
	slot      chan struct{}
	mu        sync.Mutex
	jobs      map[string]*importJob
	order     []string
	navs      navList
}

// New builds a Service. dir is the bridge data dir (token and temporary downloads).
func New(dir string, up Uploader, log *slog.Logger) (*Service, error) {
	ts, err := NewTokenStore(dir)
	if err != nil {
		return nil, err
	}
	sweepPartials(dir)
	return newService(dir, up, ts, newClient(ts.Get), log), nil
}

func newService(dir string, up Uploader, ts *TokenStore, c *client, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{c: c, cache: newCache(cacheTTL, cacheMax), pend: newPendingTFA(time.Now), tokens: ts, up: up, dir: dir, log: log, slot: make(chan struct{}, 1), jobs: map[string]*importJob{}}
}

func (s *Service) Enabled() bool { return true }

// TokenSet reports whether a token is stored. The value is never exposed.
func (s *Service) TokenSet() bool { return s.tokens.Get() != "" }

// SetToken stores (or with "" clears) the access token.
func (s *Service) SetToken(tok string) error {
	err := s.tokens.Set(tok)
	s.cache.clear()
	return err
}

type designDTO struct {
	ID        flexID `json:"id"`
	Title     string `json:"title"`
	Cover     string `json:"cover"`
	Instances []struct {
		ID        flexID `json:"id"`
		ProfileID flexID `json:"profileId"`
		Title     string `json:"title"`
		Cover     string `json:"cover"`
	} `json:"instances"`
}

// Resolve fetches a model and its profiles. LIVE: the field names are unofficial and
// unconfirmed against the real service.
func (s *Service) Resolve(ctx context.Context, rawURL string) (Model, error) {
	id, profile, err := ParseModelURL(rawURL)
	if err != nil {
		return Model{}, err
	}
	var d designDTO
	if err := s.call(ctx, "design-service/design/"+strconv.FormatInt(id, 10), "", &d); err != nil {
		return Model{}, err
	}
	m := Model{ModelID: id, Title: cleanTitle(d.Title), CoverURL: s.safeImage(d.Cover), Profiles: []Profile{}}
	for _, in := range d.Instances {
		if in.ID <= 0 {
			continue
		}
		m.Profiles = append(m.Profiles, Profile{InstanceID: int64(in.ID), ProfileID: int64(in.ProfileID), Title: cleanTitle(in.Title), CoverURL: s.safeImage(in.Cover)})
		if profile != 0 && int64(in.ProfileID) == profile {
			m.SelectedProfileID = profile
		}
	}
	if len(m.Profiles) == 0 {
		return Model{}, ErrNotFound
	}
	return m, nil
}

// safeImage passes on an image link only when it is https on an allowed host.
func (s *Service) safeImage(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || s.c.check(u) != nil {
		return ""
	}
	return u.String()
}

func cleanTitle(t string) string {
	var b strings.Builder
	n := 0
	for _, r := range t {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if n++; n > maxTitleRunes {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// StartImport begins downloading a profile in the background. Only one import runs at a time.
func (s *Service) StartImport(instanceID int64) (ImportJob, error) {
	if instanceID <= 0 || instanceID > maxID {
		return ImportJob{}, ErrInvalid
	}
	if s.tokens.Get() == "" {
		return ImportJob{}, ErrNoToken
	}
	select {
	case s.slot <- struct{}{}:
	default:
		return ImportJob{}, ErrBusy
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	j := &importJob{snap: ImportJob{ID: "m_" + hex.EncodeToString(b[:]), State: StateDownloading}}
	s.mu.Lock()
	s.pruneLocked()
	s.jobs[j.snap.ID] = j
	s.order = append(s.order, j.snap.ID)
	s.mu.Unlock()
	go func() {
		defer func() { <-s.slot }()
		s.run(j, instanceID)
	}()
	return s.snapshot(j), nil
}

// ImportStatus returns a snapshot of a known import.
func (s *Service) ImportStatus(id string) (ImportJob, bool) {
	s.mu.Lock()
	j, ok := s.jobs[id]
	s.mu.Unlock()
	if !ok {
		return ImportJob{}, false
	}
	return s.snapshot(j), true
}

func (s *Service) snapshot(j *importJob) ImportJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := j.snap
	out.BytesDone = j.done.Load()
	return out
}

// pruneLocked drops the oldest finished imports once keptImports are held.
func (s *Service) pruneLocked() {
	for len(s.order) >= keptImports {
		old := s.jobs[s.order[0]]
		old.mu.Lock()
		running := old.finished.IsZero()
		old.mu.Unlock()
		if running {
			return
		}
		delete(s.jobs, s.order[0])
		s.order = s.order[1:]
	}
}

func (j *importJob) set(f func(*ImportJob)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f(&j.snap)
}

func (j *importJob) fail(err error) {
	msg, code := errText(err)
	j.set(func(s *ImportJob) { s.State = StateFailed; s.Error = &msg; s.ErrorCode = code })
	j.mu.Lock()
	j.finished = time.Now()
	j.mu.Unlock()
}

type fileResp struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func (s *Service) run(j *importJob, instanceID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), importTimeout)
	defer cancel()
	var fr fileResp
	path := "design-service/instance/" + strconv.FormatInt(instanceID, 10) + "/f3mf"
	if err := s.call(ctx, path, "type=download", &fr); err != nil {
		j.fail(err)
		return
	}
	name := uploadName(fr.Name, instanceID)
	f, err := os.CreateTemp(s.dir, ".mw-*.part")
	if err != nil {
		s.log.Error("makerworld temp file", "err", err)
		j.fail(err)
		return
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	size, err := s.c.downloadTo(ctx, fr.URL, f, s.up.MaxUploadBytes(), j.done.Store)
	if err != nil {
		j.fail(err)
		return
	}
	j.set(func(x *ImportJob) { x.State = StateValidating })
	if size == 0 {
		j.fail(ErrBadFile)
		return
	}
	m, err := threemf.Parse(f, size, threemf.DefaultLimits())
	if err != nil || !m.Printable() {
		j.fail(ErrBadFile)
		return
	}
	if _, err := f.Seek(0, 0); err != nil {
		j.fail(err)
		return
	}
	res, err := s.up.Upload(ctx, files.UploadRequest{Storage: files.StorageUSB, Name: name, Size: size, Body: f})
	if err != nil {
		j.fail(err)
		return
	}
	j.set(func(x *ImportJob) {
		x.State = StateUploading
		x.UploadID = res.Job.ID
		x.Name = res.Job.Name
		x.Storage = string(res.Storage)
	})
	j.mu.Lock()
	j.finished = time.Now()
	j.mu.Unlock()
}

// uploadName turns the service's file name into a name the files service accepts.
func uploadName(raw string, instanceID int64) string {
	raw = filepath.Base(strings.ReplaceAll(raw, "\\", "/"))
	var b strings.Builder
	for _, r := range raw {
		if files.ValidateName("a"+string(r)+"a") == nil {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	n := strings.Trim(b.String(), ". _")
	if !strings.HasSuffix(strings.ToLower(n), ".3mf") {
		n = strings.TrimSuffix(n, ".") + ".3mf"
	}
	if len(n) > 120 {
		n = "makerworld-" + strconv.FormatInt(instanceID, 10) + ".3mf"
	}
	if len(n) <= len(".3mf") || files.ValidateUploadName(n) != nil {
		n = "makerworld-" + strconv.FormatInt(instanceID, 10) + ".3mf"
	}
	return n
}

// sweepPartials removes downloads a crash left behind.
func sweepPartials(dir string) {
	old, _ := filepath.Glob(filepath.Join(dir, ".mw-*.part"))
	for _, f := range old {
		_ = os.Remove(f)
	}
}
