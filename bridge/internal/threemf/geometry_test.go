package threemf

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"
)

// genModel builds a model XML with the given objects; paint[i] is the paint_color of object i's triangles.
func genModel(objs int, tris int, paint string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><model xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02" unit="millimeter"><resources>`)
	for o := 1; o <= objs; o++ {
		fmt.Fprintf(&b, `<object id="%d" type="model"><mesh><vertices>`, o)
		for v := 0; v < 3; v++ {
			fmt.Fprintf(&b, `<vertex x="%d" y="0" z="0"/>`, v)
		}
		b.WriteString(`</vertices><triangles>`)
		for i := 0; i < tris; i++ {
			if paint != "" {
				fmt.Fprintf(&b, `<triangle v1="0" v2="1" v3="2" paint_color="%s"/>`, paint)
			} else {
				b.WriteString(`<triangle v1="0" v2="1" v3="2"/>`)
			}
		}
		b.WriteString(`</triangles></mesh></object>`)
	}
	b.WriteString(`</resources><build>`)
	for o := 1; o <= objs; o++ {
		fmt.Fprintf(&b, `<item objectid="%d"/>`, o)
	}
	b.WriteString(`</build></model>`)
	return b.String()
}

const settings2 = `<?xml version="1.0" encoding="UTF-8"?><config>
<object id="1"><metadata key="name" value="A"/><metadata key="extruder" value="2"/></object>
<object id="2"><metadata key="name" value="B"/><part id="1" subtype="normal_part"><metadata key="extruder" value="5"/></part><part id="2"><metadata key="name" value="p2"/></part></object>
<plate><metadata key="plater_id" value="1"/><metadata key="thumbnail_file" value="Metadata/plate_1.png"/><metadata key="gcode_file" value="x"/>
<model_instance><metadata key="object_id" value="1"/></model_instance></plate>
<plate><metadata key="plater_id" value="2"/></plate></config>`

