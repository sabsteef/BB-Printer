// Package files serves the printer's USB storage over FTPS: listing, streaming download, delete,
// 3MF metadata with a bounded on-disk cache, and a background upload with job status.
package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jlaffaye/ftp"

	"bbprinter/internal/ftps"
	"bbprinter/internal/threemf"
)

const (
	DefaultMaxUploadBytes = 95 << 20  // Cloudflare caps a request body near 100 MB
	DefaultCacheMaxBytes  = 512 << 20 // 3MF cache on disk
	DefaultMaxFetchBytes  = 128 << 20 // per-file cap of the 3MF cache fetch, also at most a quarter of the cache
	maxDownloadBytes      = 1 << 30   // largest file staged for a client download
	maxListEntries        = 2000
	retryableExpiry       = 5 * time.Second
	permanentExpiry       = 5 * time.Minute
)

// Options configure a Service. Pool and DataDir are required.
type Options struct {
	DataDir        string
	Pool           *ftps.Pool
	MaxUploadBytes int64
	CacheMaxBytes  int64
	Limits         threemf.Limits
	// StoragePresent reports whether a USB stick is inserted; known is false when the printer has not said.
	StoragePresent func() (present, known bool)
	// FreeBytes reports the free space of the filesystem holding dir. Defaults to statfs.
	FreeBytes func(dir string) (uint64, error)
	// Printing reports the print job in progress, so its file is never deleted or replaced. Nil means none.
	Printing func() PrintState
	Log      *slog.Logger
	// EMMC is the file tunnel to the printer's internal storage; nil disables eMMC uploads.
	EMMC EMMC
	// EMMCCapable reports whether the printer says it can print from eMMC (print.fun2 bit 0).
	EMMCCapable func() bool
}

// PrintState is what the bridge knows about the running print. Files holds the names the printer
// reports for it (gcode_file, subtask_name); they are compared by stem, ignoring directory and extensions.
type PrintState struct {
	Active bool // gcode_state is RUNNING, PAUSE or PREPARE
	Files  []string
}

// Service is safe for concurrent use.
type Service struct {
	// bg tracks background fetches and transfers so Wait can let them finish (shutdown, tests).
	bg       sync.WaitGroup
	ctx      context.Context
	pool     *ftps.Pool
	cache    *cache
	tmpDir   string
	limits   threemf.Limits
	maxUp    int64
	maxFile  int64 // per-file cap of a cache fetch
	present  func() (bool, bool)
	free     func(string) (uint64, error)
	printing func() PrintState
	log      *slog.Logger
	t        tuning
	emmc     EMMC
	emmcOK   func() bool
	emmcRecs *emmcStore

	slot         chan struct{} // one upload at a time
	downloads    chan struct{} // downloads staged on disk at once
	renameBroken atomic.Bool   // the printer's FTP server refused RNFR/RNTO or the temp name

	mu           sync.Mutex
	jobs         map[string]*job
	order        []string // job ids, oldest first
	fetches      map[string]*fetch
	fetchRunning bool              // at most one cache fetch at a time
	reserved     int64             // disk bytes promised to transfers in flight
	gens         map[string]uint64 // per-file generation, see cacheKey
	genSeq       uint64
	lists        map[Dir]listed

	evMu    sync.Mutex
	evicted map[string]time.Time // cache keys dropped recently
}

type listed struct {
	ents []*ftp.Entry
	at   time.Time
}

type fetch struct {
	err error // nil while running
	end time.Time
}

