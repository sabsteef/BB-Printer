package sliceproto

import (
	"os"
	"testing"
)

// The fixture is a trimmed copy of the manifest that slicer/flatten writes into the image (one preset per kind
// and nozzle). slicerd decodes it strictly at start, so every field flatten emits must exist here with the same
// JSON type.
func TestImageManifestDecodesStrictly(t *testing.T) {
	raw, err := os.ReadFile("testdata/image-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := DecodeStrict(raw, MaxManifestBytes, &m); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	var machine, filament bool
	for _, p := range m.Presets {
		switch p.Kind {
		case "machine":
			machine = machine || p.PrinterModel != ""
		case "filament":
			filament = filament || (p.TempMin > 0 && p.TempMax > p.TempMin)
		}
	}
	if !machine || !filament {
		t.Fatalf("fixture lost fields: machine printer_model %v, filament temps %v", machine, filament)
	}
}
