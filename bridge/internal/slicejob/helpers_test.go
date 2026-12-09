package slicejob

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bbprinter/internal/files"
	"bbprinter/internal/makerworld"
	"bbprinter/internal/sliceproto"
	"bbprinter/internal/threemf"
)

func testManifest() sliceproto.Manifest {
	both := []string{"bs", "orca"}
	return sliceproto.Manifest{Version: 1, Presets: []sliceproto.Preset{
		{ID: "m04", Kind: "machine", Name: "Bambu Lab H2D 0.4 nozzle", Nozzle: "0.4", Engines: both},
		{ID: "m08", Kind: "machine", Name: "Bambu Lab H2D 0.8 nozzle", Nozzle: "0.8", Engines: both},
		{ID: "mx", Kind: "machine", Name: "Bambu Lab X1C 0.4 nozzle", Nozzle: "0.4", Engines: both},
		{ID: "p08", Kind: "process", Name: "0.40mm Standard @BBL H2D 0.8 nozzle", Nozzle: "0.8", Engines: both, LayerHeight: 0.4},
		{ID: "p08q", Kind: "process", Name: "0.24mm Balanced Quality @BBL H2D 0.8 nozzle", Nozzle: "0.8", Engines: both, Default: true},
		{ID: "p04", Kind: "process", Name: "0.20mm Standard @BBL H2D", Nozzle: "0.4", Engines: both},
		{ID: "p-draft", Kind: "process", Name: "0.60mm Draft @BBL H2D 0.8 nozzle", Nozzle: "0.8", Engines: both},
		{ID: "f-pla", Kind: "filament", Name: "Bambu PLA Basic @BBL H2D 0.8 nozzle", Nozzle: "0.8", Engines: both, FilamentType: "PLA", FilamentID: "GFA00", TempMin: 190, TempMax: 240, BedTypesOK: allBeds},
		// Tampered manifest rows: an id that is no filament id, a band beyond the type's cap, an unknown type.
		{ID: "f-evil", Kind: "filament", Name: "Bambu PLA Basic @BBL H2D 0.8 nozzle", Nozzle: "0.8", Engines: both, FilamentType: "PLA", FilamentID: "EVIL", TempMin: 1, TempMax: 900, BedTypesOK: allBeds},
		{ID: "f-hot", Kind: "filament", Name: "Bambu PLA Matte @BBL H2D 0.8 nozzle", Nozzle: "0.8", Engines: both, FilamentType: "PLA", FilamentID: "GFA01", TempMin: 190, TempMax: 300, BedTypesOK: allBeds},
		{ID: "f-odd", Kind: "filament", Name: "Bambu PPS-CF @BBL H2D", Nozzle: "0.8", Engines: both, FilamentType: "PPS-CF", FilamentID: "GFT02", TempMin: 280, TempMax: 300, BedTypesOK: allBeds},
		{ID: "f-petg", Kind: "filament", Name: "Bambu PETG Basic @BBL H2D 0.8 nozzle", Nozzle: "0.8", Engines: []string{"orca"}, FilamentType: "PETG", FilamentID: "GFG00", TempMin: 220, TempMax: 270, BedTypesOK: petgBeds},
		{ID: "f-tpu", Kind: "filament", Name: "Bambu TPU 95A HF @BBL H2D 0.8 nozzle", Nozzle: "0.8", Engines: both, FilamentType: "TPU", FilamentID: "GFU00", TempMin: 200, TempMax: 250, BedTypesOK: allBeds},
		{ID: "f-pla04", Kind: "filament", Name: "Bambu PLA Basic @BBL H2D", Nozzle: "0.4", Engines: both, FilamentType: "PLA", FilamentID: "GFA00", TempMin: 190, TempMax: 240, BedTypesOK: allBeds},
		{ID: "f-pacf", Kind: "filament", Name: "Bambu PA-CF @BBL H2D", Nozzle: "0.8", Engines: both, FilamentType: "PA-CF", FilamentID: "GFN03", TempMin: 260, TempMax: 300, BedTypesOK: warmBeds},
		{ID: "f-pa", Kind: "filament", Name: "Bambu PA6-CF @BBL H2D 0.8 nozzle", Nozzle: "0.8", Engines: both},
	}}
}