// New prepares the cache and upload directories, removing leftovers of an earlier run.
// ctx bounds background work.
func New(ctx context.Context, o Options) (*Service, error) {
	if o.DataDir == "" || o.Pool == nil {
		return nil, errors.New("files: data dir and pool are required")
	}
	if o.MaxUploadBytes <= 0 {
		o.MaxUploadBytes = DefaultMaxUploadBytes
	}
	if o.CacheMaxBytes <= 0 {
		o.CacheMaxBytes = DefaultCacheMaxBytes
	}
	if o.StoragePresent == nil {
		o.StoragePresent = func() (bool, bool) { return false, false }
	}
	if o.FreeBytes == nil {
		o.FreeBytes = freeBytes
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	c, err := newCache(filepath.Join(o.DataDir, "cache", "3mf"), o.CacheMaxBytes)
	if err != nil {
		return nil, err
	}
	tmp := filepath.Join(o.DataDir, "tmp", "files")
	if err := os.RemoveAll(tmp); err != nil {
		return nil, fmt.Errorf("clean upload dir: %w", err)
	}
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, fmt.Errorf("create upload dir: %w", err)
	}
	svc := &Service{
		ctx: ctx, pool: o.Pool, cache: c, tmpDir: tmp, limits: o.Limits,
		maxUp: o.MaxUploadBytes, maxFile: min(DefaultMaxFetchBytes, o.CacheMaxBytes/4),
		present: o.StoragePresent, free: o.FreeBytes, printing: o.Printing, log: o.Log, t: defaultTuning(),
		slot: make(chan struct{}, 1), downloads: make(chan struct{}, maxDownloads),
		jobs: map[string]*job{}, fetches: map[string]*fetch{}, evicted: map[string]time.Time{},
		gens: map[string]uint64{}, lists: map[Dir]listed{},
	}
	svc.emmc, svc.emmcOK = o.EMMC, o.EMMCCapable
	if svc.emmcRecs, err = newEMMCStore(filepath.Join(o.DataDir, "emmc"), o.Log); err != nil {
		return nil, err
	}
	// Generations start from the clock so a restart never reuses one a stale cache entry was keyed on.
	svc.genSeq = uint64(time.Now().UnixNano())
	c.onEvict = svc.noteEvicted
	return svc, nil
}

func (s *Service) noteEvicted(key string) {
	s.evMu.Lock()
	defer s.evMu.Unlock()
	now := s.t.now()
	for k, at := range s.evicted {
		if now.Sub(at) > s.t.evictedHold {
			delete(s.evicted, k)
		}
	}
	s.evicted[key] = now
}

func (s *Service) recentlyEvicted(key string) bool {
	s.evMu.Lock()
	defer s.evMu.Unlock()
	at, ok := s.evicted[key]
	return ok && s.t.now().Sub(at) <= s.t.evictedHold
}

func genKey(st Storage, dir Dir, name string) string {
	return string(st) + "/" + string(dir) + "/" + name
}

// generation returns the file's cache generation; it changes whenever the bridge replaces or deletes the file.
func (s *Service) generation(st Storage, dir Dir, name string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g, ok := s.gens[genKey(st, dir, name)]; ok {
		return g
	}
	return 0
}

// changed records that the bridge replaced or deleted a file: its cache key moves on and listings are refetched.
func (s *Service) changed(st Storage, dir Dir, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.genSeq++
	s.gens[genKey(st, dir, name)] = s.genSeq
	clear(s.lists)
}

// reserveDisk promises need bytes of free space on the data volume to one transfer, counting the
// promises of the transfers already running so concurrent temp files cannot overrun the volume.
func (s *Service) reserveDisk(need int64) (release func(), err error) {
	free, ferr := s.free(s.tmpDir)
	if ferr != nil {
		return nil, fmt.Errorf("%w: cannot read free space on the bridge", ErrBusy)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if need < 0 || uint64(s.reserved)+uint64(need) > free {
		return nil, fmt.Errorf("%w: not enough free space on the bridge", ErrBusy)
	}
	s.reserved += need
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			s.reserved -= need
			s.mu.Unlock()
		})
	}, nil
}

// inUse reports whether the printer is printing the file name refers to.
func (s *Service) inUse(name string) bool {
	if s.printing == nil {
		return false
	}
	ps := s.printing()
	if !ps.Active {
		return false
	}
	want := stem(name)
	if want == "" {
		return false
	}
	for _, f := range ps.Files {
		if stem(f) == want {
			return true
		}
	}
	return false
}

// stem reduces a file name or path to a comparable form: base name, lower case, no .3mf/.gcode suffixes.
func stem(n string) string {
	n = strings.ToLower(path.Base(strings.ReplaceAll(n, "\\", "/")))
	for {
		switch {
		case strings.HasSuffix(n, ".3mf"):
			n = strings.TrimSuffix(n, ".3mf")
		case strings.HasSuffix(n, ".gcode"):
			n = strings.TrimSuffix(n, ".gcode")
		default:
			if n == "." || n == "/" {
				return ""
			}
			return n
		}
	}
}

func (s *Service) Enabled() bool         { return true }
func (s *Service) MaxUploadBytes() int64 { return s.maxUp }

// Entry is one file in a listing.
type Entry struct {
	Name      string    `json:"name"`
	Size      uint64    `json:"size"`
	Modified  time.Time `json:"modified"`
	Kind      string    `json:"kind"`
	Printable *bool     `json:"printable"` // nil until the 3MF metadata is cached
}

