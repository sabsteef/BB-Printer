package slicejob

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"bbprinter/internal/files"
	"bbprinter/internal/sliceproto"
	"bbprinter/internal/threemf"
)

// Job states, in order.
const (
	StateQueued     = "queued"
	StateFetching   = "fetching"
	StatePreparing  = "preparing"
	StateSlicing    = "slicing"
	StateValidating = "validating"
	StateUploading  = "uploading"
	StateDone       = "done"
	StateFailed     = "failed"
	StateCanceled   = "canceled"
)

const (
	defaultJobTimeout = 15 * time.Minute
	defaultStale      = 30 * time.Second
	defaultPoll       = 500 * time.Millisecond
	defaultDiskCap    = 2 << 30
	keptJobs          = 10
	jobRetention      = 30 * time.Minute
	cancelWait        = 15 * time.Second
	minFreeAfter      = 256 << 20
)

// Source fetches the raw 3MF of a MakerWorld instance (makerworld.Service).
type Source interface {
	TokenSet() bool
	FetchRaw(ctx context.Context, instanceID int64, w io.Writer, max int64, progress func(int64)) (int64, error)
}

// Uploader is the files service as far as the slicer needs it.
type Uploader interface {
	MaxUploadBytes() int64
	Upload(ctx context.Context, req files.UploadRequest) (files.UploadResult, error)
	// UploadStatus reports a running upload; the slice is done only once its file is on the printer.
	UploadStatus(id string) (files.Job, bool)
}

// Options configure a Service. Dir is the volume shared with the slicer, WorkDir the bridge's private scratch
// space (never shared).
type Options struct {
	Dir        string
	WorkDir    string
	Source     Source
	Up         Uploader
	Limits     threemf.Limits
	Log        *slog.Logger
	Now        func() time.Time
	Poll       time.Duration
	JobTimeout time.Duration
	StaleAfter time.Duration
	DiskCap    int64
	// PrinterState returns the latest printer report (print.device.nozzle.info). When set, a slice is made for
	// the mounted nozzle flow types and refused when they are unknown; nil leaves the preset's flow type.
	PrinterState func() map[string]any
	// Free reports free bytes of a path; tests replace it.
	Free func(string) (uint64, error)
}

// Service runs slice jobs one at a time.
type Service struct {
	o      Options
	log    *slog.Logger
	limits threemf.Limits

	mu     sync.Mutex
	jobs   map[string]*job
	order  []string
	active *job
	inputs map[string]Input

	diskMu   sync.Mutex // guards reserved and serialises the disk check
	reserved int64      // bytes promised to uploads still in flight

	keysMu sync.Mutex
	keys   map[string]keyEntry

	// prep serialises geometry work (extraction and validation of an upload or a download): the bridge has
	// 128 MB of memory, one at a time.
	prep chan struct{}

	mfMu    sync.Mutex
	mfMod   time.Time
	mfSize  int64
	mfCache sliceproto.Manifest
}

