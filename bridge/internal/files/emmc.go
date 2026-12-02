package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"lanbridge/internal/threemf"
	"lanbridge/internal/tunnel"
)

// EMMC is the printer's file tunnel (port 6000) for the internal storage. The tunnel can upload and test
// for a name, but cannot list, read or delete: the bridge keeps its own record of what it uploaded.
type EMMC interface {
	Storages(ctx context.Context) ([]string, error)
	Exists(ctx context.Context, name string) (bool, error)
	Upload(ctx context.Context, name string, body io.ReadSeeker, size int64, progress func(int64)) (md5 string, err error)
}

const (
	maxEMMCRecords = 500
	// maxEMMCRecordBytes bounds one stored record, maxEMMCFileBytes the whole record file.
	maxEMMCRecordBytes = 64 << 10
	maxEMMCFileBytes   = 4 << 20
	maxMetaString      = 256
	maxMetaPlates      = 64
	maxMetaObjects     = 200
	maxMetaFilaments   = 64
	maxMetaWarnings    = 16
	maxMetaNozzles     = 16
	emmcProbeTime      = 15 * time.Second
)

// emmcRecord is one file the bridge put on the eMMC. Meta is kept so the file can be printed without
// reading it back (which the tunnel cannot do).
type emmcRecord struct {
	Name string       `json:"name"`
	Size int64        `json:"size"`
	MD5  string       `json:"md5"`
	Time time.Time    `json:"time"`
	Meta threemf.Meta `json:"meta"`
}

// emmcStore is the record in <data>/emmc/files.json (0600), rewritten atomically.
type emmcStore struct {
	path string
	log  *slog.Logger
	mu   sync.Mutex
	recs []emmcRecord
}

func newEMMCStore(dir string, log *slog.Logger) (*emmcStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create emmc dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("secure emmc dir: %w", err)
	}
	st := &emmcStore{path: filepath.Join(dir, "files.json"), log: log}
	data, err := readCapped(st.path, maxEMMCFileBytes)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil && !errors.Is(err, errTooBig):
		return nil, fmt.Errorf("read emmc record: %w", err)
	case errors.Is(err, errTooBig), json.Unmarshal(data, &st.recs) != nil:
		log.Warn("emmc record is corrupt; keeping it as files.json.corrupt and starting empty")
		_ = os.Rename(st.path, st.path+".corrupt")
		st.recs = nil
	}
	return st, nil
}

func (e *emmcStore) has(name string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.ContainsFunc(e.recs, func(r emmcRecord) bool { return r.Name == name })
}

func (e *emmcStore) get(name string) (emmcRecord, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range e.recs {
		if r.Name == name {
			return r, true
		}
	}
	return emmcRecord{}, false
}

func (e *emmcStore) all() []emmcRecord {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.recs)
}

// add records a file and persists the list; the oldest records fall off beyond maxEMMCRecords.
func (e *emmcStore) add(r emmcRecord) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	r.Meta = boundMeta(r.Meta)
	next := append(slices.Clone(e.recs), r)
	if len(next) > maxEMMCRecords {
		next = next[len(next)-maxEMMCRecords:]
	}
	var data []byte
	for {
		var err error
		if data, err = json.Marshal(next); err != nil {
			return err
		}
		if len(data) <= maxEMMCFileBytes || len(next) <= 1 {
			break
		}
		next = next[1:] // the oldest record falls off first
	}
	tmp, err := os.CreateTemp(filepath.Dir(e.path), ".files-*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), e.path); err != nil {
		return err
	}
	e.recs = next
	return nil
}

func (s *Service) listEMMC(dir Dir) Listing {
	out := Listing{Storage: StorageEMMC, Dir: dir, Files: []Entry{}}
	if dir != DirRoot {
		return out
	}
	for _, r := range s.emmcRecs.all() {
		p := r.Meta.Printable()
		out.Files = append(out.Files, Entry{Name: r.Name, Size: uint64(r.Size), Modified: r.Time.UTC(), Kind: Kind(r.Name), Printable: &p})
	}
	slices.SortFunc(out.Files, func(a, b Entry) int { return b.Modified.Compare(a.Modified) })
	return out
}

