package slicejob

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bbprinter/internal/files"
	"bbprinter/internal/makerworld"
	"bbprinter/internal/sliceproto"
	"bbprinter/internal/tunnel"
)

func TestMakerWorldSingleColourEndToEnd(t *testing.T) {
	r := newRig(t, nil)
	sn := r.run(startReq())
	if sn.State != StateDone || sn.Result == nil || sn.Error != nil {
		t.Fatalf("%+v", sn)
	}
	if !strings.HasPrefix(sn.Result.Name, "makerworld-7-h2d0.8-") || !strings.HasSuffix(sn.Result.Name, ".gcode.3mf") || sn.Result.UploadID != "u_1" || sn.Engine != "bs" {
		t.Errorf("result %+v engine %s", sn.Result, sn.Engine)
	}
	req := r.slicer.lastReq()
	if req.Engine != "bs" || !req.Fallback || req.Machine != "m08" || req.Process != "p08" || req.BedType != "textured_plate" ||
		len(req.Filaments) != 1 || req.Filaments[0] != "f-pla" || req.Plate != 1 || req.Input != "in.3mf" {
		t.Errorf("request %+v", req)
	}
	up := r.up.reqs[0]
	if up.Storage != files.StorageUSB || !up.Overwrite || up.Size != int64(len(r.up.body)) {
		t.Errorf("upload %+v", up)
	}
	got := readZipEntries(t, r.up.body)
	si := got["Metadata/slice_info.config"]
	for _, frag := range []string{`value="O1D"`, `tray_info_idx="GFA00"`, `extruder="0"`} { // filament_maps "2" = right = printjob 0
		if !strings.Contains(si, frag) {
			t.Errorf("slice_info lacks %s:\n%s", frag, si)
		}
	}
	for _, n := range []string{"Metadata/plate_1_small.png", "Metadata/top_1.png", "Metadata/pick_1.png"} {
		if got[n] == "" {
			t.Errorf("missing placeholder %s", n)
		}
	}
	if !strings.Contains(got["[Content_Types].xml"], `Extension="png"`) {
		t.Error("png content type not declared")
	}
	if !bytes.Contains([]byte(got["Metadata/plate_1.gcode"]), []byte("G1 X1 Y1")) {
		t.Error("gcode changed")
	}
	if len(sn.Result.Extruders) != 1 || sn.Result.Extruders[0] != 0 {
		t.Errorf("extruders %v", sn.Result.Extruders)
	}
	// nothing left behind
	if ids, _ := sliceproto.ListJobs(r.dir); len(ids) != 0 {
		t.Errorf("job dirs left: %v", ids)
	}
	if left, _ := os.ReadDir(r.svc.tmpDir()); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
}

func TestTwoColoursGoToOrca(t *testing.T) {
	r := newRig(t, nil)
	r.src.data = genProject(t, 2, 1)
	r.slicer.mu.Lock()
	r.slicer.sliced.maps = "2 1"
	r.slicer.sliced.fils = nil
	r.slicer.mu.Unlock()
	req := startReq()
	req.BedType = "textured_plate"
	req.Filaments = append(req.Filaments, FilamentChoice{Index: 2, PresetID: "f-petg", Tray: Tray{AMSID: 1, SlotID: 0}})
	sn := r.run(req)
	if sn.State != StateDone {
		t.Fatalf("%+v", sn)
	}
	got := r.slicer.lastReq()
	if got.Engine != "orca" || got.Fallback || len(got.Filaments) != 2 {
		t.Errorf("%+v", got)
	}
	if e := sn.Result.Extruders; len(e) != 2 || e[0] != 0 || e[1] != 1 {
		t.Errorf("extruders %v", e)
	}
	si := readZipEntries(t, r.up.body)["Metadata/slice_info.config"]
	if !strings.Contains(si, `tray_info_idx="GFA00"`) || !strings.Contains(si, `tray_info_idx="GFG00"`) {
		t.Errorf("tray ids: %s", si)
	}
}