// New prepares the directories and sweeps leftovers of a previous run: every job directory on the shared volume
// is cancelled and removed, and the private scratch space is emptied.
func New(o Options) (*Service, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Poll <= 0 {
		o.Poll = defaultPoll
	}
	if o.JobTimeout <= 0 {
		o.JobTimeout = defaultJobTimeout
	}
	if o.StaleAfter <= 0 {
		o.StaleAfter = defaultStale
	}
	if o.DiskCap <= 0 {
		o.DiskCap = defaultDiskCap
	}
	if o.Free == nil {
		o.Free = freeBytes
	}
	s := &Service{o: o, log: o.Log, limits: o.Limits, jobs: map[string]*job{}, inputs: map[string]Input{}, keys: map[string]keyEntry{}, prep: make(chan struct{}, 1)}
	if err := os.MkdirAll(o.WorkDir, 0o700); err != nil {
		return nil, err
	}
	s.sweep()
	for _, d := range []string{s.tmpDir(), s.inputDir()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Service) Enabled() bool { return true }

func (s *Service) now() time.Time   { return s.o.Now() }
func (s *Service) tmpDir() string   { return filepath.Join(s.o.WorkDir, "tmp") }
func (s *Service) inputDir() string { return filepath.Join(s.o.WorkDir, "inputs") }

func (s *Service) sweep() {
	if ids, err := sliceproto.ListJobs(s.o.Dir); err == nil {
		for _, id := range ids {
			_ = sliceproto.RequestCancel(sliceproto.JobDir(s.o.Dir, id))
			_ = sliceproto.RemoveJob(s.o.Dir, id)
		}
	}
	ents, _ := os.ReadDir(s.o.WorkDir)
	for _, e := range ents {
		_ = os.RemoveAll(filepath.Join(s.o.WorkDir, e.Name()))
	}
}

// checkDisk refuses new work when the shared and private areas together would pass the cap or the filesystem
// would run low.
func (s *Service) checkDisk(extra int64) *Error {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	return s.checkDiskLocked(extra)
}

// reserveDisk checks extra bytes against the cap on top of every reservation still in flight, then holds them
// until release runs, so concurrent uploads cannot each pass the check on the same free space.
func (s *Service) reserveDisk(extra int64) (release func(), e *Error) {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	if e := s.checkDiskLocked(extra); e != nil {
		return nil, e
	}
	s.reserved += extra
	var once sync.Once
	return func() {
		once.Do(func() {
			s.diskMu.Lock()
			s.reserved -= extra
			s.diskMu.Unlock()
		})
	}, nil
}

func (s *Service) checkDiskLocked(extra int64) *Error {
	extra += s.reserved
	shared, err1 := dirUsage(s.o.Dir)
	private, err2 := dirUsage(s.o.WorkDir)
	if err1 != nil || err2 != nil {
		return fail(CodeDiskFull, "the slicer storage cannot be measured")
	}
	if shared+private+extra > s.o.DiskCap {
		return fail(CodeDiskFull, "the slicer storage is full")
	}
	for _, p := range []string{s.o.Dir, s.o.WorkDir} {
		if free, err := s.o.Free(p); err == nil && free < uint64(extra)+minFreeAfter {
			return fail(CodeDiskFull, "the NAS is low on disk space")
		}
	}
	return nil
}

// manifest returns the manifest the watcher published, cached by modification time.
func (s *Service) manifest() (sliceproto.Manifest, bool) {
	fi, err := os.Lstat(filepath.Join(s.o.Dir, sliceproto.FileManifest))
	if err != nil || !fi.Mode().IsRegular() {
		return sliceproto.Manifest{}, false
	}
	s.mfMu.Lock()
	defer s.mfMu.Unlock()
	if fi.ModTime().Equal(s.mfMod) && fi.Size() == s.mfSize {
		return s.mfCache, true
	}
	raw, err := sliceproto.ReadFile(s.o.Dir, sliceproto.FileManifest, sliceproto.MaxManifestBytes)
	if err != nil {
		return sliceproto.Manifest{}, false
	}
	var m sliceproto.Manifest
	if sliceproto.DecodeStrict(raw, sliceproto.MaxManifestBytes, &m) != nil || m.Validate() != nil {
		return sliceproto.Manifest{}, false
	}
	s.mfMod, s.mfSize, s.mfCache = fi.ModTime(), fi.Size(), m
	return m, true
}

// watcher returns the watcher's heartbeat and whether it is fresh.
func (s *Service) watcher() (sliceproto.WatcherStatus, bool) {
	raw, err := sliceproto.ReadFile(s.o.Dir, sliceproto.FileWatcher, sliceproto.MaxWatcherBytes)
	if err != nil {
		return sliceproto.WatcherStatus{}, false
	}
	var w sliceproto.WatcherStatus
	if sliceproto.DecodeStrict(raw, sliceproto.MaxWatcherBytes, &w) != nil || w.Version != sliceproto.Version {
		return sliceproto.WatcherStatus{}, false
	}
	return w, s.now().Sub(time.Unix(w.UpdatedUnix, 0)) <= s.o.StaleAfter
}

// Presets lists what the app may choose from: the manifest through the allow-list. A missing manifest or a
// silent watcher yields an empty, unavailable view rather than an error.
func (s *Service) Presets() View {
	w, fresh := s.watcher()
	m, ok := s.manifest()
	if !ok {
		return Catalog{}.BuildView()
	}
	v := Filter(m).BuildView()
	v.Engines = append(v.Engines, w.Engines...)
	v.Available = fresh && len(w.Engines) > 0
	return v
}

// Snapshot is the status document of a job.
type Snapshot struct {
	SliceID  string  `json:"slice_id"`
	State    string  `json:"state"`
	Stage    string  `json:"stage,omitempty"`
	ElapsedS int     `json:"elapsed_s"`
	Engine   string  `json:"engine,omitempty"`
	Result   *Result `json:"result,omitempty"`
	Error    *Error  `json:"error,omitempty"`
}

// Result is a finished job's outcome: the upload to follow on the files service.
type Result struct {
	UploadID string `json:"upload_id"`
	Name     string `json:"name"`
	// Storage is where the file was uploaded (usb or emmc); the print start must name it.
	Storage   string `json:"storage"`
	Size      int64  `json:"size"`
	Extruders []int  `json:"extruders"` // printjob extruder per filament, -1 unknown
	FellBack  bool   `json:"fell_back,omitempty"`
}

type job struct {
	mu       sync.Mutex
	id       string
	state    string
	stage    string
	engine   string
	started  time.Time
	finished time.Time
	result   *Result
	err      *Error
	cancel   context.CancelFunc
	userStop bool
}

func (j *job) set(state, stage string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.finished.IsZero() {
		j.state, j.stage = state, stage
	}
}

func (s *Service) snapshot(j *job) Snapshot {
	j.mu.Lock()
	defer j.mu.Unlock()
	end := s.now()
	if !j.finished.IsZero() {
		end = j.finished
	}
	return Snapshot{SliceID: j.id, State: j.state, Stage: j.stage, ElapsedS: int(end.Sub(j.started).Seconds()), Engine: j.engine, Result: j.result, Error: j.err}
}

// Status returns a snapshot of a known job.
func (s *Service) Status(id string) (Snapshot, bool) {
	s.mu.Lock()
	j, ok := s.jobs[id]
	s.mu.Unlock()
	if !ok {
		return Snapshot{}, false
	}
	return s.snapshot(j), true
}

// Cancel asks a running job to stop and returns its snapshot. A finished job is returned unchanged.
func (s *Service) Cancel(id string) (Snapshot, bool) {
	s.mu.Lock()
	j, ok := s.jobs[id]
	s.mu.Unlock()
	if !ok {
		return Snapshot{}, false
	}
	j.mu.Lock()
	if j.finished.IsZero() {
		j.userStop = true
		if j.cancel != nil {
			j.cancel()
		}
	}
	j.mu.Unlock()
	return s.snapshot(j), true
}

// Wait blocks until the job has finished (tests and shutdown).
func (s *Service) Wait(id string, d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if sn, ok := s.Status(id); ok && (sn.State == StateDone || sn.State == StateFailed || sn.State == StateCanceled) {
			return true
		}
	}
	return false
}

