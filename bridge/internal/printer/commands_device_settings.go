package printer

import (
	"encoding/json"
	"slices"
)

// AMS user settings and camera settings. Non-public: only POST /api/v1/ams/settings and /api/v1/camera/settings
// reach them (SendInternal behind the control guard).
//
// Payloads were checked against the commands of the official app and Bambu Studio
// DeviceManager.cpp (command_ams_user_settings, command_ipcam_record/timelapse/resolution_set, command_switch_camera),
// facts only. LIVE-unverified, none of these was sent to an H2D yet:
//   - ams_user_setting: Studio sends ams_id -1 (all units), the official app 0. LIVE 2026-12-02: the H2D answers -1 with
//     result fail and leaves the cfg bits unchanged, so ams_id 0 is used.
//   - ipcam_timelapse_set is the name the official app uses; Studio still uses "ipcam_timelapse". Change cameraTimelapseCommand if
//     the H2D ignores it.
//   - ipcam_resolution_set values "720p"/"1080p"; Studio only shows the choice when resolution_supported has 2+.
//   - change_liveview_cam_idx: Studio also sends peer_name and version 1, the official app only camera_id (used here). It is
//     not known whether the RTSPS path /streaming/live/1 follows the selected camera.
//   - Report fields: print.ams.{power_on_flag, insert_flag, calibrate_remain_flag}, print.ipcam.{resolution,
//     resolution_supported, current_liveview, support_liveview_cams, timelapse, ipcam_record} ("enable"/"disable").
const (
	ActionAMSUserSetting   = "ams_user_setting"
	ActionCameraResolution = "camera_resolution"
	ActionCameraSelect     = "camera_select"
	ActionCameraTimelapse  = "camera_timelapse"
	ActionCameraRecord     = "camera_record"

	cameraTimelapseCommand = "ipcam_timelapse_set"

	ReasonResolutionUnsupported = "resolution_unsupported"
	ReasonCameraUnsupported     = "camera_unsupported"
)

var cameraResolutions = []string{"720p", "1080p"}

var deviceSettingSpecs = map[string]Spec{
	// Idle only: the unit may re-read RFID tags and the toolhead is not needed, but a running print owns the AMS.
	ActionAMSUserSetting: {Pre: preMotion, Check: checkAMSUserSetting, Build: buildAMSUserSetting},
	// Idle only: Bambu Studio also locks these while printing, and a stream change mid-print is no use.
	ActionCameraResolution: {Pre: preMotion, Check: checkCameraResolution, Build: buildCameraResolution},
	ActionCameraSelect:     {Pre: preControl, Check: checkCameraSelect, Build: buildCameraSelect},
	ActionCameraTimelapse:  {Pre: preMotion, Check: checkCameraToggle, Build: buildCameraTimelapse},
	ActionCameraRecord:     {Pre: preMotion, Check: checkCameraToggle, Build: buildCameraRecord},
}

type amsUserSettingParams struct {
	StartupRead     *bool `json:"startup_read"`
	TrayRead        *bool `json:"tray_read"`
	RemainCalibrate *bool `json:"remain_calibrate"`
}

// All three flags are required: the printer takes them as one set, so a partial request would reset the others.
func parseAMSUserSetting(raw json.RawMessage) (amsUserSettingParams, error) {
	p, err := decodeParams[amsUserSettingParams](raw)
	if err != nil {
		return p, err
	}
	if p.StartupRead == nil || p.TrayRead == nil || p.RemainCalibrate == nil {
		return p, invalid("startup_read, tray_read and remain_calibrate are required")
	}
	return p, nil
}

func checkAMSUserSetting(_ map[string]any, raw json.RawMessage) error {
	_, err := parseAMSUserSetting(raw)
	return err
}

func buildAMSUserSetting(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := parseAMSUserSetting(raw)
	if err != nil {
		return nil, err
	}
	return envelope("print", "ams_user_setting", seq, map[string]any{
		"ams_id": 0, "startup_read_option": *p.StartupRead, "tray_read_option": *p.TrayRead,
		"calibrate_remain_flag": *p.RemainCalibrate,
	}), nil
}

// amsFlagSources lists, per AMS flag, its print.cfg bit, its field in print.ams and its field directly under print
// (the last only as the echo of ams_user_setting).
var amsFlagSources = map[string]struct {
	bit        uint
	ams, print string
}{
	"startup_read":     {cfgBitStartupRead, "power_on_flag", "startup_read_option"},
	"tray_read":        {cfgBitTrayRead, "insert_flag", "tray_read_option"},
	"remain_calibrate": {cfgBitRemainCalibrate, "calibrate_remain_flag", "calibrate_remain_flag"},
}

// AMSUserSettings reads the three AMS flags: print.cfg on new-format reports, otherwise print.ams and then print.
// A flag the report does not show is absent.
func AMSUserSettings(state map[string]any) map[string]bool {
	pr := printSection(state)
	ams := asMap(pr["ams"])
	cfg, np := cfgFlags(pr)
	out := map[string]bool{}
	for key, src := range amsFlagSources {
		if np {
			out[key] = cfgBit(cfg, src.bit)
		} else if b, ok := ams[src.ams].(bool); ok {
			out[key] = b
		} else if b, ok := pr[src.print].(bool); ok {
			out[key] = b
		}
	}
	return out
}