// Listing is the list response.
type Listing struct {
	Storage   Storage `json:"storage"`
	Dir       Dir     `json:"dir"`
	Files     []Entry `json:"files"`
	FreeBytes *int64  `json:"free_bytes"`
}

// List returns the files of dir. Folders and names a client could not use are left out.
func (s *Service) List(ctx context.Context, st Storage, dir Dir) (Listing, error) {
	if st == StorageEMMC {
		return s.listEMMC(dir), nil
	}
	ents, err := s.listDir(ctx, st, dir)
	if err != nil {
		return Listing{}, err
	}
	out := Listing{Storage: st, Dir: dir, Files: []Entry{}}
	for _, e := range ents {
		if e.Type != ftp.EntryTypeFile || ValidateName(e.Name) != nil {
			continue
		}
		ent := Entry{Name: e.Name, Size: e.Size, Modified: e.Time.UTC(), Kind: Kind(e.Name)}
		if ent.Kind == "3mf" {
			ent.Printable = s.cachedPrintable(st, dir, e)
		}
		out.Files = append(out.Files, ent)
		if len(out.Files) >= maxListEntries {
			break
		}
	}
	slices.SortFunc(out.Files, func(a, b Entry) int {
		return b.Modified.Compare(a.Modified)
	})
	return out, nil
}

func (s *Service) cachedPrintable(st Storage, dir Dir, e *ftp.Entry) *bool {
	data, err := s.cache.readMeta(cacheKey(st, dir, e.Name, int64(e.Size), e.Time, s.generation(st, dir, e.Name)))
	if err != nil {
		return nil
	}
	var m threemf.Meta
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	p := m.Printable()
	return &p
}

// listDir lists one remote directory. A 550 on a sub-directory means it does not exist yet (empty);
// on the root it means the printer has no storage mounted.
func (s *Service) listDir(ctx context.Context, st Storage, dir Dir) ([]*ftp.Entry, error) {
	if st != StorageUSB {
		return nil, fmt.Errorf("%w: unknown storage", ErrInvalid)
	}
	if err := s.checkStorage(); err != nil {
		return nil, err
	}
	if ents, ok := s.cachedList(dir); ok {
		return ents, nil
	}
	var ents []*ftp.Entry
	err := s.pool.Do(ctx, func(c ftps.Client) error {
		var err error
		ents, err = c.List(dirPaths[dir])
		return err
	})
	switch {
	case err == nil:
		s.storeList(dir, ents)
		return ents, nil
	case ftps.IsReply(err, 550) && dir == DirRoot:
		return nil, ErrNoStorage
	case ftps.IsReply(err, 550):
		return nil, nil
	}
	return nil, s.mapErr(err)
}

func (s *Service) cachedList(dir Dir) ([]*ftp.Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.lists[dir]
	if !ok || s.t.now().Sub(l.at) >= s.t.listTTL {
		return nil, false
	}
	return l.ents, true
}

func (s *Service) storeList(dir Dir, ents []*ftp.Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lists[dir] = listed{ents: ents, at: s.t.now()}
}

func (s *Service) checkStorage() error {
	if present, known := s.present(); known && !present {
		return ErrNoStorage
	}
	return nil
}

// mapErr turns pool and FTP errors into package sentinels, logging the cause.
func (s *Service) mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case isKnown(err):
		return err
	case errors.Is(err, ftps.ErrBusy):
		return ErrBusy
	case errors.Is(err, ftps.ErrNotConfigured):
		return ErrNotConfigured
	}
	s.log.Warn("printer storage operation failed", "err", err)
	return ErrUnavailable
}

func findFile(ents []*ftp.Entry, name string) (*ftp.Entry, error) {
	for _, e := range ents {
		if e.Name == name {
			if e.Type != ftp.EntryTypeFile {
				return nil, fmt.Errorf("%w: not a file", ErrInvalid)
			}
			return e, nil
		}
	}
	return nil, ErrNotFound
}

