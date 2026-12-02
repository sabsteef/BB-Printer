package printer

import (
	"encoding/json"
	"sync/atomic"
)

// Printer options and calibration. Both are non-public: only POST /api/v1/options and /api/v1/calibration reach them.
//
// Exposed options are the print_option keys listed in notes/2026-11-30-protocol-mqtt-lan.md plus the
// first_layer_inspector xcam module (seen live as xcam.first_layer_inspector in the report).
// LIVE, not exposed: air_purification (hardware dependent), spaghetti_detector and printing_monitor (module names
// not confirmed in the notes), flow calibration (not part of the calibration command), print_halt semantics.
const (
	ActionOption    = "printer_option"
	ActionCalibrate = "calibrate"

	groupPrintOption = "print_option"
	groupXcam        = "xcam"
)

// OptionDef is one allow-listed on/off printer option.
type OptionDef struct {
	Key   string
	group string
}

// Options is the fixed, ordered list of switchable options.
var Options = []OptionDef{
	{"auto_recovery", groupPrintOption},
	{"auto_switch_filament", groupPrintOption},
	{"sound_enable", groupPrintOption},
	{"filament_tangle_detect", groupPrintOption},
	{"nozzle_blob_detect", groupPrintOption},
	{"first_layer_inspector", groupXcam},
	// Build plate detection: the camera reads the plate marker and the printer pauses when the plate type or position
	// does not match the job (Studio PrintOptionsDialog "Build Plate Detection"). Reported as
	// print.xcam.buildplate_marker_detector.
	{"buildplate_marker_detector", groupXcam},
}

func optionByKey(key string) (OptionDef, bool) {
	for _, o := range Options {
		if o.Key == key {
			return o, true
		}
	}
	return OptionDef{}, false
}

type optionParams struct {
	Option  string `json:"option"`
	Enabled *bool  `json:"enabled"`
}

// Calibration kinds and their print.option bits, checked against Bambu Studio command_start_calibration and the
// official app (notes/2026-11-30-protocol-mqtt-lan.md, 2026-12-01): xcam 1, bed levelling 2,
// vibration 4, motor noise 8, nozzle offset 16, high-temp bed levelling 32, clump position 64. The official app
// offers the five below (not xcam, not clump position). One kind per request, so levelling and high-temp levelling
// never run together. LIVE: not yet run on the H2D (calibration stays off until the operator enables it).
var calibrationBits = map[string]int{
	"bed_leveling": 1 << 1, "vibration": 1 << 2, "motor_noise": 1 << 3, "nozzle_offset": 1 << 4, "high_temp_bed_leveling": 1 << 5,
}

// CalibrationKinds lists the calibrations the bridge can start.
var CalibrationKinds = []string{"bed_leveling", "vibration", "motor_noise", "nozzle_offset", "high_temp_bed_leveling"}

type calibrateParams struct {
	Kind    string `json:"kind"`
	Confirm bool   `json:"confirm"`
	// PlateClear is the operator's statement that the build plate is empty: the toolhead and bed move.
	PlateClear *bool `json:"plate_clear"`
}

// ReasonNotConfirmed is the reason when a calibration start lacks the explicit confirmation.
const ReasonNotConfirmed = "confirmation_required"

// ReasonCalibrationDisabled is the reason while the operator switch BRIDGE_CALIBRATION is off.
const ReasonCalibrationDisabled = "calibration_disabled"

var calibrationOn atomic.Bool

// EnableCalibration switches the calibration command on or off. It is off until the operator enables it: the bits
// match Bambu Studio and the official app, but no calibration has run on the H2D yet (see notes/2026-11-30-printer-extras.md).
func EnableCalibration(on bool) { calibrationOn.Store(on) }

var optionSpecs = map[string]Spec{
	ActionOption:    {Pre: preAMSStateKnown, Check: checkOption, Build: buildOption},
	ActionCalibrate: {Pre: preCalibrate, Check: checkCalibrate, Build: buildCalibrate},
}

func parseOption(raw json.RawMessage) (OptionDef, bool, error) {
	p, err := decodeParams[optionParams](raw)
	if err != nil {
		return OptionDef{}, false, err
	}
	def, ok := optionByKey(p.Option)
	if !ok || p.Enabled == nil {
		return OptionDef{}, false, invalid("option must be a known key with enabled=true|false")
	}
	return def, *p.Enabled, nil
}

// ReasonOptionUnsupported: the printer does not offer this option (home_flag support bit off).
const ReasonOptionUnsupported = "option_unsupported"