func TestInputSourceSTLAnd3MF(t *testing.T) {
	r := newRig(t, nil)
	stl := "solid t\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid t\n"
	in, e := r.svc.AddInput(context.Background(), "My Cube.STL", strings.NewReader(stl))
	if e != nil || in.Kind != "stl" || in.Name != "My Cube" || len(in.Plates) != 1 || in.Filaments != 1 {
		t.Fatalf("%+v %v", in, e)
	}
	req := startReq()
	req.Source = SourceRef{Type: "input", InputID: in.ID}
	sn := r.run(req)
	if sn.State != StateDone || !strings.HasPrefix(sn.Result.Name, "My_Cube-h2d0.8-") {
		t.Fatalf("%+v %+v", sn, sn.Error)
	}
	if got := r.slicer.lastReq(); got.Input != "in.stl" {
		t.Errorf("%+v", got)
	}
	// 3MF with two colours
	in3, e := r.svc.AddInput(context.Background(), "multi.3mf", bytes.NewReader(genProject(t, 1, 2)))
	if e != nil || in3.Kind != "3mf" || in3.Filaments != 2 || len(in3.Plates[0].Filaments) != 2 || in3.Plates[0].Filaments[1].Type != "PETG" {
		t.Fatalf("%+v %v", in3, e)
	}
	// wrong colour count for this input
	req.Source.InputID = in3.ID
	if _, e := r.svc.Start(req); e == nil || e.Code != CodeInvalid {
		t.Errorf("count mismatch: %v", e)
	}
	// plate beyond the model
	req.Source.InputID, req.Plate = in.ID, 2
	if _, e := r.svc.Start(req); e == nil || e.Code != CodeInvalid {
		t.Errorf("plate: %v", e)
	}
}

func TestAddInputRejects(t *testing.T) {
	r := newRig(t, nil)
	ctx := context.Background()
	for name, c := range map[string]struct {
		file, body, code string
	}{
		"ext":       {"a.obj", "x", CodeInvalid},
		"empty":     {"a.stl", "", CodeInputInvalid},
		"bad stl":   {"a.stl", "solid x\nbanana\n", CodeInputInvalid},
		"not a zip": {"a.3mf", "nope", CodeInputInvalid},
		"no model":  {"a.3mf", string(zipOf(t, map[string]string{"x": "y"})), CodeInputInvalid},
		"paint gap": {"a.3mf", string(zipOf(t, map[string]string{"3D/3dmodel.model": `<model><resources><object id="1"><mesh><vertices><vertex x="0" y="0" z="0"/></vertices><triangles><triangle v1="0" v2="0" v3="0" paint_color="0C"/></triangles></mesh></object></resources></model>`})), CodeColourLayout},
		"traversal": {"../../x.stl", "solid", CodeInputInvalid},
	} {
		_, e := r.svc.AddInput(ctx, c.file, strings.NewReader(c.body))
		if e == nil || e.Code != c.code {
			t.Errorf("%s: %v want %s", name, e, c.code)
		}
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := r.svc.AddInput(cctx, "a.stl", strings.NewReader("solid")); e == nil {
		t.Error("canceled upload accepted")
	}
	if _, e := r.svc.AddInput(ctx, "a.stl", errAfter{}); e == nil {
		t.Error("broken upload accepted")
	}
	// disk cap
	r2 := newRig(t, func(o *Options) { o.DiskCap = 10 })
	if _, e := r2.svc.AddInput(ctx, "a.stl", strings.NewReader("solid")); e == nil || e.Code != CodeDiskFull {
		t.Errorf("disk cap: %v", e)
	}
	if left, _ := os.ReadDir(r.svc.tmpDir()); len(left) != 0 {
		t.Errorf("temp left: %v", left)
	}
}

type errAfter struct{}

func (errAfter) Read([]byte) (int, error) { return 0, errors.New("reset") }

func TestInputEviction(t *testing.T) {
	now := time.Now()
	r := newRig(t, func(o *Options) { o.Now = func() time.Time { return now } })
	stl := "solid t\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid t\n"
	var first Input
	for i := 0; i < maxInputs+2; i++ {
		in, e := r.svc.AddInput(context.Background(), "a.stl", strings.NewReader(stl))
		if e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			first = in
		}
		now = now.Add(time.Second)
	}
	if _, ok := r.svc.input(first.ID); ok {
		t.Error("oldest input kept past the cap")
	}
	if len(r.svc.sortedInputIDs()) != maxInputs {
		t.Errorf("%d inputs", len(r.svc.sortedInputIDs()))
	}
	now = now.Add(2 * time.Hour)
	if len(func() []string { r.svc.input("x"); return r.svc.sortedInputIDs() }()) != 0 {
		t.Error("stale inputs kept")
	}
}

