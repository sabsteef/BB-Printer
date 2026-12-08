package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"bbprinter/internal/printer"
)

func settingsServer(t *testing.T, pr map[string]any) (http.Handler, *fakeOptions) {
	t.Helper()
	svc := &fakeOptions{fakeHMSActions: fakeHMSActions{on: true}}
	return extrasServer(t, pr, Options{Options: svc}), svc
}

func TestSettingsRoutesOffWithoutBackend(t *testing.T) {
	h := extrasServer(t, map[string]any{}, Options{})
	for _, p := range []string{"/api/v1/ams/settings", "/api/v1/camera/settings"} {
		if rec := do(h, http.MethodGet, p, testToken, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", p, rec.Code)
		}
	}
}

func TestGetAMSSettingsShowsUnknownAsNull(t *testing.T) {
	h, _ := settingsServer(t, map[string]any{"ams": map[string]any{"power_on_flag": true, "insert_flag": false}})
	rec := do(h, http.MethodGet, "/api/v1/ams/settings", testToken, "")
	var v map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	if v["startup_read"] != true || v["tray_read"] != false {
		t.Fatalf("%v", v)
	}
	if x, ok := v["remain_calibrate"]; !ok || x != nil {
		t.Fatalf("remain %v", v)
	}
}

func TestGetCameraSettings(t *testing.T) {
	h, _ := settingsServer(t, map[string]any{"ipcam": map[string]any{"resolution": "1080p", "timelapse": "enable"}})
	rec := do(h, http.MethodGet, "/api/v1/camera/settings", testToken, "")
	var v printer.CameraSettings
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	if v.Resolution != "1080p" || v.Timelapse == nil || !*v.Timelapse {
		t.Fatalf("%+v", v)
	}
}

func TestSettingsPostsNeedControlLogin(t *testing.T) {
	h, _ := settingsServer(t, map[string]any{})
	for _, p := range []string{"/api/v1/ams/settings", "/api/v1/camera/settings"} {
		if rec := doAs(h, http.MethodPost, p, testToken, "", `{}`); rec.Code != http.StatusForbidden {
			t.Fatalf("%s: %d", p, rec.Code)
		}
	}
}

func TestPostAMSSettings(t *testing.T) {
	h, svc := settingsServer(t, map[string]any{"gcode_state": "IDLE"})
	if rec := do(h, http.MethodPost, "/api/v1/ams/settings", testToken, `{"startup_read":true,"tray_read":false,"remain_calibrate":true}`); rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := do(h, http.MethodPost, "/api/v1/ams/settings", testToken, `{"x":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field %d", rec.Code)
	}
	if len(svc.sent) != 1 || svc.sent[0].Action != printer.ActionAMSUserSetting {
		t.Fatalf("sent %+v", svc.sent)
	}
}

func TestPostCameraSettingsMapsOneChange(t *testing.T) {
	h, svc := settingsServer(t, map[string]any{"gcode_state": "IDLE"})
	bodies := map[string]string{
		printer.ActionCameraResolution: `{"resolution":"720p"}`,
		printer.ActionCameraSelect:     `{"camera_id":1}`,
		printer.ActionCameraTimelapse:  `{"timelapse":true}`,
		printer.ActionCameraRecord:     `{"record":false}`,
	}
	for _, body := range bodies {
		if rec := do(h, http.MethodPost, "/api/v1/camera/settings", testToken, body); rec.Code != http.StatusAccepted {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	got := map[string]bool{}
	for _, r := range svc.sent {
		got[r.Action] = true
	}
	for a := range bodies {
		if !got[a] {
			t.Fatalf("missing %s in %+v", a, svc.sent)
		}
	}
	for _, body := range []string{`{}`, `{"record":true,"timelapse":true}`, `{"x":1}`} {
		if rec := do(h, http.MethodPost, "/api/v1/camera/settings", testToken, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", body, rec.Code)
		}
	}
}

func TestGetSafetySettings(t *testing.T) {
	h, _ := settingsServer(t, map[string]any{"cfg": "100000", "fun": "1000", "aux": "0", "stat": "0"})
	rec := do(h, http.MethodGet, "/api/v1/safety", testToken, "")
	var v printer.SafetySettings
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	if rec.Code != http.StatusOK || !v.Door.Supported || v.Door.Mode == nil || *v.Door.Mode != printer.DoorWarning || v.IdleHeating.Supported {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestPostSafetySettings(t *testing.T) {
	h, svc := settingsServer(t, map[string]any{"gcode_state": "IDLE"})
	if rec := doAs(h, http.MethodPost, "/api/v1/safety", testToken, "", `{"door_mode":"pause"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("without control login %d", rec.Code)
	}
	if rec := do(h, http.MethodPost, "/api/v1/safety", testToken, `{"door_mode":"pause"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, bad := range []string{`{"x":1}`, `{}`} {
		if rec := do(h, http.MethodPost, "/api/v1/safety", testToken, bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, rec.Code)
		}
	}
	if len(svc.sent) != 1 || svc.sent[0].Action != printer.ActionDoorCheck || string(svc.sent[0].Params) != `{"mode":"pause"}` {
		t.Fatalf("sent %+v", svc.sent)
	}
}
