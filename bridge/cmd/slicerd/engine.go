package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"bbprinter/internal/sliceproto"
)

const exportName = "out.3mf" // bare file name: BS and Orca resolve it against --outputdir

// engineJob is everything one engine run needs, already resolved and safe.
type engineJob struct {
	Engine    Engine
	Input     string // absolute path of the input file
	IsSTL     bool
	Plate     int
	Machine   string // absolute preset file paths
	Process   string
	Filaments []string
	WorkDir   string
	Colour    string // "#RRGGBB" for the preview, validated by sliceproto; empty = the slicer's default
}

// buildArgs is the engine command line (spike 1 and 2). Only fixed names and resolved preset paths appear:
// no user string ever reaches argv.
func buildArgs(j engineJob) []string {
	plate := j.Plate
	if j.IsSTL || plate < 0 {
		plate = 0
	}
	fils := j.Filaments
	// Spike 1: BS wants one filament entry per extruder on the STL route.
	if j.Engine.Name == sliceproto.EngineBS && j.IsSTL && len(fils) == 1 {
		fils = []string{fils[0], fils[0]}
	}
	var a []string
	if j.Engine.Name == sliceproto.EngineOrca && j.Engine.DataDir != "" {
		a = append(a, "--datadir", j.Engine.DataDir) // the image wrapper normally adds this itself
	}
	a = append(a, "--slice", itoa(plate))
	if j.Engine.Name == sliceproto.EngineOrca {
		a = append(a, "--allow-newer-file")
		// --load-filament-ids assigns a filament per input file: right for STLs, but a 3MF already names each
		// part's extruder and Orca refuses the pair (LIVE 2026-11-30: return -2 on a MakerWorld 3MF).
		if j.IsSTL {
			a = append(a, "--load-filament-ids", filamentIDs(len(fils)), "--arrange", "1")
		}
		if j.Colour != "" {
			a = append(a, "--filament-colour", j.Colour) // LIVE 2026-12-02: the preview follows this colour
		}
	}
	a = append(a,
		"--load-settings", j.Machine+";"+j.Process,
		"--load-filaments", strings.Join(fils, ";"),
		"--export-3mf", exportName,
		"--outputdir", j.WorkDir,
		j.Input,
	)
	return a
}

func filamentIDs(n int) string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = itoa(i + 1)
	}
	return strings.Join(ids, ",")
}

// engineEnv is a minimal, explicit environment: nothing from the watcher's own environment leaks in.
func (c Config) engineEnv(e Engine) []string {
	env := []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"LC_ALL=C",
		"XDG_SESSION_TYPE=x11",
		"DISPLAY=" + c.Display,
	}
	if e.LibPath != "" {
		env = append(env, "LD_LIBRARY_PATH="+e.LibPath)
	}
	for _, k := range []string{"HOME", "TMPDIR"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return append(env, c.ExtraEnv...)
}

// outcome is what an engine run produced, before it is mapped to a result code.
type outcome struct {
	Exit     int // process exit code, -1 when killed by a signal
	Signaled bool
	TimedOut bool
	Canceled bool
	StartErr error
	RC       *int // return_code from the engine's own result.json
	Msg      string
	Tail     string // last bytes of stdout/stderr, for the log only
}