func TestStartValidation(t *testing.T) {
	r := newRig(t, nil)
	cases := map[string]struct {
		mut  func(*StartRequest)
		code string
	}{
		"plate":        {func(q *StartRequest) { q.Plate = 0 }, CodeInvalid},
		"bed":          {func(q *StartRequest) { q.BedType = "gold" }, CodeInvalid},
		"process":      {func(q *StartRequest) { q.ProcessID = "nope" }, CodeUnknownPreset},
		"off list":     {func(q *StartRequest) { q.ProcessID = "p-draft" }, CodeUnknownPreset},
		"machine id":   {func(q *StartRequest) { q.ProcessID = "m08" }, CodeUnknownPreset},
		"no filaments": {func(q *StartRequest) { q.Filaments = nil }, CodeInvalid},
		"9 colours": {func(q *StartRequest) {
			q.Filaments = nil
			for i := 1; i <= 9; i++ {
				q.Filaments = append(q.Filaments, FilamentChoice{Index: i, PresetID: "f-pla"})
			}
		}, CodeTooManyColours},
		"dup index": {func(q *StartRequest) {
			q.Filaments = []FilamentChoice{{Index: 1, PresetID: "f-pla"}, {Index: 1, PresetID: "f-pla"}}
		}, CodeInvalid},
		"index zero": {func(q *StartRequest) { q.Filaments[0].Index = 0 }, CodeInvalid},
		"filament":   {func(q *StartRequest) { q.Filaments[0].PresetID = "f-pa" }, CodeUnknownPreset},
		"nozzle mix": {func(q *StartRequest) { q.Filaments[0].PresetID = "f-pla04" }, CodeUnknownPreset},
		"tpu on ams": {func(q *StartRequest) {
			q.Filaments[0] = FilamentChoice{Index: 1, PresetID: "f-tpu", Tray: Tray{AMSID: 0}}
		}, CodeInvalid},
		"bad tray":    {func(q *StartRequest) { q.Filaments[0].Tray.SlotID = 9 }, CodeInvalid},
		"bed vs fil":  {func(q *StartRequest) { q.BedType = "cool_plate"; q.Filaments[0].PresetID = "f-petg" }, CodeInvalid},
		"source type": {func(q *StartRequest) { q.Source.Type = "ftp" }, CodeInvalid},
		"instance":    {func(q *StartRequest) { q.Source.InstanceID = 0 }, CodeInvalid},
		"input id":    {func(q *StartRequest) { q.Source = SourceRef{Type: "input", InputID: "ffffffffffffffff"} }, CodeNotFound},
	}
	for name, c := range cases {
		q := startReq()
		q.Filaments = append([]FilamentChoice{}, q.Filaments...)
		c.mut(&q)
		if _, e := r.svc.Start(q); e == nil || e.Code != c.code {
			t.Errorf("%s: %v want %s", name, e, c.code)
		}
	}
	// TPU from the external spool is fine and goes to BS
	q := startReq()
	q.Filaments[0] = FilamentChoice{Index: 1, PresetID: "f-tpu", Tray: Tray{AMSID: 254}}
	if sn := r.run(q); sn.State != StateDone {
		t.Errorf("external TPU: %+v %+v", sn, sn.Error)
	}
	// token missing
	r.src.token = false
	if _, e := r.svc.Start(startReq()); e == nil || e.Code != CodeTokenMissing {
		t.Errorf("token: %v", e)
	}
	// title override
	r.src.token = true
	q = startReq()
	q.Title = "Fancy: Vase/1"
	if sn := r.run(q); sn.Result == nil || !strings.HasPrefix(sn.Result.Name, "Fancy_Vase_1-h2d0.8-") {
		t.Errorf("title: %+v", sn)
	}
}

func TestSlicerAvailability(t *testing.T) {
	r := newRig(t, nil)
	r.slicer.mu.Lock()
	r.slicer.beat = false
	r.slicer.mu.Unlock()
	b := []byte(`{"version":1,"pid":1,"updated_unix":1,"engines":["bs"]}`)
	_ = sliceproto.WriteAtomic(r.dir, sliceproto.FileWatcher, b, 0o640)
	if _, e := r.svc.Start(startReq()); e == nil || e.Code != CodeUnavailable {
		t.Errorf("stale watcher: %v", e)
	}
	if v := r.svc.Presets(); v.Available {
		t.Error("stale watcher reported available")
	}
	_ = os.Remove(filepath.Join(r.dir, sliceproto.FileWatcher))
	if _, e := r.svc.Start(startReq()); e == nil || e.Code != CodeUnavailable {
		t.Errorf("no watcher: %v", e)
	}
	// manifest missing: empty view, start refused
	r.slicer.mu.Lock()
	r.slicer.beat = true
	r.slicer.mu.Unlock()
	r.slicer.beatOnce()
	_ = os.Remove(filepath.Join(r.dir, "manifest.json"))
	if v := r.svc.Presets(); v.Available || len(v.Presets) != 0 || v.BedTypes == nil {
		t.Errorf("view without manifest: %+v", v)
	}
	if _, e := r.svc.Start(startReq()); e == nil || e.Code != CodeUnavailable {
		t.Errorf("no manifest: %v", e)
	}
	// junk manifest
	_ = os.WriteFile(filepath.Join(r.dir, "manifest.json"), []byte("{"), 0o640)
	if _, ok := r.svc.manifest(); ok {
		t.Error("junk manifest accepted")
	}
	// only BS enabled: two colours cannot be sliced
	r2 := newRig(t, nil)
	r2.slicer.mu.Lock()
	r2.slicer.engines = []string{"bs"}
	r2.slicer.mu.Unlock()
	r2.slicer.beatOnce()
	q := startReq()
	q.Filaments = append(q.Filaments, FilamentChoice{Index: 2, PresetID: "f-pla", Tray: Tray{AMSID: 0, SlotID: 2}})
	if _, e := r2.svc.Start(q); e == nil || e.Code != CodeUnavailable {
		t.Errorf("no orca: %v", e)
	}
}