type rig struct {
	t      *testing.T
	svc    *Service
	dir    string
	work   string
	up     *fakeUp
	src    *fakeSrc
	slicer *fakeSlicer
}

type fakeUp struct {
	mu   sync.Mutex
	reqs []files.UploadRequest
	body []byte
	err  error
	max  int64
	// gate keeps the upload transferring until closed; nil means it is done at once.
	gate chan struct{}
	// final overrides the finished job (state failed, or gone when missing is set).
	final   *files.Job
	missing bool
}

func (f *fakeUp) UploadStatus(id string) (files.Job, bool) {
	f.mu.Lock()
	gate, final, missing := f.gate, f.final, f.missing
	f.mu.Unlock()
	if missing {
		return files.Job{}, false
	}
	if gate != nil {
		select {
		case <-gate:
		default:
			return files.Job{ID: id, State: files.StateTransferring}, true
		}
	}
	if final != nil {
		return *final, true
	}
	return files.Job{ID: id, State: files.StateDone}, true
}

func (f *fakeUp) MaxUploadBytes() int64 { return f.max }
func (f *fakeUp) Upload(_ context.Context, r files.UploadRequest) (files.UploadResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return files.UploadResult{}, f.err
	}
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return files.UploadResult{}, err
	}
	f.body, r.Body = b, nil
	f.reqs = append(f.reqs, r)
	return files.UploadResult{Job: files.Job{ID: "u_1", Name: r.Name}}, nil
}

type fakeSrc struct {
	token bool
	data  []byte
	err   error
}

func (f *fakeSrc) TokenSet() bool { return f.token }
func (f *fakeSrc) FetchRaw(_ context.Context, _ int64, w io.Writer, max int64, p func(int64)) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	n, err := w.Write(f.data)
	return int64(n), err
}

// genProject builds a raw project 3MF with one object per extruder in ext (settings assign extruders).
func genProject(t testing.TB, ext ...int) []byte {
	t.Helper()
	var model strings.Builder
	model.WriteString(`<?xml version="1.0"?><model xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02"><resources>`)
	var settings strings.Builder
	settings.WriteString(`<config>`)
	for i, e := range ext {
		id := i + 1
		fmt.Fprintf(&model, `<object id="%d" type="model"><mesh><vertices><vertex x="0" y="0" z="0"/><vertex x="1" y="0" z="0"/><vertex x="0" y="1" z="0"/></vertices><triangles><triangle v1="0" v2="1" v3="2"/></triangles></mesh></object>`, id)
		fmt.Fprintf(&settings, `<object id="%d"><metadata key="name" value="o%d"/><metadata key="extruder" value="%d"/></object>`, id, id, e)
	}
	model.WriteString(`</resources><build>`)
	for i := range ext {
		fmt.Fprintf(&model, `<item objectid="%d"/>`, i+1)
	}
	model.WriteString(`</build></model>`)
	settings.WriteString(`<plate><metadata key="plater_id" value="1"/></plate></config>`)
	return zipOf(t, map[string]string{
		"_rels/.rels":      `<Relationships><Relationship Target="/3D/3dmodel.model" Id="a" Type="http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"/></Relationships>`,
		"3D/3dmodel.model": model.String(), "Metadata/model_settings.config": settings.String(),
		"Metadata/project_settings.config": `{"filament_colour":["#FF0000","#00FF00"],"filament_type":["PLA","PETG"]}`,
	})
}

