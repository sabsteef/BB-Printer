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
	out, err := writeProcessOverride(filepath.Join(d, "ok.json"), d, processOverride{VolumeTypes: []string{"High Flow", "High Flow"}})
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

func TestOverrideTurnsSupportOnOnlyWhenAsked(t *testing.T) {
	d := t.TempDir()
	_ = os.WriteFile(filepath.Join(d, "ok.json"), []byte(`{"enable_support":"0","support_type":"tree(auto)"}`), 0o600)
	for _, tc := range []struct {
		support bool
		want    string
	}{{false, "0"}, {true, "1"}} {
		out, err := writeProcessOverride(filepath.Join(d, "ok.json"), d, processOverride{Support: tc.support})
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		_ = json.Unmarshal(readFile(t, out), &m)
		if m["enable_support"] != tc.want || m["support_type"] != "tree(auto)" {
			t.Errorf("support %v: %v", tc.support, m)
		}
	}
}

func TestSupportAloneNeedsAProcessOverride(t *testing.T) {
	if (processOverride{}).any() {
		t.Error("empty override reported as needed")
	}
	if !(processOverride{Support: true}).any() {
		t.Error("support alone does not trigger an override")
	}
}