func (s *Service) metaEMMC(dir Dir, name string) (FileMeta, error) {
	if dir != DirRoot {
		return FileMeta{}, ErrNotFound
	}
	r, ok := s.emmcRecs.get(name)
	if !ok {
		return FileMeta{}, ErrNotFound
	}
	return FileMeta{Name: name, MD5: r.MD5, Meta: r.Meta}, nil
}

// useEMMC decides where an upload goes. A request for usb goes to the eMMC only when the printer reports no
// SD/USB storage, says it can print from eMMC and the tunnel offers "emmc"; every other case keeps FTPS.
// A request for emmc fails with ErrNoStorage when that is not available.
func (s *Service) useEMMC(ctx context.Context, st Storage) (bool, error) {
	explicit := st == StorageEMMC
	if s.emmc == nil || s.emmcOK == nil || !s.emmcOK() {
		return false, ifExplicit(explicit)
	}
	if !explicit {
		if present, known := s.present(); !known || present {
			return false, nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, emmcProbeTime)
	defer cancel()
	list, err := s.emmc.Storages(ctx)
	if err != nil {
		return false, s.mapEMMCErr(ctx, err)
	}
	if !slices.Contains(list, tunnel.StorageEMMC) {
		return false, ifExplicit(explicit)
	}
	return true, nil
}

func ifExplicit(explicit bool) error {
	if explicit {
		return ErrNoStorage
	}
	return nil
}

// emmcFreeName returns the name to upload under, before the body is received. A name the bridge recorded is a
// real duplicate (ErrExists). A name only the printer knows is most likely the leftover of an earlier failed
// attempt, which the tunnel cannot delete: the upload then uses "<stem>-2<ext>" once. The tunnel never
// overwrites either way. The returned name is the one in the job, so callers must use it.
func (s *Service) emmcFreeName(ctx context.Context, name string) (string, error) {
	if err := tunnel.ValidName(name); err != nil {
		return "", s.mapEMMCErr(ctx, err)
	}
	ctx, cancel := context.WithTimeout(ctx, emmcProbeTime)
	defer cancel()
	for try, n := 0, name; try < 2; try, n = try+1, suffixed(name) {
		if s.emmcRecs.has(n) {
			return "", ErrExists
		}
		if tunnel.ValidName(n) != nil {
			return "", fmt.Errorf("%w: file name too long", ErrInvalid)
		}
		exists, err := s.emmc.Exists(ctx, n)
		if err != nil {
			return "", s.mapEMMCErr(ctx, err)
		}
		if !exists {
			return n, nil
		}
	}
	return "", ErrExists
}

// suffixed turns "a.gcode.3mf" into "a-2.gcode.3mf".
func suffixed(name string) string {
	for _, ext := range []string{".gcode.3mf", ".3mf"} {
		if stem, ok := strings.CutSuffix(name, ext); ok {
			return stem + "-2" + ext
		}
	}
	return name + "-2"
}

// transferEMMC sends the file through the tunnel, records it and frees the upload slot. A file is never
// overwritten, so there is nothing to clean up on failure: the printer creates the file on the first chunk
// and drops an incomplete one itself (LIVE: unconfirmed).
func (s *Service) transferEMMC(j *job, f *os.File, meta threemf.Meta, release func()) {
	ctx, cancel := context.WithTimeoutCause(s.ctx, s.t.uploadTimeout, ErrTooSlow)
	md5, err := s.emmc.Upload(ctx, j.Name, f, j.BytesTotal, func(n int64) { j.sent.Store(n) })
	if err == nil {
		err = s.emmcRecs.add(emmcRecord{Name: j.Name, Size: j.BytesTotal, MD5: md5, Time: time.Now(), Meta: meta})
		if err != nil {
			s.log.Error("uploaded to eMMC but could not record it; the file cannot be printed from the app", "err", err)
		} else {
			s.saveEMMCThumbs(f, j.BytesTotal, md5, meta)
		}
	}
	err = s.mapEMMCErr(ctx, err)
	cancel()
	s.changed(StorageEMMC, DirRoot, j.Name)
	discard(f)
	release()
	<-s.slot
	s.finish(j, err)
}

// mapEMMCErr turns tunnel errors into package sentinels, logging the cause of anything generic.
func (s *Service) mapEMMCErr(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case isKnown(err):
		return err
	case errors.Is(context.Cause(ctx), ErrTooSlow):
		return ErrTooSlow
	case errors.Is(err, tunnel.ErrInvalid):
		s.log.Warn("printer file tunnel refused the request", "err", err)
		return fmt.Errorf("%w: the internal storage did not accept the file", ErrInvalid)
	case errors.Is(err, tunnel.ErrExists):
		return ErrExists
	case errors.Is(err, tunnel.ErrNoSpace):
		return ErrTooLarge
	case errors.Is(err, tunnel.ErrStorageUnavailable):
		return ErrNoStorage
	case errors.Is(err, tunnel.ErrBusy):
		return ErrBusy
	case errors.Is(err, tunnel.ErrNotConfigured):
		return ErrNotConfigured
	}
	s.log.Warn("printer file tunnel operation failed", "err", err)
	return ErrUnavailable
}

