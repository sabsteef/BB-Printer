package printer

import (
	"encoding/json"
	"reflect"
	"testing"
)

func ctrlState(gcode string, mut func(pr map[string]any)) map[string]any {
	return h2dState(gcode, func(pr map[string]any) {
		pr["home_flag"] = float64(7)
		pr["device"] = map[string]any{
			"ctc": map[string]any{"info": map[string]any{"temp": float64(0)}},
			"extruder": map[string]any{"info": []any{
				map[string]any{"id": float64(0), "snow": float64(0xFF00)}, // external right: PLA
				map[string]any{"id": float64(1), "snow": float64(2)},      // AMS 0 slot 2: TPU
			}},
		}
		if mut != nil {
			mut(pr)
		}
	})
}

func build(t *testing.T, action string, params any) (map[string]any, error) {
	t.Helper()
	return Build(Request{Action: action, Params: rawParams(t, params)}, 7)
}

func gcodeOf(t *testing.T, action string, params any) string {
	t.Helper()
	p, err := build(t, action, params)
	if err != nil {
		t.Fatal(err)
	}
	return p["print"].(map[string]any)["param"].(string)
}

func TestControlSpecFlags(t *testing.T) {
	for _, a := range []string{ActionNozzleTemp, ActionBedTemp, ActionChamberTemp, ActionFan, ActionJog, ActionHome, ActionSpeed} {
		spec, ok := Lookup(a)
		if !ok || !spec.Public || spec.Safety || spec.Pre == nil {
			t.Errorf("%s: %+v", a, spec)
		}
	}
}

func TestControlPayloads(t *testing.T) {
	cases := []struct {
		name   string
		action string
		params any
		want   map[string]any
	}{
		{"nozzle left", ActionNozzleTemp, map[string]any{"extruder": 1, "temp": 220},
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "set_nozzle_temp", "extruder_index": 1, "target_temp": 220}}},
		{"nozzle off", ActionNozzleTemp, map[string]any{"extruder": 0, "temp": 0},
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "set_nozzle_temp", "extruder_index": 0, "target_temp": 0}}},
		{"bed", ActionBedTemp, map[string]any{"temp": 60},
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "set_bed_temp", "temp": 60}}},
		{"chamber", ActionChamberTemp, map[string]any{"temp": 45},
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "set_ctt", "ctt_val": 45}}},
		{"home", ActionHome, map[string]any{"plate_clear": true},
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "gcode_line", "param": "G28 \n"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Build(Request{Action: tc.action, Params: rawParams(t, tc.params)}, 7)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}

func TestFanAndJogTemplates(t *testing.T) {
	if g := gcodeOf(t, ActionFan, map[string]any{"fan": "part", "percent": 50}); g != "M106 P1 S128 \n" {
		t.Errorf("part 50%%: %q", g)
	}
	if g := gcodeOf(t, ActionFan, map[string]any{"fan": "chamber", "percent": 100}); g != "M106 P3 S255 \n" {
		t.Errorf("chamber: %q", g)
	}
	if g := gcodeOf(t, ActionFan, map[string]any{"fan": "aux", "percent": 0}); g != "M106 P2 S0 \n" {
		t.Errorf("aux: %q", g)
	}
	want := "M211 S \nM211 X1 Y1 Z1\nM1002 push_ref_mode\nG91 \nG1 X-10.0 F3000\nM1002 pop_ref_mode\nM211 R\n"
	if g := gcodeOf(t, ActionJog, map[string]any{"axis": "x", "dir": "minus", "step": 10}); g != want {
		t.Errorf("jog x: %q", g)
	}
	wantZ := "M211 S \nM211 X1 Y1 Z1\nM1002 push_ref_mode\nG91 \nG1 Z0.1 F1500\nM1002 pop_ref_mode\nM211 R\n"
	if g := gcodeOf(t, ActionJog, map[string]any{"axis": "z", "dir": "plus", "step": 0.1}); g != wantZ {
		t.Errorf("jog z: %q", g)
	}
}

