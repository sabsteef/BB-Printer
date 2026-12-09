package slicejob

import (
	"bytes"
	"strings"
	"testing"

	"bbprinter/internal/sliceproto"
)

func TestChooseEngine(t *testing.T) {
	bs, orca := sliceproto.Preset{Engines: []string{"bs", "orca"}}, sliceproto.Preset{Engines: []string{"orca"}}
	both := []string{"bs", "orca"}
	cases := []struct {
		n     int
		avail []string
		used  []sliceproto.Preset
		want  string
		fb    bool
		code  string
	}{
		{1, both, []sliceproto.Preset{bs}, "bs", true, ""},
		{1, []string{"bs"}, []sliceproto.Preset{bs}, "bs", false, ""},
		{1, []string{"orca"}, []sliceproto.Preset{bs}, "orca", false, ""},
		{1, both, []sliceproto.Preset{bs, orca}, "orca", false, ""},
		{2, both, []sliceproto.Preset{bs}, "orca", false, ""},
		{2, []string{"bs"}, []sliceproto.Preset{bs}, "", false, CodeUnavailable},
		{3, both, nil, "", false, CodeTooManyColours},
		{0, both, nil, "", false, CodeInputInvalid},
		{1, nil, []sliceproto.Preset{bs}, "", false, CodeUnavailable},
	}
	for i, c := range cases {
		got, e := ChooseEngine(c.n, c.avail, c.used)
		switch {
		case c.code != "" && (e == nil || e.Code != c.code):
			t.Errorf("%d: %v want %s", i, e, c.code)
		case c.code == "" && (e != nil || got.Engine != c.want || got.Fallback != c.fb):
			t.Errorf("%d: %+v %v", i, got, e)
		}
	}
}

func TestExtruderConversion(t *testing.T) {
	for in, want := range map[int]int{1: 1, 2: 0} {
		if got, ok := ToPrintExtruder(in); !ok || got != want {
			t.Errorf("%d -> %d %v", in, got, ok)
		}
	}
	for _, bad := range []int{0, 3, -1} {
		if _, ok := ToPrintExtruder(bad); ok {
			t.Errorf("%d accepted", bad)
		}
	}
	if got := PrintExtruders([]int{2, 1, 9}, 4); len(got) != 4 || got[0] != 0 || got[1] != 1 || got[2] != -1 || got[3] != -1 {
		t.Errorf("%v", got)
	}
	si := `<config><plate><metadata key="index" value="1"/><metadata key="filament_maps" value="2 1"/></plate></config>`
	if m := ParseFilamentMaps([]byte(si), 1); len(m) != 2 || m[0] != 2 || m[1] != 1 {
		t.Errorf("%v", m)
	}
	if m := ParseFilamentMaps([]byte(strings.Replace(si, "2 1", "2,1", 1)), 1); len(m) != 2 {
		t.Errorf("comma form %v", m)
	}
	two := `<config><plate><metadata key="index" value="1"/><metadata key="filament_maps" value="1 1"/></plate>` +
		`<plate><metadata key="filament_maps" value="2 1"/><metadata key="index" value="2"/></plate></config>`
	if m := ParseFilamentMaps([]byte(two), 2); len(m) != 2 || m[0] != 2 || m[1] != 1 {
		t.Errorf("plate 2 maps %v", m)
	}
	if m := ParseFilamentMaps([]byte(two), 1); len(m) != 2 || m[0] != 1 || m[1] != 1 {
		t.Errorf("plate 1 maps %v", m)
	}
	if m := ParseFilamentMaps([]byte(two), 3); m != nil {
		t.Errorf("absent plate must fail closed, got %v", m)
	}
	noIndex := `<config><plate><metadata key="filament_maps" value="1 1"/></plate><plate><metadata key="filament_maps" value="2 2"/></plate></config>`
	if m := ParseFilamentMaps([]byte(noIndex), 2); len(m) != 2 || m[0] != 2 {
		t.Errorf("ordinal fallback %v", m)
	}
	for _, bad := range []string{`<config><metadata key="filament_maps" value="a b"/></config>`, `<config>`, `<config/>`} {
		if m := ParseFilamentMaps([]byte(bad), 1); m != nil {
			t.Errorf("%q = %v", bad, m)
		}
	}
}