// Tray names the AMS slot the user picked for a filament.
type Tray struct {
	AMSID  int `json:"ams_id"`
	SlotID int `json:"slot_id"`
}

// FilamentChoice assigns a filament preset and a spool to one filament of the model (Index is 1-based).
type FilamentChoice struct {
	Index    int    `json:"index"`
	PresetID string `json:"preset_id"`
	Tray     Tray   `json:"tray"`
}

// SourceRef says where the model comes from.
type SourceRef struct {
	Type       string `json:"type"` // "makerworld" or "input"
	InstanceID int64  `json:"instance_id,omitempty"`
	InputID    string `json:"input_id,omitempty"`
}

// StartRequest is POST /api/v1/slices.
type StartRequest struct {
	Source    SourceRef        `json:"source"`
	Plate     int              `json:"plate"`
	ProcessID string           `json:"process_id"`
	BedType   string           `json:"bed_type"`
	Filaments []FilamentChoice `json:"filaments"`
	Title     string           `json:"title,omitempty"`
	// Support asks the slicer to generate support; the presets themselves have it off.
	Support bool `json:"support,omitempty"`
}

// plan is a validated StartRequest with resolved presets.
type plan struct {
	req       StartRequest
	machine   sliceproto.Preset
	process   sliceproto.Preset
	filaments []sliceproto.Preset // by filament number - 1
	avail     []string
	input     Input  // set for source "input"
	used      []bool // per filament: used on the chosen plate; nil = all
	title     string
	// volumeTypes is nozzle_volume_type in slicer extruder order, from the mounted nozzles; nil = not requested.
	volumeTypes []string
}