func TestControlBuildRejects(t *testing.T) {
	bad := map[string][2]any{
		"nozzle extruder 2":   {ActionNozzleTemp, map[string]any{"extruder": 2, "temp": 200}},
		"nozzle missing temp": {ActionNozzleTemp, map[string]any{"extruder": 0}},
		"nozzle 149":          {ActionNozzleTemp, map[string]any{"extruder": 0, "temp": 149}},
		"nozzle 301":          {ActionNozzleTemp, map[string]any{"extruder": 0, "temp": 301}},
		"nozzle negative":     {ActionNozzleTemp, map[string]any{"extruder": 0, "temp": -5}},
		"bed 29":              {ActionBedTemp, map[string]any{"temp": 29}},
		"bed 121":             {ActionBedTemp, map[string]any{"temp": 121}},
		"bed extra field":     {ActionBedTemp, map[string]any{"temp": 60, "gcode": "M104 S300"}},
		"chamber 39":          {ActionChamberTemp, map[string]any{"temp": 39}},
		"chamber 66":          {ActionChamberTemp, map[string]any{"temp": 66}},
		"fan unknown":         {ActionFan, map[string]any{"fan": "heatbreak", "percent": 50}},
		"fan 55":              {ActionFan, map[string]any{"fan": "part", "percent": 55}},
		"fan 110":             {ActionFan, map[string]any{"fan": "part", "percent": 110}},
		"fan no percent":      {ActionFan, map[string]any{"fan": "part"}},
		"jog axis e":          {ActionJog, map[string]any{"axis": "e", "dir": "plus", "step": 1}},
		"jog x 0.1":           {ActionJog, map[string]any{"axis": "x", "dir": "plus", "step": 0.1}},
		"jog x 5":             {ActionJog, map[string]any{"axis": "x", "dir": "plus", "step": 5}},
		"jog z 100":           {ActionJog, map[string]any{"axis": "z", "dir": "plus", "step": 100}},
		"jog bad dir":         {ActionJog, map[string]any{"axis": "x", "dir": "up", "step": 1}},
		"jog no step":         {ActionJog, map[string]any{"axis": "x", "dir": "plus"}},
		"jog gcode field":     {ActionJog, map[string]any{"axis": "x", "dir": "plus", "step": 1, "gcode": "G28"}},
		"home with params":    {ActionHome, map[string]any{"x": 1}},
		"home no plate flag":  {ActionHome, nil},
		"home plate false":    {ActionHome, map[string]any{"plate_clear": false}},
		"jog z 10 minus":      {ActionJog, map[string]any{"axis": "z", "dir": "minus", "step": 10}},
	}
	for name, c := range bad {
		if _, err := build(t, c[0].(string), c[1]); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestControlBuildBoundsAccepted(t *testing.T) {
	ok := map[string][2]any{
		"nozzle 150":           {ActionNozzleTemp, map[string]any{"extruder": 0, "temp": 150}},
		"nozzle 300":           {ActionNozzleTemp, map[string]any{"extruder": 1, "temp": 300}},
		"bed 30":               {ActionBedTemp, map[string]any{"temp": 30}},
		"bed 120":              {ActionBedTemp, map[string]any{"temp": 120}},
		"chamber 40":           {ActionChamberTemp, map[string]any{"temp": 40}},
		"chamber 65":           {ActionChamberTemp, map[string]any{"temp": 65}},
		"jog z 10 minus plate": {ActionJog, map[string]any{"axis": "z", "dir": "minus", "step": 10, "plate_clear": true}},
		"jog z 1 minus":        {ActionJog, map[string]any{"axis": "z", "dir": "minus", "step": 1}},
		"jog z 10 plus":        {ActionJog, map[string]any{"axis": "z", "dir": "plus", "step": 10}},
		"jog y 1":              {ActionJog, map[string]any{"axis": "y", "dir": "plus", "step": 1}},
	}
	for name, c := range ok {
		if _, err := build(t, c[0].(string), c[1]); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSpeedOnlyWhilePrinting(t *testing.T) {
	spec, _ := Lookup(ActionSpeed)
	for _, gs := range []string{"RUNNING", "PAUSE"} {
		if err := spec.Pre(ctrlState(gs, nil)); err != nil {
			t.Errorf("%s: %v", gs, err)
		}
	}
	for _, gs := range []string{"IDLE", "FINISH", "FAILED", "PREPARE"} {
		mustReason(t, spec.Pre(ctrlState(gs, nil)), ReasonNotPrinting)
	}
	mustReason(t, spec.Pre(map[string]any{"print": map[string]any{}}), ReasonStateUnknown)
}

func TestJogHomeOnlyWhenIdle(t *testing.T) {
	for _, a := range []string{ActionJog, ActionHome} {
		spec, _ := Lookup(a)
		for _, gs := range []string{"IDLE", "FINISH", "FAILED"} {
			if err := spec.Pre(ctrlState(gs, nil)); err != nil {
				t.Errorf("%s %s: %v", a, gs, err)
			}
		}
		for _, gs := range []string{"RUNNING", "PAUSE", "PREPARE"} {
			mustReason(t, spec.Pre(ctrlState(gs, nil)), ReasonBusy)
		}
		mustReason(t, spec.Pre(map[string]any{"print": map[string]any{}}), ReasonStateUnknown)
	}
}

func TestTempPreNeedsState(t *testing.T) {
	for _, a := range []string{ActionNozzleTemp, ActionBedTemp, ActionChamberTemp, ActionFan} {
		spec, _ := Lookup(a)
		mustReason(t, spec.Pre(map[string]any{"print": map[string]any{}}), ReasonStateUnknown)
	}
}

func TestNozzleCheck(t *testing.T) {
	req := func(ext, temp int) Request {
		return Request{Action: ActionNozzleTemp, Params: rawParams(t, map[string]any{"extruder": ext, "temp": temp})}
	}
	idle := ctrlState("IDLE", nil)
	if err := checkReq(idle, req(0, 230)); err != nil {
		t.Errorf("PLA 230: %v", err)
	}
	mustReason(t, checkReq(idle, req(0, 250)), ReasonTempMaterial) // PLA cap 240
	mustReason(t, checkReq(idle, req(1, 260)), ReasonTempMaterial) // TPU cap 250
	mustReason(t, checkReq(idle, req(0, 100)), ReasonTempRange)
	mustReason(t, checkReq(idle, req(0, 301)), ReasonTempRange)
	if err := checkReq(idle, req(0, 0)); err != nil {
		t.Errorf("off when idle: %v", err)
	}
	// during a print: change allowed, off refused
	run := ctrlState("RUNNING", nil)
	if err := checkReq(run, req(0, 220)); err != nil {
		t.Errorf("change during print: %v", err)
	}
	mustReason(t, checkReq(run, req(0, 0)), ReasonHeaterOffPrinting)
	// unknown extruder
	mustReason(t, checkReq(idle, Request{Action: ActionNozzleTemp, Params: rawParams(t, map[string]any{"extruder": 2, "temp": 200})}), ReasonExtruderUnknown)
}

func TestBedCheck(t *testing.T) {
	req := func(temp int) Request {
		return Request{Action: ActionBedTemp, Params: rawParams(t, map[string]any{"temp": temp})}
	}
	idle, run := ctrlState("IDLE", nil), ctrlState("RUNNING", nil)
	for _, st := range []map[string]any{idle, run} {
		if err := checkReq(st, req(60)); err != nil {
			t.Errorf("60: %v", err)
		}
		mustReason(t, checkReq(st, req(20)), ReasonTempRange)
		mustReason(t, checkReq(st, req(130)), ReasonTempRange)
	}
	if err := checkReq(idle, req(0)); err != nil {
		t.Errorf("off idle: %v", err)
	}
	mustReason(t, checkReq(run, req(0)), ReasonHeaterOffPrinting)
}

func TestChamberCheck(t *testing.T) {
	req := func(temp int) Request {
		return Request{Action: ActionChamberTemp, Params: rawParams(t, map[string]any{"temp": temp})}
	}
	noPLA := ctrlState("IDLE", func(pr map[string]any) {
		pr["device"].(map[string]any)["extruder"] = map[string]any{"info": []any{
			map[string]any{"id": float64(0), "snow": float64(0x0100)}, map[string]any{"id": float64(1), "snow": float64(0x8000)}}}
	})
	if err := checkReq(noPLA, req(55)); err != nil {
		t.Errorf("55: %v", err)
	}
	mustReason(t, checkReq(noPLA, req(66)), ReasonTempRange)
	mustReason(t, checkReq(noPLA, req(35)), ReasonTempRange)
	if err := checkReq(noPLA, req(0)); err != nil {
		t.Errorf("off: %v", err)
	}
	// PLA in the right extruder: hot chamber refused, <=40 fine
	mustReason(t, checkReq(ctrlState("IDLE", nil), req(55)), ReasonChamberMaterial)
	if err := checkReq(ctrlState("IDLE", nil), req(40)); err != nil {
		t.Errorf("40 with PLA: %v", err)
	}
	// no ctc key: not supported
	none := ctrlState("IDLE", func(pr map[string]any) { delete(pr["device"].(map[string]any), "ctc") })
	mustReason(t, checkReq(none, req(45)), ReasonNoChamberHeater)
}

func TestWarnings(t *testing.T) {
	r := Request{Action: ActionBedTemp}
	if w := Warnings(r, ctrlState("RUNNING", nil)); len(w) != 1 || w[0] != "temperature_change_during_print" {
		t.Errorf("running: %v", w)
	}
	if w := Warnings(r, ctrlState("IDLE", nil)); w != nil {
		t.Errorf("idle: %v", w)
	}
	if w := Warnings(Request{Action: ActionFan}, ctrlState("RUNNING", nil)); w != nil {
		t.Errorf("fan: %v", w)
	}
}

func req2(action string, params any) Request {
	return Request{Action: action, Params: mustJSON(params)}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func TestHomeNeedsPlateConfirmation(t *testing.T) {
	idle := ctrlState("IDLE", nil)
	mustReason(t, checkReq(idle, Request{Action: ActionHome}), ReasonPlateClear)
	mustReason(t, checkReq(idle, req2(ActionHome, map[string]any{"plate_clear": false})), ReasonPlateClear)
	if err := checkReq(idle, req2(ActionHome, map[string]any{"plate_clear": true})); err != nil {
		t.Errorf("confirmed: %v", err)
	}
	// homing is allowed from an unhomed printer
	unhomed := ctrlState("IDLE", func(pr map[string]any) { pr["home_flag"] = float64(0) })
	if err := checkReq(unhomed, req2(ActionHome, map[string]any{"plate_clear": true})); err != nil {
		t.Errorf("unhomed home: %v", err)
	}
}

func TestJogNeedsHomedAxes(t *testing.T) {
	jog := req2(ActionJog, map[string]any{"axis": "x", "dir": "plus", "step": 1})
	cases := map[string]struct {
		flag any
		ok   bool
	}{
		"all homed":            {float64(7), true},
		"homed with high bits": {float64(0x10007), true},
		"negative live idle":   {float64(-1067098984), false}, // low bits 000
		"negative but homed":   {float64(-1067098984 | 7), true},
		"only X and Y":         {float64(3), false},
		"only Z":               {float64(4), false},
		"zero":                 {float64(0), false},
		"string value":         {"7", true},
		"unreadable":           {"x", false},
		"missing":              {nil, false},
	}
	for name, c := range cases {
		st := ctrlState("IDLE", func(pr map[string]any) {
			if c.flag == nil {
				delete(pr, "home_flag")
			} else {
				pr["home_flag"] = c.flag
			}
		})
		err := checkReq(st, jog)
		if c.ok && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if !c.ok {
			mustReason(t, err, ReasonNotHomed)
		}
	}
	// z minus 10 needs the plate confirmation, whatever the homed state
	z10 := map[string]any{"axis": "z", "dir": "minus", "step": 10}
	mustReason(t, checkReq(ctrlState("IDLE", nil), req2(ActionJog, z10)), ReasonPlateClear)
	z10["plate_clear"] = false
	mustReason(t, checkReq(ctrlState("IDLE", nil), req2(ActionJog, z10)), ReasonPlateClear)
}

func TestMotionThrottle(t *testing.T) {
	c, pub, now := freshClient(t, ctrlState("IDLE", nil))
	jog := req2(ActionJog, map[string]any{"axis": "x", "dir": "plus", "step": 1})
	home := req2(ActionHome, map[string]any{"plate_clear": true})
	if err := c.Send(jog); err != nil {
		t.Fatal(err)
	}
	mustReason(t, c.Send(jog), ReasonTooFast)
	if err := c.Send(home); err != nil { // other action has its own gap
		t.Fatalf("home after jog: %v", err)
	}
	mustReason(t, c.Send(home), ReasonTooFast)
	*now = now.Add(motionMinGap)
	c.store.ApplyReport(ctrlState("IDLE", nil), *now)
	if err := c.Send(jog); err != nil {
		t.Fatalf("after gap: %v", err)
	}
	if len(pub.payloads) != 3 {
		t.Fatalf("published %d, want 3", len(pub.payloads))
	}
}

func TestUnknownMaterialCaps(t *testing.T) {
	unknown := ctrlState("IDLE", func(pr map[string]any) {
		pr["device"].(map[string]any)["extruder"] = map[string]any{"info": []any{
			map[string]any{"id": float64(0)}, map[string]any{"id": float64(1), "snow": float64(0x0001)}}} // slot 1 has no type
	})
	nz := func(ext, temp int) Request {
		return req2(ActionNozzleTemp, map[string]any{"extruder": ext, "temp": temp})
	}
	for _, ext := range []int{0, 1} {
		if err := checkReq(unknown, nz(ext, 240)); err != nil {
			t.Errorf("extruder %d at cap: %v", ext, err)
		}
		mustReason(t, checkReq(unknown, nz(ext, 245)), ReasonTempMaterial)
	}
	ch := func(temp int) Request { return req2(ActionChamberTemp, map[string]any{"temp": temp}) }
	if err := checkReq(unknown, ch(40)); err != nil {
		t.Errorf("chamber 40: %v", err)
	}
	mustReason(t, checkReq(unknown, ch(41)), ReasonChamberMaterial)
}

func TestTempDropDuringPrint(t *testing.T) {
	// right extruder PLA (min 190) targeting 220; bed target 60
	run := ctrlState("RUNNING", func(pr map[string]any) {
		dev := pr["device"].(map[string]any)["extruder"].(map[string]any)["info"].([]any)
		dev[0].(map[string]any)["temp"] = float64(220<<16 | 215)
		pr["bed_target_temper"] = float64(70)
	})
	nz := func(temp int) Request { return req2(ActionNozzleTemp, map[string]any{"extruder": 0, "temp": temp}) }
	bed := func(temp int) Request { return req2(ActionBedTemp, map[string]any{"temp": temp}) }
	if err := checkReq(run, nz(200)); err != nil {
		t.Errorf("drop 20 above min: %v", err)
	}
	mustReason(t, checkReq(run, nz(185)), ReasonTempDrop) // below PLA minimum and more than 30 down
	mustReason(t, checkReq(run, nz(189)), ReasonTempDrop) // above the 30 limit but below the PLA minimum
	if err := checkReq(run, bed(45)); err != nil {
		t.Errorf("bed -25: %v", err)
	}
	mustReason(t, checkReq(run, bed(35)), ReasonTempDrop)
	// the same drops are fine when idle
	idle := ctrlState("IDLE", func(pr map[string]any) { pr["bed_target_temper"] = float64(70) })
	if err := checkReq(idle, bed(30)); err != nil {
		t.Errorf("idle: %v", err)
	}
}

func TestSendWarnUsesCheckedSnapshot(t *testing.T) {
	c, _, _ := freshClient(t, ctrlState("RUNNING", nil))
	w, err := c.SendWarn(req2(ActionBedTemp, map[string]any{"temp": 60}))
	if err != nil || len(w) != 1 || w[0] != "temperature_change_during_print" {
		t.Fatalf("warnings %v, err %v", w, err)
	}
	c2, _, _ := freshClient(t, ctrlState("IDLE", nil))
	if w, err := c2.SendWarn(req2(ActionBedTemp, map[string]any{"temp": 60})); err != nil || w != nil {
		t.Fatalf("idle warnings %v, err %v", w, err)
	}
}

func TestFilamentChangeBlocksControls(t *testing.T) {
	cases := []Request{
		req2(ActionNozzleTemp, map[string]any{"extruder": 0, "temp": 200}),
		req2(ActionBedTemp, map[string]any{"temp": 60}),
		req2(ActionChamberTemp, map[string]any{"temp": 40}),
		req2(ActionFan, map[string]any{"fan": "part", "percent": 50}),
		req2(ActionJog, map[string]any{"axis": "x", "dir": "plus", "step": 1}),
		req2(ActionHome, map[string]any{"plate_clear": true}),
	}
	withStatus := func(v any) map[string]any {
		return ctrlState("IDLE", func(pr map[string]any) { pr["ams_status"] = v })
	}
	for _, r := range cases {
		spec, _ := Lookup(r.Action)
		for _, v := range []any{float64(258), float64(263), float64(0x1FF), "258"} {
			mustReason(t, spec.Pre(withStatus(v)), ReasonFilamentChange)
		}
		for _, v := range []any{float64(768), float64(0), float64(0x200), float64(0x101 + 0x1000), nil} {
			if err := spec.Pre(withStatus(v)); err != nil {
				t.Errorf("%s with ams_status %v: %v", r.Action, v, err)
			}
		}
	}
	c, pub, _ := freshClient(t, withStatus(float64(258)))
	mustReason(t, c.Send(cases[0]), ReasonFilamentChange)
	if len(pub.payloads) != 0 {
		t.Fatal("published during a filament change")
	}
}
