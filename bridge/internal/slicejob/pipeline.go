package slicejob

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"bbprinter/internal/files"
	"bbprinter/internal/makerworld"
	"bbprinter/internal/sliceproto"
	"bbprinter/internal/threemf"
	"bbprinter/internal/tunnel"
)

// run executes one job and records its end state. Every file it created is removed on every path.
func (s *Service) run(ctx context.Context, j *job, p plan) {
	var tmp []string
	dir := sliceproto.JobDir(s.o.Dir, j.id)
	res, err := s.pipeline(ctx, j, p, dir, &tmp)
	// clean up before the end state is visible: a client that sees "done" finds nothing left behind
	_ = sliceproto.RemoveJob(s.o.Dir, j.id)
	for _, f := range tmp {
		_ = os.Remove(f)
	}
	// free the slot before the end state is visible, so a client that sees "done" can start the next job
	s.mu.Lock()
	s.active = nil
	s.mu.Unlock()
	j.mu.Lock()
	defer j.mu.Unlock()
	j.finished = s.now()
	switch {
	case err == nil:
		j.state, j.result = StateDone, res
	case j.userStop && (err.Code == CodeCanceled || errors.Is(ctx.Err(), context.Canceled)):
		j.state, j.err = StateCanceled, fail(CodeCanceled, "canceled")
	default:
		j.state, j.err = StateFailed, err
	}
	if err != nil {
		s.log.Warn("slice failed", "slice", j.id, "code", err.Code, "reason", err.Msg)
	}
}

func (s *Service) scratch(tmp *[]string, pattern string) (*os.File, error) {
	f, err := os.CreateTemp(s.tmpDir(), pattern)
	if err == nil {
		*tmp = append(*tmp, f.Name())
	}
	return f, err
}

func (s *Service) pipeline(ctx context.Context, j *job, p plan, dir string, tmp *[]string) (*Result, *Error) {
	src, size, e := s.source(ctx, j, p, tmp)
	if e != nil {
		return nil, e
	}
	j.set(StatePreparing, "")
	fromUpload := p.req.Source.Type == "input"
	if !fromUpload {
		if !s.acquirePrep(ctx) {
			_ = src.Close()
			return nil, ctxError(ctx)
		}
	}
	geo, in, e := s.prepareInput(p, src, size, tmp)
	if !fromUpload {
		s.releasePrep() // extraction is done; slicing itself must not block uploads
	}
	if e != nil {
		return nil, e
	}
	defer geo.Close()
	n := len(p.filaments)
	if in.filaments != n {
		return nil, fail(CodeInvalid, "the model has %d filament(s), %d chosen", in.filaments, n)
	}
	if p.req.Plate > in.plates {
		return nil, fail(CodeInvalid, "the model has no plate %d", p.req.Plate)
	}
	if p.req.Source.Type != "input" {
		var u []int
		if p.req.Plate <= len(in.plateUsed) {
			u = in.plateUsed[p.req.Plate-1]
		}
		p.used = usedMask(n, u)
		if usedCount(p.used, n) > MaxFilaments {
			return nil, fail(CodeTooManyColours, "at most %d colours are supported", MaxFilaments)
		}
	}
	used := append([]sliceproto.Preset{p.machine, p.process}, p.filaments...)
	choice, e := ChooseEngine(engineCount(n), p.avail, used)
	if e != nil {
		return nil, e
	}
	j.mu.Lock()
	j.engine = choice.Engine
	j.mu.Unlock()

	if _, err := sliceproto.CreateJobDir(s.o.Dir, j.id); err != nil {
		return nil, fail(CodeInternal, "could not create the slicer job")
	}
	if e := s.handOver(dir, geo, in, p, choice); e != nil {
		return nil, e
	}
	j.set(StateSlicing, "")
	if e := s.await(ctx, j, dir); e != nil {
		return nil, e
	}
	j.set(StateValidating, "")
	out, outSize, e := s.collectOutput(dir, tmp)
	if e != nil {
		return nil, e
	}
	defer out.Close()
	_ = sliceproto.RemoveJob(s.o.Dir, j.id) // free the shared volume as soon as the output is in private storage
	return s.finish(ctx, j, p, out, outSize, tmp)
}

