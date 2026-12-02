package printer

import (
	"encoding/json"
	"errors"
	"testing"
)

type builderFn func(json.RawMessage, string) (map[string]any, error)

func idleReport(extra map[string]any) map[string]any {
	pr := map[string]any{"gcode_state": "IDLE"}
	for k, v := range extra {
		pr[k] = v
	}
	return map[string]any{"print": pr}
}

func TestDeviceSettingActionsAreNotPublic(t *testing.T) {
	for _, a := range []string{ActionAMSUserSetting, ActionCameraResolution, ActionCameraSelect, ActionCameraTimelapse, ActionCameraRecord} {
		spec, ok := Lookup(a)
		if !ok || spec.Public || spec.Check == nil {
			t.Fatalf("%s: ok=%v public=%v check=%v", a, ok, spec.Public, spec.Check != nil)
		}
	}
}

func TestBuildAMSUserSetting(t *testing.T) {
	got, err := buildAMSUserSetting(raw(t, map[string]any{"startup_read": true, "tray_read": false, "remain_calibrate": true}), "5")
	if err != nil {
		t.Fatal(err)
	}
	b := got["print"].(map[string]any)
	if b["command"] != "ams_user_setting" || b["ams_id"] != 0 || b["startup_read_option"] != true ||
		b["tray_read_option"] != false || b["calibrate_remain_flag"] != true || b["sequence_id"] != "5" {
		t.Fatalf("payload %v", b)
	}
	if _, ok := b["filament_tab_auto_read_rfid"]; ok {
		t.Fatal("optional rfid tab field must stay out")
	}
}

func TestAMSUserSettingNeedsAllThreeFlags(t *testing.T) {
	for _, p := range []map[string]any{
		{"startup_read": true, "tray_read": true},
		{"startup_read": true, "remain_calibrate": true},
		{"tray_read": true, "remain_calibrate": true},
		{"startup_read": true, "tray_read": true, "remain_calibrate": true, "ams_id": 1},
	} {
		if _, err := buildAMSUserSetting(raw(t, p), "1"); !errors.Is(err, ErrInvalidAction) {
			t.Fatalf("%v: %v", p, err)
		}
	}
}

func TestAMSUserSettingOnlyWhenIdle(t *testing.T) {
	spec, _ := Lookup(ActionAMSUserSetting)
	if err := spec.Pre(idleReport(nil)); err != nil {
		t.Fatalf("idle: %v", err)
	}
	busy := map[string]any{"print": map[string]any{"gcode_state": "RUNNING"}}
	mustReason(t, spec.Pre(busy), ReasonBusy)
	mustReason(t, spec.Pre(map[string]any{}), ReasonStateUnknown)
}

func TestAMSUserSettingsFromReport(t *testing.T) {
	st := idleReport(map[string]any{"ams": map[string]any{"power_on_flag": true, "insert_flag": false}})
	got := AMSUserSettings(st)
	if v, ok := got["startup_read"]; !ok || !v {
		t.Fatalf("startup %v", got)
	}
	if v, ok := got["tray_read"]; !ok || v {
		t.Fatalf("tray %v", got)
	}
	if _, ok := got["remain_calibrate"]; ok {
		t.Fatalf("missing flag must stay absent: %v", got)
	}
}

func camState(extra map[string]any) map[string]any {
	ip := map[string]any{"resolution": "1080p", "resolution_supported": []any{"720p", "1080p"}, "current_liveview": 0.0,
		"support_liveview_cams": []any{0.0, 1.0}, "timelapse": "disable", "ipcam_record": "enable"}
	for k, v := range extra {
		ip[k] = v
	}
	return idleReport(map[string]any{"ipcam": ip})
}

func TestBuildCameraCommands(t *testing.T) {
	cases := []struct {
		name    string
		builder builderFn
		params  map[string]any
		command string
		field   string
		want    any
	}{
		{"resolution", buildCameraResolution, map[string]any{"resolution": "720p"}, "ipcam_resolution_set", "resolution", "720p"},
		{"select", buildCameraSelect, map[string]any{"camera_id": 1}, "change_liveview_cam_idx", "camera_id", 1},
		{"timelapse", buildCameraTimelapse, map[string]any{"enabled": true}, "ipcam_timelapse_set", "control", "enable"},
		{"record off", buildCameraRecord, map[string]any{"enabled": false}, "ipcam_record_set", "control", "disable"},
	}
	for _, c := range cases {
		got, err := c.builder(raw(t, c.params), "9")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		b := got["camera"].(map[string]any)
		if b["command"] != c.command || b[c.field] != c.want || b["sequence_id"] != "9" {
			t.Fatalf("%s payload %v", c.name, got)
		}
	}
}