func TestPresetsView(t *testing.T) {
	r := newRig(t, nil)
	v := r.svc.Presets()
	if !v.Available || len(v.Engines) != 2 {
		t.Fatalf("%+v", v)
	}
	ids := map[string]PresetView{}
	for _, p := range v.Presets {
		ids[p.ID] = p
	}
	for _, gone := range []string{"p-draft", "f-pa", "f-evil", "f-hot", "f-odd", "m08", "mx"} {
		if _, ok := ids[gone]; ok {
			t.Errorf("%s passed the allow-list", gone)
		}
	}
	if !ids["p08"].Default || !ids["p08q"].Default || !ids["f-tpu"].ExternalOnly || ids["f-pla"].FilamentID != "GFA00" || ids["f-pla"].TempMin != 190 || ids["f-pla"].TempMax != 240 || ids["f-petg"].BedTypesOK[0] != "eng_plate" {
		t.Errorf("view fields: %+v", ids)
	}
	if len(v.BedTypes) != 5 || v.BedTypes[4] != "supertack_plate" {
		t.Errorf("bed types %v", v.BedTypes)
	}
}

func TestBusyIdempotencyAndCancel(t *testing.T) {
	r := newRig(t, nil)
	r.slicer.setMode("hang")
	body := []byte(`{"a":1}`)
	key := "0123456789abcdef"
	sn, replay, e := r.svc.StartKeyed(key, body, startReq())
	if e != nil || replay {
		t.Fatalf("%v %v", e, replay)
	}
	// same key, same body: the same job
	sn2, replay, e := r.svc.StartKeyed(key, body, startReq())
	if e != nil || !replay || sn2.SliceID != sn.SliceID {
		t.Errorf("replay: %+v %v %v", sn2, replay, e)
	}
	// same key, other body
	if _, _, e := r.svc.StartKeyed(key, []byte("other"), startReq()); e == nil || e.Code != "conflict" {
		t.Errorf("key conflict: %v", e)
	}
	// other key while running
	if _, _, e := r.svc.StartKeyed("fedcba9876543210", body, startReq()); e == nil || e.Code != CodeBusy {
		t.Errorf("busy: %v", e)
	}
	waitFor(t, func() bool { s, _ := r.svc.Status(sn.SliceID); return s.State == StateSlicing })
	if _, ok := r.svc.Cancel("nope"); ok {
		t.Error("cancel of unknown job")
	}
	r.svc.Cancel(sn.SliceID)
	fin := r.finish(sn.SliceID)
	if fin.State != StateCanceled || fin.Error == nil || fin.Error.Code != CodeCanceled {
		t.Errorf("%+v", fin)
	}
	// cancel again is harmless; a new job may start
	if again, ok := r.svc.Cancel(sn.SliceID); !ok || again.State != StateCanceled {
		t.Errorf("%+v", again)
	}
	r.slicer.setMode("ok")
	if sn3 := r.run(startReq()); sn3.State != StateDone {
		t.Errorf("after cancel: %+v", sn3)
	}
	// replay of a job that has been pruned still answers
	r.svc.mu.Lock()
	delete(r.svc.jobs, sn.SliceID)
	r.svc.mu.Unlock()
	if s, replay, e := r.svc.StartKeyed(key, body, startReq()); e != nil || !replay || s.Error == nil {
		t.Errorf("pruned replay: %+v %v %v", s, replay, e)
	}
	if !ValidKey(key) || ValidKey("short") || ValidKey(strings.Repeat("a", 65)) {
		t.Error("ValidKey")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal("condition not met")
}

func TestKeyLimits(t *testing.T) {
	now := time.Now()
	r := newRig(t, func(o *Options) { o.Now = func() time.Time { return now } })
	r.slicer.setMode("fail:slice_failed")
	for i := 0; i < maxKeys; i++ {
		k := strings.Repeat("a", 10) + string(rune('a'+i%26)) + string(rune('a'+i/26)) + "xxxxxx"
		if _, _, e := r.svc.StartKeyed(k, []byte(k), StartRequest{}); e == nil || e.Code != CodeInvalid {
			// failed starts are not remembered, so the table stays empty
			t.Fatalf("%d: %v", i, e)
		}
	}
	r.svc.keysMu.Lock()
	for i := 0; i < maxKeys; i++ {
		r.svc.keys[string(rune('A'+i%26))+strings.Repeat("k", 15)+string(rune('a'+i/26))] = keyEntry{at: now}
	}
	r.svc.keysMu.Unlock()
	if _, _, e := r.svc.StartKeyed("zzzzzzzzzzzzzzzz", nil, startReq()); e == nil || e.Code != "rate_limited" {
		t.Errorf("full key table: %v", e)
	}
	now = now.Add(time.Hour)
	if _, _, e := r.svc.StartKeyed("zzzzzzzzzzzzzzzz", nil, StartRequest{}); e == nil || e.Code != CodeInvalid {
		t.Errorf("expired keys not purged: %v", e)
	}
}

func TestSlicerFailureCodes(t *testing.T) {
	for code, want := range map[string]string{
		"engine_crash": "engine_crash", "slice_failed": "slice_failed", "slice_timeout": "slice_timeout",
		"preset_incompatible": "preset_incompatible", "bed_filament_mismatch": "bed_filament_mismatch",
		"unprintable_area": "unprintable_area", "unknown_preset": "unknown_preset", "input_invalid": "input_invalid",
		"engine_unavailable": "slicer_unavailable", "watcher_restarted": "slicer_unavailable", "invalid_request": "internal",
	} {
		r := newRig(t, nil)
		r.slicer.setMode("fail:" + code)
		sn := r.run(startReq())
		if sn.State != StateFailed || sn.Error == nil || sn.Error.Code != want || sn.Result != nil || strings.Contains(sn.Error.Msg, "\x1b") {
			t.Errorf("%s: %+v %+v", code, sn, sn.Error)
		}
	}
	r := newRig(t, nil)
	r.slicer.setMode("badresult")
	if sn := r.run(startReq()); sn.State != StateFailed || sn.Error.Code != CodeInternal {
		t.Errorf("bad result: %+v %+v", sn, sn.Error)
	}
	r = newRig(t, nil)
	r.slicer.setMode("nooutput")
	if sn := r.run(startReq()); sn.State != StateFailed || sn.Error.Code != CodeValidationFailed {
		t.Errorf("no output: %+v %+v", sn, sn.Error)
	}
	r = newRig(t, nil)
	r.slicer.symlink = true
	if sn := r.run(startReq()); sn.State != StateFailed || sn.Error.Code != CodeValidationFailed {
		t.Errorf("symlink output: %+v %+v", sn, sn.Error)
	}
}

func TestJobTimeoutWritesCancel(t *testing.T) {
	r := newRig(t, func(o *Options) { o.JobTimeout = 200 * time.Millisecond })
	r.slicer.setMode("hang")
	sn := r.run(startReq())
	if sn.State != StateFailed || sn.Error.Code != CodeTimeout {
		t.Errorf("%+v %+v", sn, sn.Error)
	}
}

func TestStaleHeartbeat(t *testing.T) {
	r := newRig(t, func(o *Options) { o.StaleAfter = 1500 * time.Millisecond })
	r.slicer.setMode("silent")
	// the watcher claims the job and then never reports again; its own heartbeat keeps running
	sn := r.run(startReq())
	if sn.State != StateFailed || sn.Error.Code != CodeUnavailable {
		t.Errorf("%+v %+v", sn, sn.Error)
	}
}

func TestUnclaimedJobFails(t *testing.T) {
	r := newRig(t, func(o *Options) { o.StaleAfter = 1500 * time.Millisecond })
	r.slicer.setMode("blind")
	sn := r.run(startReq())
	if sn.State != StateFailed || sn.Error.Code != CodeUnavailable {
		t.Errorf("%+v %+v", sn, sn.Error)
	}
}

func TestOutputRejected(t *testing.T) {
	cases := map[string]struct {
		mut  func(*slicedOpts)
		code string
	}{
		"printer":   {func(o *slicedOpts) { o.model = "Bambu Lab X1 Carbon" }, CodeValidationFailed},
		"nozzle":    {func(o *slicedOpts) { o.nozzle = "0.4,0.4" }, CodeValidationFailed},
		"md5":       {func(o *slicedOpts) { o.badMD5 = true }, CodeValidationFailed},
		"no md5":    {func(o *slicedOpts) { o.noMD5 = true }, CodeValidationFailed},
		"machine":   {func(o *slicedOpts) { o.machine = "Other" }, CodeValidationFailed},
		"process":   {func(o *slicedOpts) { o.process = "0.10mm Fine" }, CodeValidationFailed},
		"filament":  {func(o *slicedOpts) { o.fils = []string{"Bambu ABS"} }, CodeValidationFailed},
		"temp high": {func(o *slicedOpts) { o.temps = "320,320" }, CodeValidationFailed},
		"temp low":  {func(o *slicedOpts) { o.temps = "100" }, CodeValidationFailed},
	}
	for name, c := range cases {
		r := newRig(t, nil)
		o := defaultSliced()
		c.mut(&o)
		raw := slicedFile(t, o)
		r.slicer.mu.Lock()
		r.slicer.rawOut = raw
		r.slicer.mu.Unlock()
		sn := r.run(startReq())
		if sn.State != StateFailed || sn.Error.Code != c.code {
			t.Errorf("%s: %+v %+v", name, sn, sn.Error)
		}
		if len(r.up.reqs) != 0 {
			t.Errorf("%s: rejected output was uploaded", name)
		}
	}
	// garbage and oversize
	r := newRig(t, nil)
	r.slicer.mu.Lock()
	r.slicer.rawOut = []byte("not a zip at all")
	r.slicer.mu.Unlock()
	if sn := r.run(startReq()); sn.State != StateFailed || sn.Error.Code != CodeValidationFailed {
		t.Errorf("garbage: %+v", sn)
	}
	r = newRig(t, nil)
	r.up.max = 100
	if sn := r.run(startReq()); sn.State != StateFailed || sn.Error.Code != CodeTooLarge {
		t.Errorf("oversize: %+v %+v", sn, sn.Error)
	}
}

func TestOutputWithExistingExtruderIsOverwritten(t *testing.T) {
	r := newRig(t, nil)
	o := defaultSliced()
	o.modelID, o.extruderAttr, o.noThumbs = "O1D", "1", false
	r.slicer.mu.Lock()
	r.slicer.rawOut = slicedFile(t, o)
	r.slicer.mu.Unlock()
	if sn := r.run(startReq()); sn.State != StateDone {
		t.Fatalf("%+v %+v", sn, sn.Error)
	}
	si := readZipEntries(t, r.up.body)["Metadata/slice_info.config"]
	// the bridge value wins over whatever the file said: filament_maps "2" = right = printjob 0
	if !strings.Contains(si, `extruder="0"`) || strings.Contains(si, `extruder="1"`) || strings.Count(si, `printer_model_id`) != 1 {
		t.Errorf("extruder not overwritten:\n%s", si)
	}
}

func TestMissingFilamentMapsFailsTheJob(t *testing.T) {
	r := newRig(t, nil)
	o := defaultSliced()
	o.maps = ""
	r.slicer.mu.Lock()
	r.slicer.rawOut = slicedFile(t, o)
	r.slicer.mu.Unlock()
	sn := r.run(startReq())
	if sn.State != StateFailed || sn.Error == nil || sn.Error.Code != CodeValidationFailed {
		t.Fatalf("%+v %+v", sn, sn.Error)
	}
	if r.up.body != nil {
		t.Error("a dead-end file was uploaded")
	}
}

func TestSourceErrors(t *testing.T) {
	for _, c := range []struct {
		err  error
		code string
	}{
		{makerworld.ErrNoToken, CodeTokenMissing}, {makerworld.ErrTooLarge, CodeTooLarge},
		{makerworld.ErrNotFound, CodeSourceUnavailable}, {makerworld.ErrUpstream, CodeSourceUnavailable},
		{makerworld.ErrBadFile, CodeSourceUnavailable},
	} {
		r := newRig(t, nil)
		r.src.err = c.err
		if sn := r.run(startReq()); sn.State != StateFailed || sn.Error.Code != c.code {
			t.Errorf("%v: %+v %+v", c.err, sn, sn.Error)
		}
	}
	r := newRig(t, nil)
	r.src.data = []byte("not a 3mf")
	if sn := r.run(startReq()); sn.State != StateFailed || sn.Error.Code != CodeInputInvalid {
		t.Errorf("junk download: %+v %+v", sn, sn.Error)
	}
	r = newRig(t, nil)
	r.src.data = genProject(t, 1, 2) // two colours, one chosen
	if sn := r.run(startReq()); sn.State != StateFailed || sn.Error.Code != CodeInvalid {
		t.Errorf("colour mismatch: %+v %+v", sn, sn.Error)
	}
	r = newRig(t, nil)
	r.src.data = genProject(t, 1, 2, 3)
	q := startReq()
	if sn := r.run(q); sn.State != StateFailed {
		t.Errorf("three colours: %+v", sn)
	}
	r = newRig(t, nil)
	q = startReq()
	q.Plate = 2
	if sn := r.run(q); sn.State != StateFailed || sn.Error.Code != CodeInvalid {
		t.Errorf("plate: %+v %+v", sn, sn.Error)
	}
}

func TestUploadErrors(t *testing.T) {
	for _, c := range []struct {
		err  error
		code string
	}{
		{files.ErrBusy, CodeUploadFailed}, {files.ErrNoStorage, CodeUploadFailed}, {files.ErrNotConfigured, CodeUploadFailed},
		{files.ErrTooLarge, CodeTooLarge}, {errors.New("x"), CodeUploadFailed},
	} {
		r := newRig(t, nil)
		r.up.err = c.err
		if sn := r.run(startReq()); sn.State != StateFailed || sn.Error.Code != c.code {
			t.Errorf("%v: %+v %+v", c.err, sn, sn.Error)
		}
	}
}

func TestDiskLimits(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Free = func(string) (uint64, error) { return 1 << 20, nil } })
	if _, e := r.svc.Start(startReq()); e == nil || e.Code != CodeDiskFull {
		t.Errorf("low disk: %v", e)
	}
	r = newRig(t, func(o *Options) { o.DiskCap = 1 << 20 })
	if _, e := r.svc.Start(startReq()); e == nil || e.Code != CodeDiskFull {
		t.Errorf("cap: %v", e)
	}
	if u, err := dirUsage(t.TempDir()); u != 0 || err != nil {
		t.Error("usage of an empty dir")
	}
	if free, err := freeBytes(t.TempDir()); err != nil || free == 0 {
		t.Errorf("freeBytes %d %v", free, err)
	}
	if _, err := freeBytes("/nonexistent/dir"); err == nil {
		t.Error("freeBytes of a missing dir")
	}
}

