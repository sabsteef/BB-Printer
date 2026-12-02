package printer

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func amsBody(command string, extra map[string]any) map[string]any {
	body := map[string]any{"sequence_id": "9", "command": command}
	for k, v := range extra {
		body[k] = v
	}
	return map[string]any{"print": body}
}

func TestAMSSpecFlags(t *testing.T) {
	public := map[string]bool{
		ActionAMSLoad: true, ActionAMSUnload: true, ActionAMSSlotSet: true, ActionAMSDryStart: true,
		ActionAMSDryStop: true, ActionAMSRFIDRead: true, ActionAMSControl: false,
	}
	for name, want := range public {
		spec, ok := Lookup(name)
		if !ok {
			t.Fatalf("%s not registered", name)
		}
		if spec.Public != want || spec.Safety != (name == ActionAMSDryStop) {
			t.Errorf("%s flags = public:%v safety:%v", name, spec.Public, spec.Safety)
		}
	}
	if len(amsSpecs) != len(public) {
		t.Errorf("amsSpecs has %d actions, test knows %d", len(amsSpecs), len(public))
	}
}

func TestBuildAMSPayloads(t *testing.T) {
	cases := []struct {
		name   string
		action string
		params any
		want   map[string]any
	}{
		{"load ams0 slot0", ActionAMSLoad, map[string]any{"ams_id": 0, "slot_id": 0},
			amsBody("ams_change_filament", map[string]any{"ams_id": 0, "slot_id": 0, "target": 0, "curr_temp": -1, "tar_temp": -1})},
		{"load ams1 slot2 left extruder", ActionAMSLoad, map[string]any{"ams_id": 1, "slot_id": 2, "extruder": 1},
			amsBody("ams_change_filament", map[string]any{"ams_id": 1, "slot_id": 2, "target": 6, "curr_temp": -1, "tar_temp": -1, "extruder_id": 1})},
		{"load HT", ActionAMSLoad, map[string]any{"ams_id": 128, "slot_id": 0},
			amsBody("ams_change_filament", map[string]any{"ams_id": 128, "slot_id": 0, "target": 128, "curr_temp": -1, "tar_temp": -1})},
		{"load external right", ActionAMSLoad, map[string]any{"ams_id": 255, "slot_id": 0, "extruder": 0},
			amsBody("ams_change_filament", map[string]any{"ams_id": 255, "slot_id": 0, "target": 255, "curr_temp": -1, "tar_temp": -1, "extruder_id": 0})},
		{"unload ams1", ActionAMSUnload, map[string]any{"ams_id": 1},
			amsBody("ams_change_filament", map[string]any{"ams_id": 1, "slot_id": 255, "target": 255, "curr_temp": -1, "tar_temp": -1})},
		{"unload external left", ActionAMSUnload, map[string]any{"ams_id": 254, "extruder": 1},
			amsBody("ams_change_filament", map[string]any{"ams_id": 254, "slot_id": 255, "target": 255, "curr_temp": -1, "tar_temp": -1, "extruder_id": 1})},
		{"slot set with default info idx", ActionAMSSlotSet, map[string]any{
			"ams_id": 0, "slot_id": 3, "tray_type": "pla", "color": "ff8800ff", "temp_min": 190, "temp_max": 230},
			amsBody("ams_filament_setting", map[string]any{"ams_id": 0, "slot_id": 3, "tray_id": 3, "tray_info_idx": "GFL99",
				"setting_id": "", "tray_color": "FF8800FF", "nozzle_temp_min": 190, "nozzle_temp_max": 230, "tray_type": "PLA"})},
		{"slot set external TPU explicit idx", ActionAMSSlotSet, map[string]any{
			"ams_id": 255, "slot_id": 0, "tray_type": "TPU", "color": "00000000", "temp_min": 200, "temp_max": 240, "info_idx": "GFU01"},
			amsBody("ams_filament_setting", map[string]any{"ams_id": 255, "slot_id": 0, "tray_id": 254, "tray_info_idx": "GFU01",
				"setting_id": "", "tray_color": "00000000", "nozzle_temp_min": 200, "nozzle_temp_max": 240, "tray_type": "TPU"})},
		{"dry start", ActionAMSDryStart, map[string]any{"ams_id": 128, "filament": "PA-CF", "temp_c": 80, "hours": 8, "rotate": true},
			amsBody("ams_filament_drying", map[string]any{"ams_id": 128, "zone_id": 0, "mode": 1, "filament": "PA-CF", "temp": 80,
				"duration": 8, "humidity": 0, "rotate_tray": true, "cooling_temp": 50, "close_power_conflict": false})},
		{"dry stop", ActionAMSDryStop, map[string]any{"ams_id": 2},
			amsBody("ams_filament_drying", map[string]any{"ams_id": 2, "mode": 0, "filament": "", "temp": 0, "duration": 0,
				"humidity": 0, "rotate_tray": false, "cooling_temp": 0, "close_power_conflict": false})},
		{"rfid read", ActionAMSRFIDRead, map[string]any{"ams_id": 1, "slot_id": 1},
			amsBody("ams_get_rfid", map[string]any{"ams_id": 1, "slot_id": 1, "mode": 0})},
		{"control done", ActionAMSControl, map[string]any{"op": "done", "kind": "hms", "code": "0700200000010001"},
			amsBody("ams_control", map[string]any{"param": "done"})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Build(Request{Action: tc.action, Params: rawParams(t, tc.params)}, 9)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Build() = %v\nwant %v", got, tc.want)
			}
		})
	}
}

