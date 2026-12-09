package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"bbprinter/internal/sliceproto"
)

type watcher struct {
	cfg      Config
	log      *slog.Logger
	manifest sliceproto.Manifest
	x        *xvfb
	busy     bool
	lastBeat time.Time
}

func newWatcher(cfg Config) (*watcher, error) {
	if err := cfg.Check(); err != nil {
		return nil, err
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	raw, err := sliceproto.ReadFile(filepath.Dir(cfg.Manifest), filepath.Base(cfg.Manifest), sliceproto.MaxManifestBytes)
	if err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	var m sliceproto.Manifest
	if err := sliceproto.DecodeStrict(raw, sliceproto.MaxManifestBytes, &m); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	return &watcher{cfg: cfg, log: cfg.Log, manifest: m, x: &xvfb{cfg: cfg.Xvfb}}, nil
}

// Run publishes the manifest, sweeps leftovers and serves jobs until ctx ends.
func (w *watcher) Run(ctx context.Context) error {
	defer w.x.stop()
	if err := w.x.ensure(ctx); err != nil {
		return fmt.Errorf("display: %w", err)
	}
	if err := w.publishManifest(); err != nil {
		return err
	}
	w.sweep()
	w.beat()
	tick := time.NewTicker(w.cfg.Poll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		if id := w.next(); id != "" {
			w.runJob(ctx, id)
		}
		if w.cfg.Now().Sub(w.lastBeat) >= w.cfg.Heartbeat {
			w.beat()
		}
	}
}

// publishManifest (re)writes <jobs>/manifest.json from the manifest read at start. The shared volume is the one
// place the slicer side can be tampered with, so it is republished after every job.
func (w *watcher) publishManifest() error {
	raw, _ := json.Marshal(w.manifest)
	if err := sliceproto.WriteAtomic(w.cfg.Jobs, sliceproto.FileManifest, raw, 0o640); err != nil {
		return fmt.Errorf("publish manifest: %w", err)
	}
	return nil
}

// beat rewrites watcher.json, the proof of life the bridge checks even when no job runs.
func (w *watcher) beat() {
	w.lastBeat = w.cfg.Now()
	st := sliceproto.WatcherStatus{Version: sliceproto.Version, PID: os.Getpid(), UpdatedUnix: w.lastBeat.Unix(), Engines: w.cfg.engineNames(), Busy: w.busy}
	raw, _ := json.Marshal(st)
	if err := sliceproto.WriteAtomic(w.cfg.Jobs, sliceproto.FileWatcher, raw, 0o640); err != nil {
		w.log.Warn("watcher heartbeat", "err", err)
	}
}

// next claims the oldest READY job. Directories are visited in name-independent order of modification time.
func (w *watcher) next() string {
	ids, err := sliceproto.ListJobs(w.cfg.Jobs)
	if err != nil {
		w.log.Warn("list jobs", "err", err)
		return ""
	}
	type cand struct {
		id string
		at time.Time
	}
	var cs []cand
	for _, id := range ids {
		dir := sliceproto.JobDir(w.cfg.Jobs, id)
		if !sliceproto.Exists(dir, sliceproto.FileReady) {
			continue
		}
		fi, err := os.Lstat(dir)
		if err != nil {
			continue
		}
		cs = append(cs, cand{id, fi.ModTime()})
	}
	slices.SortFunc(cs, func(a, b cand) int { return a.at.Compare(b.at) })
	for _, c := range cs {
		ok, err := sliceproto.Claim(sliceproto.JobDir(w.cfg.Jobs, c.id))
		if err != nil {
			w.log.Warn("claim", "job", c.id, "err", err)
			continue
		}
		if ok {
			return c.id
		}
	}
	return ""
}

// finish writes result.json then DONE. A job without DONE is never reported as finished.
func (w *watcher) finish(dir string, r sliceproto.Result) {
	r.Version = sliceproto.Version
	raw, _ := json.Marshal(r)
	if err := sliceproto.WriteAtomic(dir, sliceproto.FileResult, raw, 0o660); err != nil {
		w.log.Error("write result", "err", err)
	}
	st := sliceproto.StateDone
	if !r.OK {
		st = sliceproto.StateFailed
		if r.Code == sliceproto.CodeCanceled {
			st = sliceproto.StateCanceled
		}
	}
	w.writeStatus(dir, sliceproto.Status{State: st, Engine: r.Engine, ElapsedMS: r.ElapsedMS})
	if err := sliceproto.Mark(dir, sliceproto.FileDone); err != nil {
		w.log.Error("write done", "err", err)
	}
}

func (w *watcher) writeStatus(dir string, s sliceproto.Status) {
	s.Version = sliceproto.Version
	s.UpdatedUnix = w.cfg.Now().Unix()
	raw, _ := json.Marshal(s)
	if err := sliceproto.WriteAtomic(dir, sliceproto.FileStatus, raw, 0o660); err != nil {
		w.log.Warn("write status", "err", err)
	}
}

// sweep runs at start: it fails jobs a crashed watcher left half done and removes stale directories.
func (w *watcher) sweep() {
	ids, err := sliceproto.ListJobs(w.cfg.Jobs)
	if err != nil {
		return
	}
	now := w.cfg.Now()
	for _, id := range ids {
		dir := sliceproto.JobDir(w.cfg.Jobs, id)
		fi, err := os.Lstat(dir)
		if err != nil {
			continue
		}
		age := now.Sub(fi.ModTime())
		switch {
		case sliceproto.Exists(dir, sliceproto.FileDone):
			if age > w.cfg.RetainDone {
				w.remove(id)
			}
		case sliceproto.Exists(dir, sliceproto.FileClaimed):
			_ = sliceproto.RemoveAllIn(dir, sliceproto.DirWork)
			w.finish(dir, sliceproto.Result{Code: sliceproto.CodeWatcherRestarted, Message: "the slicer restarted during this job"})
		case sliceproto.Exists(dir, sliceproto.FileReady):
		case age > w.cfg.OrphanAge:
			w.remove(id)
		}
	}
}

// runJob executes one claimed job end to end.
func (w *watcher) runJob(ctx context.Context, id string) {
	w.busy = true
	w.beat()
	defer func() { w.busy = false; w.beat() }()
	dir := sliceproto.JobDir(w.cfg.Jobs, id)
	start := w.cfg.Now()
	elapsed := func() int64 { return w.cfg.Now().Sub(start).Milliseconds() }
	fail := func(code, msg string) {
		w.finish(dir, sliceproto.Result{Code: code, Message: msg, ElapsedMS: elapsed()})
	}
	st := sliceproto.Status{State: sliceproto.StateClaimed, StartedUnix: start.Unix()}
	w.writeStatus(dir, st)

	req, err := w.readRequest(dir)
	if err != nil {
		w.log.Warn("bad request", "job", id, "err", err)
		fail(sliceproto.CodeInvalidRequest, "the request was rejected")
		return
	}
	if sliceproto.Canceled(dir) {
		fail(sliceproto.CodeCanceled, "canceled")
		return
	}
	if err := w.x.ensure(ctx); err != nil {
		w.log.Error("display", "err", err)
		fail(sliceproto.CodeEngineUnavailable, "display unavailable")
		return
	}
	engines := []string{req.Engine}
	if req.Engine == sliceproto.EngineBS && req.Fallback {
		engines = append(engines, sliceproto.EngineOrca)
	}
	var res sliceproto.Result
	for i, name := range engines {
		e, ok := w.cfg.Engines[name]
		if !ok {
			res = sliceproto.Result{Code: sliceproto.CodeEngineUnavailable, Message: "engine not enabled", Engine: name}
			continue
		}
		res = w.attempt(ctx, dir, id, req, e, start)
		res.FellBack = i > 0
		if res.OK || (res.Code != sliceproto.CodeEngineCrash && res.Code != sliceproto.CodeSliceFailed) {
			break
		}
		w.log.Warn("engine failed, trying fallback", "job", id, "engine", name, "code", res.Code)
	}
	res.ElapsedMS = elapsed()
	w.finish(dir, res)
	w.scrub(ctx)
}

func (w *watcher) readRequest(dir string) (sliceproto.Request, error) {
	var req sliceproto.Request
	raw, err := sliceproto.ReadFile(dir, sliceproto.FileRequest, sliceproto.MaxRequestBytes)
	if err != nil {
		return req, err
	}
	if err := sliceproto.DecodeStrict(raw, sliceproto.MaxRequestBytes, &req); err != nil {
		return req, err
	}
	return req, req.Validate()
}

// resolve maps a request to preset files for one engine.
func (w *watcher) resolve(e Engine, req sliceproto.Request) (machine, process string, fils []string, err error) {
	pick := func(id, kind string) (string, error) {
		p, ok := w.manifest.Find(id)
		if !ok || p.Kind != kind || !p.SupportsEngine(e.Name) {
			return "", errUnknownPreset
		}
		return presetFile(e, p)
	}
	if machine, err = pick(req.Machine, sliceproto.KindMachine); err != nil {
		return
	}
	if process, err = pick(req.Process, sliceproto.KindProcess); err != nil {
		return
	}
	for _, id := range req.Filaments {
		var f string
		if f, err = pick(id, sliceproto.KindFilament); err != nil {
			return
		}
		fils = append(fils, f)
	}
	return
}

var errUnknownPreset = errors.New("unknown preset")

// attempt runs one engine on the job and returns the result, without writing it.
func (w *watcher) attempt(ctx context.Context, dir, id string, req sliceproto.Request, e Engine, start time.Time) sliceproto.Result {
	res := sliceproto.Result{Engine: e.Name}
	bad := func(code, msg string) sliceproto.Result { res.Code, res.Message = code, msg; return res }
	machine, process, fils, err := w.resolve(e, req)
	if err != nil {
		if errors.Is(err, errUnknownPreset) {
			return bad(sliceproto.CodeUnknownPreset, "preset not available for this engine")
		}
		w.log.Error("preset file", "job", id, "err", err)
		return bad(sliceproto.CodeEngineUnavailable, "preset file missing")
	}
	work := filepath.Join(dir, sliceproto.DirWork)
	_ = sliceproto.RemoveAllIn(dir, sliceproto.DirWork)
	if err := sliceproto.MkdirIn(dir, sliceproto.DirWork, 0o770); err != nil {
		return bad(sliceproto.CodeInternal, "cannot create work directory")
	}
	defer func() { _ = sliceproto.RemoveAllIn(dir, sliceproto.DirWork) }()
	status := func(state string) {
		w.writeStatus(dir, sliceproto.Status{State: state, Engine: e.Name, StartedUnix: start.Unix(), ElapsedMS: w.cfg.Now().Sub(start).Milliseconds()})
	}
	status(sliceproto.StatePreparing)

	if _, _, err := sliceproto.OpenRegularClose(dir, req.Input); err != nil {
		return bad(sliceproto.CodeInputInvalid, "input file missing")
	}
	input := filepath.Join(dir, req.Input)
	isSTL := req.Input == sliceproto.FileInSTL
	if over := (processOverride{Bed: req.BedType, VolumeTypes: req.NozzleVolumeTypes, Support: req.Support}); over.any() {
		base := process
		if e.Name == sliceproto.EngineOrca {
			base = w.flatProcess(e, req.Process, process)
		}
		if process, err = writeProcessOverride(base, work, over); err != nil {
			w.log.Error("bed override", "job", id, "err", err)
			return bad(sliceproto.CodeUnknownPreset, "process preset cannot take the overrides")
		}
	}
	if e.Name == sliceproto.EngineBS && !isSTL {
		stubbed := filepath.Join(work, "in.3mf")
		if err := w.stubInput(e, input, stubbed, len(req.Filaments)); err != nil {
			w.log.Error("stub input", "job", id, "err", err)
			return bad(sliceproto.CodeInputInvalid, "input could not be prepared")
		}
		input = stubbed
	}
	status(sliceproto.StateSlicing)
	o := w.execEngine(ctx, dir, engineJob{Engine: e, Input: input, IsSTL: isSTL, Plate: req.Plate, Machine: machine, Process: process, Filaments: fils, WorkDir: work, Colour: req.FilamentColour},
		func() { status(sliceproto.StateSlicing) })
	code, ok := mapOutcome(o)
	res.Message = o.Msg
	if rc := o.RC; rc != nil {
		res.ReturnCode = *rc
	} else if o.Exit != 0 {
		res.ReturnCode = o.Exit
	}
	if !ok {
		w.log.Warn("engine failed", "job", id, "engine", e.Name, "code", code, "exit", o.Exit, "tail", o.Tail)
		res.Code = code
		if res.Message == "" {
			res.Message = code
		}
		return res
	}
	status(sliceproto.StateFinishing)
	if err := publishOutput(dir); err != nil {
		w.log.Error("publish output", "job", id, "err", err)
		return bad(sliceproto.CodeSliceFailed, "the engine produced no usable output")
	}
	res.OK = true
	return res
}

// stubInput writes work/in.3mf: the geometry-only 3MF plus the project_settings stub BS needs.
func (w *watcher) stubInput(e Engine, src, dst string, n int) error {
	var tpl []byte
	if e.StubPath != "" {
		if data, err := sliceproto.ReadFile(filepath.Dir(e.StubPath), filepath.Base(e.StubPath), maxStubBytes); err == nil {
			tpl = data
		}
	}
	stub, err := projectSettingsStub(tpl, n)
	if err != nil {
		return err
	}
	return injectStub(src, dst, stub)
}

// publishOutput moves the engine's export to out.gcode.3mf after checking it is a plain, non-empty file. Every
// step stays inside the job directory and the mode is set on the open handle.
func publishOutput(dir string) error {
	src := sliceproto.DirWork + "/" + exportName
	f, fi, err := sliceproto.OpenRegular(dir, src)
	if err != nil {
		return err
	}
	defer f.Close()
	if fi.Size() == 0 || fi.Size() > maxOutputBytes {
		return fmt.Errorf("output size %d", fi.Size())
	}
	if err := f.Chmod(0o660); err != nil {
		return err
	}
	return sliceproto.Move(dir, src, sliceproto.FileOutput)
}

// remove deletes a job directory if the volume's permissions allow it. With the sticky job root (mode 3770,
// owned by the bridge) the slicer may not; the bridge cleans up then.
func (w *watcher) remove(id string) {
	if err := sliceproto.RemoveJob(w.cfg.Jobs, id); err != nil {
		w.log.Debug("remove job dir", "job", id, "err", err)
	}
}

// flatProcess returns the flattened (inherits resolved) copy of a process preset for an Orca bed override.
// Orca's system presets inherit by name, and a copy outside its datadir loses that chain (LIVE: exit -2); the
// flattened Bambu Studio file is complete and Orca reads it (LIVE 2026-11-30: H2D 0.8, PETG HF, Supertack,
// bed 60 C). Falls back to the system file.
func (w *watcher) flatProcess(e Engine, id, fallback string) string {
	p, ok := w.manifest.Find(id)
	if !ok {
		return fallback
	}
	if _, has := p.Files[sliceproto.EngineBS]; !has {
		return fallback
	}
	flat, err := presetFile(Engine{Name: sliceproto.EngineBS, PresetRoot: e.PresetRoot}, p)
	if err != nil {
		return fallback
	}
	return flat
}

// processOverride is what a job changes in the process preset; the zero value changes nothing.
type processOverride struct {
	Bed         string   // curr_bed_type key; empty keeps the preset's plate
	VolumeTypes []string // nozzle_volume_type; empty keeps the preset's
	Support     bool     // enable_support on; false keeps the preset's setting
}

func (o processOverride) any() bool { return o.Bed != "" || len(o.VolumeTypes) > 0 || o.Support }

// writeProcessOverride copies the process preset into work with the override applied. LIVE for Orca: its system
// presets inherit by name, which a copy outside the datadir may lose.
func writeProcessOverride(process, work string, o processOverride) (string, error) {
	raw, err := sliceproto.ReadFile(filepath.Dir(process), filepath.Base(process), maxStubBytes)
	if err != nil {
		return "", err
	}
	m := map[string]any{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	if o.Bed != "" {
		m["curr_bed_type"] = sliceproto.BedTypeNames[o.Bed]
	}
	if len(o.VolumeTypes) > 0 {
		m["nozzle_volume_type"] = o.VolumeTypes // LIVE 2026-12-01: both engines slice High Flow with this key
	}
	if o.Support {
		m["enable_support"] = "1" // support_type stays the preset's (tree(auto) on every H2D process)
	}
	out, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(work, "process.json")
	return dst, sliceproto.WriteAtomic(work, "process.json", out, 0o660)
}
