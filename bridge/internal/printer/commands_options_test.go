package printer

import (
	"encoding/json"
	"errors"
	"testing"
)

func raw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOptionsAreNotPublic(t *testing.T) {
	for _, a := range []string{ActionOption, ActionCalibrate} {
		spec, ok := Lookup(a)
		if !ok || spec.Public {
			t.Fatalf("%s: ok=%v public=%v", a, ok, spec.Public)
		}
	}
}

func TestBuildOption(t *testing.T) {
	got, err := buildOption(raw(t, map[string]any{"option": "sound_enable", "enabled": false}), "7")
	if err != nil {
		t.Fatal(err)
	}
	body := got["print"].(map[string]any)
	if body["command"] != "print_option" || body["sound_enable"] != false || body["sequence_id"] != "7" {
		t.Fatalf("payload %v", got)
	}
	got, err = buildOption(raw(t, map[string]any{"option": "first_layer_inspector", "enabled": true}), "8")
	if err != nil {
		t.Fatal(err)
	}
	x := got["xcam"].(map[string]any)
	if x["command"] != "xcam_control_set" || x["module_name"] != "first_layer_inspector" || x["enable"] != true || x["print_halt"] != false {
		t.Fatalf("xcam payload %v", x)
	}
}

func TestBuildOptionRejects(t *testing.T) {
	bad := []any{
		map[string]any{"option": "air_purification", "enabled": true},
		map[string]any{"option": "sound_enable"},
		map[string]any{"enabled": true},
		map[string]any{"option": "sound_enable", "enabled": true, "extra": 1},
	}
	for _, b := range bad {
		if _, err := buildOption(raw(t, b), "1"); !errors.Is(err, ErrInvalidAction) {
			t.Fatalf("%v: err %v", b, err)
		}
	}
}

func enableCal(t *testing.T) {
	t.Helper()
	EnableCalibration(true)
	t.Cleanup(func() { EnableCalibration(false) })
}

func TestCalibrate(t *testing.T) {
	enableCal(t)
	ok := map[string]any{"kind": "vibration", "confirm": true, "plate_clear": true}
	got, err := buildCalibrate(raw(t, ok), "3")
	if err != nil {
		t.Fatal(err)
	}
	if b := got["print"].(map[string]any); b["command"] != "calibration" || b["option"] != 4 {
		t.Fatalf("payload %v", got)
	}
	if _, err := buildCalibrate(raw(t, map[string]any{"kind": "vibration", "plate_clear": true}), "3"); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("no confirm: %v", err)
	}
	if _, err := buildCalibrate(raw(t, map[string]any{"kind": "flow", "confirm": true, "plate_clear": true}), "3"); !errors.Is(err, ErrInvalidAction) {
		t.Fatalf("unknown kind: %v", err)
	}
}

func calReason(t *testing.T, err error) string {
	t.Helper()
	var pe *PreconditionError
	if !errors.As(err, &pe) {
		t.Fatalf("want precondition, got %v", err)
	}
	return pe.Reason
}

func TestCalibrateNeedsPlateClear(t *testing.T) {
	enableCal(t)
	for _, p := range []map[string]any{
		{"kind": "bed_leveling", "confirm": true},
		{"kind": "bed_leveling", "confirm": true, "plate_clear": false},
	} {
		if r := calReason(t, checkCalibrate(nil, raw(t, p))); r != ReasonPlateClear {
			t.Fatalf("%v: reason %s", p, r)
		}
		if _, err := buildCalibrate(raw(t, p), "1"); err == nil {
			t.Fatalf("%v: build must refuse", p)
		}
	}
}

func TestCalibrateUnknownKindRefused(t *testing.T) {
	enableCal(t)
	err := checkCalibrate(nil, raw(t, map[string]any{"kind": "flow", "confirm": true, "plate_clear": true}))
	if !errors.Is(err, ErrInvalidAction) {
		t.Fatalf("err %v", err)
	}
}

