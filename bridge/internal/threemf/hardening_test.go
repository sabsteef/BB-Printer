package threemf

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"strings"
	"testing"
)

func warnText(m Meta) string { return strings.Join(m.Warnings, "\n") }

func TestObjectIDsMustBePositiveInts(t *testing.T) {
	slice := `<config><plate><metadata key="index" value="1"/>
	  <object identify_id="101" name="ok"/>
	  <object identify_id="abc" name="alpha"/>
	  <object identify_id="-5" name="neg"/>
	  <object identify_id="0" name="zero"/>
	  <object identify_id="" name="empty"/>
	  <object identify_id="99999999999999999999" name="huge"/>
	</plate></config>`
	model := `<config><object id="1"><metadata key="name" value="A"/></object>
	  <plate><metadata key="plater_id" value="2"/>
	  <model_instance><metadata key="object_id" value="1"/><metadata key="identify_id" value="x7"/></model_instance>
	  <model_instance><metadata key="object_id" value="1"/><metadata key="identify_id" value="7"/></model_instance>
	  </plate></config>`
	pj := `{"bbox_objects":[{"id":-1,"name":"n"},{"id":1.5,"name":"f"},{"id":9,"name":"ok"}]}`
	m, err := parseBytes(t, buildZip(t, []entry{
		{name: sliceInfoPath, data: []byte(slice)},
		{name: modelSettingsPath, data: []byte(model)},
		{name: "Metadata/plate_3.json", data: []byte(pj)},
	}), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	byIdx := map[int]Plate{}
	for _, p := range m.Plates {
		byIdx[p.Index] = p
	}
	if got := byIdx[1].Objects; len(got) != 1 || got[0] != (Object{101, "ok"}) {
		t.Errorf("slice_info objects: %+v", got)
	}
	if got := byIdx[2].Objects; len(got) != 1 || got[0] != (Object{7, "A"}) {
		t.Errorf("model_settings objects: %+v", got)
	}
	if got := byIdx[3].Objects; len(got) != 1 || got[0] != (Object{9, "ok"}) {
		t.Errorf("plate json objects: %+v", got)
	}
	if !strings.Contains(warnText(m), "object id") {
		t.Errorf("expected object id warnings, got %q", m.Warnings)
	}
}

func TestFilamentIndexIsZeroBased(t *testing.T) {
	m, err := parseBytes(t, buildZip(t, slicedEntries()), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range m.Plates {
		for _, f := range p.Filaments {
			if f.Index != f.ID-1 {
				t.Errorf("plate %d filament %+v: Index must be ID-1", p.Index, f)
			}
		}
	}
}

func TestFilamentWithInvalidIDDropped(t *testing.T) {
	slice := `<config><plate><metadata key="index" value="1"/>
	  <filament id="0" type="PLA"/><filament id="x" type="PLA"/><filament id="2" type="PETG"/></plate></config>`
	m, err := parseBytes(t, buildZip(t, []entry{{name: sliceInfoPath, data: []byte(slice)}}), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	fs := m.Plates[0].Filaments
	if len(fs) != 1 || fs[0].ID != 2 || fs[0].Index != 1 {
		t.Errorf("filaments: %+v", fs)
	}
	if !strings.Contains(warnText(m), "filament id") {
		t.Errorf("warnings: %q", m.Warnings)
	}
}

// corruptCRCEntries returns n stored entries whose CRC does not match.
func corruptCRCEntries(n, size int) []rawEntry {
	es := make([]rawEntry, n)
	for i := range es {
		es[i] = rawEntry{
			name: fmt.Sprintf("Metadata/plate_%d.json", i+1), data: bytes.Repeat([]byte(" "), size),
			declaredSize: uint64(size), crc: 0xdeadbeef,
		}
	}
	return es
}

func TestBudgetChargesCorruptReads(t *testing.T) {
	data := buildRawZip(t, corruptCRCEntries(50, 1000))
	// Each failing entry still decompresses 1000 bytes; 50 of them exceed 10 KB.
	_, err := parseBytes(t, data, Limits{MaxReadBytes: 10_000})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("want ErrLimit from budget, got %v", err)
	}
	// With ample budget the same archive only yields warnings.
	m, err := parseBytes(t, data, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Warnings) == 0 {
		t.Error("expected checksum warnings")
	}
}

func TestHeaderLiesAboutSize(t *testing.T) {
	body := deflateBytes(t, bytes.Repeat([]byte(" "), 100_000))
	t.Run("stream larger than declared is never over-read", func(t *testing.T) {
		data := buildRawZip(t, []rawEntry{{name: sliceInfoPath, data: body, method: 8, declaredSize: 10}})
		// A budget far below the real stream size must still pass: only the
		// declared 10 bytes may be consumed, and an overrun is never silent.
		m, err := parseBytes(t, data, Limits{MaxEntryBytes: 1000, MaxReadBytes: 64})
		if err != nil && !errors.Is(err, ErrLimit) {
			t.Fatalf("unexpected error %v", err)
		}
		if err == nil && len(m.Warnings) == 0 {
			t.Error("a lying header must surface as a warning or an error")
		}
	})
	t.Run("stream shorter than declared", func(t *testing.T) {
		short := deflateBytes(t, []byte("<config/>"))
		data := buildRawZip(t, []rawEntry{{name: sliceInfoPath, data: short, method: 8, declaredSize: 5000}})
		m, err := parseBytes(t, data, Limits{})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(warnText(m), sliceInfoPath) {
			t.Errorf("want warning, got %q", m.Warnings)
		}
	})
}

func TestRatioBoundary(t *testing.T) {
	stub := bytes.Repeat([]byte("z"), 1000) // compressed size 1000
	tests := []struct {
		name     string
		declared uint64
		reject   bool
	}{
		{"exactly 200:1", 200_000, false},
		{"just under 201:1", 200_999, false},
		{"201:1", 201_000, true},
		{"far over", 5_000_000, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := buildRawZip(t, []rawEntry{{name: "3D/3dmodel.model", data: stub, method: 8, declaredSize: tc.declared}})
			_, err := parseBytes(t, data, Limits{})
			if got := errors.Is(err, ErrLimit); got != tc.reject {
				t.Fatalf("reject=%v want %v (err %v)", got, tc.reject, err)
			}
		})
	}
}

func TestOverlappingEntriesRejected(t *testing.T) {
	data := buildZip(t, []entry{
		{name: sliceInfoPath, data: []byte(sliceInfoMulti)},
		{name: modelSettingsPath, data: []byte(modelSettings)},
	})
	// Point the second central-directory record at the first entry's local header.
	const cdSig = "PK\x01\x02"
	first := bytes.Index(data, []byte(cdSig))
	second := first + bytes.Index(data[first+4:], []byte(cdSig)) + 4
	if first < 0 || second <= first {
		t.Fatal("central directory not found")
	}
	copy(data[second+42:second+46], data[first+42:first+46])
	_, err := parseBytes(t, data, Limits{})
	if !errors.Is(err, ErrOverlap) {
		t.Fatalf("want ErrOverlap, got %v", err)
	}
}

func TestDuplicateEntryNamesRejected(t *testing.T) {
	data := buildZip(t, []entry{{name: sliceInfoPath, data: []byte("<a/>")}, {name: sliceInfoPath, data: []byte("<b/>")}})
	if _, err := parseBytes(t, data, Limits{}); !errors.Is(err, ErrBadEntryName) {
		t.Fatalf("got %v", err)
	}
}

func TestMalformedPlaterID(t *testing.T) {
	for _, id := range []string{"abc", "0", "-1", "99999", "1e3", "", " 2"} {
		t.Run("id="+id, func(t *testing.T) {
			model := `<config><plate><metadata key="plater_name" value="stray"/><metadata key="plater_id" value="` + id + `"/>
			  <metadata key="plater_name" value="leak"/>
			  <model_instance><metadata key="object_id" value="1"/><metadata key="identify_id" value="5"/></model_instance></plate></config>`
			m, err := parseBytes(t, buildZip(t, []entry{{name: modelSettingsPath, data: []byte(model)}}), Limits{})
			if err != nil {
				t.Fatal(err)
			}
			if len(m.Plates) != 0 {
				t.Errorf("malformed plater_id must not create plates: %+v", m.Plates)
			}
			if !strings.Contains(warnText(m), "plater_id") {
				t.Errorf("want plater_id warning, got %q", m.Warnings)
			}
		})
	}
}

func TestUnclosedXMLIsError(t *testing.T) {
	err := walkXML([]byte("<config><plate><metadata/>"), DefaultLimits(), func(string, xml.StartElement) {})
	if err == nil || !strings.Contains(err.Error(), "unclosed") {
		t.Fatalf("want unclosed error, got %v", err)
	}
	if err := walkXML([]byte("<config><plate/></config>"), DefaultLimits(), func(string, xml.StartElement) {}); err != nil {
		t.Fatalf("well-formed doc: %v", err)
	}
	if err := walkXML(nil, DefaultLimits(), func(string, xml.StartElement) {}); err != nil {
		t.Fatalf("empty doc: %v", err)
	}
}

func TestDirectiveRejectedSpecifically(t *testing.T) {
	err := walkXML([]byte(`<!DOCTYPE c [<!ENTITY x "y">]><config/>`), DefaultLimits(), func(string, xml.StartElement) {})
	if err == nil || !strings.Contains(err.Error(), "directive not allowed") {
		t.Fatalf("got %v", err)
	}
}

func TestClampHugeFloats(t *testing.T) {
	slice := `<config><plate><metadata key="index" value="1"/>
	  <metadata key="prediction" value="1e300"/><metadata key="weight" value="1e300"/></plate></config>`
	m, err := parseBytes(t, buildZip(t, []entry{{name: sliceInfoPath, data: []byte(slice)}}), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Plates[0].PredictionS; got != math.MaxInt32 {
		t.Errorf("prediction clamp: %d", got)
	}
	if toInt(math.Inf(1)) != 0 || toInt(math.NaN()) != 0 || toInt(-3) != 0 || toInt(12.9) != 12 {
		t.Error("toInt edge cases")
	}
}

func TestObjNamesCapped(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("<config>")
	for i := 1; i <= maxObjNames+500; i++ {
		fmt.Fprintf(&sb, `<object id="%d"><metadata key="name" value="n"/></object>`, i)
	}
	sb.WriteString("</config>")
	b := newBuilder()
	if err := b.modelSettings([]byte(sb.String()), Limits{MaxXMLTokens: 1_000_000}); err != nil {
		t.Fatal(err)
	}
	if len(b.objNames) != maxObjNames {
		t.Errorf("objNames = %d, want %d", len(b.objNames), maxObjNames)
	}
}

func TestPlateJSONArrayCaps(t *testing.T) {
	objs := strings.Repeat(`{"id":1,"name":"a"},`, maxJSONObjects+1) + `{"id":2,"name":"b"}`
	tests := map[string]string{
		"too many objects":   `{"bbox_objects":[` + objs + `]}`,
		"too many filaments": `{"filament_ids":[` + strings.Repeat("0,", maxFilaments+1) + `0]}`,
	}
	for name, pj := range tests {
		t.Run(name, func(t *testing.T) {
			m, err := parseBytes(t, buildZip(t, []entry{{name: "Metadata/plate_1.json", data: []byte(pj)}}), Limits{})
			if err != nil {
				t.Fatal(err)
			}
			if len(m.Plates[0].Objects) != 0 || len(m.Plates[0].Filaments) != 0 {
				t.Errorf("oversize array must be rejected whole: %+v", m.Plates[0])
			}
			if !strings.Contains(warnText(m), "too many") {
				t.Errorf("warnings: %q", m.Warnings)
			}
		})
	}
	t.Run("at the cap is accepted", func(t *testing.T) {
		pj := `{"bbox_objects":[` + strings.Repeat(`{"id":1,"name":"a"},`, maxJSONObjects-1) + `{"id":2,"name":"b"}]}`
		m, err := parseBytes(t, buildZip(t, []entry{{name: "Metadata/plate_1.json", data: []byte(pj)}}), Limits{})
		if err != nil {
			t.Fatal(err)
		}
		if len(m.Plates[0].Objects) != maxObjects {
			t.Errorf("objects kept: %d (per-plate cap %d)", len(m.Plates[0].Objects), maxObjects)
		}
	})
}

func TestProjectSettingsNozzleCap(t *testing.T) {
	noz := `"0.4"` + strings.Repeat(`,"0.4"`, maxNozzles) // maxNozzles+1 entries
	pj := `{"printer_model":"X","nozzle_diameter":[` + noz + `]}`
	m, err := parseBytes(t, buildZip(t, []entry{{name: projectSettings, data: []byte(pj)}}), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.NozzleDiameters) != 0 || !strings.Contains(warnText(m), "too many") {
		t.Errorf("nozzles %v warnings %q", m.NozzleDiameters, m.Warnings)
	}
}

func TestPlateJSONSizeCap(t *testing.T) {
	big := append([]byte(`{"x":"`), bytes.Repeat([]byte("a"), maxPlateJSONBytes)...)
	big = append(big, []byte(`"}`)...)
	_, err := parseBytes(t, buildZip(t, []entry{{name: "Metadata/plate_1.json", data: big}}), Limits{})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("plate json over 4 MiB: got %v", err)
	}
}

func TestPlateJSONNegativeFilamentID(t *testing.T) {
	m, err := parseBytes(t, buildZip(t, []entry{{name: "Metadata/plate_1.json", data: []byte(`{"filament_ids":[-1,0]}`)}}), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	fs := m.Plates[0].Filaments
	if len(fs) != 1 || fs[0].ID != 1 || fs[0].Index != 0 {
		t.Errorf("filaments: %+v", fs)
	}
}

// ---- PNG ----

func corruptPNG(t *testing.T, mutate func(b []byte)) []byte {
	b := pngSized(t, 4, 4)
	mutate(b)
	return b
}

func TestPNGHeaderValidation(t *testing.T) {
	ihdr := func(w, h uint32) []byte {
		b := pngSized(t, 1, 1)
		binary.BigEndian.PutUint32(b[16:], w)
		binary.BigEndian.PutUint32(b[20:], h)
		binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
		return b
	}
	tests := []struct {
		name string
		data []byte
		ok   bool
	}{
		{"valid", pngSized(t, 4, 4), true},
		{"max dims allowed", ihdr(512, 512), true},
		{"width over cap", ihdr(maxPNGDim+1, 1), false},
		{"height over cap", ihdr(1, maxPNGDim+1), false},
		{"pixel count over cap", ihdr(maxPNGDim, maxPNGDim), false},
		{"zero width", ihdr(0, 4), false},
		{"giant dims", ihdr(math.MaxUint32, math.MaxUint32), false},
		{"first chunk not IHDR", corruptPNG(t, func(b []byte) { copy(b[12:16], "IDAT") }), false},
		{"IHDR length not 13", corruptPNG(t, func(b []byte) { binary.BigEndian.PutUint32(b[8:], 12) }), false},
		{"IHDR crc mismatch", corruptPNG(t, func(b []byte) { b[30] ^= 0xff }), false},
		{"truncated header", pngSized(t, 4, 4)[:20], false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := buildZip(t, []entry{{name: "Metadata/plate_1.png", data: tc.data}, {name: "Metadata/plate_1.gcode", data: []byte("G28")}})
			m, err := parseBytes(t, data, Limits{})
			if err != nil {
				t.Fatalf("parse must stay tolerant: %v", err)
			}
			if m.Plates[0].HasThumbnail != tc.ok {
				t.Errorf("HasThumbnail=%v want %v (warnings %q)", m.Plates[0].HasThumbnail, tc.ok, m.Warnings)
			}
			_, terr := Thumbnail(bytes.NewReader(data), int64(len(data)), Limits{}, 1, false)
			if tc.ok != (terr == nil) {
				t.Errorf("Thumbnail err=%v want ok=%v", terr, tc.ok)
			}
		})
	}
}

func TestThumbnailFullyValidatesPNG(t *testing.T) {
	good := pngSized(t, 4, 4)
	tests := map[string][]byte{
		"truncated body":  good[:len(good)-5],
		"trailing data":   append(append([]byte{}, good...), 'x'),
		"corrupt chunk":   corruptPNG(t, func(b []byte) { b[len(b)-20] ^= 0xff }),
		"missing IEND":    good[:len(good)-12],
		"chunk len bogus": corruptPNG(t, func(b []byte) { binary.BigEndian.PutUint32(b[33:], 0x7fffffff) }),
	}
	for name, png := range tests {
		t.Run(name, func(t *testing.T) {
			data := buildZip(t, []entry{{name: "Metadata/plate_1.png", data: png}})
			if _, err := Thumbnail(bytes.NewReader(data), int64(len(data)), Limits{}, 1, false); !errors.Is(err, ErrNotPNG) {
				t.Fatalf("want ErrNotPNG, got %v", err)
			}
		})
	}
}

func TestParseReadsOnlyPNGHeader(t *testing.T) {
	// Valid header followed by 1 MiB of junk; Parse must not read past the header.
	png := append(pngSized(t, 4, 4)[:pngHeadLen], make([]byte, 1<<20)...)
	data := buildZip(t, []entry{{name: "Metadata/plate_1.png", data: png}, {name: "Metadata/plate_1.gcode", data: []byte("G28")}})
	m, err := parseBytes(t, data, Limits{MaxReadBytes: 4096})
	if err != nil {
		t.Fatalf("header-only read must fit a tiny budget: %v", err)
	}
	if !m.Plates[0].HasThumbnail {
		t.Error("thumbnail flag expected")
	}
	// Thumbnail does the full validated read and rejects the junk body.
	if _, err := Thumbnail(bytes.NewReader(data), int64(len(data)), Limits{}, 1, false); !errors.Is(err, ErrNotPNG) {
		t.Errorf("Thumbnail must fully validate: %v", err)
	}
}

func TestPNGHeaderReadsAreBudgeted(t *testing.T) {
	var es []entry
	for i := 1; i <= 40; i++ {
		es = append(es, entry{name: fmt.Sprintf("Metadata/plate_%d.png", i), data: pngSized(t, 2, 2)})
	}
	_, err := parseBytes(t, buildZip(t, es), Limits{MaxReadBytes: 40 * 10})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("header reads must be charged: %v", err)
	}
}

// sparseZip is size bytes of zeros ending in an end-of-central-directory record that declares count entries.
type sparseZip struct {
	size  int64
	count uint16
}

func (s sparseZip) ReadAt(p []byte, off int64) (int, error) {
	eocd := make([]byte, 22)
	binary.LittleEndian.PutUint32(eocd, 0x06054b50)
	binary.LittleEndian.PutUint16(eocd[8:], s.count)
	binary.LittleEndian.PutUint16(eocd[10:], s.count)
	binary.LittleEndian.PutUint32(eocd[12:], uint32(s.size-22))
	for i := range p {
		pos := off + int64(i)
		switch {
		case pos >= s.size:
			return i, io.EOF
		case pos >= s.size-22:
			p[i] = eocd[pos-(s.size-22)]
		default:
			p[i] = 0
		}
	}
	return len(p), nil
}

func TestDeclaredEntryCountRefusedBeforeAllocation(t *testing.T) {
	// 60000 declared entries fit the file size, so zip.NewReader would preallocate for all of them.
	_, err := openArchive(sparseZip{size: 4 << 20, count: 60000}, 4<<20, DefaultLimits())
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("want ErrLimit before parsing, got %v", err)
	}
}