// source gets the original model into a private file: a MakerWorld download or the stored input.
func (s *Service) source(ctx context.Context, j *job, p plan, tmp *[]string) (*os.File, int64, *Error) {
	if p.req.Source.Type == "input" {
		f, err := os.Open(p.input.path)
		if err != nil {
			return nil, 0, fail(CodeNotFound, "the input is gone, upload it again")
		}
		fi, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return nil, 0, fail(CodeInternal, "internal error")
		}
		return f, fi.Size(), nil
	}
	j.set(StateFetching, "")
	f, err := s.scratch(tmp, "src-*.3mf")
	if err != nil {
		return nil, 0, fail(CodeInternal, "internal error")
	}
	n, err := s.o.Source.FetchRaw(ctx, p.req.Source.InstanceID, f, maxSourceBytes, nil)
	if err != nil {
		_ = f.Close()
		return nil, 0, sourceError(ctx, err)
	}
	return f, n, nil
}

func sourceError(ctx context.Context, err error) *Error {
	switch {
	case ctx.Err() != nil:
		return ctxError(ctx)
	case errors.Is(err, makerworld.ErrNoToken):
		return fail(CodeTokenMissing, "set a MakerWorld access token first")
	case errors.Is(err, makerworld.ErrTooLarge):
		return fail(CodeTooLarge, "the MakerWorld file is too large")
	case errors.Is(err, makerworld.ErrNotFound):
		return fail(CodeSourceUnavailable, "MakerWorld has no such model file")
	}
	return fail(CodeSourceUnavailable, "MakerWorld could not deliver the file")
}

func ctxError(ctx context.Context) *Error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fail(CodeTimeout, "the slice took too long")
	}
	return fail(CodeCanceled, "canceled")
}

// prepared is a geometry-only file ready for the slicer.
type prepared struct {
	*os.File
	kind      string
	size      int64
	filaments int
	plates    int
	plateUsed [][]int
}

// prepareInput returns the geometry-only 3MF (or validated STL) as an open file. Stored inputs already are
// geometry-only; a MakerWorld download is reduced here.
func (s *Service) prepareInput(p plan, src *os.File, size int64, tmp *[]string) (*prepared, prepared, *Error) {
	if p.req.Source.Type == "input" {
		pr := prepared{File: src, kind: p.input.Kind, size: size, filaments: p.input.Filaments, plates: len(p.input.Plates)}
		return &pr, pr, nil
	}
	defer src.Close()
	out, err := s.scratch(tmp, "geo-*.3mf")
	if err != nil {
		return nil, prepared{}, fail(CodeInternal, "internal error")
	}
	g, err := threemf.ExtractGeometry(src, size, out, s.limits, threemf.GeometryLimits{})
	if err != nil {
		_ = out.Close()
		return nil, prepared{}, geometryError(err)
	}
	fi, err := out.Stat()
	if err != nil {
		_ = out.Close()
		return nil, prepared{}, fail(CodeInternal, "internal error")
	}
	pr := prepared{File: out, kind: Kind3MF, size: fi.Size(), filaments: g.Filaments, plates: g.Plates, plateUsed: g.PlateUsed}
	return &pr, pr, nil
}

// handOver copies the input into the job directory and publishes request.json, READY last.
func (s *Service) handOver(dir string, geo *prepared, in prepared, p plan, c Choice) *Error {
	name := sliceproto.FileIn3MF
	if in.kind == KindSTL {
		name = sliceproto.FileInSTL
	}
	if _, err := geo.Seek(0, io.SeekStart); err != nil {
		return fail(CodeInternal, "internal error")
	}
	if err := sliceproto.WriteAtomicFrom(dir, name, geo, in.size, 0o660); err != nil {
		return fail(CodeInternal, "could not stage the model for the slicer")
	}
	req := sliceproto.Request{
		Version: sliceproto.Version, Input: name, Engine: c.Engine, Fallback: c.Fallback,
		Machine: p.machine.ID, Process: p.process.ID, BedType: p.req.BedType, Plate: p.req.Plate,
		NozzleVolumeTypes: p.volumeTypes, FilamentColour: singleColour(s.spoolColoursNow(p)),
		Support: p.req.Support,
	}
	for _, f := range p.filaments {
		req.Filaments = append(req.Filaments, f.ID)
	}
	if err := sliceproto.WriteAtomic(dir, sliceproto.FileRequest, s.marshalRequest(req), 0o660); err != nil {
		return fail(CodeInternal, "could not publish the slicer request")
	}
	if err := sliceproto.Mark(dir, sliceproto.FileReady); err != nil {
		return fail(CodeInternal, "could not publish the slicer request")
	}
	return nil
}

