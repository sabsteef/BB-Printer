package printer

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
)

// ActionProjectFile starts a print. It is not public: only POST /api/v1/prints reaches it.
const ActionProjectFile = "project_file"

const (
	maxPrintFilaments = 32
	maxSubtaskName    = 64
	// PrintURLPrefix is the file URL prefix of the printer storage. LIVE: the right prefix for USB on an H2D is unconfirmed.
	PrintURLPrefix = "file:///sdcard/"
	// PrintURLPrefixEMMC is the URL prefix for a file on the internal storage. LIVE-UNVERIFIED: inferred from the
	// string format "brtc://emmc/%1%" in libbambu_networking (start_local_print), never sent to a printer yet.
	PrintURLPrefixEMMC = "brtc://emmc/"
	// ExternalSpoolSlot is the slot id reported for an external spool in ams_mapping2.
	ExternalSpoolSlot = 0
	// Unused is the ams_mapping2 sentinel for a filament that is not printed (LIVE).
	Unused = 255
)

var (
	gcodeParamPattern = regexp.MustCompile(`^Metadata/[A-Za-z0-9_.-]{1,64}\.gcode$`)
	// urlPattern allows only names that need no URL escaping (LIVE: how the printer decodes file URLs is unconfirmed).
	urlPattern      = regexp.MustCompile(`^file:///sdcard/([A-Za-z0-9._-]+/)*[A-Za-z0-9._()-]+$`)
	urlPatternEMMC  = regexp.MustCompile(`^brtc://emmc/[A-Za-z0-9._()-]+$`)
	md5Pattern      = regexp.MustCompile(`^[0-9A-F]{32}$`)
	allowedTriState = map[int]bool{0: true, 1: true, 2: true}
)

// ReasonPrintDisabled is the reason while the operator switch BRIDGE_PRINT_START is off.
const ReasonPrintDisabled = "print_start_disabled"

var printStartOn atomic.Bool

// EnablePrintStart switches the project_file command on or off; it is off until the operator enables it.
func EnablePrintStart(on bool) { printStartOn.Store(on) }

func prePrintStart(state map[string]any) error {
	if !printStartOn.Load() {
		return Precondition(ReasonPrintDisabled)
	}
	return CheckPrintable(state)
}

// AMSRef addresses a tray in ams_mapping2.
type AMSRef struct {
	AMSID  int `json:"ams_id"`
	SlotID int `json:"slot_id"`
}

// TrayExpect is what the validated plan assumed about a target tray; Check re-verifies it on the sending snapshot.
type TrayExpect struct {
	AMSID  int    `json:"ams_id"`
	SlotID int    `json:"slot_id"`
	Family string `json:"family"` // material family the plate filament needs
	Loose  bool   `json:"loose"`  // material mismatch was explicitly allowed
	// Extruder is the extruder the plate filament needs; the tray must feed exactly that one.
	Extruder int `json:"extruder"`
}

// ProjectFileParams is the params of project_file. Everything is derived by internal/printjob, never by a client.
// Expect is checked and then dropped: it is not sent to the printer.
type ProjectFileParams struct {
	Param string `json:"param"`
	URL   string `json:"url"`
	// File and MD5 (upper case hex of the 3MF) name a file on the internal storage; empty for USB. The vendor's
	// networking library always sends both, and without them the H2D never fetched the file (LIVE 2026-12-02).
	File          string   `json:"file"`
	MD5           string   `json:"md5"`
	SubtaskName   string   `json:"subtask_name"`
	UseAMS        bool     `json:"use_ams"`
	AMSMapping    []int    `json:"ams_mapping"`
	AMSMapping2   []AMSRef `json:"ams_mapping2"`
	Timelapse     bool     `json:"timelapse"`
	BedLeveling   bool     `json:"bed_leveling"`
	AutoBedLevel  int      `json:"auto_bed_leveling"`
	FlowCali      bool     `json:"flow_cali"`
	ExtrudeCali   int      `json:"extrude_cali_flag"`
	VibrationCali bool     `json:"vibration_cali"`
	LayerInspect  bool     `json:"layer_inspect"`
	NozzleOffset  int      `json:"nozzle_offset_cali"`
	// BedType is "" or "auto" (printer decides) or one of BedTypes.
	BedType string       `json:"bed_type"`
	Expect  []TrayExpect `json:"expect"`
}

// BedTypes are the build plate types a print start may name (LIVE: strings as the official app uses them).
var BedTypes = []string{"cool_plate", "eng_plate", "hot_plate", "textured_plate", "supertack_plate"}

// BedTypeAuto lets the printer use the plate type of the sliced file.
const BedTypeAuto = "auto"

func validBedType(s string) bool { return s == "" || s == BedTypeAuto || slices.Contains(BedTypes, s) }

var printSpecs = map[string]Spec{
	ActionProjectFile: {Public: false, Pre: prePrintStart, Check: checkProjectFile, Build: buildProjectFile},
}