var errTooBig = errors.New("record file too large")

// readCapped reads a file of at most max bytes.
func readCapped(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, errTooBig
	}
	return data, nil
}

// boundMeta returns a copy of m that fits one record: capped counts and string lengths, and when that is still
// above maxEMMCRecordBytes, without object names and warnings, then with fewer plates.
func boundMeta(m threemf.Meta) threemf.Meta {
	out := m
	out.PrinterModel = capString(m.PrinterModel)
	out.PrinterProfile = capString(m.PrinterProfile)
	out.NozzleDiameters = slices.Clone(m.NozzleDiameters[:min(len(m.NozzleDiameters), maxMetaNozzles)])
	out.Warnings = nil
	for _, w := range m.Warnings[:min(len(m.Warnings), maxMetaWarnings)] {
		out.Warnings = append(out.Warnings, capString(w))
	}
	out.Plates = nil
	for _, p := range m.Plates[:min(len(m.Plates), maxMetaPlates)] {
		p.Name, p.Gcode, p.BedType = capString(p.Name), capString(p.Gcode), capString(p.BedType)
		objs, fils := p.Objects, p.Filaments
		p.Objects, p.Filaments = nil, nil
		for _, o := range objs[:min(len(objs), maxMetaObjects)] {
			o.Name = capString(o.Name)
			p.Objects = append(p.Objects, o)
		}
		for _, f := range fils[:min(len(fils), maxMetaFilaments)] {
			f.Type, f.Color = capString(f.Type), capString(f.Color)
			p.Filaments = append(p.Filaments, f)
		}
		out.Plates = append(out.Plates, p)
	}
	for tooBig(out) && len(out.Warnings) > 0 {
		out.Warnings = nil
	}
	for tooBig(out) && len(out.Plates) > 1 {
		if out.Plates[0].Objects != nil {
			out.Plates = slices.Clone(out.Plates)
			for i := range out.Plates {
				out.Plates[i].Objects = nil
			}
			continue
		}
		out.Plates = out.Plates[:len(out.Plates)/2]
	}
	return out
}

func tooBig(m threemf.Meta) bool {
	data, err := json.Marshal(m)
	return err != nil || len(data) > maxEMMCRecordBytes
}

func capString(s string) string {
	if len(s) > maxMetaString {
		s = s[:maxMetaString]
	}
	return strings.ToValidUTF8(s, "?")
}