type cameraResolutionParams struct {
	Resolution string `json:"resolution"`
}

type cameraSelectParams struct {
	CameraID *int `json:"camera_id"`
}

type cameraToggleParams struct {
	Enabled *bool `json:"enabled"`
}

func parseCameraResolution(raw json.RawMessage) (string, error) {
	p, err := decodeParams[cameraResolutionParams](raw)
	if err != nil {
		return "", err
	}
	if !slices.Contains(cameraResolutions, p.Resolution) {
		return "", invalid("resolution must be 720p or 1080p")
	}
	return p.Resolution, nil
}

func parseCameraSelect(raw json.RawMessage) (int, error) {
	p, err := decodeParams[cameraSelectParams](raw)
	if err != nil {
		return 0, err
	}
	if p.CameraID == nil || *p.CameraID < 0 {
		return 0, invalid("camera_id must be a non-negative number")
	}
	return *p.CameraID, nil
}

func parseCameraToggle(raw json.RawMessage) (string, error) {
	p, err := decodeParams[cameraToggleParams](raw)
	if err != nil {
		return "", err
	}
	if p.Enabled == nil {
		return "", invalid("enabled=true|false is required")
	}
	if *p.Enabled {
		return "enable", nil
	}
	return "disable", nil
}

func ipcam(state map[string]any) map[string]any { return asMap(printSection(state)["ipcam"]) }

func checkCameraResolution(state map[string]any, raw json.RawMessage) error {
	res, err := parseCameraResolution(raw)
	if err != nil {
		return err
	}
	supported := stringList(ipcam(state)["resolution_supported"])
	if len(supported) < 2 || !slices.Contains(supported, res) {
		return Precondition(ReasonResolutionUnsupported)
	}
	return nil
}

func checkCameraSelect(state map[string]any, raw json.RawMessage) error {
	id, err := parseCameraSelect(raw)
	if err != nil {
		return err
	}
	cams := intList(ipcam(state)["support_liveview_cams"])
	if len(cams) < 2 || !slices.Contains(cams, id) {
		return Precondition(ReasonCameraUnsupported)
	}
	return nil
}

func checkCameraToggle(_ map[string]any, raw json.RawMessage) error {
	_, err := parseCameraToggle(raw)
	return err
}

func buildCameraResolution(raw json.RawMessage, seq string) (map[string]any, error) {
	res, err := parseCameraResolution(raw)
	if err != nil {
		return nil, err
	}
	return envelope("camera", "ipcam_resolution_set", seq, map[string]any{"resolution": res}), nil
}

func buildCameraSelect(raw json.RawMessage, seq string) (map[string]any, error) {
	id, err := parseCameraSelect(raw)
	if err != nil {
		return nil, err
	}
	return envelope("camera", "change_liveview_cam_idx", seq, map[string]any{"camera_id": id}), nil
}

func buildCameraTimelapse(raw json.RawMessage, seq string) (map[string]any, error) {
	ctl, err := parseCameraToggle(raw)
	if err != nil {
		return nil, err
	}
	return envelope("camera", cameraTimelapseCommand, seq, map[string]any{"control": ctl}), nil
}

func buildCameraRecord(raw json.RawMessage, seq string) (map[string]any, error) {
	ctl, err := parseCameraToggle(raw)
	if err != nil {
		return nil, err
	}
	return envelope("camera", "ipcam_record_set", seq, map[string]any{"control": ctl}), nil
}

// CameraSettings is the report view behind GET /api/v1/camera/settings. Unknown values are empty or nil.
type CameraSettings struct {
	Resolution          string   `json:"resolution"`
	ResolutionSupported []string `json:"resolution_supported"`
	CurrentCamera       *int     `json:"current_camera"`
	Cameras             []int    `json:"cameras"`
	Timelapse           *bool    `json:"timelapse"`
	Record              *bool    `json:"record"`
}

// CameraSettingsFromReport reads print.ipcam.
func CameraSettingsFromReport(state map[string]any) CameraSettings {
	ip := ipcam(state)
	out := CameraSettings{ResolutionSupported: stringList(ip["resolution_supported"]), Cameras: intList(ip["support_liveview_cams"])}
	out.Resolution, _ = ip["resolution"].(string)
	if n, ok := ip["current_liveview"].(float64); ok {
		v := int(n)
		out.CurrentCamera = &v
	}
	out.Timelapse = enableFlag(ip["timelapse"])
	out.Record = enableFlag(ip["ipcam_record"])
	return out
}

func enableFlag(v any) *bool {
	s, ok := v.(string)
	if !ok || (s != "enable" && s != "disable") {
		return nil
	}
	b := s == "enable"
	return &b
}

func stringList(v any) []string {
	out := []string{}
	for _, e := range asList(v) {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func intList(v any) []int {
	out := []int{}
	for _, e := range asList(v) {
		if n, ok := e.(float64); ok {
			out = append(out, int(n))
		}
	}
	return out
}
