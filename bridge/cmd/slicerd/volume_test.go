package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestOverrideNozzleVolumeTypeWithoutBed(t *testing.T) {
	d := t.TempDir()
	_ = os.WriteFile(filepath.Join(d, "ok.json"), []byte(`{"a":"b","curr_bed_type":"keep"}`), 0o600)
	out, err := writeBedOverride(filepath.Join(d, "ok.json"), d, "", []string{"High Flow", "High Flow"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(readFile(t, out), &m)
	vt, _ := m["nozzle_volume_type"].([]any)
	if len(vt) != 2 || vt[0] != "High Flow" || vt[1] != "High Flow" || m["curr_bed_type"] != "keep" {
		t.Errorf("%v", m)
	}
}