func zipOf(t testing.TB, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range sortedKeys(entries) {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(entries[name]))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sortedKeys(m map[string]string) []string {
	var k []string
	for n := range m {
		k = append(k, n)
	}
	for i := range k {
		for j := i + 1; j < len(k); j++ {
			if k[j] < k[i] {
				k[i], k[j] = k[j], k[i]
			}
		}
	}
	return k
}

// slicedOpts tune the sliced fixture.
type slicedOpts struct {
	model, nozzle, process, machine string
	fils                            []string
	temps                           string
	badMD5, noMD5, noThumbs         bool
	bed                             string
	body                            string
	dropKey                         string
	maps                            string
	modelID                         string
	extruderAttr                    string
	filaments                       int
	volume                          string
}

func defaultSliced() slicedOpts {
	return slicedOpts{bed: "Textured PEI Plate", model: "Bambu Lab H2D", nozzle: "0.8,0.8", process: "0.40mm Standard @BBL H2D 0.8 nozzle", machine: "Bambu Lab H2D 0.8 nozzle",
		fils: []string{"Bambu PLA Basic @BBL H2D 0.8 nozzle"}, temps: "220,220", maps: "2 1", filaments: 1,
		body: "M73 P0 R10\nM140 S60\nM104 S140\nM190 S60 ; wait\nM109 S220\nM141 S0\nM204 S10000\nM620 S1A\nM620.10 A0\nM621 S1A\nM400\nG1 X5\n"}
}

func slicedFile(t testing.TB, o slicedOpts) []byte {
	t.Helper()
	var g strings.Builder
	g.WriteString("; HEADER_BLOCK_START\n; BambuStudio 02.09.02.62\n; HEADER_BLOCK_END\n")
	fmt.Fprintf(&g, "; CONFIG_BLOCK_START\n; printer_model = %s\n; nozzle_diameter = %s\n; printer_settings_id = %s\n; print_settings_id = %s\n; curr_bed_type = %s\n", o.model, o.nozzle, o.machine, o.process, o.bed)
	quoted := make([]string, len(o.fils))
	for i, f := range o.fils {
		quoted[i] = `"` + f + `"`
	}
	fmt.Fprintf(&g, "; filament_settings_id = %s\n; nozzle_temperature = %s\n; nozzle_temperature_initial_layer = 999\n; CONFIG_BLOCK_END\nG1 X1 Y1\n", strings.Join(quoted, ";"), o.temps)
	if o.volume != "" {
		fmt.Fprintf(&g, "; nozzle_volume_type = %s\n", o.volume)
	}
	g.WriteString(o.body)
	gcode := g.String()
	if o.dropKey != "" {
		var keep []string
		for _, l := range strings.Split(gcode, "\n") {
			if !strings.HasPrefix(l, "; "+o.dropKey+" =") {
				keep = append(keep, l)
			}
		}
		gcode = strings.Join(keep, "\n")
	}
	sum := md5.Sum([]byte(gcode))
	md5hex := strings.ToUpper(hex.EncodeToString(sum[:]))
	if o.badMD5 {
		md5hex = strings.Repeat("0", 32)
	}
	var si strings.Builder
	si.WriteString(`<?xml version="1.0" encoding="UTF-8"?><config><header><header_item key="X-BBL-Client-Type" value="slicer"/></header><plate><metadata key="index" value="1"/>`)
	fmt.Fprintf(&si, `<metadata key="printer_model_id" value="%s"/>`, o.modelID)
	fmt.Fprintf(&si, `<metadata key="prediction" value="900"/><metadata key="weight" value="3.5"/><metadata key="nozzle_diameters" value="%s"/><metadata key="filament_maps" value="%s"/>`, o.nozzle, o.maps)
	for i := 1; i <= o.filaments; i++ {
		ext := ""
		if o.extruderAttr != "" {
			ext = ` extruder="` + o.extruderAttr + `"`
		}
		fmt.Fprintf(&si, `<filament id="%d" tray_info_idx="" type="PLA" color="#FF0000" used_m="1.0" used_g="2.0"%s/>`, i, ext)
	}
	si.WriteString(`<object identify_id="5" name="cube"/></plate></config>`)
	entries := map[string]string{
		"[Content_Types].xml":        `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="x"/></Types>`,
		"Metadata/plate_1.gcode":     gcode,
		"Metadata/slice_info.config": si.String(),
	}
	if !o.noMD5 {
		entries["Metadata/plate_1.gcode.md5"] = md5hex
	}
	if !o.noThumbs {
		entries["Metadata/plate_1.png"] = string(placeholderPNG(8))
	}
	return zipOf(t, entries)
}

// fakeSlicer plays the watcher: it keeps watcher.json fresh and answers jobs with a canned behaviour.
type fakeSlicer struct {
	dir     string
	stop    chan struct{}
	wg      sync.WaitGroup
	mu      sync.Mutex
	reqs    []sliceproto.Request
	mode    string // ok, fail:<code>, hang, silent, slow
	sliced  slicedOpts
	rawOut  []byte
	symlink bool
	engines []string
	beat    bool
}

func newRig(t *testing.T, mut func(*Options)) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir(), work: filepath.Join(t.TempDir(), "work")}
	r.up = &fakeUp{max: 95 << 20}
	r.src = &fakeSrc{token: true, data: genProject(t, 1)}
	mf, _ := json.Marshal(testManifest())
	if err := os.WriteFile(filepath.Join(r.dir, "manifest.json"), mf, 0o640); err != nil {
		t.Fatal(err)
	}
	o := Options{Dir: r.dir, WorkDir: r.work, Source: r.src, Up: r.up, Log: slog.New(slog.DiscardHandler),
		Poll: 10 * time.Millisecond, JobTimeout: 20 * time.Second, StaleAfter: 5 * time.Second,
		Free: func(string) (uint64, error) { return 1 << 40, nil }}
	if mut != nil {
		mut(&o)
	}
	svc, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	r.svc = svc
	r.slicer = &fakeSlicer{dir: r.dir, stop: make(chan struct{}), mode: "ok", sliced: defaultSliced(), engines: []string{"bs", "orca"}, beat: true}
	r.slicer.start()
	t.Cleanup(r.slicer.close)
	return r
}