// slicerMessages are the texts for the slicer's result codes; engine output is never shown.
var slicerMessages = map[string]struct{ code, msg string }{
	sliceproto.CodeSliceTimeout:       {CodeTimeout, "the slice took too long"},
	sliceproto.CodeEngineCrash:        {"engine_crash", "the slicer crashed on this model"},
	sliceproto.CodeSliceFailed:        {"slice_failed", "the slicer could not slice this model"},
	sliceproto.CodePresetIncompatible: {"preset_incompatible", "these presets do not work together"},
	sliceproto.CodeUnknownPreset:      {CodeUnknownPreset, "a preset is not available in the slicer"},
	sliceproto.CodeBedFilamentMatch:   {"bed_filament_mismatch", "a filament cannot be printed on the chosen plate"},
	sliceproto.CodeUnprintableArea:    {"unprintable_area", "the model does not fit the printable area"},
	sliceproto.CodeInputInvalid:       {CodeInputInvalid, "the slicer could not read the model"},
	sliceproto.CodeEngineUnavailable:  {CodeUnavailable, "the slicer engine is not available"},
	sliceproto.CodeWatcherRestarted:   {CodeUnavailable, "the slicer restarted during the job"},
	sliceproto.CodeCanceled:           {CodeCanceled, "canceled"},
}

func mapResult(r sliceproto.Result) *Error {
	if m, ok := slicerMessages[r.Code]; ok {
		return &Error{Code: m.code, Msg: m.msg}
	}
	return fail(CodeInternal, "the slicer reported an error")
}

// await waits for DONE, mirrors the slicer's stage, honours cancellation and watches the heartbeat.
func (s *Service) await(ctx context.Context, j *job, dir string) *Error {
	tick := time.NewTicker(s.o.Poll)
	defer tick.Stop()
	start := s.now()
	for {
		select {
		case <-ctx.Done():
			_ = sliceproto.RequestCancel(dir)
			s.waitDone(dir)
			return ctxError(ctx)
		case <-tick.C:
		}
		if sliceproto.Exists(dir, sliceproto.FileDone) {
			raw, err := sliceproto.ReadFile(dir, sliceproto.FileResult, sliceproto.MaxResultBytes)
			var r sliceproto.Result
			if err != nil || sliceproto.DecodeStrict(raw, sliceproto.MaxResultBytes, &r) != nil {
				return fail(CodeInternal, "the slicer wrote no valid result")
			}
			if !r.OK {
				return mapResult(r)
			}
			j.mu.Lock()
			j.engine = sanitizeEngine(r.Engine, j.engine)
			j.mu.Unlock()
			return nil
		}
		alive := start
		if raw, err := sliceproto.ReadFile(dir, sliceproto.FileStatus, sliceproto.MaxStatusBytes); err == nil {
			var st sliceproto.Status
			if sliceproto.DecodeStrict(raw, sliceproto.MaxStatusBytes, &st) == nil {
				alive = time.Unix(st.UpdatedUnix, 0)
				j.mu.Lock()
				j.stage = sanitizeStage(st.State)
				j.mu.Unlock()
			}
		}
		if w, fresh := s.watcher(); fresh && time.Unix(w.UpdatedUnix, 0).After(alive) && !sliceproto.Exists(dir, sliceproto.FileClaimed) {
			alive = time.Unix(w.UpdatedUnix, 0) // queued: the watcher itself proves life
		}
		if s.now().Sub(alive) > s.o.StaleAfter {
			_ = sliceproto.RequestCancel(dir)
			return fail(CodeUnavailable, "the slicer stopped responding")
		}
		// Jobs run one at a time, so a live watcher that has not claimed this job by now cannot see it
		// (for example a job volume whose group the slicer cannot read).
		if s.now().Sub(start) > 2*s.o.StaleAfter && !sliceproto.Exists(dir, sliceproto.FileClaimed) {
			_ = sliceproto.RequestCancel(dir)
			return fail(CodeUnavailable, "the slicer did not pick up the job")
		}
	}
}