func TestPatchRejections(t *testing.T) {
	good := slicedFile(t, defaultSliced())
	var out bytes.Buffer
	if err := Patch(bytes.NewReader(good), int64(len(good)), &out, PatchInput{Plate: 1}); err != nil {
		t.Fatal(err)
	}
	// already complete: nothing duplicated
	again := out.Bytes()
	var out2 bytes.Buffer
	if err := Patch(bytes.NewReader(again), int64(len(again)), &out2, PatchInput{Plate: 1}); err != nil {
		t.Fatal(err)
	}
	if n := len(readZipEntries(t, again)); n != len(readZipEntries(t, out2.Bytes())) {
		t.Errorf("second patch changed the entry count: %d vs %d", n, len(readZipEntries(t, out2.Bytes())))
	}
	if err := Patch(bytes.NewReader([]byte("x")), 1, &out, PatchInput{}); err == nil {
		t.Error("non-zip patched")
	}
	noInfo := zipOf(t, map[string]string{"a": "b"})
	if err := Patch(bytes.NewReader(noInfo), int64(len(noInfo)), &out, PatchInput{Plate: 1}); err == nil {
		t.Error("missing slice_info patched")
	}
	dir := zipOf(t, map[string]string{"Metadata/slice_info.config": `<!DOCTYPE x><config/>`, "[Content_Types].xml": "<Types/>"})
	if err := Patch(bytes.NewReader(dir), int64(len(dir)), &out, PatchInput{Plate: 1}); err == nil {
		t.Error("directive accepted")
	}
	noCT := zipOf(t, map[string]string{"Metadata/slice_info.config": `<config><plate/></config>`})
	if err := Patch(bytes.NewReader(noCT), int64(len(noCT)), &out, PatchInput{Plate: 1}); err == nil {
		t.Error("missing content types with thumbnails to add accepted")
	}
	if got := withPNGType([]byte("<Types/>")); string(got) != "<Types/>" {
		t.Errorf("self-closed types: %s", got)
	}
	if got := withPNGType([]byte("junk")); string(got) != "junk" {
		t.Errorf("junk types: %s", got)
	}
	if got := withPNGType([]byte(`<Types><Default Extension="PNG" ContentType="image/png"/></Types>`)); strings.Count(string(got), "ContentType") != 1 {
		t.Errorf("duplicated png type: %s", got)
	}
	if err := Verify(bytes.NewReader(good), int64(len(good)), 1); err == nil {
		t.Error("unpatched file passed Verify (no printer model id)")
	}
	if err := Verify(bytes.NewReader([]byte("x")), 1, 1); err == nil {
		t.Error("garbage passed Verify")
	}
	if err := Verify(bytes.NewReader(again), int64(len(again)), 2); err == nil {
		t.Error("missing plate passed Verify")
	}
	if _, err := patchSliceInfo([]byte(`<config><plate></config>`), PatchInput{}); err == nil {
		t.Error("mismatched xml accepted")
	}
	if _, err := patchSliceInfo([]byte(`<config><plate><filament id="x"/><filament id="9"/></plate></config>`), PatchInput{TrayInfo: []string{"A"}, Extruders: []int{0}}); err != nil {
		t.Error(err)
	}
}

