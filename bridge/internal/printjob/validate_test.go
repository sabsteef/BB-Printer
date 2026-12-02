package printjob

import (
	"testing"
	"time"

	"lanbridge/internal/threemf"
)

func TestValidateOK(t *testing.T) {
	plan, err := Validate(baseInput())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Warnings) != 0 || !plan.Params.UseAMS || plan.Params.SubtaskName != "benchy" {
		t.Fatalf("unexpected plan %+v", plan)
	}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name   string
		mut    func(*Input)
		kind   Kind
		code   string
		reason string
	}{
		{"bed not confirmed", func(i *Input) { i.Req.BedClearConfirm = false }, KindPrecondition, "", "bed_not_confirmed"},
		{"not connected", func(i *Input) { i.Snap.Connected = false }, KindPrecondition, "", "not_connected"},
		{"stale", func(i *Input) { i.Now = i.Now.Add(time.Hour) }, KindPrecondition, "", "state_stale"},
		{"busy", func(i *Input) { prState(i)["gcode_state"] = "RUNNING" }, KindPrecondition, "", "printer_busy"},
		{"state unknown", func(i *Input) { delete(prState(i), "gcode_state") }, KindPrecondition, "", "printer_state_unknown"},
		{"print error", func(i *Input) { prState(i)["print_error"] = float64(117473297) }, KindPrecondition, "", "print_error_active"},
		{"plate missing", func(i *Input) { i.Req.Plate = 9 }, KindNotFound, "", ""},
		{"not sliced", func(i *Input) { i.Req.Plate = 2 }, KindPrecondition, "", "not_sliced"},
		{"no filaments", func(i *Input) { i.Meta.Plates[0].Filaments = nil }, KindPrecondition, "", "not_sliced"},
		{"wrong model", func(i *Input) { i.Meta.PrinterModel = "C12" }, KindPrecondition, "", "wrong_printer_model"},
		{"unknown serial", func(i *Input) { i.Serial = "01SAB1234" }, KindPrecondition, "", "wrong_printer_model"},
		{"mapping required", func(i *Input) { i.Req.Mapping = nil }, KindMapping, "mapping_required", "mapping_required"},
		{"unknown filament", func(i *Input) { i.Req.Mapping[1].FilamentID = 7 }, KindMapping, "mapping_incomplete", "unknown_filament"},
		{"duplicate filament", func(i *Input) { i.Req.Mapping[1].FilamentID = 1 }, KindMapping, "mapping_incomplete", "duplicate_filament"},
		{"missing filament", func(i *Input) { i.Req.Mapping = i.Req.Mapping[:1] }, KindMapping, "mapping_incomplete", "missing_filament"},
		{"duplicate tray other material", func(i *Input) { i.Req.Mapping[1].SlotID = 0 }, KindMapping, "mapping_incomplete", "duplicate_tray"},
		{"tray empty", func(i *Input) { i.Req.Mapping[1].SlotID = 2 }, KindPrecondition, "", "tray_empty"},
		{"tray unknown", func(i *Input) { i.Req.Mapping[1].AMSID = 2 }, KindPrecondition, "", "tray_empty"},
		{"wrong extruder", func(i *Input) { i.Meta.Plates[0].Filaments[0].Extruder = 1 }, KindPrecondition, "", "tray_wrong_extruder"},
		{"extruder unknown", func(i *Input) { i.Meta.Plates[0].Filaments[0].Extruder = 5 }, KindMapping, "mapping_incomplete", "extruder_unknown"},
		{"tpu on ams", func(i *Input) { i.Meta.Plates[0].Filaments[0].Type = "TPU" }, KindPrecondition, "", "tpu_not_allowed"},
		{"tpu spool in ams slot", func(i *Input) {
			prState(i)["ams"].(map[string]any)["ams"].([]any)[0].(map[string]any)["tray"].([]any)[0].(map[string]any)["tray_type"] = "TPU"
		}, KindPrecondition, "", "tpu_not_allowed"},
		{"material mismatch", func(i *Input) { i.Meta.Plates[0].Filaments[1].Type = "ABS" }, KindPrecondition, "", "material_mismatch"},
		{"nozzle mismatch", func(i *Input) { i.Meta.NozzleDiameters = []float64{0.6, 0.6} }, KindPrecondition, "", "nozzle_mismatch"},
		{"extruder missing in 3mf", func(i *Input) { i.Meta.Plates[0].Filaments[0].Extruder = -1 }, KindMapping, "mapping_incomplete", "extruder_unknown"},
		{"ams unit extruder unknown", func(i *Input) {
			prState(i)["ams"].(map[string]any)["ams"].([]any)[0].(map[string]any)["info"] = "e03"
		}, KindPrecondition, "", "tray_extruder_unknown"},
		{"ams ht", func(i *Input) { i.Req.Mapping[1] = MapEntry{FilamentID: 2, AMSID: 128} }, KindPrecondition, "", "ams_ht_unsupported"},
		{"tpe on ams", func(i *Input) { i.Meta.Plates[0].Filaments[0].Type = "TPE" }, KindPrecondition, "", "tpu_not_allowed"},
		{"peba on ams", func(i *Input) { i.Meta.Plates[0].Filaments[0].Type = "PEBA 90A" }, KindPrecondition, "", "tpu_not_allowed"},
		{"override across bands", func(i *Input) {
			i.Req.Options.AllowMaterialMismatch = true
			i.Meta.Plates[0].Filaments[1].Type = "PC"
		}, KindPrecondition, "", "material_band_mismatch"},
		{"nozzle unverified", func(i *Input) { delete(prState(i), "device") }, KindPrecondition, "", "nozzle_unverified"},
		{"too many filaments", func(i *Input) { i.Meta.Plates[0].Filaments[1].Index = 40 }, KindMapping, "mapping_incomplete", "too_many_filaments"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := baseInput()
			c.mut(&in)
			_, err := Validate(in)
			f := mustFail(t, err)
			if f.Kind != c.kind || f.Code != c.code || f.Reason != c.reason {
				t.Fatalf("got kind %d code %q reason %q, want %d %q %q", f.Kind, f.Code, f.Reason, c.kind, c.code, c.reason)
			}
		})
	}
}