func (s *Service) waitDone(dir string) {
	for end := time.Now().Add(cancelWait); time.Now().Before(end); time.Sleep(s.o.Poll) {
		if sliceproto.Exists(dir, sliceproto.FileDone) {
			return
		}
	}
}

func sanitizeEngine(got, fallback string) string {
	if got == sliceproto.EngineBS || got == sliceproto.EngineOrca {
		return got
	}
	return fallback
}

func sanitizeStage(st string) string {
	switch st {
	case sliceproto.StateClaimed, sliceproto.StatePreparing, sliceproto.StateSlicing, sliceproto.StateFinishing:
		return st
	}
	return ""
}

// collectOutput copies out.gcode.3mf into private storage under the printer's size cap. The slicer cannot
// change the bytes after this copy.
func (s *Service) collectOutput(dir string, tmp *[]string) (*os.File, int64, *Error) {
	limit := s.o.Up.MaxUploadBytes()
	f, fi, err := sliceproto.OpenRegular(dir, sliceproto.FileOutput)
	if err != nil {
		return nil, 0, fail(CodeValidationFailed, "the slicer produced no usable file")
	}
	defer f.Close()
	if fi.Size() > limit {
		return nil, 0, fail(CodeTooLarge, "the sliced file is too large for the printer")
	}
	out, err := s.scratch(tmp, "out-*.3mf")
	if err != nil {
		return nil, 0, fail(CodeInternal, "internal error")
	}
	n, err := io.Copy(out, io.LimitReader(f, limit+1))
	if err != nil || n > limit {
		_ = out.Close()
		return nil, 0, fail(CodeTooLarge, "the sliced file is too large for the printer")
	}
	return out, n, nil
}

// finish validates, patches and uploads the output.
func (s *Service) finish(ctx context.Context, j *job, p plan, out *os.File, size int64, tmp *[]string) (*Result, *Error) {
	nozzle, _ := strconv.ParseFloat(p.process.Nozzle, 64)
	exp := Expect{Machine: p.machine.Name, Nozzle: nozzle, Process: p.process.Name, Plate: p.req.Plate, Bed: p.req.BedType, VolumeTypes: p.volumeTypes}
	tray := make([]string, len(p.filaments))
	for i, f := range p.filaments {
		exp.Filaments = append(exp.Filaments, f.Name)
		band := TempBand(f)
		exp.Bands = append(exp.Bands, band)
		if isUsed(p.used, i) {
			exp.NozzleMax = max(exp.NozzleMax, band[1])
		}
		tray[i] = TrayInfoID(f)
	}
	exp.Used = p.used
	rep, e := ValidateOutput(out, size, s.o.Up.MaxUploadBytes(), exp)
	if e != nil {
		return nil, e
	}
	ext := PrintExtruders(rep.FilamentMaps, len(p.filaments))
	for i := range ext {
		switch {
		case !isUsed(p.used, i):
			ext[i] = -1 // an unused slot is never routed
		case ext[i] < 0:
			return nil, invalid("the sliced file does not say which nozzle filament %d uses", i+1)
		}
	}
	patched, err := s.scratch(tmp, "patched-*.3mf")
	if err != nil {
		return nil, fail(CodeInternal, "internal error")
	}
	defer patched.Close()
	if err := Patch(out, size, patched, PatchInput{Plate: p.req.Plate, TrayInfo: tray, Extruders: ext, Colors: s.spoolColoursNow(p)}); err != nil {
		s.log.Warn("patch failed", "slice", j.id, "err", err)
		return nil, fail(CodeValidationFailed, "the sliced file could not be completed")
	}
	fi, err := patched.Stat()
	if err != nil || fi.Size() > s.o.Up.MaxUploadBytes() {
		return nil, fail(CodeTooLarge, "the sliced file is too large for the printer")
	}
	if err := Verify(patched, fi.Size(), p.req.Plate); err != nil {
		s.log.Warn("verify failed", "slice", j.id, "err", err)
		return nil, fail(CodeValidationFailed, "the completed file failed its final check")
	}
	if _, err := patched.Seek(0, io.SeekStart); err != nil {
		return nil, fail(CodeInternal, "internal error")
	}
	j.set(StateUploading, "")
	name := uploadName(p.title, p.process.Nozzle, j.id)
	up, err := s.o.Up.Upload(ctx, files.UploadRequest{Storage: files.StorageUSB, Name: name, Size: fi.Size(), Overwrite: true, Body: patched})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctxError(ctx)
		}
		s.log.Warn("upload failed", "slice", j.id, "err", err)
		return nil, uploadError(err)
	}
	if e := s.waitUpload(ctx, j.id, up.Job.ID); e != nil {
		return nil, e
	}
	st := up.Storage
	if st == "" {
		st = files.StorageUSB
	}
	return &Result{UploadID: up.Job.ID, Name: up.Job.Name, Storage: string(st), Size: fi.Size(), Extruders: ext}, nil
}

