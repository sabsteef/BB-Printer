package printer

import (
	"encoding/json"
	"os"
	"testing"
)

// Every settings reader must find its value in a real H2D report. The fixture holds the settings fields of a live
// full report (2026-12-02, firmware 01.04.20.00, right after a reconnect). The H2D sends its settings only as bits in
// print.cfg; the plain fields (print.auto_recovery, print.calibrate_remain_flag, ...) appear only as the echo of a
// set command, so a reader that relies on them loses the value after a bridge restart.
func loadH2DSettingsReport(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("testdata/h2d-settings-report.json")
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestH2DReportFillsEveryAMSSetting(t *testing.T) {
	got := AMSUserSettings(loadH2DSettingsReport(t))
	want := map[string]bool{"startup_read": true, "tray_read": true, "remain_calibrate": true}
	for key, w := range want {
		if v, ok := got[key]; !ok || v != w {
			t.Errorf("%s: got %v (ok %v), want %v", key, v, ok, w)
		}
	}
}

// Values decoded from cfg 4C0341FDA93 with the Bambu Studio bit map; they match what the printer echoed for the
// switches it supports (tangle and blob detection are off and unsupported per home_flag bits 19 and 25).
func TestH2DReportFillsEveryOption(t *testing.T) {
	got := OptionValues(loadH2DSettingsReport(t))
	want := map[string]bool{
		"auto_recovery": true, "auto_switch_filament": true, "sound_enable": false,
		"filament_tangle_detect": false, "nozzle_blob_detect": false,
		"first_layer_inspector": true, "buildplate_marker_detector": true,
	}
	for _, o := range Options {
		v, ok := got[o.Key]
		if !ok {
			t.Errorf("option %s not found in the H2D report", o.Key)
			continue
		}
		if w, has := want[o.Key]; has && v != w {
			t.Errorf("option %s: got %v, want %v", o.Key, v, w)
		}
	}
}

func TestH2DReportFillsCameraSettings(t *testing.T) {
	got := CameraSettingsFromReport(loadH2DSettingsReport(t))
	if got.Resolution == "" || got.CurrentCamera == nil || len(got.Cameras) == 0 || got.Timelapse == nil || got.Record == nil {
		t.Errorf("camera settings incomplete: %+v", got)
	}
}

// cfg wins over a stale echo field; without the new-protocol keys the plain fields still count.
func TestSettingsPreferCfgOverEcho(t *testing.T) {
	np := func(cfg string, extra map[string]any) map[string]any {
		pr := map[string]any{"gcode_state": "IDLE", "cfg": cfg, "fun": "0", "aux": "0", "stat": "0"}
		for k, v := range extra {
			pr[k] = v
		}
		return map[string]any{"print": pr}
	}
	// bit 17 (remain) off, bit 16 (auto recovery) on; the echo says the opposite.
	st := np("10000", map[string]any{"calibrate_remain_flag": true, "auto_recovery": false})
	if v, ok := AMSUserSettings(st)["remain_calibrate"]; !ok || v {
		t.Errorf("remain: got %v %v, want false from cfg", v, ok)
	}
	if v, ok := OptionValues(st)["auto_recovery"]; !ok || !v {
		t.Errorf("auto_recovery: got %v %v, want true from cfg", v, ok)
	}
	old := idleReport(map[string]any{"calibrate_remain_flag": true, "auto_recovery": false})
	if v, ok := AMSUserSettings(old)["remain_calibrate"]; !ok || !v {
		t.Errorf("old protocol remain: %v %v", v, ok)
	}
	if v, ok := OptionValues(old)["auto_recovery"]; !ok || v {
		t.Errorf("old protocol auto_recovery: %v %v", v, ok)
	}
	if _, ok := AMSUserSettings(np("zz", nil))["remain_calibrate"]; ok {
		t.Error("unreadable cfg must leave the flag unknown")
	}
}

// home_flag bits 18, 19 and 25 say whether the printer offers sound, tangle and blob detection. The H2D (live) offers
// sound only; tangle and blob commands changed nothing.
func TestH2DOptionSupport(t *testing.T) {
	st := loadH2DSettingsReport(t)
	want := map[string]bool{"sound_enable": true, "filament_tangle_detect": false, "nozzle_blob_detect": false,
		"auto_recovery": true, "first_layer_inspector": true}
	for key, w := range want {
		if got := OptionSupported(st, key); got != w {
			t.Errorf("%s supported: got %v, want %v", key, got, w)
		}
	}
	if !OptionSupported(map[string]any{"print": map[string]any{}}, "nozzle_blob_detect") {
		t.Error("without home_flag an option must count as supported")
	}
}

func TestUnsupportedOptionIsRefused(t *testing.T) {
	st := loadH2DSettingsReport(t)
	err := checkOption(st, json.RawMessage(`{"option":"nozzle_blob_detect","enabled":true}`))
	mustReason(t, err, ReasonOptionUnsupported)
	if err := checkOption(st, json.RawMessage(`{"option":"sound_enable","enabled":true}`)); err != nil {
		t.Fatalf("sound is supported: %v", err)
	}
}
