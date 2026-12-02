package printer

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func printState(t map[string]any) map[string]any {
	return map[string]any{"print": map[string]any{
		"gcode_state": "IDLE",
		"ams": map[string]any{"ams": []any{map[string]any{"id": "0", "info": "3", "tray": []any{
			map[string]any{"id": "0", "tray_type": "PLA Basic", "tray_color": "ff0000ff", "state": 11},
			map[string]any{"id": "1", "state": 10},
		}}}},
		"vir_slot": []any{map[string]any{"id": "255", "tray_type": "TPU", "state": 11}},
		"device":   map[string]any{"nozzle": map[string]any{"info": []any{map[string]any{"id": 0, "diameter": "0.4"}, map[string]any{"id": 1, "diameter": 0.6}}}},
	}}
}

func goodParams() ProjectFileParams {
	return ProjectFileParams{
		Param: "Metadata/plate_1.gcode", URL: PrintURLPrefix + "a.gcode.3mf", SubtaskName: "a", UseAMS: true,
		AMSMapping: []int{0}, AMSMapping2: []AMSRef{{0, 0}},
		AutoBedLevel: 2, ExtrudeCali: 2, NozzleOffset: 2,
		Expect: []TrayExpect{{AMSID: 0, SlotID: 0, Family: "PLA"}},
	}
}

func enablePrint(t *testing.T) {
	t.Helper()
	EnablePrintStart(true)
	t.Cleanup(func() { EnablePrintStart(false) })
}

func TestProjectFileOffByDefault(t *testing.T) {
	spec, _ := Lookup(ActionProjectFile)
	mustReason(t, spec.Pre(printState(nil)), ReasonPrintDisabled)
	mustReason(t, checkReq(printState(nil), projectReq(goodParams())), ReasonPrintDisabled)
	enablePrint(t)
	if err := spec.Pre(printState(nil)); err != nil {
		t.Fatal(err)
	}
}

func projectReq(p ProjectFileParams) Request {
	raw, _ := json.Marshal(p)
	return Request{Action: ActionProjectFile, Params: raw}
}

func TestProjectFileNotPublic(t *testing.T) {
	enablePrint(t)
	m, _, _ := newTestManager(t, t.TempDir())
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	if err := m.Send(projectReq(goodParams())); !errors.Is(err, ErrNotPublic) {
		t.Fatalf("got %v", err)
	}
}

func TestProjectFilePre(t *testing.T) {
	enablePrint(t)
	spec, _ := Lookup(ActionProjectFile)
	if spec.Public || spec.Safety || spec.Pre == nil || spec.Check == nil {
		t.Fatalf("spec %+v", spec)
	}
	for state, reason := range map[string]string{"RUNNING": ReasonBusy, "PAUSE": ReasonBusy, "": ReasonStateUnknown} {
		st := printState(nil)
		st["print"].(map[string]any)["gcode_state"] = state
		if state == "" {
			delete(st["print"].(map[string]any), "gcode_state")
		}
		mustReason(t, spec.Pre(st), reason)
	}
	for _, ok := range []string{"IDLE", "FINISH", "FAILED"} {
		st := printState(nil)
		st["print"].(map[string]any)["gcode_state"] = ok
		if err := spec.Pre(st); err != nil {
			t.Fatalf("%s: %v", ok, err)
		}
	}
	st := printState(nil)
	st["print"].(map[string]any)["print_error"] = float64(5)
	mustReason(t, spec.Pre(st), ReasonPrintError)
	st = printState(nil)
	st["print"].(map[string]any)["hms"] = []any{map[string]any{"attr": float64(0x05000300), "code": float64(0x00020070)}}
	mustReason(t, spec.Pre(st), ReasonHMSError)
}

func TestProjectFileCheck(t *testing.T) {
	enablePrint(t)
	good := goodParams()
	if err := checkReq(printState(nil), projectReq(good)); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		mut    func(*ProjectFileParams)
		state  func(map[string]any)
		reason string
	}{
		"slot empty":                    {mut: func(p *ProjectFileParams) { p.Expect[0].SlotID = 1 }, reason: "tray_empty"},
		"ht tray":                       {mut: func(p *ProjectFileParams) { p.Expect[0].AMSID = 128 }, reason: "ams_ht_unsupported"},
		"extruder differs at send time": {mut: func(p *ProjectFileParams) { p.Expect[0].Extruder = 1 }, reason: "tray_wrong_extruder"},
		"band differs":                  {mut: func(p *ProjectFileParams) { p.Expect[0].Family, p.Expect[0].Loose = "PC", true }, reason: "material_band_mismatch"},
		"unit unknown":                  {mut: func(p *ProjectFileParams) { p.Expect[0].AMSID = 2 }, reason: "tray_empty"},
		"tray unloaded":                 {state: func(s map[string]any) { s["print"].(map[string]any)["ams"] = map[string]any{"ams": []any{}} }, reason: "tray_empty"},
		"material":                      {mut: func(p *ProjectFileParams) { p.Expect[0].Family = "PETG" }, reason: "material_mismatch"},
		"tpu in ams": {state: func(s map[string]any) {
			s["print"].(map[string]any)["ams"].(map[string]any)["ams"].([]any)[0].(map[string]any)["tray"].([]any)[0].(map[string]any)["tray_type"] = "TPU"
		}, mut: func(p *ProjectFileParams) { p.Expect[0].Family = "TPU" }, reason: "tpu_not_allowed"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p, st := goodParams(), printState(nil)
			if c.mut != nil {
				c.mut(&p)
			}
			if c.state != nil {
				c.state(st)
			}
			mustReason(t, checkReq(st, projectReq(p)), c.reason)
		})
	}
	loose := goodParams()
	loose.Expect[0].Family, loose.Expect[0].Loose = "PVA", true
	if err := checkReq(printState(nil), projectReq(loose)); err != nil {
		t.Fatalf("explicit mismatch must pass: %v", err)
	}
	ext := goodParams()
	ext.Expect = []TrayExpect{{AMSID: 255, Family: "TPU"}}
	if err := checkReq(printState(nil), projectReq(ext)); err != nil {
		t.Fatalf("tpu on external right: %v", err)
	}
}

