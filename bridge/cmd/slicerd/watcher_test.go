package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"bbprinter/internal/sliceproto"
)

type env struct {
	jobs, cfgDir string
	w            *watcher
	argsFile     string
}

func manifest() sliceproto.Manifest {
	return sliceproto.Manifest{Version: 1, Presets: []sliceproto.Preset{
		{ID: "m08", Kind: sliceproto.KindMachine, Name: "Machine 0.8", Nozzle: "0.8", Engines: []string{"bs", "orca"}},
		{ID: "p040", Kind: sliceproto.KindProcess, Name: "Proc 0.40", Nozzle: "0.8", Engines: []string{"bs", "orca"}},
		{ID: "f-pla", Kind: sliceproto.KindFilament, Name: "PLA", Engines: []string{"bs", "orca"}},
		{ID: "f-petg", Kind: sliceproto.KindFilament, Name: "PETG", Engines: []string{"orca"}},
	}}
}

func setup(t *testing.T, mut func(*Config)) *env {
	t.Helper()
	e := &env{jobs: t.TempDir(), cfgDir: t.TempDir()}
	mf := manifest()
	for i, p := range mf.Presets {
		mf.Presets[i].Files = map[string]string{}
		for _, root := range []string{"bs", "orca"} {
			rel := root + "/" + p.ID + ".json"
			mf.Presets[i].Files[root] = rel
			_ = os.MkdirAll(filepath.Join(e.cfgDir, root), 0o755)
			_ = os.WriteFile(filepath.Join(e.cfgDir, rel), []byte(`{"name":"`+p.Name+`","layer_height":"0.4"}`), 0o644)
		}
	}
	_ = os.WriteFile(filepath.Join(e.cfgDir, "manifest.json"), mustJSON(mf), 0o644)
	e.argsFile = filepath.Join(t.TempDir(), "args")
	self, _ := os.Executable()
	cfg := Config{
		Jobs: e.jobs, Manifest: filepath.Join(e.cfgDir, "manifest.json"),
		Engines: map[string]Engine{
			"bs":   {Name: "bs", Bin: self, LibPath: "/lib/bs", PresetRoot: e.cfgDir, Timeout: 20 * time.Second},
			"orca": {Name: "orca", Bin: self, LibPath: "/lib/orca", PresetRoot: e.cfgDir, DataDir: "/dd", Timeout: 20 * time.Second},
		},
		Poll: 10 * time.Millisecond, Heartbeat: 20 * time.Millisecond, KillGrace: 200 * time.Millisecond,
		RetainDone: time.Hour, OrphanAge: time.Minute, Display: ":77",
		ExtraEnv: []string{"SLICERD_FAKE=engine", "FAKE_ARGS_FILE=" + e.argsFile},
		Log:      slog.New(slog.DiscardHandler), Now: time.Now,
	}
	t.Setenv("WATCHER_SECRET", "must-not-leak")
	if mut != nil {
		mut(&cfg)
	}
	w, err := newWatcher(cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.w = w
	return e
}

func (e *env) job(t *testing.T, id string, req sliceproto.Request, input string) string {
	t.Helper()
	dir, err := sliceproto.CreateJobDir(e.jobs, id)
	if err != nil {
		t.Fatal(err)
	}
	switch input {
	case "3mf":
		writeZip(t, filepath.Join(dir, "in.3mf"), map[string]string{"3D/3dmodel.model": "<model/>", projectSettingsEntry: "old"})
	case "stl":
		_ = os.WriteFile(filepath.Join(dir, "in.stl"), []byte("solid x\nendsolid"), 0o660)
	}
	if err := sliceproto.WriteAtomic(dir, sliceproto.FileRequest, mustJSON(req), 0o660); err != nil {
		t.Fatal(err)
	}
	if err := sliceproto.Mark(dir, sliceproto.FileReady); err != nil {
		t.Fatal(err)
	}
	return dir
}

func req3mf(engine string) sliceproto.Request {
	return sliceproto.Request{Version: 1, Input: "in.3mf", Engine: engine, Machine: "m08", Process: "p040", Filaments: []string{"f-pla"}, Plate: 2}
}

const id1 = "0123456789abcdef"

func (e *env) run(t *testing.T, id string) sliceproto.Result {
	t.Helper()
	if got := e.w.next(); got != id {
		t.Fatalf("next() = %q, want %q", got, id)
	}
	e.w.runJob(context.Background(), id)
	dir := sliceproto.JobDir(e.jobs, id)
	if !sliceproto.Exists(dir, sliceproto.FileDone) {
		t.Fatal("no DONE marker")
	}
	raw, err := sliceproto.ReadFile(dir, sliceproto.FileResult, 1<<16)
	if err != nil {
		t.Fatal(err)
	}
	var r sliceproto.Result
	if err := sliceproto.DecodeStrict(raw, 1<<16, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func setMode(t *testing.T, bs, orca string) {
	t.Setenv("FAKE_BS_MODE", bs)
	t.Setenv("FAKE_ORCA_MODE", orca)
}

// engine env is explicit, so FAKE_* must travel via ExtraEnv.
func withModes(bs, orca string) func(*Config) {
	return func(c *Config) {
		c.ExtraEnv = append(c.ExtraEnv, "FAKE_BS_MODE="+bs, "FAKE_ORCA_MODE="+orca)
	}
}

func TestSuccessBS3MF(t *testing.T) {
	e := setup(t, withModes("ok", "ok"))
	dir := e.job(t, id1, req3mf("bs"), "3mf")
	r := e.run(t, id1)
	if !r.OK || r.Engine != "bs" || r.Code != "" {
		t.Fatalf("result %+v", r)
	}
	if string(readFile(t, filepath.Join(dir, sliceproto.FileOutput))) != "PK-fake-output" {
		t.Error("output not published")
	}
	if _, err := os.Stat(filepath.Join(dir, "work")); !os.IsNotExist(err) {
		t.Error("work dir left behind")
	}
	args := strings.Split(string(readFile(t, e.argsFile+".bs")), "\n")
	got := strings.Split(args[0], "\x00")
	want := []string{"--slice", "2", "--load-settings"}
	for i, w := range want {
		if got[i] != w {
			t.Fatalf("argv = %q", got)
		}
	}
	joined := strings.Join(got, " ")
	for _, frag := range []string{"bs/m08.json;" + e.cfgDir + "/bs/p040.json", "--load-filaments " + e.cfgDir + "/bs/f-pla.json --export-3mf out.3mf --outputdir"} {
		if !strings.Contains(joined, frag) {
			t.Errorf("argv lacks %q: %s", frag, joined)
		}
	}
	if strings.Contains(joined, "--datadir") {
		t.Error("bs got orca flags")
	}
	// BS input is the stubbed copy inside work/
	if !strings.HasSuffix(got[len(got)-1], "/work/in.3mf") {
		t.Errorf("input = %s", got[len(got)-1])
	}
	env := args[1]
	if !strings.Contains(env, "DISPLAY=:77") || !strings.Contains(env, "LD=/lib/bs") || strings.Contains(env, "must-not-leak") {
		t.Errorf("engine env = %s", env)
	}
	st := readStatus(t, dir)
	if st.State != sliceproto.StateDone {
		t.Errorf("final status %+v", st)
	}
}

func TestOrcaArgsAndBedOverride(t *testing.T) {
	e := setup(t, withModes("ok", "ok"))
	req := req3mf("orca")
	req.Filaments = []string{"f-pla", "f-petg"}
	req.BedType = "textured_plate"
	e.job(t, id1, req, "3mf")
	if r := e.run(t, id1); !r.OK || r.Engine != "orca" {
		t.Fatalf("%+v", r)
	}
	got := strings.Split(strings.Split(string(readFile(t, e.argsFile+".orca")), "\n")[0], "\x00")
	joined := strings.Join(got, " ")
	for _, frag := range []string{"--datadir /dd --slice 2 --allow-newer-file --load-settings", "f-pla.json;" + e.cfgDir + "/orca/f-petg.json", "/work/process.json"} {
		if !strings.Contains(joined, frag) {
			t.Errorf("argv lacks %q: %s", frag, joined)
		}
	}
	if strings.HasSuffix(got[len(got)-1], "/work/in.3mf") {
		t.Error("orca must read the clean job input, not a stubbed copy")
	}
	if strings.Contains(joined, "--load-filament-ids") {
		t.Error("a 3MF names its own extruders; --load-filament-ids makes Orca refuse it")
	}
}

func TestBuildArgsSTL(t *testing.T) {
	bs := buildArgs(engineJob{Engine: Engine{Name: "bs"}, Input: "/j/in.stl", IsSTL: true, Plate: 3, Machine: "m", Process: "p", Filaments: []string{"f"}, WorkDir: "/w"})
	if strings.Join(bs, " ") != "--slice 0 --load-settings m;p --load-filaments f;f --export-3mf out.3mf --outputdir /w /j/in.stl" {
		t.Errorf("bs stl: %q", bs)
	}
	or := buildArgs(engineJob{Engine: Engine{Name: "orca", DataDir: "/dd"}, Input: "/j/in.stl", IsSTL: true, Machine: "m", Process: "p", Filaments: []string{"f"}, WorkDir: "/w"})
	if !strings.Contains(strings.Join(or, " "), "--arrange 1") {
		t.Errorf("orca stl: %q", or)
	}
}

func TestSTLInputAndBedOverrideContent(t *testing.T) {
	e := setup(t, withModes("ok", "ok"))
	req := req3mf("bs")
	req.Input = "in.stl"
	req.BedType = "textured_plate"
	dir := e.job(t, id1, req, "stl")
	if r := e.run(t, id1); !r.OK {
		t.Fatalf("%+v", r)
	}
	_ = dir
	got := string(readFile(t, e.argsFile+".bs"))
	if !strings.Contains(got, "--slice\x000\x00") || !strings.Contains(got, "f-pla.json;"+e.cfgDir+"/bs/f-pla.json") {
		t.Errorf("stl args %q", got)
	}
}

func TestReturnCodeMapping(t *testing.T) {
	for _, c := range []struct {
		mode, code string
	}{
		{"rc:-17", "preset_incompatible"}, {"rc:-61", "bed_filament_mismatch"}, {"rc:-100", "slice_failed"},
		{"rc:-102", "unprintable_area"}, {"exit:139", "engine_crash"}, {"kill", "engine_crash"},
		{"exit:3", "slice_failed"}, {"nooutput", "slice_failed"},
	} {
		e := setup(t, withModes(c.mode, "ok"))
		e.job(t, id1, req3mf("bs"), "3mf")
		r := e.run(t, id1)
		if r.OK || r.Code != c.code {
			t.Errorf("%s: %+v, want %s", c.mode, r, c.code)
		}
	}
}

func TestMessageSanitised(t *testing.T) {
	e := setup(t, withModes("rc:-17", "ok"))
	e.job(t, id1, req3mf("bs"), "3mf")
	r := e.run(t, id1)
	if strings.ContainsRune(r.Message, 0x1b) || r.Message != "engine says no[31m" || r.ReturnCode != -17 {
		t.Errorf("%+v", r)
	}
}

func TestFallbackToOrca(t *testing.T) {
	e := setup(t, withModes("exit:139", "ok"))
	req := req3mf("bs")
	req.Fallback = true
	e.job(t, id1, req, "3mf")
	r := e.run(t, id1)
	if !r.OK || r.Engine != "orca" || !r.FellBack {
		t.Fatalf("%+v", r)
	}
	// preset errors never fall back
	e2 := setup(t, withModes("rc:-17", "ok"))
	e2.job(t, id1, req, "3mf")
	if r := e2.run(t, id1); r.OK || r.Code != "preset_incompatible" || r.FellBack {
		t.Fatalf("%+v", r)
	}
	// no fallback unless asked
	e3 := setup(t, withModes("exit:139", "ok"))
	e3.job(t, id1, req3mf("bs"), "3mf")
	if r := e3.run(t, id1); r.OK || r.Code != "engine_crash" {
		t.Fatalf("%+v", r)
	}
	// fallback target disabled
	e4 := setup(t, func(c *Config) { withModes("exit:139", "ok")(c); delete(c.Engines, "orca") })
	e4.job(t, id1, req, "3mf")
	if r := e4.run(t, id1); r.OK {
		t.Fatalf("%+v", r)
	}
}

func TestTimeoutKillsProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child")
	e := setup(t, func(c *Config) {
		withModes("hang", "ok")(c)
		c.ExtraEnv = append(c.ExtraEnv, "FAKE_CHILD_PID_FILE="+pidFile)
		eng := c.Engines["bs"]
		eng.Timeout = 400 * time.Millisecond
		c.Engines["bs"] = eng
	})
	e.job(t, id1, req3mf("bs"), "3mf")
	r := e.run(t, id1)
	if r.OK || r.Code != "slice_timeout" {
		t.Fatalf("%+v", r)
	}
	assertDead(t, pidFile)
}

func TestCancelKillsProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child")
	e := setup(t, func(c *Config) {
		withModes("hang", "ok")(c)
		c.ExtraEnv = append(c.ExtraEnv, "FAKE_CHILD_PID_FILE="+pidFile)
	})
	dir := e.job(t, id1, req3mf("bs"), "3mf")
	if e.w.next() != id1 {
		t.Fatal("not claimed")
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); e.w.runJob(context.Background(), id1) }()
	waitFor(t, func() bool { _, err := os.Stat(pidFile); return err == nil })
	if err := sliceproto.RequestCancel(dir); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	raw := readFile(t, filepath.Join(dir, sliceproto.FileResult))
	var r sliceproto.Result
	_ = json.Unmarshal(raw, &r)
	if r.OK || r.Code != "canceled" {
		t.Fatalf("%+v", r)
	}
	if readStatus(t, dir).State != sliceproto.StateCanceled {
		t.Error("status not canceled")
	}
	assertDead(t, pidFile)
}