func TestCalibrateFlagOff(t *testing.T) {
	EnableCalibration(false)
	idle := map[string]any{"print": map[string]any{"gcode_state": "IDLE"}}
	if r := calReason(t, preCalibrate(idle)); r != ReasonCalibrationDisabled {
		t.Fatalf("pre: %s", r)
	}
	ok := raw(t, map[string]any{"kind": "vibration", "confirm": true, "plate_clear": true})
	if r := calReason(t, checkCalibrate(idle, ok)); r != ReasonCalibrationDisabled {
		t.Fatalf("check: %s", r)
	}
}

func TestCalibrateOnlyWhenIdle(t *testing.T) {
	enableCal(t)
	idle := map[string]any{"print": map[string]any{"gcode_state": "IDLE"}}
	busy := map[string]any{"print": map[string]any{"gcode_state": "RUNNING"}}
	if err := preCalibrate(idle); err != nil {
		t.Fatalf("idle: %v", err)
	}
	if r := calReason(t, preCalibrate(busy)); r != ReasonBusy {
		t.Fatalf("busy: %s", r)
	}
	if r := calReason(t, preCalibrate(map[string]any{})); r != ReasonStateUnknown {
		t.Fatalf("unknown: %s", r)
	}
	errState := map[string]any{"print": map[string]any{"gcode_state": "IDLE", "print_error": float64(5)}}
	if err := preCalibrate(errState); err == nil {
		t.Fatal("error active must refuse")
	}
}

func TestCalibrateRefusedDuringFilamentChange(t *testing.T) {
	enableCal(t)
	st := map[string]any{"print": map[string]any{"gcode_state": "IDLE", "ams_status": float64(258)}}
	if !FilamentChangeActive(st) {
		t.Fatal("test state must show a filament change")
	}
	if r := calReason(t, preCalibrate(st)); r != ReasonFilamentChange {
		t.Fatalf("reason %s", r)
	}
}

func TestOptionValues(t *testing.T) {
	st := map[string]any{"print": map[string]any{
		"sound_enable": true,
		"xcam":         map[string]any{"first_layer_inspector": false},
	}}
	v := OptionValues(st)
	if v["sound_enable"] != true || v["first_layer_inspector"] != false {
		t.Fatalf("values %v", v)
	}
	if _, ok := v["auto_recovery"]; ok {
		t.Fatal("unknown must be absent")
	}
}

// Bits per kind as in Bambu Studio command_start_calibration and the official app (H2D set).
func TestCalibrationBits(t *testing.T) {
	want := map[string]int{"bed_leveling": 2, "vibration": 4, "motor_noise": 8, "nozzle_offset": 16, "high_temp_bed_leveling": 32}
	for kind, bit := range want {
		msg, err := buildCalibrate(raw(t, map[string]any{"kind": kind, "confirm": true, "plate_clear": true}), "9")
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if got := msg["print"].(map[string]any)["option"]; got != bit {
			t.Errorf("%s option = %v, want %d", kind, got, bit)
		}
	}
	for _, kind := range []string{"xcam", "clump_position"} {
		if _, err := buildCalibrate(raw(t, map[string]any{"kind": kind, "confirm": true, "plate_clear": true}), "9"); err == nil {
			t.Errorf("%s accepted", kind)
		}
	}
}

// Build plate detection uses Studio's payload: print_halt true, nothing about skip parts or sensitivity.
func TestBuildPlateDetectionOption(t *testing.T) {
	msg, err := buildOption(raw(t, map[string]any{"option": "buildplate_marker_detector", "enabled": true}), "5")
	if err != nil {
		t.Fatal(err)
	}
	x := msg["xcam"].(map[string]any)
	if x["command"] != "xcam_control_set" || x["module_name"] != "buildplate_marker_detector" || x["enable"] != true ||
		x["control"] != true || x["print_halt"] != true {
		t.Fatalf("payload %v", x)
	}
	for _, k := range []string{"allow_skip_parts", "halt_print_sensitivity"} {
		if _, has := x[k]; has {
			t.Fatalf("unexpected %s in %v", k, x)
		}
	}
	state := map[string]any{"print": map[string]any{"xcam": map[string]any{"buildplate_marker_detector": true}}}
	if OptionValues(state)["buildplate_marker_detector"] != true {
		t.Fatal("value not read from xcam")
	}
}