func checkOption(state map[string]any, raw json.RawMessage) error {
	def, _, err := parseOption(raw)
	if err != nil {
		return err
	}
	if !OptionSupported(state, def.Key) {
		return Precondition(ReasonOptionUnsupported)
	}
	return nil
}

func buildOption(raw json.RawMessage, seq string) (map[string]any, error) {
	def, on, err := parseOption(raw)
	if err != nil {
		return nil, err
	}
	if def.Key == "buildplate_marker_detector" {
		// Studio DevPrintOptions::command_xcam_control: module, control, enable and print_halt=true (pausing on a
		// mismatch is the point of this module), no sensitivity and no allow_skip_parts. LIVE: not yet sent to the H2D.
		return envelope(groupXcam, "xcam_control_set", seq, map[string]any{
			"module_name": def.Key, "control": on, "enable": on, "print_halt": true,
		}), nil
	}
	if def.group == groupXcam {
		// LIVE: print_halt=false keeps the printer from stopping a print on its own; sensitivity is the Studio default.
		return envelope(groupXcam, "xcam_control_set", seq, map[string]any{
			"module_name": def.Key, "control": on, "enable": on,
			"print_halt": false, "halt_print_sensitivity": "medium",
		}), nil
	}
	params := map[string]any{def.Key: on}
	if def.Key == "auto_recovery" {
		// The official app and Studio send the option bit with it (bit 0 in the app). LIVE-unverified on H2D.
		bit := 0
		if on {
			bit = 1
		}
		params["option"] = bit
	}
	return envelope("print", groupPrintOption, seq, params), nil
}

// optionCfgBits maps options to their print.cfg bit (new-format reports, see settings_cfg.go). Build plate
// detection has no cfg bit and is read from print.xcam.
var optionCfgBits = map[string]uint{
	"auto_recovery":          cfgBitAutoRecovery,
	"auto_switch_filament":   cfgBitAutoSwitchFilament,
	"sound_enable":           cfgBitSound,
	"filament_tangle_detect": cfgBitTangle,
	"nozzle_blob_detect":     cfgBitNozzleBlob,
	"first_layer_inspector":  cfgBitFirstLayer,
}

// OptionValues reads the current value of every option from the report: the print.cfg bit on new-format reports,
// otherwise print.<key> and then print.xcam.<key>. A missing key is absent from the result.
func OptionValues(state map[string]any) map[string]bool {
	pr := printSection(state)
	xc := asMap(pr["xcam"])
	cfg, np := cfgFlags(pr)
	out := map[string]bool{}
	for _, o := range Options {
		if bit, has := optionCfgBits[o.Key]; has && np {
			out[o.Key] = cfgBit(cfg, bit)
			continue
		}
		for _, src := range []map[string]any{pr, xc} {
			if b, ok := src[o.Key].(bool); ok {
				out[o.Key] = b
				break
			}
		}
	}
	return out
}

// preCalibrate allows a calibration only while the switch is on, the printer is idle with no filament change
// running, and no error is open.
func preCalibrate(state map[string]any) error {
	if !calibrationOn.Load() {
		return Precondition(ReasonCalibrationDisabled)
	}
	if err := preMotion(state); err != nil {
		return err
	}
	if err := CheckPrintable(state); err != nil {
		return err
	}
	if hmsBlocks(state, true) {
		return Precondition(ReasonHMSError)
	}
	return nil
}

func parseCalibrate(raw json.RawMessage) (int, error) {
	p, err := decodeParams[calibrateParams](raw)
	if err != nil {
		return 0, err
	}
	bit, ok := calibrationBits[p.Kind]
	if !ok {
		return 0, invalid("kind must be bed_leveling or vibration")
	}
	if p.PlateClear == nil || !*p.PlateClear {
		return 0, Precondition(ReasonPlateClear)
	}
	if !p.Confirm {
		return 0, Precondition(ReasonNotConfirmed)
	}
	return bit, nil
}

func checkCalibrate(_ map[string]any, raw json.RawMessage) error {
	if !calibrationOn.Load() {
		return Precondition(ReasonCalibrationDisabled)
	}
	_, err := parseCalibrate(raw)
	return err
}

func buildCalibrate(raw json.RawMessage, seq string) (map[string]any, error) {
	bit, err := parseCalibrate(raw)
	if err != nil {
		return nil, err
	}
	return envelope("print", "calibration", seq, map[string]any{"option": bit}), nil
}