// StartKeyed starts a job under an Idempotency-Key: the same key and body returns the existing job.
func (s *Service) StartKeyed(key string, body []byte, req StartRequest) (snap Snapshot, replay bool, err *Error) {
	h := sha256.Sum256(body)
	s.keysMu.Lock()
	defer s.keysMu.Unlock()
	now := s.now()
	for k, e := range s.keys {
		if now.Sub(e.at) > keyTTL {
			delete(s.keys, k)
		}
	}
	if e, ok := s.keys[key]; ok {
		if e.hash != h {
			return Snapshot{}, false, fail("conflict", "this Idempotency-Key was used for another request")
		}
		if sn, ok := s.Status(e.id); ok {
			return sn, true, nil
		}
		return Snapshot{SliceID: e.id, State: StateFailed, Error: fail(CodeNotFound, "the job is gone")}, true, nil
	}
	if len(s.keys) >= maxKeys {
		return Snapshot{}, false, fail("rate_limited", "too many recent slice requests")
	}
	snap, err = s.Start(req)
	if err == nil {
		s.keys[key] = keyEntry{hash: h, id: snap.SliceID, at: now}
	}
	return snap, false, err
}

// Start validates a request and begins the job. One job runs at a time.
func (s *Service) Start(req StartRequest) (Snapshot, *Error) {
	p, e := s.validate(req)
	if e != nil {
		return Snapshot{}, e
	}
	if e := s.checkDisk(2 * maxSourceBytes); e != nil {
		return Snapshot{}, e
	}
	id, err := sliceproto.NewID()
	if err != nil {
		return Snapshot{}, fail(CodeInternal, "internal error")
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.o.JobTimeout)
	j := &job{id: id, state: StateQueued, started: s.now(), cancel: cancel}
	s.mu.Lock()
	if s.active != nil {
		s.mu.Unlock()
		cancel()
		return Snapshot{}, fail(CodeBusy, "a slice is already running")
	}
	s.active = j
	s.pruneLocked()
	s.jobs[id] = j
	s.order = append(s.order, id)
	s.mu.Unlock()
	go func() {
		defer cancel()
		s.run(ctx, j, p)
	}()
	return s.snapshot(j), nil
}

func (s *Service) pruneLocked() {
	now := s.now()
	var keep []string
	for i, id := range s.order {
		j := s.jobs[id]
		j.mu.Lock()
		old := !j.finished.IsZero() && (now.Sub(j.finished) > jobRetention || len(s.order)-i > keptJobs)
		j.mu.Unlock()
		if old {
			delete(s.jobs, id)
			continue
		}
		keep = append(keep, id)
	}
	s.order = keep
}

