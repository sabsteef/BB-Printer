package files

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/textproto"
	"os"
	"sync/atomic"
	"time"

	"lanbridge/internal/ftps"
	"lanbridge/internal/threemf"
)

// Upload job states.
const (
	StateReceived     = "received"
	StateValidating   = "validating"
	StateTransferring = "transferring"
	StateDone         = "done"
	StateFailed       = "failed"
)

const (
	keptJobs       = 10
	jobTTL         = time.Hour
	freeSpaceRatio = 2 // keep this many times the upload size free on the data volume
)

// Job is a snapshot of an upload job for the status endpoint.
type Job struct {
	ID         string  `json:"upload_id"`
	Name       string  `json:"name"`
	State      string  `json:"state"`
	BytesSent  int64   `json:"bytes_sent"`
	BytesTotal int64   `json:"bytes_total"`
	Error      *string `json:"error"`
	// Storage is where the file goes: usb, or emmc when the printer has no SD/USB.
	Storage Storage `json:"storage"`
}

type job struct {
	Job
	sent     atomic.Int64
	finished time.Time
}

// UploadRequest is a validated-by-name upload. Body must already be size-limited by the caller.
type UploadRequest struct {
	Storage   Storage
	Name      string
	Size      int64
	Overwrite bool
	Body      io.Reader
}

// UploadResult is returned once the 3MF is received and validated; the transfer to the printer continues.
type UploadResult struct {
	Job  Job
	Meta FileMeta
	// Storage is where the file went: usb (FTPS) or emmc (file tunnel). Prints must name it.
	Storage Storage
}

// Upload receives the body into a temp file, validates it as a sliced 3MF and starts the transfer to
// the printer in the background. It fails fast with ErrBusy when another upload is active.
func (s *Service) Upload(ctx context.Context, req UploadRequest) (UploadResult, error) {
	if err := ValidateUploadName(req.Name); err != nil {
		return UploadResult{}, err
	}
	remote, err := RemotePath(DirRoot, req.Name)
	if err != nil {
		return UploadResult{}, err
	}
	if req.Storage != StorageUSB && req.Storage != StorageEMMC {
		return UploadResult{}, fmt.Errorf("%w: unknown storage", ErrInvalid)
	}
	if req.Size <= 0 {
		return UploadResult{}, fmt.Errorf("%w: empty upload", ErrInvalid)
	}
	if req.Size > s.maxUp {
		return UploadResult{}, ErrTooLarge
	}
	select {
	case s.slot <- struct{}{}:
	default:
		return UploadResult{}, fmt.Errorf("%w: an upload is already running", ErrBusy)
	}
	started := false
	defer func() {
		if !started {
			<-s.slot
		}
	}()

	toEMMC, err := s.useEMMC(ctx, req.Storage)
	if err != nil {
		return UploadResult{}, err
	}
	if !toEMMC {
		if req.Storage == StorageEMMC {
			return UploadResult{}, ErrNoStorage
		}
		if err := s.checkStorage(); err != nil {
			return UploadResult{}, err
		}
	}
	releaseDisk, err := s.reserveDisk(req.Size * freeSpaceRatio)
	if err != nil {
		return UploadResult{}, err
	}
	defer func() {
		if !started {
			releaseDisk()
		}
	}()
	switch {
	case toEMMC: // the tunnel never overwrites, whatever the request says
		name, err := s.emmcFreeName(ctx, req.Name)
		if err != nil {
			return UploadResult{}, err
		}
		req.Name = name
	case req.Overwrite:
		if s.inUse(req.Name) {
			return UploadResult{}, ErrInUse
		}
	default:
		if err := s.mustNotExist(ctx, req.Name); err != nil {
			return UploadResult{}, err
		}
	}

	f, err := s.receive(req)
	if err != nil {
		return UploadResult{}, err
	}
	meta, err := s.validate(f, req.Size)
	if err != nil {
		discard(f)
		return UploadResult{}, err
	}

	st := StorageUSB
	if toEMMC {
		st = StorageEMMC
	}
	j := s.newJob(req.Name, req.Size, st)
	started = true
	if toEMMC {
		s.bg.Go(func() { s.transferEMMC(j, f, meta, releaseDisk) })
	} else {
		s.bg.Go(func() { s.transfer(j, f, remote, req.Overwrite, releaseDisk) })
	}
	return UploadResult{Job: s.snapshot(j), Meta: FileMeta{Name: req.Name, Meta: meta}, Storage: st}, nil
}