func TestBuildCameraRejects(t *testing.T) {
	bad := []struct {
		fn     builderFn
		params map[string]any
	}{
		{buildCameraResolution, map[string]any{"resolution": "4k"}},
		{buildCameraResolution, map[string]any{}},
		{buildCameraSelect, map[string]any{"camera_id": -1}},
		{buildCameraSelect, map[string]any{}},
		{buildCameraTimelapse, map[string]any{}},
		{buildCameraRecord, map[string]any{"enabled": true, "x": 1}},
	}
	for i, c := range bad {
		if _, err := c.fn(raw(t, c.params), "1"); !errors.Is(err, ErrInvalidAction) {
			t.Fatalf("case %d: %v", i, err)
		}
	}
}

func TestCameraResolutionMustBeSupported(t *testing.T) {
	r := Request{Action: ActionCameraResolution, Params: raw(t, map[string]any{"resolution": "720p"})}
	if err := checkReq(camState(nil), r); err != nil {
		t.Fatalf("supported: %v", err)
	}
	only := camState(map[string]any{"resolution_supported": []any{"1080p"}})
	mustReason(t, checkReq(only, r), ReasonResolutionUnsupported)
	unknown := camState(map[string]any{"resolution_supported": nil})
	mustReason(t, checkReq(unknown, r), ReasonResolutionUnsupported)
}

func TestCameraSelectMustBeListed(t *testing.T) {
	ok := Request{Action: ActionCameraSelect, Params: raw(t, map[string]any{"camera_id": 1})}
	if err := checkReq(camState(nil), ok); err != nil {
		t.Fatalf("listed: %v", err)
	}
	other := Request{Action: ActionCameraSelect, Params: raw(t, map[string]any{"camera_id": 2})}
	mustReason(t, checkReq(camState(nil), other), ReasonCameraUnsupported)
	one := camState(map[string]any{"support_liveview_cams": []any{4.0}})
	mustReason(t, checkReq(one, Request{Action: ActionCameraSelect, Params: raw(t, map[string]any{"camera_id": 4})}), ReasonCameraUnsupported)
}

func TestCameraPreNeedsKnownState(t *testing.T) {
	spec, _ := Lookup(ActionCameraTimelapse)
	if err := spec.Pre(camState(nil)); err != nil {
		t.Fatalf("idle: %v", err)
	}
	mustReason(t, spec.Pre(map[string]any{}), ReasonStateUnknown)
	running := map[string]any{"print": map[string]any{"gcode_state": "RUNNING"}}
	for _, a := range []string{ActionCameraTimelapse, ActionCameraRecord, ActionCameraResolution} {
		spec, _ := Lookup(a)
		mustReason(t, spec.Pre(running), ReasonBusy)
	}
	sel, _ := Lookup(ActionCameraSelect)
	if err := sel.Pre(running); err != nil {
		t.Fatalf("viewing another camera is allowed while printing: %v", err)
	}
}

func TestCameraSettingsFromReport(t *testing.T) {
	v := CameraSettingsFromReport(camState(nil))
	if v.Resolution != "1080p" || len(v.ResolutionSupported) != 2 || v.CurrentCamera == nil || *v.CurrentCamera != 0 ||
		len(v.Cameras) != 2 || v.Timelapse == nil || *v.Timelapse || v.Record == nil || !*v.Record {
		t.Fatalf("%+v", v)
	}
	empty := CameraSettingsFromReport(map[string]any{})
	if empty.Timelapse != nil || empty.Record != nil || empty.CurrentCamera != nil || empty.ResolutionSupported == nil || empty.Cameras == nil {
		t.Fatalf("empty %+v", empty)
	}
}

func TestAutoRecoverySendsOptionBit(t *testing.T) {
	got, err := buildOption(raw(t, map[string]any{"option": "auto_recovery", "enabled": true}), "1")
	if err != nil {
		t.Fatal(err)
	}
	b := got["print"].(map[string]any)
	if b["auto_recovery"] != true || b["option"] != 1 {
		t.Fatalf("payload %v", b)
	}
	off, _ := buildOption(raw(t, map[string]any{"option": "auto_recovery", "enabled": false}), "2")
	if o := off["print"].(map[string]any)["option"]; o != 0 {
		t.Fatalf("off %v", o)
	}
}