func (f *fakeSlicer) beatOnce() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.beat {
		return
	}
	b, _ := json.Marshal(sliceproto.WatcherStatus{Version: 1, PID: 1, UpdatedUnix: time.Now().Unix(), Engines: f.engines})
	_ = sliceproto.WriteAtomic(f.dir, sliceproto.FileWatcher, b, 0o640)
}

func (f *fakeSlicer) start() {
	f.beatOnce()
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		for {
			select {
			case <-f.stop:
				return
			case <-time.After(10 * time.Millisecond):
			}
			f.beatOnce()
			f.mu.Lock()
			blind := f.mode == "blind"
			f.mu.Unlock()
			if blind { // alive, but cannot see the jobs (wrong group on the job volume)
				continue
			}
			ids, _ := sliceproto.ListJobs(f.dir)
			for _, id := range ids {
				dir := sliceproto.JobDir(f.dir, id)
				if ok, _ := sliceproto.Claim(dir); ok {
					f.handle(dir)
				}
			}
		}
	}()
}

func (f *fakeSlicer) close() { close(f.stop); f.wg.Wait() }

func (f *fakeSlicer) setMode(m string) { f.mu.Lock(); f.mode = m; f.mu.Unlock() }

func (f *fakeSlicer) handle(dir string) {
	raw, _ := sliceproto.ReadFile(dir, sliceproto.FileRequest, 8192)
	var req sliceproto.Request
	_ = json.Unmarshal(raw, &req)
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	mode, opts, out := f.mode, f.sliced, f.rawOut
	f.mu.Unlock()
	status := func(state string) {
		b, _ := json.Marshal(sliceproto.Status{Version: 1, State: state, Engine: req.Engine, UpdatedUnix: time.Now().Unix()})
		_ = sliceproto.WriteAtomic(dir, sliceproto.FileStatus, b, 0o660)
	}
	done := func(r sliceproto.Result) {
		r.Version = 1
		b, _ := json.Marshal(r)
		_ = sliceproto.WriteAtomic(dir, sliceproto.FileResult, b, 0o660)
		_ = sliceproto.Mark(dir, sliceproto.FileDone)
	}
	status("slicing")
	switch {
	case mode == "silent":
		return
	case mode == "hang":
		for !sliceproto.Canceled(dir) {
			status("slicing")
			select {
			case <-f.stop:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
		done(sliceproto.Result{Code: sliceproto.CodeCanceled, Engine: req.Engine})
	case strings.HasPrefix(mode, "fail:"):
		done(sliceproto.Result{Code: strings.TrimPrefix(mode, "fail:"), Engine: req.Engine})
	case mode == "badresult":
		_ = sliceproto.WriteAtomic(dir, sliceproto.FileResult, []byte("{nope"), 0o660)
		_ = sliceproto.Mark(dir, sliceproto.FileDone)
	default:
		if out == nil {
			opts.fils = nameList(req)
			if len(opts.fils) > 1 {
				opts.filaments = len(opts.fils)
			}
			out = slicedFile(f.t(), opts)
		}
		if mode == "nooutput" {
			done(sliceproto.Result{OK: true, Engine: req.Engine})
			return
		}
		if f.symlink {
			_ = os.Symlink("/etc/hosts", filepath.Join(dir, sliceproto.FileOutput))
		} else {
			_ = sliceproto.WriteAtomic(dir, sliceproto.FileOutput, out, 0o660)
		}
		done(sliceproto.Result{OK: true, Engine: req.Engine})
	}
}

func (f *fakeSlicer) t() testing.TB { return nopTB{} }

func nameList(req sliceproto.Request) []string {
	m := map[string]string{}
	for _, p := range testManifest().Presets {
		m[p.ID] = p.Name
	}
	var out []string
	for _, id := range req.Filaments {
		out = append(out, m[id])
	}
	return out
}

func (f *fakeSlicer) lastReq() sliceproto.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.reqs) == 0 {
		return sliceproto.Request{}
	}
	return f.reqs[len(f.reqs)-1]
}