func TestValidateOrderBedBeforeState(t *testing.T) {
	in := baseInput()
	in.Req.BedClearConfirm = false
	in.Snap.Connected = false
	if f := mustFail(t, func() error { _, e := Validate(in); return e }()); f.Reason != "bed_not_confirmed" {
		t.Fatalf("bed check must win, got %q", f.Reason)
	}
}

func TestValidateWarnings(t *testing.T) {
	in := baseInput()
	in.Req.Options.AllowMaterialMismatch = true
	in.Meta.Plates[0].Filaments[1].Type = "ABS"
	in.Meta.Plates[0].Filaments[0].Color = "#00FF00FF"
	plan, err := Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]int{}
	for _, w := range plan.Warnings {
		codes[w.Code] = w.FilamentID
	}
	if codes["material_mismatch"] != 2 || codes["color_mismatch"] != 1 {
		t.Fatalf("warnings %+v", plan.Warnings)
	}
	if !plan.Params.Expect[0].Loose {
		t.Fatal("explicit mismatch must travel to the printer check")
	}
}

func TestValidateNozzleUnverifiedAck(t *testing.T) {
	in := baseInput()
	delete(prState(&in), "device")
	in.Req.NozzleUnverifiedAck = true
	plan, err := Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Warnings) != 1 || plan.Warnings[0].Code != "nozzle_unverified" {
		t.Fatalf("warnings %+v", plan.Warnings)
	}
}

func TestValidateSharedTraySameMaterial(t *testing.T) {
	in := baseInput()
	in.Meta.Plates[0].Filaments[1].Type = "PLA"
	in.Req.Mapping[1].SlotID = 0
	if _, err := Validate(in); err != nil {
		t.Fatal(err)
	}
}

func TestValidateDefaultMappingExternal(t *testing.T) {
	in := baseInput()
	in.Meta.Plates[0].Filaments = []threemf.Filament{{ID: 1, Index: 0, Type: "TPU", Color: "#FFFFFFFF", Extruder: 0}}
	in.Req.Mapping = nil
	plan, err := Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	p := plan.Params
	if p.UseAMS || p.AMSMapping[0] != 255 || p.AMSMapping2[0].AMSID != 255 {
		t.Fatalf("external plan %+v", p)
	}
}

func TestValidateDefaultMappingNeedsLoadedSpool(t *testing.T) {
	in := baseInput()
	in.Meta.Plates[0].Filaments = []threemf.Filament{{ID: 1, Index: 0, Type: "PLA", Extruder: 1}}
	in.Req.Mapping = nil // external left is empty
	f := mustFail(t, func() error { _, e := Validate(in); return e }())
	if f.Code != "mapping_required" {
		t.Fatalf("got %+v", f)
	}
}

func TestPreview(t *testing.T) {
	s, err := Preview(PreviewInput{Plate: 1, Snap: snap(baseState()), Now: testNow, Meta: baseMeta()})
	if err != nil {
		t.Fatal(err)
	}
	want := []MapEntry{{1, 0, 0}, {2, 0, 1}}
	if len(s.Mapping) != 2 || s.Mapping[0] != want[0] || s.Mapping[1] != want[1] || len(s.Warnings) != 0 {
		t.Fatalf("suggestion %+v", s)
	}
	for _, in := range []PreviewInput{
		{Plate: 1, Snap: snap(baseState()), Now: testNow.Add(time.Hour), Meta: baseMeta()},
		{Plate: 5, Snap: snap(baseState()), Now: testNow, Meta: baseMeta()},
		{Plate: 2, Snap: snap(baseState()), Now: testNow, Meta: baseMeta()},
	} {
		if _, err := Preview(in); err == nil {
			t.Fatal("expected failure")
		}
	}
}