func validProjectFile(p ProjectFileParams) error {
	n := len(p.AMSMapping)
	switch {
	case !gcodeParamPattern.MatchString(p.Param):
		return invalid("param is not a plate gcode entry")
	case !(urlPattern.MatchString(p.URL) || urlPatternEMMC.MatchString(p.URL)) || strings.Contains(p.URL, ".."):
		return invalid("url is not a printer storage file")
	case !fileRefOK(p):
		return invalid("file and md5 must match the url")
	case p.SubtaskName == "" || len(p.SubtaskName) > maxSubtaskName || hasControl(p.SubtaskName):
		return invalid("subtask_name is invalid")
	case n == 0 || n > maxPrintFilaments || len(p.AMSMapping2) != n:
		return invalid("mapping arrays must be equal length 1-%d", maxPrintFilaments)
	case !allowedTriState[p.AutoBedLevel] || !allowedTriState[p.ExtrudeCali] || !allowedTriState[p.NozzleOffset]:
		return invalid("calibration flags must be 0-2")
	case !validBedType(p.BedType):
		return invalid("bed_type is not an allowed plate type")
	case len(p.Expect) == 0 || len(p.Expect) > n:
		return invalid("expect must list the used trays")
	}
	return nil
}

// fileRefOK: an eMMC file carries its own name and md5, a USB file neither.
func fileRefOK(p ProjectFileParams) bool {
	name, emmc := strings.CutPrefix(p.URL, PrintURLPrefixEMMC)
	if !emmc {
		return p.File == "" && p.MD5 == ""
	}
	return p.File == name && md5Pattern.MatchString(p.MD5)
}

func hasControl(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0
}

// checkProjectFile re-verifies the target trays on the snapshot the command is sent with.
func checkProjectFile(state map[string]any, raw json.RawMessage) error {
	if !printStartOn.Load() {
		return Precondition(ReasonPrintDisabled)
	}
	p, err := decodeParams[ProjectFileParams](raw)
	if err != nil {
		return err
	}
	if err := validProjectFile(p); err != nil {
		return err
	}
	trays := Trays(state)
	for _, e := range p.Expect {
		t, ok := findTray(trays, e.AMSID, e.SlotID)
		switch {
		case isHT(e.AMSID):
			return Precondition("ams_ht_unsupported") // LIVE: HT encoding unconfirmed
		case !ok || !t.Loaded:
			return Precondition("tray_empty")
		case t.Extruder != e.Extruder:
			return Precondition("tray_wrong_extruder")
		case !MaterialAllowedOn(t.Type, e.AMSID):
			return Precondition("tpu_not_allowed")
		case !e.Loose && MaterialFamily(t.Type) != e.Family:
			return Precondition("material_mismatch")
		case e.Loose && MaterialFamily(t.Type) != e.Family && !SameTempBand(t.Type, e.Family):
			return Precondition("material_band_mismatch")
		}
	}
	return nil
}

// SameTempBand reports whether two materials share a known nozzle temperature class.
func SameTempBand(a, b string) bool {
	x := TempBand(a)
	return x != 0 && x == TempBand(b)
}

func findTray(trays []Tray, amsID, slot int) (Tray, bool) {
	for _, t := range trays {
		if t.AMSID == amsID && t.SlotID == slot {
			return t, true
		}
	}
	return Tray{}, false
}

func buildProjectFile(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[ProjectFileParams](raw)
	if err != nil {
		return nil, err
	}
	if err := validProjectFile(p); err != nil {
		return nil, err
	}
	if p.BedType == "" {
		p.BedType = BedTypeAuto
	}
	// LIVE 2026-12-02: this field set starts a print on the H2D. With nozzle_mapping, plate_idx and job_type the
	// printer software hung for 30 s and restarted: the vendor sends nozzle_mapping only to printers with a nozzle rack,
	// and param already names the plate. Never add them back for the H2D.
	body := map[string]any{
		"param": p.Param, "url": p.URL, "subtask_name": p.SubtaskName,
		"project_id": "0", "profile_id": "0", "task_id": "0", "subtask_id": "0",
		"bed_type": p.BedType,
		"use_ams":  p.UseAMS, "ams_mapping": p.AMSMapping, "ams_mapping2": p.AMSMapping2,
		"timelapse": p.Timelapse, "bed_leveling": p.BedLeveling, "auto_bed_leveling": p.AutoBedLevel,
		"flow_cali": p.FlowCali, "extrude_cali_flag": p.ExtrudeCali, "vibration_cali": p.VibrationCali,
		"layer_inspect": p.LayerInspect, "nozzle_offset_cali": p.NozzleOffset,
	}
	if p.File != "" {
		body["file"], body["md5"] = p.File, p.MD5
	}
	return envelope("print", ActionProjectFile, seq, body), nil
}
