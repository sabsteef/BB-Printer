package api

import (
	"net/http"

	"bbprinter/internal/printer"
)

// AMS user settings and camera settings. They ride on the options backend (SendInternal, control guard on POST).

type amsSettingsView struct {
	// Each flag is null while the report does not show it.
	StartupRead     *bool `json:"startup_read"`
	TrayRead        *bool `json:"tray_read"`
	RemainCalibrate *bool `json:"remain_calibrate"`
}

// cameraBody carries exactly one change.
type cameraBody struct {
	Resolution *string `json:"resolution"`
	CameraID   *int    `json:"camera_id"`
	Timelapse  *bool   `json:"timelapse"`
	Record     *bool   `json:"record"`
}

func (s *server) registerDeviceSettings(mux *router) {
	if !enabled(s.opts.Options) {
		return
	}
	mux.Handle("GET /api/v1/ams/settings", s.auth(http.HandlerFunc(s.getAMSSettings)))
	mux.Handle("POST /api/v1/ams/settings", s.auth(http.HandlerFunc(s.setAMSSettings)))
	mux.Handle("GET /api/v1/camera/settings", s.auth(http.HandlerFunc(s.getCameraSettings)))
	mux.Handle("POST /api/v1/camera/settings", s.auth(http.HandlerFunc(s.setCameraSettings)))
	mux.Handle("GET /api/v1/safety", s.auth(http.HandlerFunc(s.getSafety)))
	mux.Handle("POST /api/v1/safety", s.auth(http.HandlerFunc(s.setSafety)))
}

func (s *server) getSafety(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, printer.SafetySettingsFromReport(s.state.Snapshot().State))
}

// safetyBody carries the one safety change the bridge can make: the door check mode.
type safetyBody struct {
	DoorMode *string `json:"door_mode"`
}

func (s *server) setSafety(w http.ResponseWriter, r *http.Request) {
	var b safetyBody
	if err := decodeStrict(w, r, maxOptionsBody, &b); err != nil || b.DoorMode == nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	s.sendOptions(w, printer.ActionDoorCheck, map[string]string{"mode": *b.DoorMode})
}

func flagPtr(m map[string]bool, key string) *bool {
	if v, ok := m[key]; ok {
		return &v
	}
	return nil
}

func (s *server) getAMSSettings(w http.ResponseWriter, _ *http.Request) {
	m := printer.AMSUserSettings(s.state.Snapshot().State)
	writeJSON(w, http.StatusOK, amsSettingsView{
		StartupRead: flagPtr(m, "startup_read"), TrayRead: flagPtr(m, "tray_read"), RemainCalibrate: flagPtr(m, "remain_calibrate"),
	})
}

func (s *server) setAMSSettings(w http.ResponseWriter, r *http.Request) {
	var b amsSettingsView
	if err := decodeStrict(w, r, maxOptionsBody, &b); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	s.sendOptions(w, printer.ActionAMSUserSetting, b)
}

func (s *server) getCameraSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, printer.CameraSettingsFromReport(s.state.Snapshot().State))
}

func (s *server) setCameraSettings(w http.ResponseWriter, r *http.Request) {
	var b cameraBody
	if err := decodeStrict(w, r, maxOptionsBody, &b); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	set := 0
	for _, present := range []bool{b.Resolution != nil, b.CameraID != nil, b.Timelapse != nil, b.Record != nil} {
		if present {
			set++
		}
	}
	if set != 1 {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "send exactly one camera setting")
		return
	}
	switch {
	case b.Resolution != nil:
		s.sendOptions(w, printer.ActionCameraResolution, map[string]any{"resolution": *b.Resolution})
	case b.CameraID != nil:
		s.sendOptions(w, printer.ActionCameraSelect, map[string]any{"camera_id": *b.CameraID})
	case b.Timelapse != nil:
		s.sendOptions(w, printer.ActionCameraTimelapse, map[string]any{"enabled": *b.Timelapse})
	default:
		s.sendOptions(w, printer.ActionCameraRecord, map[string]any{"enabled": *b.Record})
	}
}