// validate resolves every id through the manifest and the allow-list.
func (s *Service) validate(req StartRequest) (plan, *Error) {
	var p plan
	if req.Plate < 1 || req.Plate > 99 {
		return p, fail(CodeInvalid, "plate must be between 1 and 99")
	}
	bed := false
	for _, b := range AllowedBedTypes {
		bed = bed || b == req.BedType
	}
	if !bed {
		return p, fail(CodeInvalid, "unknown bed type")
	}
	w, fresh := s.watcher()
	if !fresh || len(w.Engines) == 0 {
		return p, fail(CodeUnavailable, "the slicer is not running")
	}
	m, ok := s.manifest()
	if !ok {
		return p, fail(CodeUnavailable, "the slicer has not published its presets")
	}
	cat := Filter(m)
	var found bool
	if p.process, found = cat.Find(sliceproto.KindProcess, req.ProcessID); !found {
		return p, fail(CodeUnknownPreset, "unknown process preset")
	}
	if p.machine, found = cat.MachineFor(p.process.Nozzle); !found {
		return p, fail(CodeUnknownPreset, "no machine for this nozzle")
	}
	n := len(req.Filaments)
	if n < 1 || n > sliceproto.MaxFilaments {
		if n > sliceproto.MaxFilaments {
			return p, fail(CodeTooManyColours, "at most %d colours are supported", MaxFilaments)
		}
		return p, fail(CodeInvalid, "choose a filament")
	}
	var state map[string]any
	if s.o.PrinterState != nil {
		state = s.o.PrinterState()
	}
	p.filaments = make([]sliceproto.Preset, n)
	for _, fc := range req.Filaments {
		if fc.Index < 1 || fc.Index > n || p.filaments[fc.Index-1].ID != "" {
			return p, fail(CodeInvalid, "filament indexes must be 1..%d, each once", n)
		}
		if fc.Tray.AMSID < 0 || fc.Tray.AMSID > 255 || fc.Tray.SlotID < 0 || fc.Tray.SlotID > 3 {
			return p, fail(CodeInvalid, "bad tray")
		}
		f, found := cat.Find(sliceproto.KindFilament, fc.PresetID)
		if !found || f.Nozzle != p.process.Nozzle {
			return p, fail(CodeUnknownPreset, "unknown filament preset")
		}
		if ExternalOnly(f) && !IsExternalTray(fc.Tray.AMSID) {
			return p, fail(CodeInvalid, "%s must be fed from the external spool", f.Name)
		}
		if !BedOK(f, req.BedType) {
			return p, fail(CodeInvalid, "%s cannot be printed on this plate", f.Name)
		}
		// The preset's type comes from the slicer's manifest; the spool's type from the printer. The nozzle may never
		// get hotter than the loaded spool's material allows.
		if limit, ok := trayCap(state, fc.Tray); ok && f.TempMax > limit {
			if f.TempMin >= limit {
				return p, fail(CodeInvalid, "%s needs a hotter nozzle than the spool in that tray allows", f.Name)
			}
			f.TempMax = limit
		}
		p.filaments[fc.Index-1] = f
	}
	p.avail, p.req = w.Engines, req
	if s.o.PrinterState != nil {
		vt, e := VolumeTypesFromState(state)
		if e != nil {
			return p, e
		}
		p.volumeTypes = vt
	}
	switch req.Source.Type {
	case "makerworld":
		if s.o.Source == nil || req.Source.InstanceID <= 0 {
			return p, fail(CodeInvalid, "bad MakerWorld source")
		}
		if !s.o.Source.TokenSet() {
			return p, fail(CodeTokenMissing, "set a MakerWorld access token first")
		}
		p.title = "makerworld-" + strconv.FormatInt(req.Source.InstanceID, 10)
	case "input":
		in, ok := s.input(req.Source.InputID)
		if !ok {
			return p, fail(CodeNotFound, "unknown or expired input")
		}
		if in.Filaments != n {
			return p, fail(CodeInvalid, "the model has %d filament(s), %d chosen", in.Filaments, n)
		}
		if req.Plate > len(in.Plates) {
			return p, fail(CodeInvalid, "the model has no plate %d", req.Plate)
		}
		p.input, p.title = in, in.Name
		p.used = usedMask(n, in.Plates[req.Plate-1].Used)
	default:
		return p, fail(CodeInvalid, "unknown source type")
	}
	if t := cleanTitle(req.Title); t != "" {
		p.title = t
	}
	if req.Source.Type == "input" && usedCount(p.used, n) > MaxFilaments {
		return p, fail(CodeTooManyColours, "at most %d colours are supported", MaxFilaments)
	}
	if _, e := ChooseEngine(engineCount(n), p.avail, append([]sliceproto.Preset{p.machine, p.process}, p.filaments...)); e != nil {
		return p, e
	}
	return p, nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func (s *Service) marshalRequest(r sliceproto.Request) []byte {
	b, _ := json.Marshal(r)
	return b
}

// acquirePrep takes the geometry slot, or gives up when ctx ends. The caller releases with releasePrep.
func (s *Service) acquirePrep(ctx context.Context) bool {
	select {
	case s.prep <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *Service) releasePrep() { <-s.prep }
