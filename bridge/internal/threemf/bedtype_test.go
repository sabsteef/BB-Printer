package threemf

import "testing"

func TestNormalizeBedType(t *testing.T) {
	cases := map[string]string{
		"Cool Plate": BedCool, "cool_plate": BedCool,
		"Engineering Plate": BedEng, "eng_plate": BedEng,
		"High Temp Plate": BedHighTemp, "hot_plate": BedHighTemp,
		"Smooth PEI Plate / High Temp Plate": BedHighTemp,
		"Textured PEI Plate":                 BedTextured, "textured_plate": BedTextured,
		"  TEXTURED-PEI-PLATE ": BedTextured,
		"Supertack Plate":       BedSuperTack, "supertack_plate": BedSuperTack, "cool_plate_supertack": BedSuperTack,
		"3D Effect Plate": "", "": "", "auto": "", "../evil": "",
	}
	for in, want := range cases {
		if got := NormalizeBedType(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestParseBedType(t *testing.T) {
	m, err := parseBytes(t, buildZip(t, []entry{
		{name: "Metadata/project_settings.config", data: []byte(`{"curr_bed_type":"Textured PEI Plate"}`)},
		{name: "Metadata/plate_1.json", data: []byte(`{"bed_type":"cool_plate"}`)},
		{name: "Metadata/plate_1.gcode", data: []byte("G28")},
		{name: "Metadata/plate_2.gcode", data: []byte("G28")},
	}), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Plates[0].BedType; got != BedCool {
		t.Errorf("plate json must win, got %q", got)
	}
	if got := m.Plates[1].BedType; got != BedTextured {
		t.Errorf("project fallback, got %q", got)
	}
}