// Download serves a file. The file is first copied from the printer into a private temp file, which
// frees the single FTPS session before any byte goes to the client: a slow HTTP client can only hold
// disk space (bounded by the free-space reservation and maxDownloads), never the session. open is
// called once the file is staged and receives its entry; it returns the writer the content goes to
// (typically after writing response headers).
func (s *Service) Download(ctx context.Context, st Storage, dir Dir, name string, open func(Entry) io.Writer) error {
	p, err := RemotePath(dir, name)
	if err != nil {
		return err
	}
	if st != StorageUSB {
		return fmt.Errorf("%w: unknown storage", ErrInvalid)
	}
	if err := s.checkStorage(); err != nil {
		return err
	}
	select {
	case s.downloads <- struct{}{}:
		defer func() { <-s.downloads }()
	default:
		return fmt.Errorf("%w: too many downloads in progress", ErrBusy)
	}
	tmp, err := os.CreateTemp(s.tmpDir, "dl-*") // 0600
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer discard(tmp)

	var lookupErr error // a lookup miss leaves the session healthy, so it must not fail the pool call
	var entry Entry
	release := func() {}
	defer func() { release() }() // the reservation lasts until the client has been served
	err = s.guarded(ctx, s.t.downloadTimeout, func(ctx context.Context, c ftps.Client, m *meter) error {
		ents, err := c.List(dirPaths[dir])
		if err != nil {
			return err
		}
		e, err := findFile(ents, name)
		if err != nil {
			lookupErr = err
			return nil
		}
		if e.Size > maxDownloadBytes {
			lookupErr = ErrTooLarge
			return nil
		}
		rel, err := s.reserveDisk(int64(e.Size) * freeSpaceRatio)
		if err != nil {
			lookupErr = err
			return nil
		}
		release = rel
		entry = Entry{Name: e.Name, Size: e.Size, Modified: e.Time.UTC(), Kind: Kind(e.Name)}
		n, err := c.Retr(ctx, p, &capWriter{w: &meterWriter{w: tmp, m: m}, left: int64(e.Size)})
		if err == nil && n != int64(e.Size) {
			err = fmt.Errorf("file changed during download: %d of %d bytes", n, e.Size)
		}
		return err
	})
	if lookupErr != nil {
		return lookupErr
	}
	if ftps.IsReply(err, 550) {
		return ErrNotFound
	}
	if err != nil {
		return s.mapErr(err)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("stage download: %w", err)
	}
	_, err = io.Copy(&ctxWriter{ctx: ctx, w: open(entry)}, tmp)
	return err
}

// ctxWriter stops a copy once ctx has ended.
type ctxWriter struct {
	ctx context.Context
	w   io.Writer
}

func (c *ctxWriter) Write(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.w.Write(p)
}

// deletableName is the allow-list of what a client may delete: 3MF and G-code files, and
// timelapse videos in the timelapse directory. Anything else on the stick stays untouchable.
func deletableName(dir Dir, name string) bool {
	switch Kind(name) {
	case "3mf", "gcode":
		return true
	case "mp4", "avi":
		return dir == DirTimelapse
	}
	return false
}

// Delete removes one file. Directories, the model directory, other kinds of files and the file the
// printer is printing are refused.
func (s *Service) Delete(ctx context.Context, st Storage, dir Dir, name string) error {
	p, err := RemotePath(dir, name)
	if err != nil {
		return err
	}
	if !deletable[dir] {
		return fmt.Errorf("%w: files in this directory cannot be deleted", ErrInvalid)
	}
	if !deletableName(dir, name) {
		return fmt.Errorf("%w: this kind of file cannot be deleted", ErrInvalid)
	}
	if st != StorageUSB {
		return fmt.Errorf("%w: unknown storage", ErrInvalid)
	}
	if err := s.checkStorage(); err != nil {
		return err
	}
	if s.inUse(name) {
		return ErrInUse
	}
	var lookupErr error
	err = s.pool.Do(ctx, func(c ftps.Client) error {
		ents, err := c.List(dirPaths[dir])
		if err != nil {
			return err
		}
		if _, err := findFile(ents, name); err != nil {
			lookupErr = err
			return nil
		}
		if s.inUse(name) { // read again: a print may have started while the request waited for the session
			lookupErr = ErrInUse
			return nil
		}
		return c.Delete(p)
	})
	if lookupErr != nil {
		return lookupErr
	}
	if ftps.IsReply(err, 550) {
		return ErrNotFound
	}
	if err == nil {
		s.changed(st, dir, name)
	}
	return s.mapErr(err)
}

func isKnown(err error) bool {
	for _, k := range []error{ErrInvalid, ErrNotFound, ErrExists, ErrTooLarge, ErrUnsupported, ErrNotSliced,
		ErrBadArchive, ErrBusy, ErrNoStorage, ErrNotConfigured, ErrUnavailable, ErrInUse, ErrTooSlow, ErrClientTooSlow} {
		if errors.Is(err, k) {
			return true
		}
	}
	return false
}

// Wait blocks until background fetches and transfers have returned; cancel the service context first.
func (s *Service) Wait() { s.bg.Wait() }