// waitUpload follows the files job until the file is on the printer. The app opens the file as soon as the slice
// is done, so reporting done earlier shows "not on the printer".
func (s *Service) waitUpload(ctx context.Context, sliceID, uploadID string) *Error {
	tick := time.NewTicker(s.o.Poll)
	defer tick.Stop()
	for {
		up, ok := s.o.Up.UploadStatus(uploadID)
		switch {
		case !ok:
			s.log.Warn("upload job vanished", "slice", sliceID)
			return fail(CodeUploadFailed, "sending to the printer failed")
		case up.State == files.StateDone:
			return nil
		case up.State == files.StateFailed:
			msg := "sending to the printer failed"
			if up.Error != nil && *up.Error != "" {
				msg = *up.Error
			}
			return fail(CodeUploadFailed, "%s", msg)
		}
		select {
		case <-ctx.Done():
			return ctxError(ctx)
		case <-tick.C:
		}
	}
}

func uploadError(err error) *Error {
	switch {
	case errors.Is(err, files.ErrBusy):
		return fail(CodeUploadFailed, "the printer storage is busy, try again shortly")
	case errors.Is(err, files.ErrNoStorage):
		return fail(CodeUploadFailed, "no storage inserted in the printer")
	case errors.Is(err, files.ErrNotConfigured):
		return fail(CodeUploadFailed, "no printer is configured")
	case errors.Is(err, files.ErrTooLarge):
		return fail(CodeTooLarge, "the sliced file is too large for the printer")
	}
	return fail(CodeUploadFailed, "the file could not be sent to the printer")
}

// uploadName is "<title>-h2d<nozzle>-<job>.gcode.3mf", cut so it passes the files service's name rules. The
// short job id keeps a re-slice from silently overwriting an earlier file.
func uploadName(title, nozzle, jobID string) string {
	// One name for both storages: plain ASCII the FTPS name rules and the eMMC tunnel (which refuses spaces and
	// non-ASCII) both accept, so a slice never fails late on the name.
	suffix := "-h2d" + nozzle + "-" + jobID[:min(4, len(jobID))] + ".gcode.3mf"
	var b strings.Builder
	underscore := false
	for _, r := range cleanTitle(title) {
		ok := r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-()", r))
		switch {
		case ok:
			b.WriteRune(r)
			underscore = false
		case !underscore && b.Len() > 0:
			b.WriteByte('_')
			underscore = true
		}
	}
	stem := strings.Trim(b.String(), "_-()")
	if max := 100 - len(suffix); len(stem) > max {
		stem = strings.TrimRight(stem[:max], "_-(")
	}
	if stem == "" {
		stem = "model"
	}
	name := stem + suffix
	if files.ValidateUploadName(name) != nil || tunnel.ValidName(name) != nil {
		name = "model" + suffix
	}
	return name
}