func discard(f *os.File) {
	_ = f.Close()
	_ = os.Remove(f.Name())
}

// mustNotExist fails fast with ErrExists, before the body is received. It reads the listing afresh;
// the authoritative check happens again inside the transfer, right before the file is stored.
func (s *Service) mustNotExist(ctx context.Context, name string) error {
	s.mu.Lock()
	delete(s.lists, DirRoot)
	s.mu.Unlock()
	ents, err := s.listDir(ctx, StorageUSB, DirRoot)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if e.Name == name {
			return ErrExists
		}
	}
	return nil
}

// receive copies the body into a private temp file, enforcing the declared length exactly. A body
// that arrives slower than minReceiveRate (averaged over a window), or takes longer than that rate
// allows for its size, is cut off so the upload slot is not held by a slow-drip client. The caller's
// body must return from Read within a bounded time (the API arms a read deadline per read).
func (s *Service) receive(req UploadRequest) (*os.File, error) {
	f, err := os.CreateTemp(s.tmpDir, "up-*.3mf") // 0600
	if err != nil {
		return nil, fmt.Errorf("create temp file: %w", err)
	}
	start := s.t.now()
	deadline := start.Add(time.Duration(req.Size/s.t.minReceiveRate+1)*time.Second + s.t.window)
	m := newMeter(start, s.t.window, s.t.minReceiveRate)
	body := io.LimitReader(req.Body, req.Size+1)
	buf := make([]byte, 32<<10)
	var n int64
	for {
		nr, rerr := body.Read(buf)
		if nr > 0 {
			if _, werr := f.Write(buf[:nr]); werr != nil {
				discard(f)
				return nil, fmt.Errorf("write temp file: %w", werr)
			}
			n += int64(nr)
			m.add(nr)
		}
		now := s.t.now()
		if rerr == nil && (now.After(deadline) || m.slow(now)) {
			discard(f)
			return nil, ErrClientTooSlow
		}
		if rerr == nil {
			continue
		}
		var tooBig *http.MaxBytesError
		switch {
		case errors.Is(rerr, io.EOF):
		case errors.As(rerr, &tooBig):
			discard(f)
			return nil, ErrTooLarge
		default:
			discard(f)
			return nil, fmt.Errorf("%w: upload interrupted", ErrInvalid)
		}
		break
	}
	if n != req.Size {
		discard(f)
		return nil, fmt.Errorf("%w: body does not match Content-Length", ErrInvalid)
	}
	return f, nil
}

// validate requires a well-formed 3MF with at least one sliced plate.
func (s *Service) validate(f *os.File, size int64) (threemf.Meta, error) {
	m, err := threemf.Parse(f, size, s.limits)
	if err != nil {
		return threemf.Meta{}, mapParseErr(err)
	}
	if !m.Printable() {
		return threemf.Meta{}, ErrNotSliced
	}
	return m, nil
}

func (s *Service) newJob(name string, size int64, st Storage) *job {
	var b [8]byte
	_, _ = rand.Read(b[:])
	j := &job{Job: Job{ID: "u_" + hex.EncodeToString(b[:]), Name: name, State: StateTransferring, BytesTotal: size, Storage: st}}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneJobsLocked()
	s.jobs[j.ID] = j
	s.order = append(s.order, j.ID)
	return j
}

// tempRemote is where a transfer lands before it is renamed into place: a hidden name without the
// .3mf extension, so neither the printer's UI nor the bridge's listings show a half-written file.
func tempRemote(j *job) string { return "/.upload-" + j.ID + ".part" }

// transfer sends the file to the printer, then records the outcome and frees the upload slot.
// ErrTooSlow ends it when the printer link stalls; the partial file it created is removed.
func (s *Service) transfer(j *job, f *os.File, remote string, overwrite bool, release func()) {
	name := j.Name

	var created string // the remote file this job brought into existence; the only one cleanup may delete
	err := s.guarded(s.ctx, s.t.uploadTimeout, func(ctx context.Context, c ftps.Client, m *meter) error {
		return s.store(ctx, c, m, j, f, remote, overwrite, &created)
	})
	if err != nil && created != "" {
		s.cleanup(created)
	}
	s.changed(StorageUSB, DirRoot, name)
	discard(f)
	release()
	<-s.slot
	// Free the slot before reporting the outcome, so a client that sees "done" can start the next upload.
	s.finish(j, s.mapErr(err))
}