// execEngine runs the engine in its own process group and supervises it: wall timeout, CANCEL file, heartbeat.
func (w *watcher) execEngine(ctx context.Context, jobDir string, j engineJob, hb func()) outcome {
	cmd := exec.Command(j.Engine.Bin, buildArgs(j)...)
	cmd.Dir = j.WorkDir
	cmd.Env = w.cfg.engineEnv(j.Engine)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	tail := &tailBuffer{max: 4 << 10}
	cmd.Stdout, cmd.Stderr = tail, tail
	if err := cmd.Start(); err != nil {
		return outcome{StartErr: err}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var o outcome
	deadline := time.NewTimer(j.Engine.Timeout)
	defer deadline.Stop()
	poll := time.NewTicker(w.cfg.Poll)
	defer poll.Stop()
	lastBeat := w.cfg.Now()
	kill := func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(w.cfg.KillGrace):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-done
		}
		// Anything the engine left behind in its group dies with it.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	var waitErr error
loop:
	for {
		select {
		case waitErr = <-done:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			break loop
		case <-deadline.C:
			o.TimedOut = true
			kill()
			break loop
		case <-ctx.Done():
			o.Canceled = true
			kill()
			break loop
		case <-poll.C:
			if sliceproto.Canceled(jobDir) {
				o.Canceled = true
				kill()
				break loop
			}
			if now := w.cfg.Now(); now.Sub(lastBeat) >= w.cfg.Heartbeat {
				lastBeat = now
				hb()
			}
		}
	}
	o.Tail = tail.String()
	if o.TimedOut || o.Canceled {
		return o
	}
	o.Exit = 0
	var ee *exec.ExitError
	if errors.As(waitErr, &ee) {
		o.Exit = ee.ExitCode()
		if st, ok := ee.Sys().(syscall.WaitStatus); ok && st.Signaled() {
			o.Signaled = true
			o.Exit = 128 + int(st.Signal())
		}
	} else if waitErr != nil {
		o.StartErr = waitErr
	}
	o.RC, o.Msg = readEngineResult(j.WorkDir)
	return o
}

// readEngineResult pulls return_code and error_string from the engine's own result.json, tolerantly.
func readEngineResult(work string) (*int, string) {
	data, err := sliceproto.ReadFile(work, "result.json", maxEngineJSON)
	if err != nil {
		return nil, ""
	}
	var r struct {
		ReturnCode  *int   `json:"return_code"`
		ErrorString string `json:"error_string"`
	}
	if json.Unmarshal(data, &r) != nil {
		return nil, ""
	}
	return r.ReturnCode, sanitize(r.ErrorString, 160)
}

// mapOutcome turns an engine run into a result code. ok is true only for a clean exit with return code 0.
func mapOutcome(o outcome) (code string, ok bool) {
	switch {
	case o.Canceled:
		return sliceproto.CodeCanceled, false
	case o.TimedOut:
		return sliceproto.CodeSliceTimeout, false
	case o.StartErr != nil:
		return sliceproto.CodeEngineUnavailable, false
	case o.Signaled || o.Exit == 139:
		return sliceproto.CodeEngineCrash, false
	}
	rc := 0
	switch {
	case o.RC != nil:
		rc = *o.RC
	case o.Exit != 0:
		rc = int(int8(o.Exit)) // exit codes wrap: -17 arrives as 239
	}
	if rc == 0 && o.Exit == 0 {
		return "", true
	}
	switch rc {
	case -17:
		return sliceproto.CodePresetIncompatible, false
	case -61:
		return sliceproto.CodeBedFilamentMatch, false
	case -102:
		return sliceproto.CodeUnprintableArea, false
	case 139:
		return sliceproto.CodeEngineCrash, false
	}
	return sliceproto.CodeSliceFailed, false
}

// sanitize keeps printable ASCII only and bounds the length: engine text is untrusted.
func sanitize(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= max {
			break
		}
		if r >= 0x20 && r < 0x7f {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	max int
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return sanitize(string(t.buf), t.max) }

// presetFile resolves a preset to its file under the engine's preset root, refusing anything unsafe.
func presetFile(e Engine, p sliceproto.Preset) (string, error) {
	rel, ok := p.Files[e.Name]
	if !ok {
		rel = p.Kind + "/" + p.Name + ".json"
	}
	if !sliceproto.SafeRelPath(rel) {
		return "", errors.New("unsafe preset path")
	}
	full := filepath.Join(e.PresetRoot, filepath.FromSlash(rel))
	f, _, err := sliceproto.OpenRegular(filepath.Dir(full), filepath.Base(full))
	if err != nil {
		return "", err
	}
	_ = f.Close()
	return full, nil
}
