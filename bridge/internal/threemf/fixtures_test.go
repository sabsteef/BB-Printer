package threemf

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"image"
	"image/png"
	"testing"
)

type entry struct {
	name   string
	data   []byte
	method uint16 // zero value = zip.Store
}

// pngSized returns a valid w x h PNG.
func pngSized(_ testing.TB, w, h int) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// pngBytes is a small valid PNG whose width depends on tag, so tags differ.
func pngBytes(tag string) []byte {
	sum := 0
	for _, c := range []byte(tag) {
		sum += int(c)
	}
	return pngSized(nil, 1+sum%50, 1)
}

// rawEntry writes an entry with fully caller-controlled header fields.
type rawEntry struct {
	name         string
	data         []byte // bytes stored in the archive (already compressed if method is Deflate)
	method       uint16
	declaredSize uint64 // UncompressedSize64 in the header
	crc          uint32
}

func buildRawZip(t testing.TB, entries []rawEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.CreateRaw(&zip.FileHeader{
			Name: e.name, Method: e.method, CRC32: e.crc,
			CompressedSize64: uint64(len(e.data)), UncompressedSize64: e.declaredSize,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func deflateBytes(t testing.TB, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	fw, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := fw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildZip(t testing.TB, entries []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		m := e.method
		if m == 0 {
			m = zip.Store
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: m})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func parseBytes(t testing.TB, data []byte, lim Limits) (Meta, error) {
	t.Helper()
	return Parse(bytes.NewReader(data), int64(len(data)), lim)
}

const sliceInfoMulti = `<?xml version="1.0" encoding="UTF-8"?>
<config>
  <header>
    <header_item key="X-BBL-Client-Type" value="slicer"/>
  </header>
  <plate>
    <metadata key="index" value="1"/>
    <metadata key="printer_model_id" value="C12"/>
    <metadata key="nozzle_diameters" value="0.4"/>
    <metadata key="prediction" value="3120"/>
    <metadata key="weight" value="14.2"/>
    <object identify_id="101" name="Benchy" skipped="false"/>
    <object identify_id="102" name="Stand" skipped="false"/>
    <filament id="1" tray_info_idx="GFA00" type="PLA" color="#f2c230" used_m="4.7" used_g="14.2"/>
  </plate>
  <plate>
    <metadata key="index" value="2"/>
    <metadata key="prediction" value="600"/>
    <metadata key="weight" value="3.5"/>
    <object identify_id="201" name="Clip" skipped="false"/>
    <filament id="2" type="PETG" color="#00FF0080" used_m="1.1" used_g="3.5"/>
    <filament id="3" type="TPU" color="bogus" used_m="0.2" used_g="0.6"/>
  </plate>
</config>`

const modelSettings = `<?xml version="1.0" encoding="UTF-8"?>
<config>
  <object id="2">
    <metadata key="name" value="Benchy"/>
    <part id="1" subtype="normal_part"><metadata key="name" value="partname"/></part>
  </object>
  <object id="3">
    <metadata key="name" value="Stand"/>
  </object>
  <plate>
    <metadata key="plater_id" value="1"/>
    <metadata key="plater_name" value="Hull"/>
    <model_instance>
      <metadata key="object_id" value="2"/>
      <metadata key="instance_id" value="0"/>
      <metadata key="identify_id" value="101"/>
    </model_instance>
    <model_instance>
      <metadata key="object_id" value="3"/>
      <metadata key="identify_id" value="102"/>
    </model_instance>
  </plate>
  <plate>
    <metadata key="plater_id" value="2"/>
    <metadata key="plater_name" value=""/>
  </plate>
</config>`

const projectSettingsJSON = `{"printer_model":"Bambu Lab P1S","printer_settings_id":"Bambu Lab P1S 0.4 nozzle","nozzle_diameter":["0.4"]}`

func slicedEntries() []entry {
	return []entry{
		{name: "[Content_Types].xml", data: []byte("<Types/>")},
		{name: "3D/3dmodel.model", data: []byte("<model/>")},
		{name: sliceInfoPath, data: []byte(sliceInfoMulti)},
		{name: modelSettingsPath, data: []byte(modelSettings)},
		{name: projectSettings, data: []byte(projectSettingsJSON)},
		{name: "Metadata/plate_1.gcode", data: []byte("G28\n")},
		{name: "Metadata/plate_2.gcode", data: []byte("G28\n")},
		{name: "Metadata/plate_1.png", data: pngBytes("p1")},
		{name: "Metadata/plate_1_small.png", data: pngBytes("p1s")},
		{name: "Metadata/plate_2.png", data: pngBytes("p2")},
	}
}
