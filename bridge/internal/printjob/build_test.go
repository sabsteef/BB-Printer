package printjob

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"strings"
	"testing"

	"lanbridge/internal/printer"
	"lanbridge/internal/threemf"
)

var update = flag.Bool("update", false, "rewrite golden files")

func TestMappingIndices(t *testing.T) {
	mk := func(idx, ams, slot, ext int) assignment {
		return assignment{fil: threemf.Filament{ID: idx + 1, Index: idx, Extruder: ext}, tray: printer.Tray{AMSID: ams, SlotID: slot}}
	}
	ix, f := buildIndices([]assignment{mk(0, 0, 0, 0), mk(1, 3, 2, 1), mk(3, 128, 0, 1), mk(4, 255, 0, 0), mk(5, 254, 0, 1)})
	if f != nil {
		t.Fatal(f)
	}
	if got, want := ix.AMSMapping, []int{0, 14, -1, -1, 255, 254}; !equalInts(got, want) {
		t.Fatalf("ams_mapping %v want %v", got, want)
	}
	if got := ix.AMSMapping2[1]; got != (printer.AMSRef{AMSID: 3, SlotID: 2}) {
		t.Fatalf("mapping2[1] %+v", got)
	}
	if got := ix.AMSMapping2[3]; got != (printer.AMSRef{AMSID: 128, SlotID: 0}) {
		t.Fatalf("mapping2[3] %+v", got)
	}
	if got := ix.AMSMapping2[2]; got != (printer.AMSRef{AMSID: 255, SlotID: 255}) {
		t.Fatalf("unused %+v", got)
	}
	if !ix.UseAMS {
		t.Fatal("use_ams")
	}
	ext, _ := buildIndices([]assignment{mk(0, 255, 0, 0)})
	if ext.UseAMS {
		t.Fatal("external only must not use ams")
	}
	if _, f := buildIndices(nil); f == nil {
		t.Fatal("empty must fail")
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestBuildGolden(t *testing.T) {
	in := baseInput()
	in.Req.Options = Options{BedLeveling: "off", Timelapse: true}
	plan, err := Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	req, err := Build(plan)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := printer.Build(req, 7)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.MarshalIndent(payload, "", "  ")
	got = append(got, '\n')
	const golden = "testdata/project_file.golden.json"
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("payload differs from golden:\n%s", got)
	}
	if bytes.Contains(got, []byte("expect")) {
		t.Fatal("expect must not reach the printer")
	}
}

func TestSubtaskName(t *testing.T) {
	long := strings.Repeat("a", 100) + ".3mf"
	cases := map[string]string{
		"benchy.gcode.3mf": "benchy",
		"my model.3mf":     "my model",
		`a"b\c.3mf`:        "abc",
		".3mf":             "print",
		long:               strings.Repeat("a", 64),
		"ünï.3mf":          "ünï",
	}
	for in, want := range cases {
		if got := SubtaskName(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestGcodeParamFallback(t *testing.T) {
	if got := gcodeParam(threemf.Plate{Index: 3, Gcode: "../evil"}); got != "Metadata/plate_3.gcode" {
		t.Fatal(got)
	}
	if got := gcodeParam(threemf.Plate{Index: 3, Gcode: "Metadata/plate_3.gcode"}); got != "Metadata/plate_3.gcode" {
		t.Fatal(got)
	}
}

func TestURLDerivedFromStorage(t *testing.T) {
	plan, err := Validate(baseInput())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Params.URL != "file:///sdcard/benchy.gcode.3mf" {
		t.Fatal(plan.Params.URL)
	}
}

func TestBedTypeInPayload(t *testing.T) {
	in := baseInput()
	in.Meta.Plates[0].BedType = "textured_plate"
	plan, err := Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := Build(plan)
	payload, err := printer.Build(req, 1)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(payload)
	if !bytes.Contains(got, []byte(`"bed_type":"textured_plate"`)) {
		t.Fatalf("payload %s", got)
	}
	// A bed type outside the allow-list never reaches the printer.
	plan.Params.BedType = "3d_effect_plate"
	bad, _ := Build(plan)
	if _, err := printer.Build(bad, 1); err == nil {
		t.Fatal("unlisted bed_type accepted")
	}
}