func buildGeo(t testing.TB, model, settings string, extra map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(n, body string) {
		w, _ := zw.Create(n)
		_, _ = w.Write([]byte(body))
	}
	add("[Content_Types].xml", "<Types/>")
	add("_rels/.rels", `<Relationships><Relationship Target="/3D/3dmodel.model" Id="a" Type="http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"/><Relationship Target="/Metadata/plate_1.png" Id="b" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/thumbnail"/></Relationships>`)
	add("3D/3dmodel.model", model)
	add("Metadata/plate_1.png", "PNGDATA")
	add("Metadata/plate_1.gcode", "G1 X1")
	add("Metadata/slice_info.config", "<config/>")
	if settings != "" {
		add("Metadata/model_settings.config", settings)
	}
	for n, b := range extra {
		add(n, b)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func extract(t testing.TB, data []byte, gl GeometryLimits) (Geometry, map[string]string, error) {
	t.Helper()
	var out bytes.Buffer
	g, err := ExtractGeometry(bytes.NewReader(data), int64(len(data)), &out, Limits{}, gl)
	if err != nil {
		return g, nil, err
	}
	zr, zerr := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if zerr != nil {
		t.Fatalf("output is not a zip: %v", zerr)
	}
	files := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		var b bytes.Buffer
		_, _ = b.ReadFrom(rc)
		rc.Close()
		files[f.Name] = b.String()
	}
	return g, files, nil
}

func names(m map[string]string) []string {
	var n []string
	for k := range m {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

func TestGeometrySynthesisesSettings(t *testing.T) {
	model := genModel(2, 3, "")
	g, files, err := extract(t, buildGeo(t, model, "", nil), GeometryLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if g.Triangles != 6 || g.Vertices != 6 || g.Filaments != 1 || g.Plates != 1 || g.Painted || len(g.ExtruderMap) != 1 {
		t.Errorf("%+v", g)
	}
	want := []string{"3D/3dmodel.model", "Metadata/model_settings.config", "[Content_Types].xml", "_rels/.rels"}
	if got := names(files); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("entries = %v", got)
	}
	if files["3D/3dmodel.model"] != model {
		t.Error("model not copied byte for byte")
	}
	ms := files["Metadata/model_settings.config"]
	for _, frag := range []string{`<object id="1">`, `<object id="2">`, `key="object_id" value="2"`, `key="extruder" value="1"`} {
		if !strings.Contains(ms, frag) {
			t.Errorf("synth settings lack %q:\n%s", frag, ms)
		}
	}
	if strings.Contains(files["_rels/.rels"], "thumbnail") || !strings.Contains(files["_rels/.rels"], "/3D/3dmodel.model") {
		t.Errorf("rels: %s", files["_rels/.rels"])
	}
}

func TestGeometryRemapsExtruders(t *testing.T) {
	ps := `{"filament_colour":["#FF0000","#00FF00","#0000FF","#111111","#222222"],"filament_type":["PLA","PETG","ABS","PLA","TPU"]}`
	data := buildGeo(t, genModel(2, 1, ""), settings2, map[string]string{"Metadata/project_settings.config": ps})
	g, files, err := extract(t, data, GeometryLimits{})
	if err != nil {
		t.Fatal(err)
	}
	// object1 ext 2; object2 part1 ext5, part2 default 1 -> used {1,2,5} -> 1,2,3
	if g.Filaments != 3 || fmt.Sprint(g.ExtruderMap) != "[1 2 5]" || g.Plates != 2 {
		t.Errorf("%+v", g)
	}
	if fmt.Sprint(g.Types) != "[PLA PETG TPU]" || g.Colors[2] != "#222222FF" && g.Colors[2] != "#222222" {
		t.Errorf("labels %v %v", g.Colors, g.Types)
	}
	ms := files["Metadata/model_settings.config"]
	if strings.Contains(ms, "thumbnail_file") || strings.Contains(ms, "gcode_file") {
		t.Errorf("file metadata kept:\n%s", ms)
	}
	if !strings.Contains(ms, `value="2"`) || !strings.Contains(ms, `value="3"`) || strings.Contains(ms, `value="5"`) {
		t.Errorf("not remapped:\n%s", ms)
	}
	if _, ok := files["Metadata/project_settings.config"]; ok {
		t.Error("project settings leaked into the geometry-only file")
	}
}

func TestGeometryPaint(t *testing.T) {
	// contiguous paint 1,2 -> fine
	model := strings.Replace(genModel(1, 1, "4"), `</triangles>`, `<triangle v1="0" v2="1" v3="2" paint_color="8"/></triangles>`, 1)
	g, _, err := extract(t, buildGeo(t, model, "", nil), GeometryLimits{})
	if err != nil || !g.Painted || g.Filaments != 2 {
		t.Fatalf("%+v %v", g, err)
	}
	// painted 2 only (id 1 unused, no settings -> synth uses extruder 1): {1,2} fine; painted 3 leaves a gap
	_, _, err = extract(t, buildGeo(t, genModel(1, 1, "0C"), "", nil), GeometryLimits{})
	if !errors.Is(err, ErrColourLayout) {
		t.Errorf("gap: %v", err)
	}
	_, _, err = extract(t, buildGeo(t, genModel(1, 1, "zz"), "", nil), GeometryLimits{})
	if !errors.Is(err, ErrColourLayout) {
		t.Errorf("garbage paint: %v", err)
	}
	// too many painted ids
	var b strings.Builder
	b.WriteString(strings.TrimSuffix(genModel(1, 0, ""), "</triangles></mesh></object></resources><build><item objectid=\"1\"/></build></model>"))
	for i := 0; i < 70; i++ {
		fmt.Fprintf(&b, `<triangle v1="0" v2="1" v3="2" paint_color="%X%s"/>`, i%16, "C")
	}
	b.WriteString(`</triangles></mesh></object></resources><build><item objectid="1"/></build></model>`)
	if _, _, err := extract(t, buildGeo(t, b.String(), "", nil), GeometryLimits{}); !errors.Is(err, ErrColourLayout) {
		t.Errorf("many painted: %v", err)
	}
}

func TestPaintStates(t *testing.T) {
	for in, want := range map[string]string{"4": "[1]", "8": "[2]", "0C": "[3]", "1C": "[4]", "841": "[1 2]", "0": "[0]"} {
		got, ok := paintStates(in)
		if !ok || fmt.Sprint(got) != want {
			t.Errorf("%q = %v %v, want %s", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "g", "C", "4 4", "41", strings.Repeat("1", 40), strings.Repeat("F", 5000)} {
		if _, ok := paintStates(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestGeometryLimitsAndRefusals(t *testing.T) {
	ok := genModel(1, 5, "")
	if _, _, err := extract(t, buildGeo(t, ok, "", nil), GeometryLimits{MaxTriangles: 4}); !errors.Is(err, ErrLimit) {
		t.Errorf("triangle cap: %v", err)
	}
	if _, _, err := extract(t, buildGeo(t, ok, "", nil), GeometryLimits{MaxVertices: 2}); !errors.Is(err, ErrLimit) {
		t.Errorf("vertex cap: %v", err)
	}
	if _, _, err := extract(t, buildGeo(t, ok, "", nil), GeometryLimits{MaxBytes: 200}); !errors.Is(err, ErrLimit) {
		t.Errorf("byte cap: %v", err)
	}
	if _, _, err := extract(t, buildGeo(t, genModel(1, 0, ""), "", nil), GeometryLimits{}); !errors.Is(err, ErrNoGeometry) {
		t.Errorf("no triangles: %v", err)
	}
	if _, _, err := extract(t, buildGeo(t, "<model><!DOCTYPE x></model>", "", nil), GeometryLimits{}); err == nil {
		t.Error("directive accepted")
	}
	if _, _, err := extract(t, buildGeo(t, "<model><a>", "", nil), GeometryLimits{}); err == nil {
		t.Error("truncated xml accepted")
	}
	deep := strings.Repeat("<a>", 40) + strings.Repeat("</a>", 40)
	if _, _, err := extract(t, buildGeo(t, deep, "", nil), GeometryLimits{}); !errors.Is(err, ErrLimit) {
		t.Errorf("depth: %v", err)
	}
	if _, _, err := extract(t, []byte("not a zip"), GeometryLimits{}); !errors.Is(err, ErrNotZip) {
		t.Errorf("not zip: %v", err)
	}
	// main model missing
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("readme.txt")
	_, _ = w.Write([]byte("x"))
	_ = zw.Close()
	if _, _, err := extract(t, buf.Bytes(), GeometryLimits{}); !errors.Is(err, ErrNoGeometry) {
		t.Errorf("no model: %v", err)
	}
	// extruder ids out of range
	bad := `<config><object id="1"><metadata key="extruder" value="99"/></object></config>`
	if _, _, err := extract(t, buildGeo(t, ok, bad, nil), GeometryLimits{}); !errors.Is(err, ErrColourLayout) {
		t.Errorf("extruder range: %v", err)
	}
	// settings with a directive fall back to synthesis rather than being trusted
	g, _, err := extract(t, buildGeo(t, ok, `<!DOCTYPE x><config/>`, nil), GeometryLimits{})
	if err != nil || g.Filaments != 1 {
		t.Errorf("hostile settings: %+v %v", g, err)
	}
	// ...but a listed object whose settings contain a directive in a good document cannot be rewritten
	if _, err := rewriteSettings([]byte(`<config><!DOCTYPE x></config>`), nil, Limits{MaxXMLTokens: 100}); err == nil {
		t.Error("rewrite accepted a directive")
	}
	if _, err := rewriteSettings([]byte(`<config><a/><a/><a/></config>`), nil, Limits{MaxXMLTokens: 2}); !errors.Is(err, ErrLimit) {
		t.Errorf("rewrite token cap: %v", err)
	}
	if _, err := rewriteSettings([]byte(`<config>`), nil, Limits{MaxXMLTokens: 100}); err == nil {
		t.Error("rewrite accepted truncated xml")
	}
}

func TestGeometryExtraModelsAndRels(t *testing.T) {
	extra := map[string]string{
		"3D/Objects/object_2.model":   genModel(1, 2, ""),
		"3D/_rels/3dmodel.model.rels": `<Relationships/>`,
		"Metadata/other.model":        "ignored",
	}
	g, files, err := extract(t, buildGeo(t, genModel(1, 1, ""), "", extra), GeometryLimits{})
	if err != nil || g.Triangles != 3 {
		t.Fatalf("%+v %v", g, err)
	}
	if files["3D/Objects/object_2.model"] == "" || files["3D/_rels/3dmodel.model.rels"] == "" {
		t.Errorf("entries: %v", names(files))
	}
	if _, ok := files["Metadata/other.model"]; ok {
		t.Error("model outside 3D/ kept")
	}
}

func TestGeometryCustomMainModel(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(n, b string) { w, _ := zw.Create(n); _, _ = w.Write([]byte(b)) }
	add("_rels/.rels", `<Relationships><Relationship Target="/3D/custom.model" Id="a" Type="http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"/></Relationships>`)
	add("3D/custom.model", genModel(1, 1, ""))
	_ = zw.Close()
	_, files, err := extract(t, buf.Bytes(), GeometryLimits{})
	if err != nil || !strings.Contains(files["_rels/.rels"], "/3D/custom.model") {
		t.Fatalf("%v %v", err, files["_rels/.rels"])
	}
	// traversal in the target is refused
	buf.Reset()
	zw = zip.NewWriter(&buf)
	add = func(n, b string) { w, _ := zw.Create(n); _, _ = w.Write([]byte(b)) }
	add("_rels/.rels", `<Relationships><Relationship Target="/../x.model" Type="x/3dmodel"/></Relationships>`)
	_ = zw.Close()
	if _, _, err := extract(t, buf.Bytes(), GeometryLimits{}); !errors.Is(err, ErrNoGeometry) {
		t.Errorf("traversal: %v", err)
	}
}

func TestGeometryZipBomb(t *testing.T) {
	// a model that expands far beyond the cap compresses to almost nothing; the ratio check or the byte
	// cap must stop it before it is held anywhere
	huge := `<model xmlns="x"><resources><object id="1"><mesh><vertices>` + strings.Repeat(`<vertex x="0" y="0" z="0"/>`, 300000) + `</vertices></mesh></object></resources></model>`
	_, _, err := extract(t, buildGeo(t, huge, "", nil), GeometryLimits{MaxBytes: 1 << 20})
	if !errors.Is(err, ErrLimit) {
		t.Errorf("bomb: %v", err)
	}
}

func stlBinary(n int, mut func(rec []byte, i int)) []byte {
	b := make([]byte, 84+50*n)
	binary.LittleEndian.PutUint32(b[80:], uint32(n))
	for i := 0; i < n; i++ {
		rec := b[84+50*i : 84+50*(i+1)]
		binary.LittleEndian.PutUint32(rec[12:], math.Float32bits(float32(i)))
		if mut != nil {
			mut(rec, i)
		}
	}
	return b
}

const asciiCube = "solid t\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid t\n"

func TestSTL(t *testing.T) {
	v := func(b []byte, max int) (STLInfo, error) { return ValidateSTL(bytes.NewReader(b), int64(len(b)), max) }
	if info, err := v(stlBinary(3, nil), 10); err != nil || !info.Binary || info.Triangles != 3 {
		t.Errorf("binary: %+v %v", info, err)
	}
	// binary file whose header starts with "solid" is still binary by the size equation
	sb := stlBinary(2, nil)
	copy(sb, "solid binary header")
	if info, err := v(sb, 10); err != nil || !info.Binary {
		t.Errorf("solid header: %+v %v", info, err)
	}
	if info, err := v([]byte(asciiCube), 10); err != nil || info.Binary || info.Triangles != 1 {
		t.Errorf("ascii: %+v %v", info, err)
	}
	if info, err := v([]byte(strings.TrimSuffix(asciiCube, "\n")), 10); err != nil || info.Triangles != 1 {
		t.Errorf("ascii no final newline: %+v %v", info, err)
	}
	nan := stlBinary(1, func(rec []byte, _ int) {
		binary.LittleEndian.PutUint32(rec[24:], math.Float32bits(float32(math.NaN())))
	})
	bad := map[string][]byte{
		"nan":         nan,
		"truncated":   stlBinary(3, nil)[:200],
		"trailing":    append(stlBinary(1, nil), 0),
		"zero":        stlBinary(0, nil),
		"too many":    stlBinary(11, nil),
		"junk":        []byte(strings.Repeat("\x01\x02", 100)),
		"no endsolid": []byte(strings.TrimSuffix(asciiCube, "endsolid t\n")),
		"empty solid": []byte("solid x\nendsolid x\n"),
		"2 vertices":  []byte(strings.Replace(asciiCube, "vertex 0 1 0\n", "", 1)),
		"inf vertex":  []byte(strings.Replace(asciiCube, "vertex 1 0 0", "vertex inf 0 0", 1)),
		"text vertex": []byte(strings.Replace(asciiCube, "vertex 1 0 0", "vertex a b c", 1)),
		"after end":   []byte(asciiCube + "facet normal 0 0 1\n"),
		"long line":   []byte("solid " + strings.Repeat("a", 5000) + "\n"),
		"huge line":   []byte("solid " + strings.Repeat("a", 70000) + "\n"),
		"stray":       []byte("solid x\nbanana\nendsolid\n"),
	}
	for name, b := range bad {
		if _, err := v(b, 10); !errors.Is(err, ErrBadSTL) {
			t.Errorf("%s: %v", name, err)
		}
	}
	two := strings.Replace(asciiCube, "endsolid t\n", "", 1) + strings.TrimPrefix(asciiCube, "solid t\n")
	if _, err := v([]byte(two), 1); !errors.Is(err, ErrBadSTL) {
		t.Errorf("ascii triangle cap: %v", err)
	}
	if _, err := ValidateSTL(bytes.NewReader(nil), 0, 10); err == nil {
		t.Error("empty accepted")
	}
	if _, err := ValidateSTL(errReader{}, 500, 10); err == nil {
		t.Error("read error swallowed")
	}
	if _, err := parseSTLFloat(strings.Repeat("1", 50)); err == nil {
		t.Error("long number accepted")
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestSettingsAllowListDropsPrintSettings(t *testing.T) {
	settings := `<?xml version="1.0" encoding="UTF-8"?><config>
<object id="1"><metadata key="name" value="A"/><metadata key="extruder" value="2"/>
 <metadata key="wall_loops" value="99"/><metadata key="layer_height" value="0.001"/><metadata key="sparse_infill_density" value="0%"/>
 <metadata key="support_type" value="x"/><metadata key="print_gcode" value="M500"/>
 <part id="1" subtype="normal_part"><metadata key="name" value="p"/><metadata key="matrix" value="1 0 0 0"/><metadata key="source_file" value="a.stl"/>
  <metadata key="source_offset_x" value="1"/><metadata key="extruder" value="2"/><metadata key="custom_gcode" value="M500"/><mesh_stat edges_fixed="0"/><bogus><metadata key="name" value="inside"/></bogus></part></object>
<plate><metadata key="plater_id" value="1"/><metadata key="plater_name" value="P"/><metadata key="locked" value="false"/>
 <metadata key="bed_type" value="hot_plate"/><metadata key="print_sequence" value="by object"/><metadata key="spiral_mode" value="true"/>
 <metadata key="filament_map" value="1 1"/><metadata key="first_layer_print_sequence" value="1"/><metadata key="gcode_file" value="x"/>
 <model_instance><metadata key="object_id" value="1"/><metadata key="instance_id" value="0"/><metadata key="identify_id" value="5"/><metadata key="extra" value="x"/></model_instance></plate>
<assemble><assemble_item object_id="1" instance_id="0" transform="1 0 0 0" offset="0 0 0"/></assemble></config>`
	_, files, err := extract(t, buildGeo(t, genModel(1, 1, ""), settings, nil), GeometryLimits{})
	if err != nil {
		t.Fatal(err)
	}
	ms := files["Metadata/model_settings.config"]
	for _, gone := range []string{"wall_loops", "layer_height", "sparse_infill_density", "support_type", "print_gcode", "custom_gcode", "bed_type",
		"print_sequence", "spiral_mode", "filament_map", "first_layer_print_sequence", "gcode_file", "extra", "bogus", "inside", "M500"} {
		if strings.Contains(ms, gone) {
			t.Errorf("%q survived the allow-list:\n%s", gone, ms)
		}
	}
	for _, kept := range []string{`key="name"`, `key="extruder"`, `key="matrix"`, `key="source_file"`, `key="source_offset_x"`, `key="plater_id"`,
		`key="plater_name"`, `key="locked"`, `key="object_id"`, `key="instance_id"`, `key="identify_id"`, "<model_instance>", "<assemble_item", "<plate>", "<part "} {
		if !strings.Contains(ms, kept) {
			t.Errorf("%q dropped:\n%s", kept, ms)
		}
	}
}

func TestSettingsSizeCap(t *testing.T) {
	big := `<config>` + strings.Repeat(`<object id="1"><metadata key="name" value="`+strings.Repeat("x", 1000)+`"/></object>`, 5000) + `</config>`
	if len(big) < 4<<20 {
		t.Fatal("fixture too small")
	}
	if _, _, err := extract(t, buildGeo(t, genModel(1, 1, ""), big, nil), GeometryLimits{}); !errors.Is(err, ErrLimit) {
		t.Errorf("4 MiB cap: %v", err)
	}
}

func TestSettingsValuesLoseControlCharacters(t *testing.T) {
	settings := `<config><object id="1"><metadata key="name" value="a&#10;M500&#13;b"/></object></config>`
	_, files, err := extract(t, buildGeo(t, genModel(1, 1, ""), settings, nil), GeometryLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if ms := files["Metadata/model_settings.config"]; strings.ContainsAny(ms[strings.Index(ms, `key="name"`):], "\r") || strings.Contains(ms, "a&#xA;") || strings.Contains(ms, "a\nM500") {
		t.Errorf("control characters kept:\n%s", ms)
	}
}

func TestGeometryPlateUsed(t *testing.T) {
	data := buildGeo(t, genModel(2, 1, ""), settings2, nil)
	g, _, err := extract(t, data, GeometryLimits{})
	if err != nil {
		t.Fatal(err)
	}
	// plate 1 holds object 1 (extruder 2 -> new 2); plate 2 has no instances: unknown, nil = all.
	if len(g.PlateUsed) != 2 || len(g.PlateUsed[0]) != 1 || g.PlateUsed[0][0] != 2 || g.PlateUsed[1] != nil {
		t.Errorf("PlateUsed = %v", g.PlateUsed)
	}
}

func TestGeometryOversizedXMLTokenRefused(t *testing.T) {
	big := strings.Repeat("a", maxXMLTokenBytes+1)
	for name, model := range map[string]string{
		"text":    "<model><a>" + big + "</a></model>",
		"comment": "<model><!--" + big + "--></model>",
		"attr":    `<model a="` + big + `"/>`,
	} {
		if _, _, err := extract(t, buildGeo(t, model, "", nil), GeometryLimits{}); !errors.Is(err, ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