func TestBuildAMSRejectsInvalid(t *testing.T) {
	slot := func(extra map[string]any) map[string]any {
		m := map[string]any{"ams_id": 0, "slot_id": 0, "tray_type": "PLA", "color": "FFFFFFFF", "temp_min": 190, "temp_max": 230}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	dry := func(extra map[string]any) map[string]any {
		m := map[string]any{"ams_id": 0, "filament": "PLA", "temp_c": 50, "hours": 4}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	cases := []struct {
		name, action string
		params       any
	}{
		{"load missing params", ActionAMSLoad, nil},
		{"load ams 4", ActionAMSLoad, map[string]any{"ams_id": 4, "slot_id": 0}},
		{"load ams -1", ActionAMSLoad, map[string]any{"ams_id": -1, "slot_id": 0}},
		{"load ams 127", ActionAMSLoad, map[string]any{"ams_id": 127, "slot_id": 0}},
		{"load ams 136", ActionAMSLoad, map[string]any{"ams_id": 136, "slot_id": 0}},
		{"load slot 4", ActionAMSLoad, map[string]any{"ams_id": 0, "slot_id": 4}},
		{"load HT slot 1", ActionAMSLoad, map[string]any{"ams_id": 128, "slot_id": 1}},
		{"load external slot 1", ActionAMSLoad, map[string]any{"ams_id": 254, "slot_id": 1}},
		{"load missing slot", ActionAMSLoad, map[string]any{"ams_id": 0}},
		{"load extruder 2", ActionAMSLoad, map[string]any{"ams_id": 0, "slot_id": 0, "extruder": 2}},
		{"load unknown field", ActionAMSLoad, map[string]any{"ams_id": 0, "slot_id": 0, "target": 5}},
		{"load string id", ActionAMSLoad, map[string]any{"ams_id": "0", "slot_id": 0}},
		{"unload missing ams", ActionAMSUnload, map[string]any{"extruder": 0}},
		{"unload ams 9", ActionAMSUnload, map[string]any{"ams_id": 9}},
		{"unload extruder -1", ActionAMSUnload, map[string]any{"ams_id": 0, "extruder": -1}},
		{"slot unknown type", ActionAMSSlotSet, slot(map[string]any{"tray_type": "GCODE"})},
		{"slot injection type", ActionAMSSlotSet, slot(map[string]any{"tray_type": "PLA\";x"})},
		{"slot TPU in AMS", ActionAMSSlotSet, slot(map[string]any{"tray_type": "TPU"})},
		{"slot TPU on left external", ActionAMSSlotSet, slot(map[string]any{"tray_type": "TPU", "ams_id": 254})},
		{"slot short colour", ActionAMSSlotSet, slot(map[string]any{"color": "FFFFFF"})},
		{"slot non-hex colour", ActionAMSSlotSet, slot(map[string]any{"color": "GGGGGGGG"})},
		{"slot hash colour", ActionAMSSlotSet, slot(map[string]any{"color": "#FFFFFFFF"})},
		{"slot temp too low", ActionAMSSlotSet, slot(map[string]any{"temp_min": 149})},
		{"slot temp too high", ActionAMSSlotSet, slot(map[string]any{"temp_max": 301})},
		{"slot min above max", ActionAMSSlotSet, slot(map[string]any{"temp_min": 240, "temp_max": 230})},
		{"slot span too wide", ActionAMSSlotSet, slot(map[string]any{"temp_min": 190, "temp_max": 251})},
		{"slot missing temps", ActionAMSSlotSet, map[string]any{"ams_id": 0, "slot_id": 0, "tray_type": "PLA", "color": "FFFFFFFF"}},
		{"slot bad info idx", ActionAMSSlotSet, slot(map[string]any{"info_idx": "GFL99; drop"})},
		{"slot long info idx", ActionAMSSlotSet, slot(map[string]any{"info_idx": "ABCDEFGHIJKLMNOPQ"})},
		{"slot type without generic needs idx", ActionAMSSlotSet, slot(map[string]any{"tray_type": "PAHT-CF", "temp_max": 250})},
		{"dry external", ActionAMSDryStart, dry(map[string]any{"ams_id": 255})},
		{"dry unknown unit", ActionAMSDryStart, dry(map[string]any{"ams_id": 5})},
		{"dry unknown filament", ActionAMSDryStart, dry(map[string]any{"filament": "WOOD"})},
		{"dry temp low", ActionAMSDryStart, dry(map[string]any{"temp_c": 44})},
		{"dry temp above hardware", ActionAMSDryStart, dry(map[string]any{"filament": "PA", "temp_c": 86})},
		{"dry PLA too hot", ActionAMSDryStart, dry(map[string]any{"temp_c": 56})},
		{"dry PETG too hot", ActionAMSDryStart, dry(map[string]any{"filament": "PETG", "temp_c": 66})},
		{"dry TPU too hot", ActionAMSDryStart, dry(map[string]any{"filament": "TPU", "temp_c": 66})},
		{"dry zero hours", ActionAMSDryStart, dry(map[string]any{"hours": 0})},
		{"dry too many hours", ActionAMSDryStart, dry(map[string]any{"hours": 73})},
		{"dry missing temp", ActionAMSDryStart, map[string]any{"ams_id": 0, "filament": "PLA", "hours": 4}},
		{"dry unknown field", ActionAMSDryStart, dry(map[string]any{"humidity": 5})},
		{"dry stop no id", ActionAMSDryStop, nil},
		{"dry stop external", ActionAMSDryStop, map[string]any{"ams_id": 254}},
		{"rfid external", ActionAMSRFIDRead, map[string]any{"ams_id": 255, "slot_id": 0}},
		{"rfid slot 4", ActionAMSRFIDRead, map[string]any{"ams_id": 0, "slot_id": 4}},
		{"rfid extruder", ActionAMSRFIDRead, map[string]any{"ams_id": 0, "slot_id": 0, "extruder": 0}},
		{"control unknown op", ActionAMSControl, map[string]any{"op": "format", "kind": "hms", "code": "0700200000010001"}},
		{"control pause dropped", ActionAMSControl, map[string]any{"op": "pause", "kind": "hms", "code": "0700200000010001"}},
		{"control reset dropped", ActionAMSControl, map[string]any{"op": "reset", "kind": "hms", "code": "0700200000010001"}},
		{"control no op", ActionAMSControl, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := Request{Action: tc.action}
			if tc.params != nil {
				req.Params = rawParams(t, tc.params)
			}
			if _, err := Build(req, 1); !errors.Is(err, ErrInvalidAction) {
				t.Fatalf("expected ErrInvalidAction, got %v", err)
			}
		})
	}
}

// h2dState is a merged report shaped like the protocol note: two AMS units, one HT, external spools.
func h2dState(gcode string, mut func(pr map[string]any)) map[string]any {
	pr := map[string]any{
		"gcode_state": gcode,
		"print_error": float64(0),
		"ams": map[string]any{
			"tray_now": "255",
			"ams": []any{
				map[string]any{"id": "0", "info": "2001", "tray": []any{
					map[string]any{"id": "0", "tray_type": "PLA"},
					map[string]any{"id": "1", "tray_type": ""},
					map[string]any{"id": "2", "tray_type": "TPU"},
				}},
				map[string]any{"id": "1", "info": "2103", "tray": []any{
					map[string]any{"id": "0", "tray_type": "PETG"},
				}},
				map[string]any{"id": "128", "info": "0004", "tray": []any{
					map[string]any{"id": "0", "tray_type": "PA-CF"},
				}},
			},
		},
		"vir_slot": []any{
			map[string]any{"id": "254", "tray_type": ""},
			map[string]any{"id": "255", "tray_type": "PLA"},
		},
		"device": map[string]any{"extruder": map[string]any{"info": []any{
			map[string]any{"id": float64(0), "snow": float64(0xFF00)},
			map[string]any{"id": float64(1), "snow": float64(0)},
		}}},
	}
	if mut != nil {
		mut(pr)
	}
	return map[string]any{"print": pr}
}

func reasonOf(t *testing.T, err error) string {
	t.Helper()
	var pe *PreconditionError
	if !errors.As(err, &pe) {
		t.Fatalf("expected PreconditionError, got %v", err)
	}
	return pe.Reason
}

func TestAMSPreconditionWhilePrinting412(t *testing.T) {
	for _, action := range []string{ActionAMSLoad, ActionAMSUnload, ActionAMSDryStart, ActionAMSRFIDRead} {
		spec, _ := Lookup(action)
		for _, gs := range []string{"RUNNING", "PREPARE", "PAUSE"} {
			err := spec.Pre(h2dState(gs, nil))
			if !errors.Is(err, ErrPrecondition) || reasonOf(t, err) != ReasonBusy {
				t.Errorf("%s while %s: %v", action, gs, err)
			}
		}
		for _, gs := range []string{"IDLE", "FINISH", "FAILED"} {
			if err := spec.Pre(h2dState(gs, nil)); err != nil {
				t.Errorf("%s while %s: %v", action, gs, err)
			}
		}
		if reasonOf(t, spec.Pre(map[string]any{})) != ReasonStateUnknown {
			t.Errorf("%s with empty state must report unknown state", action)
		}
	}
}

func TestAMSLoadAllowedWhilePausedOnAMSError(t *testing.T) {
	spec, _ := Lookup(ActionAMSLoad)
	hms := func(attr float64) func(map[string]any) {
		return func(pr map[string]any) { pr["hms"] = []any{map[string]any{"attr": attr, "code": float64(0x10001)}} }
	}
	if err := spec.Pre(h2dState("PAUSE", hms(0x07000100))); err != nil {
		t.Errorf("paused with AMS HMS: %v", err)
	}
	if err := spec.Pre(h2dState("PAUSE", hms(0x03000100))); reasonOf(t, err) != ReasonBusy {
		t.Errorf("paused with non-AMS HMS must stay busy: %v", err)
	}
	if err := spec.Pre(h2dState("PAUSE", func(pr map[string]any) { pr["print_error"] = float64(0x07008011) })); err != nil {
		t.Errorf("paused with print_error: %v", err)
	}
	if err := spec.Pre(h2dState("RUNNING", hms(0x07000100))); reasonOf(t, err) != ReasonBusy {
		t.Errorf("running must stay busy even with AMS HMS: %v", err)
	}
}

func TestAMSControlNeedsAMSError(t *testing.T) {
	spec, _ := Lookup(ActionAMSControl)
	if reasonOf(t, spec.Pre(h2dState("PAUSE", nil))) != ReasonNoAMSError {
		t.Error("no AMS error must be refused")
	}
	withErr := h2dState("PAUSE", func(pr map[string]any) {
		pr["hms"] = []any{map[string]any{"attr": float64(0x12000300), "code": float64(0x00020001)}}
	})
	if err := spec.Pre(withErr); err != nil {
		t.Errorf("AMS HMS active: %v", err)
	}
}

func TestSlotSetPreconditions(t *testing.T) {
	spec, _ := Lookup(ActionAMSSlotSet)
	if reasonOf(t, spec.Pre(map[string]any{})) != ReasonStateUnknown {
		t.Error("empty state must be refused")
	}
	if err := spec.Pre(h2dState("RUNNING", nil)); err != nil {
		t.Errorf("slot set while printing is allowed for unused trays: %v", err)
	}
	req := func(ams, slot int) Request {
		return Request{Action: ActionAMSSlotSet, Params: rawParams(t, map[string]any{
			"ams_id": ams, "slot_id": slot, "tray_type": "PLA", "color": "FFFFFFFF", "temp_min": 190, "temp_max": 230})}
	}
	using := func(snow float64) func(map[string]any) {
		return func(pr map[string]any) {
			pr["device"] = map[string]any{"extruder": map[string]any{"info": []any{map[string]any{"id": float64(1), "snow": snow}}}}
		}
	}
	if reasonOf(t, checkReq(h2dState("RUNNING", using(float64(1<<8|0))), req(1, 0))) != ReasonTrayInUse {
		t.Error("tray in use by extruder must be refused")
	}
	if err := checkReq(h2dState("RUNNING", using(float64(1<<8|0))), req(1, 1)); err != nil {
		t.Errorf("other tray must be allowed: %v", err)
	}
	if err := checkReq(h2dState("FINISH", using(float64(1<<8|0))), req(1, 0)); err != nil {
		t.Errorf("idle printer may edit any tray: %v", err)
	}
	if reasonOf(t, checkReq(h2dState("RUNNING", nil), req(255, 0))) != ReasonTrayInUse {
		t.Error("external spool feeding the right extruder must be refused")
	}
	if reasonOf(t, checkReq(h2dState("IDLE", nil), req(3, 0))) != ReasonUnitUnknown {
		t.Error("absent unit must be refused")
	}
}

func TestUnknownAmsID(t *testing.T) {
	st := h2dState("IDLE", nil)
	cases := []Request{
		{Action: ActionAMSLoad, Params: json.RawMessage(`{"ams_id":2,"slot_id":0}`)},
		{Action: ActionAMSRFIDRead, Params: json.RawMessage(`{"ams_id":2,"slot_id":0}`)},
		{Action: ActionAMSUnload, Params: json.RawMessage(`{"ams_id":3}`)},
		{Action: ActionAMSDryStart, Params: json.RawMessage(`{"ams_id":129,"filament":"PLA","temp_c":50,"hours":4}`)},
	}
	for _, r := range cases {
		if reasonOf(t, checkReq(st, r)) != ReasonUnitUnknown {
			t.Errorf("%s: unknown unit must be refused", r.Action)
		}
	}
}

func TestLoadSlotChecks(t *testing.T) {
	st := h2dState("IDLE", nil)
	load := func(params string) error {
		return checkReq(st, Request{Action: ActionAMSLoad, Params: json.RawMessage(params)})
	}
	if err := load(`{"ams_id":0,"slot_id":0}`); err != nil {
		t.Errorf("loaded PLA slot: %v", err)
	}
	if reasonOf(t, load(`{"ams_id":0,"slot_id":1}`)) != ReasonSlotEmpty {
		t.Error("empty slot must be refused")
	}
	if reasonOf(t, load(`{"ams_id":0,"slot_id":3}`)) != ReasonSlotUnknown {
		t.Error("slot without report entry must be refused")
	}
	if reasonOf(t, load(`{"ams_id":0,"slot_id":2}`)) != ReasonMaterialPlace {
		t.Error("TPU from an AMS must be refused")
	}
	if reasonOf(t, load(`{"ams_id":254,"slot_id":0}`)) != ReasonSlotEmpty {
		t.Error("empty left external spool must be refused")
	}
	if err := load(`{"ams_id":255,"slot_id":0,"extruder":0}`); err != nil {
		t.Errorf("right external feeds extruder 0: %v", err)
	}
	if reasonOf(t, load(`{"ams_id":255,"slot_id":0,"extruder":1}`)) != ReasonExtruderMismatch {
		t.Error("right external cannot feed extruder 1")
	}
	// ams 0 info 2001 attaches to extruder 0 (bits 8-11 = 0); ams 1 info 2103 attaches to extruder 1.
	if reasonOf(t, load(`{"ams_id":0,"slot_id":0,"extruder":1}`)) != ReasonExtruderMismatch {
		t.Error("extruder contradicting the unit attach must be refused")
	}
	if err := load(`{"ams_id":1,"slot_id":0,"extruder":1}`); err != nil {
		t.Errorf("matching attach: %v", err)
	}
	if err := load(`{"ams_id":128,"slot_id":0}`); err != nil {
		t.Errorf("HT with unknown attach and no extruder: %v", err)
	}
}

func TestDryCapsPerUnitAndMaterial(t *testing.T) {
	st := h2dState("IDLE", func(pr map[string]any) {
		pr["ams"].(map[string]any)["ams"] = append(pr["ams"].(map[string]any)["ams"].([]any),
			map[string]any{"id": "2", "info": "0003", "tray_exist_bits": "0", "tray": []any{ // AMS 2 Pro, empty
				map[string]any{"id": "0"}, map[string]any{"id": "1"}, map[string]any{"id": "2"}, map[string]any{"id": "3"}}},
			map[string]any{"id": "3"}, // no info: model unknown
		)
	})
	start := func(ams int, filament string, temp int) error {
		params := map[string]any{"ams_id": ams, "filament": filament, "temp_c": temp, "hours": 6}
		if _, err := Build(Request{Action: ActionAMSDryStart, Params: rawParams(t, params)}, 1); err != nil {
			return err
		}
		return checkReq(st, Request{Action: ActionAMSDryStart, Params: rawParams(t, params)})
	}
	if err := start(128, "PA", 85); err != nil {
		t.Errorf("PA at 85 on HT: %v", err)
	}
	if err := start(2, "PETG", 65); err != nil {
		t.Errorf("PETG at 65 on AMS 2 Pro: %v", err)
	}
	if reasonOf(t, start(2, "PA", 70)) != ReasonDryTempUnit {
		t.Error("PA at 70 on AMS 2 Pro must exceed the unit cap")
	}
	if reasonOf(t, start(0, "PLA", 50)) != ReasonNotDryer {
		t.Error("legacy AMS (info type 1) cannot dry")
	}
	if reasonOf(t, start(3, "PLA", 50)) != ReasonUnitTypeMismatch {
		t.Error("unit without info (type unknown) must not get dryer caps")
	}
	if err := start(128, "PLA", 56); !errors.Is(err, ErrInvalidAction) {
		t.Errorf("PLA above material cap: %v", err)
	}
}

func TestDryStopAndRFIDStateChecks(t *testing.T) {
	st := h2dState("IDLE", nil)
	if err := checkReq(st, Request{Action: ActionAMSDryStop, Params: json.RawMessage(`{"ams_id":128}`)}); err != nil {
		t.Errorf("dry stop: %v", err)
	}
	if err := checkReq(st, Request{Action: ActionAMSRFIDRead, Params: json.RawMessage(`{"ams_id":0,"slot_id":1}`)}); err != nil {
		t.Errorf("rfid read of an empty known slot is allowed: %v", err)
	}
	if err := checkReq(st, Request{Action: ActionPause}); err != nil {
		t.Errorf("non-AMS action must pass: %v", err)
	}
}