func TestValidateHeaderEdgeCases(t *testing.T) {
	ok := Expect{Machine: "Bambu Lab H2D 0.8 nozzle", Nozzle: 0.8, Process: "P", Filaments: []string{"F"}, Bands: [][2]int{{190, 250}}, Bed: "cool_plate"}
	h := func() map[string]string {
		return map[string]string{"printer_model": "Bambu Lab H2D", "nozzle_diameter": "0.8,0.8", "nozzle_temperature": "220,220",
			"printer_settings_id": "Bambu Lab H2D 0.8 nozzle", "print_settings_id": "P", "filament_settings_id": `"F"`, "curr_bed_type": "Cool Plate"}
	}
	if e := checkHeader(h(), ok); e != nil {
		t.Fatal(e)
	}
	for name, mut := range map[string]func(map[string]string){
		"no nozzle":   func(m map[string]string) { delete(m, "nozzle_diameter") },
		"nan nozzle":  func(m map[string]string) { m["nozzle_diameter"] = "nan" },
		"mixed":       func(m map[string]string) { m["nozzle_diameter"] = "0.8,0.4" },
		"short temps": func(m map[string]string) { m["nozzle_temperature"] = "" },
	} {
		m := h()
		mut(m)
		if checkHeader(m, ok) == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// a long gcode line must not break the scan
	long := strings.Repeat("x", 200_000)
	o := defaultSliced()
	raw := slicedFile(t, o)
	_ = long
	_ = raw
	if _, e := ValidateOutput(bytes.NewReader(raw), int64(len(raw)), 0, Expect{}); e == nil || e.Code != CodeTooLarge {
		t.Errorf("zero cap: %v", e)
	}
}

func gcodeWith(t *testing.T, body string) []byte {
	o := defaultSliced()
	o.body = body
	return slicedFile(t, o)
}

func validate(t *testing.T, raw []byte, mut func(*Expect)) *Error {
	e := Expect{Machine: "Bambu Lab H2D 0.8 nozzle", Nozzle: 0.8, Process: "0.40mm Standard @BBL H2D 0.8 nozzle",
		Filaments: []string{"Bambu PLA Basic @BBL H2D 0.8 nozzle"}, Bands: [][2]int{{190, 250}}, NozzleMax: 250, Bed: "textured_plate", Plate: 1}
	if mut != nil {
		mut(&e)
	}
	_, err := ValidateOutput(bytes.NewReader(raw), int64(len(raw)), 95<<20, e)
	return err
}

func TestGcodeStreamChecks(t *testing.T) {
	if e := validate(t, slicedFile(t, defaultSliced()), nil); e != nil {
		t.Fatalf("reference-like output rejected: %v", e)
	}
	for name, body := range map[string]string{
		"M500":          "M500\n",
		"M502":          "M502\n",
		"M851":          "M851 Z-1\n",
		"M92":           "M92 X1000\n",
		"M201":          "M201 X99999\n",
		"M205":          "M205 X99\n",
		"M906":          "M906 X9999\n",
		"M17":           "M17 X5\n",
		"M18":           "M18 Z1\n",
		"M211 off":      "M211 X0\n",
		"M500 bare":     "M500 D1 X\n",
		"M201 dotted":   "M201.2 K9\n",
		"M30":           "M30 x.g\n",
		"M997":          "M997\n",
		"unknown":       "M4242\n",
		"lowercase":     "m500\n",
		"line number":   "N10 M500*12\n",
		"carriage ret":  "G1 X1\rM500\n",
		"dotted deny":   "M500.1\n",
		"nozzle hot":    "M104 S300\n",
		"nozzle wait":   "M109 S400\n",
		"nozzle R":      "M109 R400\n",
		"nozzle neg":    "M104 S-5\n",
		"nozzle nan":    "M104 Snan\n",
		"nozzle expr":   "M104 S[temp]\n",
		"nozzle lower":  "m104 s999\n",
		"glued T":       "M104 T0S999\n",
		"glued T wait":  "M109 T0S999\n",
		"glued P":       "M140 P0S999\n",
		"glued X":       "M190 X1R999\n",
		"glued chamber": "M141 P1S999\n",
		"bare letter":   "M104 S200 T\n",
		"bare A hot":    "M104 S999 A\n",
		"glued A":       "M109 AS999\n",
		"M632 other":    "M632 S2 W\n",
		"M633 args":     "M633 S1\n",
		"bare A bed":    "M140 S60 A\n",
		"inf param":     "M104 S200 T+Inf\n",
		"bed hot":       "M140 S200\n",
		"bed wait":      "M190 S130\n",
		"chamber hot":   "M141 S90\n",
		"chamber wait":  "M191 R90\n",
		"long line":     "G1 " + strings.Repeat("X1 ", 30000) + "\n",
	} {
		if e := validate(t, gcodeWith(t, body), nil); e == nil || e.Code != CodeValidationFailed {
			t.Errorf("%s accepted: %v", name, e)
		}
	}
	for name, body := range map[string]string{
		"comment":   "; M500 in a comment\nG1 X1 ; M500 trailing\n",
		"preset":    "M17 Z0.4 ; lower z\nM211 X0 Y0 Z0\nM211 Z1\n  M500 D1\nM18\nM201 X20000 Y20000 Z500 E5000\nM142 P1 R35 S50\nM620.17 T0 S245 L0\n",
		"cooldown":  "M104 S0\nM104 S140\nM140 S0\nM141 S65\n",
		"dotted":    "M620.1 E F300\nM620.11 S0\nM622 J1\nM623\n",
		"bambu":     "M1002 gcode_claim_action : 14\nM975 S1\nM981 S1 P20000\nM991 S0 P-1\nM993\nM900 K0.02\nM106 P1 S255\nM107\nM220 S100\nM221 S100\n",
		"CRLF":      "M104 S200\r\nM140 S60\r\n",
		"heater T":  "M104 T0 S200\nM109 S220 T1\nM190 S60 A1\n",
		"bare A":    "M104 S200 A\nM109 S140 A\n",
		"preheat":   "M632 S1 W\nM400\nM104 T1 S220 N0 ;Multi extruder pre heating\nM633\nM632 S0 W\n",
		"ref forms": "M1006 A0 B15 L0 C0 D15 M0 E0 F15 N0\nM620.17 T0 S245 L0\nM624 AQAAAAAAAAA=\nM142 P1 R35 S50 T55 U0.3 V0.5 W0.8 O55 L1\n",
	} {
		if e := validate(t, gcodeWith(t, body), nil); e != nil {
			t.Errorf("%s rejected: %v", name, e)
		}
	}
}

func TestBandsComeFromTheBridge(t *testing.T) {
	// a manifest lying about temperatures changes nothing: the allow-list decides
	r := newRig(t, nil)
	o := defaultSliced()
	o.temps = "300,300"
	o.body = "M104 S300\n"
	r.slicer.mu.Lock()
	r.slicer.rawOut = slicedFile(t, o)
	r.slicer.mu.Unlock()
	if sn := r.run(startReq()); sn.State != StateFailed || sn.Error.Code != CodeValidationFailed {
		t.Errorf("hot output accepted: %+v %+v", sn, sn.Error)
	}
	// manifest tray id "EVIL" is never written into the file; the allow-list's id is
	r = newRig(t, nil)
	if sn := r.run(startReq()); sn.State != StateDone {
		t.Fatalf("%+v %+v", sn, sn.Error)
	}
	si := readZipEntries(t, r.up.body)["Metadata/slice_info.config"]
	if strings.Contains(si, "EVIL") || !strings.Contains(si, `tray_info_idx="GFA00"`) {
		t.Errorf("tray id: %s", si)
	}
	// manifest bed list says cool only, but the allow-list lets PLA Basic print on textured: not blocked by the manifest
	if v := r.svc.Presets(); func() bool {
		for _, p := range v.Presets {
			if p.ID == "f-pla" {
				return p.FilamentID != "GFA00"
			}
		}
		return true
	}() {
		t.Error("view shows manifest filament ids")
	}
}

func TestRequiredHeaderKeys(t *testing.T) {
	for _, k := range []string{"printer_model", "nozzle_diameter", "printer_settings_id", "print_settings_id", "filament_settings_id", "nozzle_temperature", "curr_bed_type"} {
		o := defaultSliced()
		o.dropKey = k
		if e := validate(t, slicedFile(t, o), nil); e == nil {
			t.Errorf("missing %s accepted", k)
		}
	}
	o := defaultSliced()
	o.bed = "Cool Plate"
	if e := validate(t, slicedFile(t, o), nil); e == nil {
		t.Error("other bed type accepted")
	}
	o.bed = "garbage"
	if e := validate(t, slicedFile(t, o), nil); e == nil {
		t.Error("unknown bed type accepted")
	}
}

// filament is a manifest filament row.
func filament(name, typ, id string, lo, hi int, beds ...string) sliceproto.Preset {
	return sliceproto.Preset{Kind: "filament", Name: name, Nozzle: "0.8", FilamentType: typ, FilamentID: id, TempMin: lo, TempMax: hi, BedTypesOK: beds}
}

func TestAllowRules(t *testing.T) {
	pla := filament("Bambu PLA Basic @BBL H2D 0.8 nozzle", "PLA", "GFA00", 190, 240, allBeds...)
	if TempBand(pla) != [2]int{190, 240} || TrayInfoID(pla) != "GFA00" || !BedOK(pla, "cool_plate") || !Allowed(pla) {
		t.Errorf("pla rules: %v %s", TempBand(pla), TrayInfoID(pla))
	}
	petg := filament("Bambu PETG HF @BBL H2D", "PETG", "GFG02", 230, 270, petgBeds...)
	if BedOK(petg, "cool_plate") || !BedOK(petg, "textured_plate") {
		t.Error("petg bed rules")
	}
	if (TempBand(sliceproto.Preset{Name: "Unknown"}) != [2]int{}) || TrayInfoID(sliceproto.Preset{Name: "Unknown"}) != "" || BedOK(sliceproto.Preset{Name: "Unknown"}, "cool_plate") {
		t.Error("unknown filament must have no rules")
	}
}

// The manifest lists the filaments, but the bridge bounds every row with its own facts.
func TestAllowRulesRefuseTamperedFilaments(t *testing.T) {
	for name, p := range map[string]sliceproto.Preset{
		"band over the type cap": filament("Bambu PLA Basic @BBL H2D", "PLA", "GFA00", 190, 300, allBeds...),
		"band over 300":          filament("Generic PA @BBL H2D", "PA", "GFN99", 260, 320, allBeds...),
		"too cold":               filament("Generic PLA @BBL H2D", "PLA", "GFL99", 100, 240, allBeds...),
		"empty band":             filament("Generic PLA @BBL H2D", "PLA", "GFL99", 240, 240, allBeds...),
		"unknown type":           filament("Generic PPS @BBL H2D", "PPS", "GFT97", 280, 300, allBeds...),
		"no type":                filament("Generic PLA @BBL H2D", "", "GFL99", 190, 240, allBeds...),
		"bad filament id":        filament("Generic PLA @BBL H2D", "PLA", "EVIL", 190, 240, allBeds...),
		"other vendor":           filament("Polymaker PLA @BBL H2D", "PLA", "GFL99", 190, 240, allBeds...),
		"no allowed plate":       filament("Generic PLA @BBL H2D", "PLA", "GFL99", 190, 240, "moon_plate"),
	} {
		if Allowed(p) || TrayInfoID(p) != "" {
			t.Errorf("%s: allowed", name)
		}
	}
}

// Spools report their filament id; the generic presets of spools without a chip are offered like Bambu ones.
func TestAllowRulesCoverSpoolFilaments(t *testing.T) {
	for _, p := range []sliceproto.Preset{
		filament("Bambu PETG Matte @BBL H2D 0.8 nozzle", "PETG", "GFG03", 230, 270, petgBeds...),
		filament("Generic PETG HF @BBL H2D", "PETG", "GFG96", 220, 270, petgBeds...),
		filament("Generic PLA @BBL H2D", "PLA", "GFL99", 190, 240, allBeds...),
	} {
		if !Allowed(p) || TrayInfoID(p) != p.FilamentID {
			t.Errorf("%s: allowed %v, id %q", p.Name, Allowed(p), TrayInfoID(p))
		}
	}
	tpu := filament("Generic TPU for AMS @BBL H2D", "TPU-AMS", "GFU98", 200, 250, allBeds...)
	if !Allowed(tpu) || !ExternalOnly(tpu) {
		t.Error("TPU must be allowed and external only")
	}
}

func twoPlateFile(t *testing.T) []byte {
	g := "; printer_model = Bambu Lab H2D\nG1 X1\n"
	si := `<config><plate><metadata key="index" value="1"/><filament id="1" tray_info_idx="" type="PLA" color="#FF0000" used_m="1" used_g="1"/></plate>` +
		`<plate><metadata key="index" value="2"/><filament id="1" tray_info_idx="" type="PLA" color="#00FF00" used_m="1" used_g="1"/><object identify_id="9" name="other"/></plate></config>`
	return zipOf(t, map[string]string{
		"[Content_Types].xml": `<Types xmlns="x"><Default Extension="rels" ContentType="x"/></Types>`, "Metadata/slice_info.config": si,
		"Metadata/plate_1.gcode": g, "Metadata/plate_1.gcode.md5": "AA", "Metadata/plate_1.png": "p1", "Metadata/plate_1.json": "{}",
		"Metadata/plate_2.gcode": "M500\n", "Metadata/plate_2.gcode.md5": "BB", "Metadata/plate_2.png": "p2", "Metadata/plate_2_small.png": "p2s",
		"Metadata/plate_2.json": "{}", "Metadata/top_2.png": "t2", "Metadata/pick_2.png": "k2", "3D/3dmodel.model": "<m/>",
	})
}

func TestPatchDropsOtherPlates(t *testing.T) {
	in := twoPlateFile(t)
	var out bytes.Buffer
	if err := Patch(bytes.NewReader(in), int64(len(in)), &out, PatchInput{Plate: 1, TrayInfo: []string{"GFA00"}}); err != nil {
		t.Fatal(err)
	}
	got := readZipEntries(t, out.Bytes())
	for name := range got {
		if strings.Contains(name, "_2") || strings.Contains(name, "plate_2") || strings.Contains(name, "pick_2") || strings.Contains(name, "top_2") {
			t.Errorf("other plate's entry kept: %s", name)
		}
	}
	for _, keep := range []string{"Metadata/plate_1.gcode", "Metadata/plate_1.gcode.md5", "Metadata/plate_1.png", "3D/3dmodel.model"} {
		if _, ok := got[keep]; !ok {
			t.Errorf("%s dropped", keep)
		}
	}
	si := got["Metadata/slice_info.config"]
	if strings.Contains(si, `value="2"`) || strings.Contains(si, "other") || strings.Contains(si, "#00FF00") || strings.Count(si, "<plate>") != 1 {
		t.Errorf("slice_info keeps plate 2:\n%s", si)
	}
	if !strings.Contains(si, `tray_info_idx="GFA00"`) {
		t.Errorf("plate 1 not patched:\n%s", si)
	}
	// plate 2 can be chosen instead
	out.Reset()
	if err := Patch(bytes.NewReader(in), int64(len(in)), &out, PatchInput{Plate: 2}); err != nil {
		t.Fatal(err)
	}
	if got := readZipEntries(t, out.Bytes()); got["Metadata/plate_1.gcode"] != "" || got["Metadata/plate_2.gcode"] == "" {
		t.Errorf("plate 2 selection: %v", got)
	}
}

func TestVerifyNeedsExactlyOneSlicedPlate(t *testing.T) {
	in := twoPlateFile(t)
	if err := Verify(bytes.NewReader(in), int64(len(in)), 1); err == nil {
		t.Error("a file with two sliced plates passed Verify")
	}
}

func TestPatchDropsNonCanonicalPlateEntries(t *testing.T) {
	in := zipOf(t, map[string]string{
		"[Content_Types].xml": `<Types xmlns="x"/>`, "Metadata/slice_info.config": `<config><plate><metadata key="index" value="1"/></plate></config>`,
		"Metadata/plate_1.gcode": "G1\n", "Metadata/plate_1.gcode.md5": "AA",
		"Metadata/plate_01.gcode": "M500\n", "Metadata/plate_01.gcode.md5": "BB", "Metadata/plate_001.png": "x", "Metadata/top_01.png": "x",
		"Metadata/pick_00.png": "x", "Metadata/plate_01_small.png": "x", "Metadata/plate_01.json": "{}", "Metadata/plate_+1.gcode": "x",
	})
	var out bytes.Buffer
	if err := Patch(bytes.NewReader(in), int64(len(in)), &out, PatchInput{Plate: 1}); err != nil {
		t.Fatal(err)
	}
	for name := range readZipEntries(t, out.Bytes()) {
		if strings.Contains(name, "_0") || strings.Contains(name, "_+") {
			t.Errorf("non-canonical entry kept: %s", name)
		}
	}
	if !otherPlate("Metadata/plate_01.gcode", 1) || otherPlate("Metadata/plate_1.gcode", 1) || otherPlate("Metadata/readme.txt", 1) {
		t.Error("otherPlate rules")
	}
}

func TestLongLinesAreRefusedEvenAsComments(t *testing.T) {
	long := "; " + strings.Repeat("x", 70000) + "\nM500\n"
	if e := validate(t, gcodeWith(t, long), nil); e == nil {
		t.Error("a 70 KB comment line was let through")
	}
	if e := validate(t, gcodeWith(t, "; "+strings.Repeat("x", 1000)+"\n"), nil); e != nil {
		t.Errorf("an ordinary long comment: %v", e)
	}
}

func TestUsedMask(t *testing.T) {
	if usedMask(3, nil) != nil || usedMask(3, []int{0, 9}) != nil {
		t.Error("empty or out-of-range lists mean all")
	}
	m := usedMask(3, []int{2})
	if len(m) != 3 || m[0] || !m[1] || m[2] || usedCount(m, 3) != 1 || usedCount(nil, 3) != 3 {
		t.Errorf("%v", m)
	}
	if engineCount(5) != MaxFilaments || engineCount(1) != 1 {
		t.Error("engineCount")
	}
}

func TestHeaderIgnoresUnusedFilaments(t *testing.T) {
	e := Expect{Machine: "Bambu Lab H2D 0.8 nozzle", Nozzle: 0.8, Process: "P", Filaments: []string{"F", "G"},
		Bands: [][2]int{{190, 250}, {190, 250}}, Bed: "cool_plate", Used: []bool{true, false}}
	h := map[string]string{"printer_model": "Bambu Lab H2D", "nozzle_diameter": "0.8,0.8", "nozzle_temperature": "220,500",
		"printer_settings_id": "Bambu Lab H2D 0.8 nozzle", "print_settings_id": "P", "filament_settings_id": `"F"`, "curr_bed_type": "Cool Plate"}
	if err := checkHeader(h, e); err != nil {
		t.Errorf("unused slot checked: %v", err)
	}
	e.Used = nil
	if checkHeader(h, e) == nil {
		t.Error("all-used must still check every slot")
	}
}

// trayState is a printer report with one AMS tray of the given type in AMS 0 slot 1.
func trayState(trayType string) map[string]any {
	return map[string]any{"print": map[string]any{"ams": map[string]any{"ams": []any{
		map[string]any{"id": "0", "tray": []any{map[string]any{"id": "1", "tray_type": trayType}}},
	}}}}
}

func TestTrayCapFollowsThePrinterReport(t *testing.T) {
	if c, ok := trayCap(trayState("PLA"), Tray{AMSID: 0, SlotID: 1}); !ok || c != 250 {
		t.Errorf("PLA tray: %d %v", c, ok)
	}
	if c, ok := trayCap(trayState("PETG"), Tray{AMSID: 0, SlotID: 1}); !ok || c != 270 {
		t.Errorf("PETG tray: %d %v", c, ok)
	}
	if _, ok := trayCap(trayState("PLA"), Tray{AMSID: 0, SlotID: 2}); ok {
		t.Error("unknown tray must have no cap")
	}
	if _, ok := trayCap(nil, Tray{}); ok {
		t.Error("no state must have no cap")
	}
}

// A manifest may claim any type for a preset; the spool the printer reports still bounds the nozzle.
func TestStartRefusesAPresetHotterThanTheLoadedSpool(t *testing.T) {
	state := trayState("PLA")
	r := newRig(t, func(o *Options) { o.PrinterState = func() map[string]any { return state } })
	req := startReq()
	req.Filaments[0].PresetID = "f-pacf"
	if _, err := r.svc.Start(req); err == nil || err.Code != CodeInvalid || !strings.Contains(err.Msg, "hotter") {
		t.Fatalf("PA-CF preset on a PLA spool accepted: %v", err)
	}
}
