package printer

import (
	"encoding/json"
	"testing"
)

func TestH2DSafetySettings(t *testing.T) {
	got := SafetySettingsFromReport(loadH2DSettingsReport(t))
	if !got.Door.Supported || got.Door.Mode == nil || *got.Door.Mode != DoorWarning {
		t.Errorf("door: %+v, want supported warning (cfg bits 20-21 = 1, fun bit 12 = 1)", got.Door)
	}
	if got.IdleHeating.Supported {
		t.Errorf("idle heating: %+v, want unsupported (fun bit 62 = 0)", got.IdleHeating)
	}
}

func TestSafetySettingsOldReport(t *testing.T) {
	got := SafetySettingsFromReport(idleReport(nil))
	if got.Door.Supported || got.Door.Mode != nil || got.IdleHeating.Supported {
		t.Errorf("old report must offer nothing: %+v", got)
	}
}

func TestDoorCheckCommand(t *testing.T) {
	spec, ok := Lookup(ActionDoorCheck)
	if !ok {
		t.Fatal("door_check not registered")
	}
	for mode, config := range map[string]int{DoorOff: 0, DoorWarning: 1, DoorPause: 2} {
		raw := json.RawMessage(`{"mode":"` + mode + `"}`)
		if err := spec.Check(nil, raw); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		msg, err := spec.Build(raw, "7")
		if err != nil {
			t.Fatal(err)
		}
		sys := msg["system"].(map[string]any)
		if sys["command"] != "set_door_stat" || sys["config"] != config || sys["sequence_id"] != "7" {
			t.Errorf("%s: %v", mode, msg)
		}
	}
	for _, bad := range []string{`{"mode":"slow_down"}`, `{"mode":""}`, `{}`, `{"mode":"pause","x":1}`} {
		if err := spec.Check(nil, json.RawMessage(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestDoorCheckOnlyWhenIdleAndSupported(t *testing.T) {
	spec, _ := Lookup(ActionDoorCheck)
	mustReason(t, spec.Pre(map[string]any{"print": map[string]any{"gcode_state": "RUNNING"}}), ReasonBusy)
	if err := spec.Pre(loadH2DSettingsReport(t)); err != nil {
		t.Fatalf("idle H2D: %v", err)
	}
	mustReason(t, spec.Pre(idleReport(nil)), ReasonOptionUnsupported)
}

func TestSafetySettingsEdgeCases(t *testing.T) {
	np := func(cfg, fun string) map[string]any {
		return map[string]any{"print": map[string]any{"cfg": cfg, "fun": fun, "aux": "0", "stat": "0"}}
	}
	// door bits 20-21 = 3 (slow down) is not offered here: supported, mode unknown.
	if d := SafetySettingsFromReport(np("300000", "1000")).Door; !d.Supported || d.Mode != nil {
		t.Errorf("slow down: %+v", d)
	}
	// fun bit 62 offers idle heating; cfg bits 32-33 non-zero = on.
	idle := SafetySettingsFromReport(np("100000000", "4000000000000000")).IdleHeating
	if !idle.Supported || idle.Enabled == nil || !*idle.Enabled {
		t.Errorf("idle heating: %+v", idle)
	}
	if got := SafetySettingsFromReport(np("zz", "1000")); got.Door.Supported {
		t.Errorf("bad cfg: %+v", got)
	}
	if got := SafetySettingsFromReport(np("0", "xyz")); got.Door.Supported {
		t.Errorf("bad fun: %+v", got)
	}
}

func TestOptionSupportedReadsStringHomeFlag(t *testing.T) {
	st := map[string]any{"print": map[string]any{"home_flag": "262144"}} // bit 18 only
	if !OptionSupported(st, "sound_enable") || OptionSupported(st, "nozzle_blob_detect") {
		t.Error("home_flag as string")
	}
}
