package threemf

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseMultiPlateSliced(t *testing.T) {
	m, err := parseBytes(t, buildZip(t, slicedEntries()), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	want := Meta{
		PrinterModel:    "C12",
		PrinterProfile:  "Bambu Lab P1S 0.4 nozzle",
		NozzleDiameters: []float64{0.4},
		Plates: []Plate{
			{Index: 1, Name: "Hull", Sliced: true, Gcode: "Metadata/plate_1.gcode", PredictionS: 3120, WeightG: 14.2,
				HasThumbnail: true, HasSmallThumbnail: true,
				Objects:   []Object{{101, "Benchy"}, {102, "Stand"}},
				Filaments: []Filament{{ID: 1, Index: 0, Type: "PLA", Color: "#F2C230FF", UsedG: 14.2, UsedM: 4.7, Extruder: -1}}},
			{Index: 2, Sliced: true, Gcode: "Metadata/plate_2.gcode", PredictionS: 600, WeightG: 3.5, HasThumbnail: true,
				Objects: []Object{{201, "Clip"}},
				Filaments: []Filament{
					{ID: 2, Index: 1, Type: "PETG", Color: "#00FF0080", UsedG: 3.5, UsedM: 1.1, Extruder: -1},
					{ID: 3, Index: 2, Type: "TPU", Color: "", UsedG: 0.6, UsedM: 0.2, Extruder: -1},
				}},
		},
	}
	if !reflect.DeepEqual(m, want) {
		t.Fatalf("got  %+v\nwant %+v", m, want)
	}
	if !m.Printable() {
		t.Error("expected printable")
	}
	if _, err := json.Marshal(m); err != nil {
		t.Errorf("json: %v", err)
	}
}

func TestParseUnslicedProject(t *testing.T) {
	m, err := parseBytes(t, buildZip(t, []entry{
		{name: "3D/3dmodel.model", data: []byte("<model/>")},
		{name: modelSettingsPath, data: []byte(modelSettings)},
		{name: projectSettings, data: []byte(projectSettingsJSON)},
		{name: "Metadata/plate_1.png", data: pngBytes("p1")},
	}), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if m.Printable() {
		t.Error("unsliced project must not be printable")
	}
	if m.PrinterModel != "Bambu Lab P1S" || len(m.NozzleDiameters) != 1 {
		t.Errorf("project settings fallback: %+v", m)
	}
	if len(m.Plates) != 2 {
		t.Fatalf("plates: %+v", m.Plates)
	}
	p := m.Plates[0]
	if p.Sliced || p.Gcode != "" || p.Name != "Hull" || !p.HasThumbnail {
		t.Errorf("plate 1: %+v", p)
	}
	if !reflect.DeepEqual(p.Objects, []Object{{101, "Benchy"}, {102, "Stand"}}) {
		t.Errorf("objects from model_settings: %+v", p.Objects)
	}
}

func TestParsePlateJSONFallback(t *testing.T) {
	pj := `{"nozzle_diameter":0.6,"filament_ids":[0,2],"filament_colors":["#112233","#AABBCCDD"],
	 "bbox_objects":[{"id":7,"name":"Cube"}]}`
	m, err := parseBytes(t, buildZip(t, []entry{
		{name: "Metadata/plate_1.json", data: []byte(pj)},
		{name: "Metadata/plate_1.gcode", data: []byte("G28")},
	}), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	p := m.Plates[0]
	if !p.Sliced || !reflect.DeepEqual(m.NozzleDiameters, []float64{0.6}) {
		t.Errorf("%+v", m)
	}
	if !reflect.DeepEqual(p.Objects, []Object{{7, "Cube"}}) ||
		len(p.Filaments) != 2 || p.Filaments[1].ID != 3 || p.Filaments[1].Index != 2 || p.Filaments[1].Color != "#AABBCCDD" || p.Filaments[0].Color != "#112233FF" {
		t.Errorf("fallback: %+v", p)
	}
}

func TestParseMissingMetadata(t *testing.T) {
	tests := []struct {
		name    string
		entries []entry
	}{
		{"empty zip", nil},
		{"model only", []entry{{name: "3D/3dmodel.model", data: []byte("<model/>")}}},
		{"gcode without config", []entry{{name: "Metadata/plate_1.gcode", data: []byte("G28")}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, err := parseBytes(t, buildZip(t, tc.entries), Limits{})
			if err != nil {
				t.Fatal(err)
			}
			if m.NozzleDiameters == nil || m.Plates == nil {
				t.Error("slices must be non-nil for JSON")
			}
			if tc.name == "gcode without config" && !m.Printable() {
				t.Error("gcode presence alone marks sliced")
			}
		})
	}
}

func TestParseTolerantOfBadMetadata(t *testing.T) {
	tests := []struct{ name, slice, proj, warn string }{
		{"malformed xml", "<config><plate>", "{", "unclosed"},
		{"doctype entity", `<!DOCTYPE c [<!ENTITY x SYSTEM "file:///etc/passwd">]><config><plate><metadata key="index" value="&x;"/></plate></config>`, "[]", "directive not allowed"},
		{"huge numbers", `<config><plate><metadata key="index" value="1"/><metadata key="weight" value="NaN"/><metadata key="prediction" value="-5"/></plate></config>`, "{}", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, err := parseBytes(t, buildZip(t, []entry{
				{name: sliceInfoPath, data: []byte(tc.slice)}, {name: projectSettings, data: []byte(tc.proj)},
			}), Limits{})
			if err != nil {
				t.Fatalf("want tolerant, got %v", err)
			}
			if _, err := json.Marshal(m); err != nil {
				t.Errorf("json: %v", err)
			}
			if !strings.Contains(strings.Join(m.Warnings, "\n"), tc.warn) {
				t.Errorf("want warning containing %q, got %q", tc.warn, m.Warnings)
			}
			if tc.name == "doctype entity" && len(m.Plates) != 0 {
				t.Errorf("rejected document must contribute nothing: %+v", m.Plates)
			}
		})
	}
}

func TestParseLimits(t *testing.T) {
	big := bytes.Repeat([]byte("A"), 1<<20)
	tests := []struct {
		name    string
		entries []entry
		lim     Limits
	}{
		{"declared entry over cap", []entry{{name: sliceInfoPath, data: bytes.Repeat([]byte("x"), 200)}}, Limits{MaxEntryBytes: 100}},
		{"gcode declared over skip cap", []entry{{name: "Metadata/plate_1.gcode", data: bytes.Repeat([]byte("x"), 200)}}, Limits{MaxSkipBytes: 100}},
		{"compression bomb ratio", []entry{{name: sliceInfoPath, data: big, method: zip.Deflate}}, Limits{}},
		{"bomb on unread entry", []entry{{name: "3D/3dmodel.model", data: big, method: zip.Deflate}}, Limits{}},
		{"too many entries", []entry{{name: "a", data: nil}, {name: "b", data: nil}, {name: "c", data: nil}}, Limits{MaxEntries: 2}},
		{"read budget", []entry{
			{name: sliceInfoPath, data: []byte(sliceInfoMulti)}, {name: modelSettingsPath, data: []byte(modelSettings)},
		}, Limits{MaxReadBytes: 500}},
		{"xml token cap", []entry{{name: sliceInfoPath, data: []byte("<config>" + strings.Repeat("<a/>", 100) + "</config>")}}, Limits{MaxXMLTokens: 50}},
		{"xml depth", []entry{{name: sliceInfoPath, data: []byte(strings.Repeat("<a>", 100) + strings.Repeat("</a>", 100))}}, Limits{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseBytes(t, buildZip(t, tc.entries), tc.lim)
			if !errors.Is(err, ErrLimit) {
				t.Fatalf("want ErrLimit, got %v", err)
			}
		})
	}
}

func TestParseDoesNotReadGcode(t *testing.T) {
	gcode := bytes.Repeat([]byte("G1 X1 Y1\n"), 50_000) // 450 KB, stored
	es := append(slicedEntries(), entry{name: "Metadata/plate_3.gcode", data: gcode})
	m, err := parseBytes(t, buildZip(t, es), Limits{MaxReadBytes: 16 << 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Plates) != 3 || !m.Plates[2].Sliced {
		t.Errorf("plates: %+v", m.Plates)
	}
}

func TestParseRejectsUnsafeNames(t *testing.T) {
	for _, name := range []string{"../evil.txt", "Metadata/../../evil", "/etc/passwd", "a\\..\\b", "C:/x", "./x", "a//b", "nul\x00.txt"} {
		t.Run(name, func(t *testing.T) {
			_, err := parseBytes(t, buildZip(t, append(slicedEntries(), entry{name: name, data: []byte("x")})), Limits{})
			if !errors.Is(err, ErrBadEntryName) {
				t.Fatalf("want ErrBadEntryName, got %v", err)
			}
		})
	}
	t.Run("duplicate", func(t *testing.T) {
		_, err := parseBytes(t, buildZip(t, []entry{{name: sliceInfoPath, data: nil}, {name: sliceInfoPath, data: nil}}), Limits{})
		if !errors.Is(err, ErrBadEntryName) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestParseCorruptZip(t *testing.T) {
	good := buildZip(t, slicedEntries())
	tests := map[string][]byte{
		"garbage":       []byte("this is definitely not a zip file at all"),
		"empty":         {},
		"truncated":     good[:len(good)/2],
		"bad directory": append(append([]byte{}, good[:len(good)-10]...), bytes.Repeat([]byte{0xff}, 10)...),
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := parseBytes(t, data, Limits{})
			if !errors.Is(err, ErrNotZip) {
				t.Fatalf("want ErrNotZip, got %v", err)
			}
		})
	}
}

func TestNonPNGThumbnail(t *testing.T) {
	data := buildZip(t, []entry{
		{name: "Metadata/plate_1.png", data: []byte("<html>not a png</html>")},
		{name: "Metadata/plate_1.gcode", data: []byte("G28")},
	})
	m, err := parseBytes(t, data, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if m.Plates[0].HasThumbnail || len(m.Warnings) == 0 {
		t.Errorf("non-png must not count as thumbnail: %+v", m)
	}
	if _, err := Thumbnail(bytes.NewReader(data), int64(len(data)), Limits{}, 1, false); !errors.Is(err, ErrNotPNG) {
		t.Errorf("want ErrNotPNG, got %v", err)
	}
}

func TestThumbnail(t *testing.T) {
	data := buildZip(t, slicedEntries())
	r := bytes.NewReader(data)
	tests := []struct {
		name  string
		plate int
		small bool
		want  []byte
		err   error
	}{
		{"plate 1", 1, false, pngBytes("p1"), nil},
		{"plate 1 small", 1, true, pngBytes("p1s"), nil},
		{"plate 2", 2, false, pngBytes("p2"), nil},
		{"plate 2 small missing", 2, true, nil, ErrNoThumbnail},
		{"plate 9 missing", 9, false, nil, ErrNoThumbnail},
		{"plate 0", 0, false, nil, ErrNoThumbnail},
		{"plate huge", 1 << 30, false, nil, ErrNoThumbnail},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Thumbnail(r, int64(len(data)), Limits{}, tc.plate, tc.small)
			if !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			if !bytes.Equal(got, tc.want) {
				t.Errorf("bytes mismatch")
			}
		})
	}
	t.Run("oversize png", func(t *testing.T) {
		d := buildZip(t, []entry{{name: "Metadata/plate_1.png", data: append(pngBytes("x"), make([]byte, 500)...)}})
		_, err := Thumbnail(bytes.NewReader(d), int64(len(d)), Limits{MaxPNGBytes: 100}, 1, false)
		if !errors.Is(err, ErrLimit) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("traversal archive", func(t *testing.T) {
		d := buildZip(t, []entry{{name: "../x", data: nil}})
		if _, err := Thumbnail(bytes.NewReader(d), int64(len(d)), Limits{}, 1, false); !errors.Is(err, ErrBadEntryName) {
			t.Errorf("got %v", err)
		}
	})
}

func TestPlateEntry(t *testing.T) {
	tests := []struct {
		in     string
		n      int
		suffix string
		ok     bool
	}{
		{"Metadata/plate_1.png", 1, ".png", true},
		{"Metadata/plate_12_small.png", 12, "_small.png", true},
		{"Metadata/plate_3.gcode", 3, ".gcode", true},
		{"Metadata/plate_.png", 0, "", false},
		{"Metadata/plate_0.png", 0, "", false},
		{"Metadata/plate_99999.png", 0, "", false},
		{"Other/plate_1.png", 0, "", false},
	}
	for _, tc := range tests {
		n, s, ok := plateEntry(tc.in)
		if n != tc.n || s != tc.suffix || ok != tc.ok {
			t.Errorf("%s: got (%d,%q,%v)", tc.in, n, s, ok)
		}
	}
}

func TestPlateNamesMustBeCanonical(t *testing.T) {
	base := []entry{
		{name: "[Content_Types].xml", data: []byte("<Types/>")}, {name: "3D/3dmodel.model", data: []byte("<model/>")},
		{name: sliceInfoPath, data: []byte(sliceInfoMulti)},
	}
	// plate_01.gcode is not plate 1
	m, err := parseBytes(t, buildZip(t, append(append([]entry{}, base...), entry{name: "Metadata/plate_01.gcode", data: []byte("G28\n")})), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range m.Plates {
		if p.Sliced {
			t.Errorf("plate %d sliced by a non-canonical name (%s)", p.Index, p.Gcode)
		}
	}
	// next to the real one it changes nothing, whatever the map order
	for i := 0; i < 50; i++ {
		m, err = parseBytes(t, buildZip(t, append(append([]entry{}, base...),
			entry{name: "Metadata/plate_01.gcode", data: []byte("M500\n")}, entry{name: "Metadata/plate_1.gcode", data: []byte("G28\n")},
			entry{name: "Metadata/plate_001.gcode", data: []byte("M500\n")})), Limits{})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range m.Plates {
			if p.Index == 1 && p.Gcode != "Metadata/plate_1.gcode" {
				t.Fatalf("gcode = %q", p.Gcode)
			}
		}
	}
	for name, ok := range map[string]bool{"Metadata/plate_1.gcode": true, "Metadata/plate_12.png": true, "Metadata/plate_01.gcode": false,
		"Metadata/plate_00.gcode": false, "Metadata/plate_0.gcode": false, "Metadata/plate_001_small.png": false, "Metadata/plate_+1.gcode": false} {
		if _, _, got := plateEntry(name); got != ok {
			t.Errorf("%s: %v want %v", name, got, ok)
		}
	}
}