func TestProjectFileParamValidation(t *testing.T) {
	enablePrint(t)
	mut := map[string]func(*ProjectFileParams){
		"param":       func(p *ProjectFileParams) { p.Param = "../x.gcode" },
		"url prefix":  func(p *ProjectFileParams) { p.URL = "ftp://host/a" },
		"url escape":  func(p *ProjectFileParams) { p.URL = PrintURLPrefix + "a b.3mf" },
		"url percent": func(p *ProjectFileParams) { p.URL = PrintURLPrefix + "a%2e.3mf" },
		"url dotdot":  func(p *ProjectFileParams) { p.URL = PrintURLPrefix + "../etc" },
		"url control": func(p *ProjectFileParams) { p.URL = PrintURLPrefix + "a\nb" },
		"name empty":  func(p *ProjectFileParams) { p.SubtaskName = "" },
		"arrays":      func(p *ProjectFileParams) { p.AMSMapping2 = nil },
		"tri state":   func(p *ProjectFileParams) { p.AutoBedLevel = 3 },
		"expect":      func(p *ProjectFileParams) { p.Expect = nil },
	}
	for name, m := range mut {
		t.Run(name, func(t *testing.T) {
			p := goodParams()
			m(&p)
			spec, _ := Lookup(ActionProjectFile)
			r := projectReq(p)
			if err := spec.Check(printState(nil), r.Params); !errors.Is(err, ErrInvalidAction) {
				t.Fatalf("check: %v", err)
			}
			if _, err := spec.Build(r.Params, "1"); !errors.Is(err, ErrInvalidAction) {
				t.Fatalf("build: %v", err)
			}
		})
	}
	spec, _ := Lookup(ActionProjectFile)
	if err := spec.Check(nil, json.RawMessage(`{"url":"x","bogus":1}`)); !errors.Is(err, ErrInvalidAction) {
		t.Fatalf("unknown field: %v", err)
	}
}

func TestTrays(t *testing.T) {
	trays := Trays(printState(nil))
	if len(trays) != 3 {
		t.Fatalf("%+v", trays)
	}
	if !trays[0].Loaded || trays[0].Color != "FF0000FF" || trays[0].Extruder != 0 || trays[1].Loaded {
		t.Fatalf("%+v", trays)
	}
	if ext := trays[2]; ext.AMSID != 255 || !ext.Loaded || ext.Extruder != 0 {
		t.Fatalf("%+v", ext)
	}
	left := map[string]any{"print": map[string]any{"vir_slot": []any{map[string]any{"id": "254", "tray_type": "PLA", "state": 11}}}}
	if got := Trays(left); len(got) != 1 || got[0].Extruder != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestNozzleDiameter(t *testing.T) {
	st := printState(nil)
	for ext, want := range map[int]float64{0: 0.4, 1: 0.6} {
		if d, ok := NozzleDiameter(st, ext); !ok || d != want {
			t.Fatalf("extruder %d: %v %v", ext, d, ok)
		}
	}
	if _, ok := NozzleDiameter(st, 2); ok {
		t.Fatal("unknown extruder")
	}
	if _, ok := NozzleDiameter(map[string]any{}, 0); ok {
		t.Fatal("no report")
	}
}

func TestStateReason(t *testing.T) {
	now := time.Unix(1000, 0)
	snap := Snapshot{Connected: true, Baseline: true, UpdatedAt: now}
	if StateReason(snap, now) != "" {
		t.Fatal("fresh")
	}
	if StateReason(snap, now.Add(time.Minute)) != ReasonStale {
		t.Fatal("stale")
	}
	snap.Baseline = false
	if StateReason(snap, now) != ReasonStale {
		t.Fatal("no baseline")
	}
	snap.Connected = false
	if StateReason(snap, now) != "not_connected" {
		t.Fatal("offline")
	}
}