func TestNewSweepsLeftovers(t *testing.T) {
	dir, work := t.TempDir(), filepath.Join(t.TempDir(), "w")
	old := mustJobDir(t, dir, "aaaaaaaaaaaaaaaa")
	_ = os.WriteFile(filepath.Join(old, "in.3mf"), []byte("x"), 0o660)
	_ = os.MkdirAll(filepath.Join(work, "tmp"), 0o700)
	_ = os.WriteFile(filepath.Join(work, "tmp", "stale"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("{}"), 0o640)
	if _, err := New(Options{Dir: dir, WorkDir: work, Up: &fakeUp{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("old job dir kept")
	}
	if _, err := os.Stat(filepath.Join(work, "tmp", "stale")); !os.IsNotExist(err) {
		t.Error("scratch not emptied")
	}
	if _, err := os.Stat(filepath.Join(dir, "manifest.json")); err != nil {
		t.Error("sweep removed the manifest")
	}
	if _, err := New(Options{Dir: dir, WorkDir: "/proc/nope/x"}); err == nil {
		t.Error("unusable work dir accepted")
	}
	s, _ := New(Options{Dir: dir, WorkDir: work})
	if !s.Enabled() {
		t.Error("Enabled")
	}
}

func TestJobPruning(t *testing.T) {
	now := time.Now()
	r := newRig(t, func(o *Options) { o.Now = func() time.Time { return now }; o.StaleAfter = 10 * time.Hour })
	var first string
	for i := 0; i < keptJobs+3; i++ {
		sn := r.run(startReq())
		if i == 0 {
			first = sn.SliceID
		}
		now = now.Add(time.Second)
	}
	if _, ok := r.svc.Status(first); ok {
		t.Error("oldest finished job kept")
	}
	now = now.Add(time.Hour)
	r.svc.mu.Lock()
	r.svc.pruneLocked()
	n := len(r.svc.jobs)
	r.svc.mu.Unlock()
	if n != 0 {
		t.Errorf("%d jobs after retention", n)
	}
}

func TestUploadName(t *testing.T) {
	for in, want := range map[string]string{
		"vase": "vase-h2d0.4-ab12.gcode.3mf", "": "model-h2d0.4-ab12.gcode.3mf", "a/b:c": "a_b_c-h2d0.4-ab12.gcode.3mf",
		"../../x": "x-h2d0.4-ab12.gcode.3mf",
	} {
		if got := uploadName(in, "0.4", "ab12cdef"); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
	long := uploadName(strings.Repeat("ab", 100), "0.8", "ab12cdef")
	if len(long) > 100 || files.ValidateUploadName(long) != nil {
		t.Errorf("long name %q", long)
	}
	for _, in := range []string{"kuip \u00e9\u00e8", "Modern Christmas Decor Set Tree Reindeer Angel", "  [Gift] box + lid  ", "\u00e9\u00e8"} {
		got := uploadName(in, "0.8", "ab12cdef")
		if files.ValidateUploadName(got) != nil || tunnel.ValidName(got) != nil {
			t.Errorf("%q -> %q not valid for both storages", in, got)
		}
	}
	if got := uploadName("Modern Christmas Decor", "0.8", "ab12cdef"); got != "Modern_Christmas_Decor-h2d0.8-ab12.gcode.3mf" {
		t.Errorf("spaces: %q", got)
	}
}

func TestDiskUsageFailsClosed(t *testing.T) {
	r := newRig(t, nil)
	// a job directory the bridge cannot read (planted by the slicer side) must not hide its size
	bad := filepath.Join(r.dir, "aaaaaaaaaaaaaaaa", "locked")
	if err := os.MkdirAll(bad, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(bad, "big"), make([]byte, 1<<20), 0o600)
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(bad, 0o700)
	if os.Geteuid() != 0 {
		if e := r.svc.checkDisk(1); e == nil || e.Code != CodeDiskFull {
			t.Errorf("unreadable dir ignored: %v", e)
		}
	}
	_ = os.Chmod(bad, 0o700)
	if e := r.svc.checkDisk(1); e != nil {
		t.Errorf("readable dir: %v", e)
	}
	// work dir counts too, directories included
	_ = os.WriteFile(filepath.Join(r.work, "tmp", "x"), make([]byte, 4096), 0o600)
	if u, err := dirUsage(r.work); err != nil || u < 4096 {
		t.Errorf("usage %d %v", u, err)
	}
	// sparse files count at their full size: the slicer could fill them afterwards
	sp := filepath.Join(r.work, "tmp", "sparse")
	f, _ := os.Create(sp)
	_ = f.Truncate(5 << 30)
	_ = f.Close()
	if e := r.svc.checkDisk(1); e == nil || e.Code != CodeDiskFull {
		t.Errorf("sparse file ignored: %v", e)
	}
	if u, err := dirUsage(filepath.Join(r.work, "missing")); u != 0 || err != nil {
		t.Errorf("missing dir: %d %v", u, err)
	}
}

func TestGeometryWorkIsSerialised(t *testing.T) {
	r := newRig(t, nil)
	stl := "solid t\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid t\n"
	r.svc.prep <- struct{}{} // someone else is extracting geometry
	done := make(chan *Error, 1)
	go func() {
		_, e := r.svc.AddInput(context.Background(), "a.stl", strings.NewReader(stl))
		done <- e
	}()
	select {
	case <-done:
		t.Fatal("AddInput ran while geometry work was in progress")
	case <-time.After(150 * time.Millisecond):
	}
	// a MakerWorld job waits too, before any slicer request is written
	sn, e := r.svc.Start(startReq())
	if e != nil {
		t.Fatal(e)
	}
	time.Sleep(150 * time.Millisecond)
	if got := r.slicer.lastReq(); got.Engine != "" {
		t.Fatalf("job prepared while the slot was taken: %+v", got)
	}
	if st, _ := r.svc.Status(sn.SliceID); st.State != StatePreparing {
		t.Errorf("state %s", st.State)
	}
	<-r.svc.prep
	if e := <-done; e != nil {
		t.Errorf("AddInput after release: %v", e)
	}
	if fin := r.finish(sn.SliceID); fin.State != StateDone {
		t.Errorf("%+v %+v", fin, fin.Error)
	}
	// a canceled caller does not wait forever
	r.svc.prep <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, e := r.svc.AddInput(ctx, "a.stl", strings.NewReader(stl)); e == nil {
		t.Error("AddInput waited past its context")
	}
	<-r.svc.prep
}

func TestUploadsAreNotBlockedWhileSlicing(t *testing.T) {
	r := newRig(t, nil)
	r.slicer.setMode("hang")
	sn, e := r.svc.Start(startReq())
	if e != nil {
		t.Fatal(e)
	}
	waitFor(t, func() bool { s, _ := r.svc.Status(sn.SliceID); return s.State == StateSlicing })
	stl := "solid t\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid t\n"
	done := make(chan *Error, 1)
	go func() { _, e := r.svc.AddInput(context.Background(), "a.stl", strings.NewReader(stl)); done <- e }()
	select {
	case e := <-done:
		if e != nil {
			t.Error(e)
		}
	case <-time.After(2 * time.Second):
		t.Error("upload blocked by a running slice")
	}
	r.svc.Cancel(sn.SliceID)
	r.finish(sn.SliceID)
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

// PETG prints on SuperTack (system preset plate temperature 60), ABS does not (0).
func TestSuperTackPlateRules(t *testing.T) {
	petg := filament("Bambu PETG HF @BBL H2D 0.8 nozzle", "PETG", "GFG02", 230, 270, petgBeds...)
	abs := filament("Bambu ABS @BBL H2D 0.8 nozzle", "ABS", "GFB00", 240, 280, warmBeds...)
	if !BedOK(petg, "supertack_plate") || BedOK(petg, "cool_plate") {
		t.Errorf("PETG plates wrong")
	}
	if BedOK(abs, "supertack_plate") {
		t.Errorf("ABS must not be allowed on SuperTack")
	}
}