func TestCancelBeforeStart(t *testing.T) {
	e := setup(t, withModes("ok", "ok"))
	dir := e.job(t, id1, req3mf("bs"), "3mf")
	_ = sliceproto.RequestCancel(dir)
	if r := e.run(t, id1); r.OK || r.Code != "canceled" {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(e.argsFile + ".bs"); err == nil {
		t.Error("engine ran despite cancel")
	}
}

func TestHeartbeatWhileRunning(t *testing.T) {
	e := setup(t, func(c *Config) {
		withModes("hang", "ok")(c)
		eng := c.Engines["bs"]
		eng.Timeout = 600 * time.Millisecond
		c.Engines["bs"] = eng
	})
	dir := e.job(t, id1, req3mf("bs"), "3mf")
	_ = e.w.next()
	done := make(chan struct{})
	go func() { e.w.runJob(context.Background(), id1); close(done) }()
	seen := map[int64]bool{}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		select {
		case <-done:
			if len(seen) < 2 {
				t.Fatalf("saw %d distinct elapsed values", len(seen))
			}
			return
		default:
		}
		if raw, err := sliceproto.ReadFile(dir, sliceproto.FileStatus, 4096); err == nil {
			var s sliceproto.Status
			if json.Unmarshal(raw, &s) == nil && s.State == sliceproto.StateSlicing {
				seen[s.ElapsedMS] = true
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("job did not finish")
}

func TestRejects(t *testing.T) {
	cases := map[string]struct {
		mut  func(*sliceproto.Request)
		code string
	}{
		"unknown preset": {func(r *sliceproto.Request) { r.Process = "nope" }, "unknown_preset"},
		"wrong kind":     {func(r *sliceproto.Request) { r.Machine = "p040" }, "unknown_preset"},
		"orca only":      {func(r *sliceproto.Request) { r.Filaments = []string{"f-petg"} }, "unknown_preset"},
	}
	for name, c := range cases {
		e := setup(t, withModes("ok", "ok"))
		r := req3mf("bs")
		c.mut(&r)
		e.job(t, id1, r, "3mf")
		if got := e.run(t, id1); got.OK || got.Code != c.code {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// request.json problems
	e := setup(t, withModes("ok", "ok"))
	dir := e.job(t, id1, req3mf("bs"), "3mf")
	_ = sliceproto.WriteAtomic(dir, sliceproto.FileRequest, []byte(`{"version":1,"unknown":true}`), 0o660)
	if got := e.run(t, id1); got.Code != "invalid_request" {
		t.Errorf("%+v", got)
	}
	// missing input
	e = setup(t, withModes("ok", "ok"))
	dir = e.job(t, id1, req3mf("bs"), "")
	if got := e.run(t, id1); got.Code != "input_invalid" {
		t.Errorf("%+v", got)
	}
	_ = dir
	// engine not enabled
	e = setup(t, func(c *Config) { delete(c.Engines, "orca") })
	e.job(t, id1, req3mf("orca"), "3mf")
	if got := e.run(t, id1); got.Code != "engine_unavailable" {
		t.Errorf("%+v", got)
	}
	// symlinked input is refused
	e = setup(t, withModes("ok", "ok"))
	dir = e.job(t, id1, req3mf("orca"), "")
	_ = os.Symlink("/etc/hosts", filepath.Join(dir, "in.3mf"))
	if got := e.run(t, id1); got.Code != "input_invalid" {
		t.Errorf("symlink input: %+v", got)
	}
	// missing engine binary
	e = setup(t, func(c *Config) { eng := c.Engines["bs"]; eng.Bin = "/nonexistent/engine"; c.Engines["bs"] = eng })
	e.job(t, id1, req3mf("bs"), "3mf")
	if got := e.run(t, id1); got.Code != "engine_unavailable" {
		t.Errorf("%+v", got)
	}
	// preset file missing from the image
	e = setup(t, withModes("ok", "ok"))
	_ = os.Remove(filepath.Join(e.cfgDir, "bs", "f-pla.json"))
	e.job(t, id1, req3mf("bs"), "3mf")
	if got := e.run(t, id1); got.Code != "engine_unavailable" {
		t.Errorf("%+v", got)
	}
}

func TestSweepAndPublish(t *testing.T) {
	e := setup(t, withModes("ok", "ok"))
	// crashed mid-job: CLAIMED without DONE
	crashed := mustJobDir(t, e.jobs, "1111111111111111")
	_ = os.Mkdir(filepath.Join(crashed, "work"), 0o770)
	_ = sliceproto.Mark(crashed, sliceproto.FileClaimed)
	// finished long ago
	old := mustJobDir(t, e.jobs, "2222222222222222")
	_ = sliceproto.Mark(old, sliceproto.FileDone)
	past := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(old, past, past)
	// orphan that never became READY
	orphan := mustJobDir(t, e.jobs, "3333333333333333")
	_ = os.Chtimes(orphan, past, past)
	// fresh READY job is kept
	ready := mustJobDir(t, e.jobs, "4444444444444444")
	_ = sliceproto.Mark(ready, sliceproto.FileReady)
	_ = os.Chtimes(ready, past, past)

	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(150 * time.Millisecond); cancel() }()
	if err := e.w.Run(ctx); err != nil {
		t.Fatal(err)
	}
	raw := readFile(t, filepath.Join(crashed, sliceproto.FileResult))
	var r sliceproto.Result
	_ = json.Unmarshal(raw, &r)
	if r.Code != "watcher_restarted" || !sliceproto.Exists(crashed, sliceproto.FileDone) {
		t.Errorf("crashed job: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(crashed, "work")); !os.IsNotExist(err) {
		t.Error("work not swept")
	}
	for _, gone := range []string{old, orphan} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s survived the sweep", gone)
		}
	}
	// the READY job was picked up by the loop and ran (BS fake needs a valid input: it fails cleanly)
	if !sliceproto.Exists(ready, sliceproto.FileDone) {
		t.Error("READY job was not processed")
	}
	// manifest republished, watcher heartbeat present
	var m sliceproto.Manifest
	if err := sliceproto.DecodeStrict(readFile(t, filepath.Join(e.jobs, "manifest.json")), 1<<20, &m); err != nil || len(m.Presets) != 4 {
		t.Errorf("manifest: %v %+v", err, m)
	}
	var ws sliceproto.WatcherStatus
	if err := sliceproto.DecodeStrict(readFile(t, filepath.Join(e.jobs, "watcher.json")), 4096, &ws); err != nil || ws.PID != os.Getpid() || len(ws.Engines) != 2 {
		t.Errorf("watcher.json: %v %+v", err, ws)
	}
}

func TestNewWatcherRejectsBadManifest(t *testing.T) {
	for name, body := range map[string]string{"junk": "{", "unknown": `{"version":1,"x":1}`, "invalid": `{"version":2,"presets":[]}`} {
		e := setup(t, nil)
		_ = os.WriteFile(filepath.Join(e.cfgDir, "manifest.json"), []byte(body), 0o644)
		cfg := e.w.cfg
		if _, err := newWatcher(cfg); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	e := setup(t, nil)
	_ = os.Remove(filepath.Join(e.cfgDir, "manifest.json"))
	if _, err := newWatcher(e.w.cfg); err == nil {
		t.Error("missing manifest accepted")
	}
}

func TestConfigFromEnv(t *testing.T) {
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	c, err := ConfigFromEnv(get(nil))
	if err != nil || len(c.Engines) != 2 || c.Engines["bs"].Timeout != 300*time.Second || c.Engines["orca"].Timeout != 600*time.Second || c.Jobs != "/jobs" {
		t.Fatalf("%+v %v", c, err)
	}
	c, err = ConfigFromEnv(get(map[string]string{"SLICER_ENGINES": "orca", "SLICERD_TIMEOUT_ORCA": "30", "SLICERD_TIMEOUT_BS": "9999"}))
	if err != nil || len(c.Engines) != 1 || c.Engines["orca"].Timeout != 30*time.Second {
		t.Fatalf("%+v %v", c, err)
	}
	if c, _ := ConfigFromEnv(get(nil)); c.Engines["bs"].Bin != "/opt/bin/bambu-studio" || c.Engines["orca"].Bin != "/opt/bin/orca-slicer" || c.Manifest != "/cfg/manifest.json" || c.Display != ":99" {
		t.Errorf("image defaults: %+v", c)
	}
	if c, _ := ConfigFromEnv(get(map[string]string{"SLICER_CFG": "/x", "SLICER_JOBS": "/y"})); c.Manifest != "/x/manifest.json" || c.Jobs != "/y" || c.Engines["bs"].PresetRoot != "/x" {
		t.Errorf("env overrides: %+v", c)
	}
	if c, _ := ConfigFromEnv(get(map[string]string{"SLICERD_TIMEOUT_ORCA": "9999"})); c.Engines["orca"].Timeout != 600*time.Second {
		t.Error("timeout above cap accepted")
	}
	for name, m := range map[string]map[string]string{
		"unknown engine": {"SLICER_ENGINES": "cura"}, "no engines": {"SLICER_ENGINES": " "},
		"semicolon jobs": {"SLICERD_JOBS": "/a;b"}, "semicolon presets": {"SLICER_CFG": "/a;b"},
	} {
		if _, err := ConfigFromEnv(get(m)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestXvfb(t *testing.T) {
	sock := t.TempDir()
	t.Setenv("SLICERD_FAKE", "xvfb")
	t.Setenv("FAKE_SOCKDIR", sock)
	self, _ := os.Executable()
	x := &xvfb{cfg: XvfbConfig{Bin: self, Display: ":55", SocketDir: sock, Wait: 3 * time.Second}}
	ctx := context.Background()
	if err := x.ensure(ctx); err != nil {
		t.Fatal(err)
	}
	pid := x.cmd.Process.Pid
	if err := x.ensure(ctx); err != nil || x.cmd.Process.Pid != pid {
		t.Error("second ensure restarted a live server")
	}
	// a crashed server is restarted
	_ = syscall.Kill(pid, syscall.SIGKILL)
	<-x.done
	if err := x.ensure(ctx); err != nil || x.cmd.Process.Pid == pid {
		t.Errorf("no restart: %v", err)
	}
	x.stop()
	x.stop()

	if err := (&xvfb{cfg: XvfbConfig{Display: ":1"}}).ensure(ctx); err != nil {
		t.Error("disabled xvfb must be a no-op")
	}
	if err := (&xvfb{cfg: XvfbConfig{Bin: self, Display: "x;1", SocketDir: sock}}).ensure(ctx); err == nil {
		t.Error("bad display accepted")
	}
	if err := (&xvfb{cfg: XvfbConfig{Bin: "/nonexistent", Display: ":1", SocketDir: sock}}).ensure(ctx); err == nil {
		t.Error("missing binary accepted")
	}
	t.Setenv("FAKE_XVFB_FAIL", "1")
	if err := (&xvfb{cfg: XvfbConfig{Bin: self, Display: ":56", SocketDir: sock, Wait: time.Second}}).ensure(ctx); err == nil {
		t.Error("exiting xvfb accepted")
	}
	t.Setenv("FAKE_XVFB_FAIL", "")
	t.Setenv("FAKE_XVFB_NOSOCK", "1")
	slow := &xvfb{cfg: XvfbConfig{Bin: self, Display: ":57", SocketDir: sock, Wait: 150 * time.Millisecond}}
	if err := slow.ensure(ctx); err == nil {
		t.Error("xvfb without socket accepted")
	}
	slow.stop()
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	slow2 := &xvfb{cfg: XvfbConfig{Bin: self, Display: ":58", SocketDir: sock, Wait: time.Second}}
	if err := slow2.ensure(cctx); err == nil {
		t.Error("canceled context accepted")
	}
	slow2.stop()
}

func TestRunFailsWithoutDisplay(t *testing.T) {
	e := setup(t, func(c *Config) {
		c.Xvfb = XvfbConfig{Bin: "/nonexistent", Display: ":1", SocketDir: t.TempDir(), Wait: time.Second}
	})
	if err := e.w.Run(context.Background()); err == nil {
		t.Error("run without display succeeded")
	}
}

func TestStub(t *testing.T) {
	b, err := projectSettingsStub(nil, 2)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if len(m["filament_map"].([]any)) != 2 || len(m["flush_volumes_matrix"].([]any)) != 8 || len(m["flush_volumes_vector"].([]any)) != 4 || len(m["flush_multiplier"].([]any)) != 2 {
		t.Errorf("minimal stub: %v", m)
	}
	if m["wipe_tower_x"].([]any)[0] != "260" {
		t.Errorf("wipe tower: %v", m["wipe_tower_x"])
	}
	tpl := `{"filament_colour":["#112233"],"filament_map":["2"],"other":"keep","wipe_tower_x":"15","wipe_tower_y":["220"]}`
	b, err = projectSettingsStub([]byte(tpl), 3)
	if err != nil {
		t.Fatal(err)
	}
	m = map[string]any{}
	_ = json.Unmarshal(b, &m)
	cols := m["filament_colour"].([]any)
	if len(cols) != 3 || cols[2] != "#112233" || m["other"] != "keep" || m["wipe_tower_x"] != "260" || m["wipe_tower_y"].([]any)[0] != "220" {
		t.Errorf("template stub: %v", m)
	}
	if _, ok := m["filament_nozzle_map"]; ok {
		t.Error("template keys that were absent must stay absent")
	}
	for _, n := range []int{0, 65} {
		if _, err := projectSettingsStub(nil, n); err == nil {
			t.Errorf("n=%d accepted", n)
		}
	}
	if _, err := projectSettingsStub([]byte("{"), 1); err == nil {
		t.Error("broken template accepted")
	}
	// zip injection replaces the old entry and copies the rest raw
	dir := t.TempDir()
	writeZip(t, filepath.Join(dir, "a.3mf"), map[string]string{"3D/3dmodel.model": "<m/>", projectSettingsEntry: "old"})
	if err := injectStub(filepath.Join(dir, "a.3mf"), filepath.Join(dir, "b.3mf"), []byte("NEW")); err != nil {
		t.Fatal(err)
	}
	got := readZip(t, filepath.Join(dir, "b.3mf"))
	if got[projectSettingsEntry] != "NEW" || got["3D/3dmodel.model"] != "<m/>" || len(got) != 2 {
		t.Errorf("%v", got)
	}
	if err := injectStub(filepath.Join(dir, "a.3mf"), filepath.Join(dir, "b.3mf"), nil); err == nil {
		t.Error("existing destination overwritten")
	}
	_ = os.WriteFile(filepath.Join(dir, "bad.3mf"), []byte("not a zip"), 0o600)
	if err := injectStub(filepath.Join(dir, "bad.3mf"), filepath.Join(dir, "c.3mf"), nil); err == nil {
		t.Error("non-zip accepted")
	}
	if err := injectStub(filepath.Join(dir, "missing"), filepath.Join(dir, "d.3mf"), nil); err == nil {
		t.Error("missing input accepted")
	}
}

func TestStubTemplateFromDisk(t *testing.T) {
	e := setup(t, withModes("ok", "ok"))
	tplPath := filepath.Join(e.cfgDir, "tpl.json")
	_ = os.WriteFile(tplPath, []byte(`{"keepme":"yes"}`), 0o644)
	eng := e.w.cfg.Engines["bs"]
	eng.StubPath = tplPath
	dir := t.TempDir()
	writeZip(t, filepath.Join(dir, "in.3mf"), map[string]string{"a": "b"})
	if err := e.w.stubInput(eng, filepath.Join(dir, "in.3mf"), filepath.Join(dir, "out.3mf"), 2); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readZip(t, filepath.Join(dir, "out.3mf"))[projectSettingsEntry], "keepme") {
		t.Error("template not used")
	}
}

func TestMapOutcomeAndHelpers(t *testing.T) {
	rc := func(n int) *int { return &n }
	cases := []struct {
		o    outcome
		code string
		ok   bool
	}{
		{outcome{}, "", true},
		{outcome{RC: rc(0)}, "", true},
		{outcome{Exit: 239}, "preset_incompatible", false},
		{outcome{Exit: 156}, "slice_failed", false},
		{outcome{Exit: 1, RC: rc(0)}, "slice_failed", false},
		{outcome{RC: rc(139)}, "engine_crash", false},
		{outcome{Canceled: true, TimedOut: true}, "canceled", false},
		{outcome{StartErr: os.ErrNotExist}, "engine_unavailable", false},
	}
	for i, c := range cases {
		if code, ok := mapOutcome(c.o); code != c.code || ok != c.ok {
			t.Errorf("%d: got %q %v, want %q %v", i, code, ok, c.code, c.ok)
		}
	}
	if got := sanitize("a\x00béc\n"+strings.Repeat("x", 300), 10); len(got) > 10 || strings.ContainsAny(got, "\x00\né") {
		t.Errorf("sanitize = %q", got)
	}
	tb := &tailBuffer{max: 5}
	_, _ = tb.Write([]byte("abc"))
	_, _ = tb.Write([]byte("defgh"))
	if tb.String() != "defgh" {
		t.Errorf("tail = %q", tb.String())
	}
	if _, err := presetFile(Engine{Name: "bs", PresetRoot: "/nonexistent"}, sliceproto.Preset{Kind: "machine", Name: "x", Files: map[string]string{"bs": "m.json"}}); err == nil {
		t.Error("missing preset file accepted")
	}
	if _, err := presetFile(Engine{Name: "bs"}, sliceproto.Preset{Kind: "machine", Name: "../x"}); err == nil {
		t.Error("unsafe preset name accepted")
	}
	if rc, msg := readEngineResult(t.TempDir()); rc != nil || msg != "" {
		t.Error("missing engine result must be empty")
	}
	d := t.TempDir()
	_ = os.WriteFile(filepath.Join(d, "result.json"), []byte("junk"), 0o600)
	if rc, _ := readEngineResult(d); rc != nil {
		t.Error("junk engine result parsed")
	}
	if itoa(7) != strconv.Itoa(7) {
		t.Error("itoa")
	}
}

func TestPublishOutputRefusals(t *testing.T) {
	dir := t.TempDir()
	work := filepath.Join(dir, "work")
	_ = os.Mkdir(work, 0o770)
	if err := publishOutput(dir); err == nil {
		t.Error("missing output accepted")
	}
	_ = os.WriteFile(filepath.Join(work, exportName), nil, 0o600)
	if err := publishOutput(dir); err == nil {
		t.Error("empty output accepted")
	}
	_ = os.Remove(filepath.Join(work, exportName))
	_ = os.Symlink("/etc/hosts", filepath.Join(work, exportName))
	if err := publishOutput(dir); err == nil {
		t.Error("symlinked output accepted")
	}
	_ = os.Remove(filepath.Join(work, exportName))
	_ = os.WriteFile(filepath.Join(work, exportName), []byte("ok"), 0o600)
	if err := publishOutput(dir); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "out.gcode.3mf")); err != nil || fi.Mode().Perm() != 0o660 {
		t.Errorf("published output: %v %v", fi, err)
	}
	// work replaced by a symlink to elsewhere: nothing is published from outside
	other := t.TempDir()
	_ = os.WriteFile(filepath.Join(other, exportName), []byte("evil"), 0o600)
	d2 := t.TempDir()
	_ = os.Symlink(other, filepath.Join(d2, "work"))
	if err := publishOutput(d2); err == nil {
		t.Error("output published through a symlinked work dir")
	}
}

func TestBedOverrideErrors(t *testing.T) {
	d := t.TempDir()
	if _, err := writeProcessOverride(filepath.Join(d, "missing.json"), d, processOverride{Bed: "cool_plate"}); err == nil {
		t.Error("missing process accepted")
	}
	_ = os.WriteFile(filepath.Join(d, "bad.json"), []byte("["), 0o600)
	if _, err := writeProcessOverride(filepath.Join(d, "bad.json"), d, processOverride{Bed: "cool_plate"}); err == nil {
		t.Error("junk process accepted")
	}
	_ = os.WriteFile(filepath.Join(d, "ok.json"), []byte(`{"a":"b"}`), 0o600)
	out, err := writeProcessOverride(filepath.Join(d, "ok.json"), d, processOverride{Bed: "textured_plate"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	_ = json.Unmarshal(readFile(t, out), &m)
	if m["curr_bed_type"] != "Textured PEI Plate" || m["a"] != "b" {
		t.Errorf("%v", m)
	}
}

func readFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func readStatus(t *testing.T, dir string) sliceproto.Status {
	t.Helper()
	var s sliceproto.Status
	if err := json.Unmarshal(readFile(t, filepath.Join(dir, sliceproto.FileStatus)), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal("condition not met")
}

func assertDead(t *testing.T, pidFile string) {
	t.Helper()
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(string(b))
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
	}
	t.Errorf("grandchild %d survived", pid)
}

func TestScrubAfterJob(t *testing.T) {
	home, tmp := t.TempDir(), t.TempDir()
	sock := filepath.Join(tmp, ".X11-unix")
	_ = os.MkdirAll(sock, 0o755)
	t.Setenv("SLICERD_FAKE", "xvfb")
	t.Setenv("FAKE_SOCKDIR", sock)
	self, _ := os.Executable()
	reaped := 0
	e := setup(t, func(c *Config) {
		withModes("ok", "ok")(c)
		c.Xvfb = XvfbConfig{Bin: self, Display: ":66", SocketDir: sock, Wait: 3 * time.Second}
		c.Scrub = []string{home, tmp}
		c.Reap = func() { reaped++ }
	})
	if err := e.w.x.ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	firstPID := e.w.x.cmd.Process.Pid
	defer e.w.x.stop()
	// leftovers an engine could plant: files, a dir, a hidden file, a symlink to something precious
	precious := filepath.Join(t.TempDir(), "precious")
	_ = os.WriteFile(precious, []byte("keep"), 0o600)
	for _, d := range []string{home, tmp} {
		_ = os.WriteFile(filepath.Join(d, "leftover"), []byte("x"), 0o600)
		_ = os.MkdirAll(filepath.Join(d, ".cache", "deep"), 0o700)
		_ = os.WriteFile(filepath.Join(d, ".cache", "deep", "f"), []byte("x"), 0o600)
		_ = os.Symlink(precious, filepath.Join(d, "link"))
	}
	e.job(t, id1, req3mf("bs"), "3mf")
	if r := e.run(t, id1); !r.OK {
		t.Fatalf("%+v", r)
	}
	if reaped != 1 {
		t.Errorf("reap hook ran %d times", reaped)
	}
	for _, d := range []string{home, tmp} {
		ents, _ := os.ReadDir(d)
		for _, en := range ents {
			if en.Name() != ".X11-unix" {
				t.Errorf("%s still holds %s", d, en.Name())
			}
		}
	}
	if b, _ := os.ReadFile(precious); string(b) != "keep" {
		t.Error("scrub followed a symlink")
	}
	if fi, err := os.Stat(sock); err != nil || !fi.IsDir() {
		t.Errorf("X socket dir must survive: %v", err)
	}
	if e.w.x.cmd == nil || e.w.x.cmd.Process.Pid == firstPID {
		t.Error("Xvfb was not restarted")
	}
	if _, err := os.Stat(filepath.Join(sock, "X66")); err != nil {
		t.Errorf("restarted Xvfb has no socket: %v", err)
	}
}

func TestReapAllIsInertOutsideInit(t *testing.T) {
	// the real hook kills every process of the user; it must refuse to run unless it is PID 1
	if os.Getpid() == 1 {
		t.Skip()
	}
	if reapAll() {
		t.Error("reapAll acted although not PID 1")
	}
	cfg, _ := ConfigFromEnv(func(string) string { return "" })
	if cfg.Reap != nil {
		t.Error("Reap must only be wired when running as PID 1")
	}
	if len(cfg.Scrub) == 0 {
		t.Error("scrub dirs missing from the production config")
	}
}

func TestScrubKeepsRunningJobsFromFailing(t *testing.T) {
	// a failed job is scrubbed too
	home := t.TempDir()
	e := setup(t, func(c *Config) { withModes("exit:139", "ok")(c); c.Scrub = []string{home}; c.Reap = func() {} })
	_ = os.WriteFile(filepath.Join(home, "x"), nil, 0o600)
	e.job(t, id1, req3mf("bs"), "3mf")
	_ = e.run(t, id1)
	if ents, _ := os.ReadDir(home); len(ents) != 0 {
		t.Error("failed job not scrubbed")
	}
}

// mustJobDir creates a job directory or stops the test: a silent failure would leave an empty path and the
// following writes would land in the working directory.
func mustJobDir(t testing.TB, root, id string) string {
	t.Helper()
	dir, err := sliceproto.CreateJobDir(root, id)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestScrubRepublishesManifestAndHeartbeat(t *testing.T) {
	e := setup(t, func(c *Config) { withModes("ok", "ok")(c); c.Reap = func() {} })
	e.job(t, id1, req3mf("bs"), "3mf")
	// the slicer side swaps the published files for junk during the job; the next one must see the real ones
	mf := filepath.Join(e.jobs, "manifest.json")
	wj := filepath.Join(e.jobs, "watcher.json")
	_ = os.WriteFile(mf, []byte(`{"version":1,"presets":[]}`), 0o640)
	_ = os.Remove(wj)
	if r := e.run(t, id1); !r.OK {
		t.Fatalf("%+v", r)
	}
	var m sliceproto.Manifest
	if err := sliceproto.DecodeStrict(readFile(t, mf), 1<<20, &m); err != nil || len(m.Presets) != 4 {
		t.Errorf("manifest not republished: %v %+v", err, m)
	}
	var ws sliceproto.WatcherStatus
	if err := sliceproto.DecodeStrict(readFile(t, wj), 4096, &ws); err != nil || ws.Busy || ws.PID != os.Getpid() {
		t.Errorf("watcher.json: %v %+v", err, ws)
	}
}

func TestOrcaBedOverrideUsesFlatProcess(t *testing.T) {
	e := setup(t, nil)
	orca := e.w.cfg.Engines["orca"]
	if got, want := e.w.flatProcess(orca, "p040", "fallback"), filepath.Join(e.cfgDir, "bs", "p040.json"); got != want {
		t.Errorf("flatProcess = %q, want %q", got, want)
	}
	if got := e.w.flatProcess(orca, "nope", "fallback"); got != "fallback" {
		t.Errorf("unknown id = %q", got)
	}
}
