package slicejob

import "testing"

func TestNozzleVolumeTypeTable(t *testing.T) {
	ok := map[string]string{"HS00": "Standard", "HA01": "Standard", "HX05": "Standard", "HH01": "High Flow", "HE00": "High Flow",
		"HU01": "TPU High Flow", "HT00": "TPU285", "HB05": "E3D High Flow"}
	for code, want := range ok {
		if got, e := NozzleVolumeType(code); e != nil || got != want {
			t.Errorf("%s: %q %v", code, got, e)
		}
	}
	for _, code := range []string{"", "HH", "HH99", "XH01", "HZ01", "hh01", "HH011", "HH0 "} {
		if _, e := NozzleVolumeType(code); e == nil {
			t.Errorf("%q accepted", code)
		}
	}
}

func nozzleState(infos ...map[string]any) map[string]any {
	var l []any
	for _, i := range infos {
		l = append(l, i)
	}
	return map[string]any{"print": map[string]any{"device": map[string]any{"nozzle": map[string]any{"info": l}}}}
}

func TestVolumeTypesFromState(t *testing.T) {
	got, e := VolumeTypesFromState(nozzleState(map[string]any{"id": 0.0, "type": "HH01"}, map[string]any{"id": 1.0, "type": "HS00"}))
	if e != nil || len(got) != 2 || got[0] != "Standard" || got[1] != "High Flow" {
		t.Errorf("left first: %v %v", got, e)
	}
	for name, st := range map[string]map[string]any{
		"empty":   {},
		"one":     nozzleState(map[string]any{"id": 0.0, "type": "HH01"}),
		"unknown": nozzleState(map[string]any{"id": 0.0, "type": "HH01"}, map[string]any{"id": 1.0, "type": "ZZZZ"}),
	} {
		if _, e := VolumeTypesFromState(st); e == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestCheckHeaderNozzleVolumeType(t *testing.T) {
	h := map[string]string{"printer_model": "Bambu Lab H2D", "nozzle_diameter": "0.8,0.8", "printer_settings_id": "Bambu Lab H2D 0.8 nozzle", "print_settings_id": "P",
		"filament_settings_id": `"F"`, "nozzle_temperature": "220,220", "curr_bed_type": "Cool Plate", "nozzle_volume_type": "High Flow,High Flow"}
	e := Expect{Machine: "Bambu Lab H2D 0.8 nozzle", Nozzle: 0.8, Process: "P", Bed: "cool_plate", Filaments: []string{"F"}, Bands: [][2]int{{200, 250}}}
	if err := checkHeader(h, e); err != nil {
		t.Fatalf("not requested: %v", err)
	}
	e.VolumeTypes = []string{"High Flow", "High Flow"}
	if err := checkHeader(h, e); err != nil {
		t.Fatalf("match: %v", err)
	}
	h["nozzle_volume_type"] = "Standard,High Flow"
	if checkHeader(h, e) == nil {
		t.Error("mismatch accepted")
	}
	delete(h, "nozzle_volume_type")
	if checkHeader(h, e) == nil {
		t.Error("missing accepted")
	}
}