func TestSuggestNoMatchAndColour(t *testing.T) {
	plate := baseMeta().Plates[0]
	plate.Filaments = []threemf.Filament{
		{ID: 1, Index: 0, Type: "ABS", Color: "#FF0000FF"},
		{ID: 2, Index: 1, Type: "PLA", Color: "#222222FF"},
	}
	s := Suggest(plate, trays(baseState()))
	if len(s.Mapping) != 1 || s.Mapping[0].FilamentID != 2 {
		t.Fatalf("mapping %+v", s.Mapping)
	}
	codes := map[string]bool{}
	for _, w := range s.Warnings {
		codes[w.Code] = true
	}
	if !codes["no_match"] || !codes["color_mismatch"] {
		t.Fatalf("warnings %+v", s.Warnings)
	}
}

func TestSuggestPicksNearestColour(t *testing.T) {
	st := baseState()
	plate := baseMeta().Plates[0]
	plate.Filaments = []threemf.Filament{{ID: 1, Index: 0, Type: "PLA", Color: "#00FF10FF", Extruder: 0}}
	// The green PLA sits on the left AMS: not allowed for a right extruder filament, red wins by extruder.
	s := Suggest(plate, trays(st))
	if s.Mapping[0].AMSID != 0 {
		t.Fatalf("extruder rule ignored: %+v", s.Mapping)
	}
	plate.Filaments[0].Extruder = 1
	s = Suggest(plate, trays(st))
	if s.Mapping[0].AMSID != 1 {
		t.Fatalf("left filament must use the left AMS: %+v", s.Mapping)
	}
}

func TestBedType(t *testing.T) {
	sliced := func(i *Input, bed string) { i.Meta.Plates[0].BedType = bed }
	t.Run("default is the sliced type", func(t *testing.T) {
		in := baseInput()
		sliced(&in, "textured_plate")
		plan, err := Validate(in)
		if err != nil || plan.Params.BedType != "textured_plate" || len(plan.Warnings) != 0 {
			t.Fatalf("%+v %v", plan, err)
		}
	})
	t.Run("unknown sliced type sends auto", func(t *testing.T) {
		plan, err := Validate(baseInput())
		if err != nil || plan.Params.BedType != "auto" {
			t.Fatalf("%+v %v", plan.Params.BedType, err)
		}
	})
	t.Run("same choice passes without ack", func(t *testing.T) {
		in := baseInput()
		sliced(&in, "cool_plate")
		in.Req.BedType = "cool_plate"
		if _, err := Validate(in); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("mismatch is refused without ack", func(t *testing.T) {
		in := baseInput()
		sliced(&in, "cool_plate")
		in.Req.BedType = "eng_plate"
		f := mustFail(t, func() error { _, e := Validate(in); return e }())
		if f.Kind != KindPrecondition || f.Reason != "bed_type_mismatch" {
			t.Fatalf("%+v", f)
		}
	})
	t.Run("mismatch with ack warns and sends the choice", func(t *testing.T) {
		in := baseInput()
		sliced(&in, "cool_plate")
		in.Req.BedType, in.Req.BedTypeMismatchAck = "eng_plate", true
		plan, err := Validate(in)
		if err != nil || plan.Params.BedType != "eng_plate" || !hasW(plan.Warnings, "bed_type_mismatch") {
			t.Fatalf("%+v %v", plan, err)
		}
	})
	t.Run("choice without sliced type needs no ack", func(t *testing.T) {
		in := baseInput()
		in.Req.BedType = "hot_plate"
		plan, err := Validate(in)
		if err != nil || plan.Params.BedType != "hot_plate" {
			t.Fatalf("%+v %v", plan, err)
		}
	})
	t.Run("not in the allow-list is a 400", func(t *testing.T) {
		for _, v := range []string{"auto", "3d_effect_plate", "../x", "COOL_PLATE"} {
			body := `{"name":"a.3mf","plate":1,"bed_type":"` + v + `"}`
			if _, err := Parse([]byte(body)); err == nil {
				t.Errorf("%q accepted", v)
			}
		}
	})
	t.Run("preview lists sliced and allowed types", func(t *testing.T) {
		in := baseMeta()
		in.Plates[0].BedType = "textured_plate"
		s, err := Preview(PreviewInput{Plate: 1, Snap: snap(baseState()), Now: testNow, Meta: in})
		if err != nil || s.BedType != "textured_plate" || len(s.BedTypes) != 5 {
			t.Fatalf("%+v %v", s, err)
		}
	})
}

func hasW(ws []Warning, code string) bool {
	for _, w := range ws {
		if w.Code == code {
			return true
		}
	}
	return false
}