// nopTB lets the fake build fixtures from its goroutine without touching *testing.T.
type nopTB struct{ testing.TB }

func (nopTB) Helper()                   {}
func (nopTB) Fatal(args ...any)         { panic(fmt.Sprint(args...)) }
func (nopTB) Fatalf(f string, a ...any) { panic(fmt.Sprintf(f, a...)) }

func startReq() StartRequest {
	return StartRequest{
		Source: SourceRef{Type: "makerworld", InstanceID: 7}, Plate: 1, ProcessID: "p08", BedType: "textured_plate",
		Filaments: []FilamentChoice{{Index: 1, PresetID: "f-pla", Tray: Tray{AMSID: 0, SlotID: 1}}},
	}
}

func (r *rig) run(req StartRequest) Snapshot {
	r.t.Helper()
	sn, err := r.svc.Start(req)
	if err != nil {
		r.t.Fatalf("start: %v", err)
	}
	return r.finish(sn.SliceID)
}

func (r *rig) finish(id string) Snapshot {
	r.t.Helper()
	if !r.svc.Wait(id, 15*time.Second) {
		sn, _ := r.svc.Status(id)
		r.t.Fatalf("job did not finish: %+v", sn)
	}
	sn, _ := r.svc.Status(id)
	return sn
}

func readZipEntries(t *testing.T, b []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(rc)
		_ = rc.Close()
		m[f.Name] = buf.String()
	}
	return m
}

var (
	_ = threemf.DefaultLimits
	_ = makerworld.ErrBusy
)

// Plates of the system presets per filament group (manifest bed_types_ok).
var (
	allBeds  = []string{"cool_plate", "eng_plate", "hot_plate", "textured_plate", "supertack_plate"}
	petgBeds = []string{"eng_plate", "hot_plate", "textured_plate", "supertack_plate"}
	warmBeds = []string{"eng_plate", "hot_plate", "textured_plate"}
)