// store puts the file on the printer without trusting an earlier existence check: the root is
// listed again inside the session right before anything is written. With rename support the data
// goes to a temp name first and is renamed into place on success, so a failed or aborted upload
// never leaves a truncated file under the real name, and an overwrite keeps the old file until the
// new one is complete. Without it (the server refuses RNFR/RNTO or the temp name) it stores directly.
func (s *Service) store(ctx context.Context, c ftps.Client, m *meter, j *job, f *os.File, remote string, overwrite bool, created *string) error {
	name := j.Name
	check := func() (exists bool, err error) {
		ents, err := c.List(dirPaths[DirRoot])
		if err != nil {
			return false, err
		}
		for _, e := range ents {
			if e.Name == name {
				exists = true
			}
		}
		switch {
		case exists && !overwrite:
			return true, ErrExists
		case exists && s.inUse(name):
			return true, ErrInUse
		}
		return exists, nil
	}
	send := func(to string) error {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		j.sent.Store(0)
		return c.Stor(ctx, to, &progressReader{r: &meterReader{r: f, m: m}, n: &j.sent})
	}

	if _, err := check(); err != nil {
		return err
	}
	if !s.renameBroken.Load() {
		tmp := tempRemote(j)
		*created = tmp
		err := send(tmp)
		switch {
		case err == nil:
			exists, cerr := check() // the swap is the last moment the answer can change
			if cerr != nil {
				return cerr
			}
			if exists {
				if derr := c.Delete(remote); derr != nil && !ftps.IsReply(derr, 550) {
					return derr
				}
			}
			err = c.Rename(tmp, remote)
			switch {
			case err == nil:
				*created = ""
				return nil
			case !noRenameSupport(err):
				return err
			}
			s.renameBroken.Store(true)
			s.log.Warn("printer storage does not support rename; storing directly from now on")
			_ = c.Delete(tmp)
			*created = ""
		case !noRenameSupport(err):
			return err
		default:
			s.renameBroken.Store(true)
			s.log.Warn("printer storage refused the temporary upload name; storing directly from now on")
			*created = ""
		}
		if _, err := check(); err != nil {
			return err
		}
	}
	*created = remote
	return send(remote)
}

// noRenameSupport reports an FTP reply meaning the command or name is not accepted at all
// (500/501/502/504 not implemented, 553 name not allowed), as opposed to a transfer failure.
func noRenameSupport(err error) bool {
	var te *textproto.Error
	if !errors.As(err, &te) {
		return false
	}
	switch te.Code {
	case 500, 501, 502, 504, 553:
		return true
	}
	return false
}

// cleanup removes a file this job created. It uses its own short context: the transfer's may be the
// reason the job failed.
func (s *Service) cleanup(remote string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), cleanupTimeout)
	defer cancel()
	err := s.pool.Do(ctx, func(c ftps.Client) error { return c.Delete(remote) })
	if err != nil && !ftps.IsReply(err, 550) {
		s.log.Warn("could not remove the partial upload", "err", err)
	}
}

func (s *Service) finish(j *job, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j.finished = time.Now()
	if err == nil {
		s.log.Info("upload done", "name", j.Name, "storage", j.Storage, "bytes", j.BytesTotal)
		j.State = StateDone
		j.sent.Store(j.BytesTotal)
		return
	}
	s.log.Warn("upload failed", "name", j.Name, "storage", j.Storage, "err", err)
	j.State = StateFailed
	msg := err.Error()
	j.Error = &msg
}

// UploadStatus returns the job with the given id.
func (s *Service) UploadStatus(id string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneJobsLocked()
	j, ok := s.jobs[id]
	if !ok {
		return Job{}, false
	}
	return s.snapshotLocked(j), true
}

func (s *Service) snapshot(j *job) Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked(j)
}

func (s *Service) snapshotLocked(j *job) Job {
	out := j.Job
	out.BytesSent = min(j.sent.Load(), j.BytesTotal)
	return out
}

// pruneJobsLocked forgets finished jobs older than jobTTL and keeps at most keptJobs finished ones.
func (s *Service) pruneJobsLocked() {
	now := time.Now()
	finished := 0
	for i := len(s.order) - 1; i >= 0; i-- { // newest first
		j := s.jobs[s.order[i]]
		if j.finished.IsZero() {
			continue
		}
		finished++
		if finished > keptJobs || now.Sub(j.finished) > jobTTL {
			delete(s.jobs, j.ID)
			s.order = append(s.order[:i], s.order[i+1:]...)
		}
	}
}

type progressReader struct {
	r io.Reader
	n *atomic.Int64
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.n.Add(int64(n))
	return n, err
}
