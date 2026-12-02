package printer

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// AMS control actions. Payload field names were checked against Bambu Studio's open source
// (read only, nothing copied): src/slic3r/GUI/DeviceManager.cpp (command_ams_change_filament,
// command_ams_filament_settings, command_ams_refresh_rfid2, command_ams_control),
// src/slic3r/GUI/DeviceCore/DevDryer.cpp (CtrlStartDrying/CtrlStopDrying, module temp ranges),
// src/slic3r/GUI/AMSDryControl.cpp (hour bounds, cooling temp default) and
// resources/profiles/BBL/filament/Generic * @base.json (generic filament ids).

const (
	ActionAMSLoad     = "ams_load"
	ActionAMSUnload   = "ams_unload"
	ActionAMSSlotSet  = "ams_slot_set"
	ActionAMSDryStart = "ams_dry_start"
	ActionAMSDryStop  = "ams_dry_stop"
	ActionAMSRFIDRead = "ams_rfid_read"
	ActionAMSControl  = "ams_control"
)

// Stable precondition reason codes.
const (
	ReasonStateUnknown     = "printer_state_unknown"
	ReasonBusy             = "printer_busy"
	ReasonNoAMSError       = "no_ams_error"
	ReasonUnitUnknown      = "ams_unit_unknown"
	ReasonSlotUnknown      = "ams_slot_unknown"
	ReasonSlotEmpty        = "ams_slot_empty"
	ReasonTrayInUse        = "ams_tray_in_use"
	ReasonNotDryer         = "ams_not_drying_capable"
	ReasonDryTempUnit      = "drying_temp_exceeds_unit"
	ReasonExtruderMismatch = "extruder_mismatch"
	ReasonExtruderUnknown  = "extruder_unknown"
	ReasonNotLoadedFrom    = "not_loaded_from_unit"
	ReasonMaterialPlace    = "material_not_allowed_here"

	ReasonOffline             = "printer_offline"
	ReasonStale               = "state_stale"
	ReasonDryThrottled        = "dry_start_throttled"
	ReasonDryTempLoaded       = "drying_temp_exceeds_loaded_material"
	ReasonDryMaterialMismatch = "drying_material_mismatch"
	ReasonDryMaterialUnknown  = "loaded_material_unknown"
	ReasonMessageInactive     = "message_not_active"
	ReasonActionNotAllowed    = "action_not_allowed"
	ReasonStateIncomplete     = "state_incomplete"
	ReasonUnitTypeMismatch    = "unit_type_mismatch"
	ReasonNotPaused           = "printer_not_paused"
)

const (
	amsHTFirst     = 128
	amsHTLast      = 135
	amsLastRegular = 3

	nozzleTempMin  = 150
	nozzleTempMax  = 300
	nozzleTempSpan = 60

	dryHoursMin = 1
	dryHoursMax = 72 // Bambu Studio AMS_DRY_MAX_HOUR
	dryTempMin  = 45 // lowest module range in Bambu Studio
	dryTempMax  = 85
	dryCooling  = 50 // Bambu Studio default when no preset is known

	amsTypeMask = 0xF // low nibble of ams[].info: 1 AMS, 2 AMS Lite, 3 AMS 2 Pro, 4 AMS HT
	amsTypeN3F  = 3
	amsTypeN3S  = 4
)

// amsDryUnitMax is the highest drying temperature per unit type. Bambu Studio DevDryer.cpp s_ams_dryer_specs:
// DevAmsType::N3F (AMS 2 Pro) 45-65 C, N3S (AMS HT) 45-85 C. The source does not name the marketing products;
// the mapping comes from the ams[].info type nibble (3 = AMS 2 Pro, 4 = AMS HT, see the protocol note).
var amsDryUnitMax = map[int]int{amsTypeN3F: 65, amsTypeN3S: 85}

// trayTypes is the filament type allow-list. Value = generic Bambu filament id used as the default
// tray_info_idx; empty means the caller must supply info_idx (no generic preset known).
var trayTypes = map[string]string{
	"PLA": "GFL99", "PLA-CF": "GFL98", "PETG": "GFG99", "PETG-CF": "GFG98", "PET-CF": "",
	"ABS": "GFB99", "ASA": "GFB98", "PC": "GFC99", "PA": "GFN99", "PA-CF": "GFN98",
	"PAHT-CF": "", "PPA-CF": "", "PPS": "", "PPS-CF": "GFT98", "TPU": "GFU99",
	"PVA": "GFS99", "BVOH": "GFS97", "HIPS": "GFS98", "SUPPORT": "",
}

// dryMaterialMax is a conservative per-material drying cap in degrees C chosen by this project (Bambu Studio has no
// fixed table: DevDryer.cpp reads per-filament presets at runtime). Materials not listed here are rejected, both as
// the requested filament and when found loaded in the unit.
var dryMaterialMax = map[string]int{
	"PLA": 55, "PLA-CF": 55, "PVA": 55, "BVOH": 55, "SUPPORT": 55,
	"PETG": 65, "PETG-CF": 65, "TPU": 65, "HIPS": 65,
	"ABS": 80, "ASA": 80,
	"PC": 85, "PA": 85, "PA-CF": 85, "PAHT-CF": 85, "PPA-CF": 85, "PPS": 85, "PPS-CF": 85, "PET-CF": 85,
}

// slotTempMax is the highest nozzle_temp_max accepted per tray type, never above nozzleTempMax. Values follow the
// nozzle_temperature_range_high of the generic Bambu Studio filament profiles (resources/profiles/BBL/filament,
// recalled and rounded down, NOT re-fetched: confirm against the profile JSON before relying on the exact numbers).
// Types whose profile range exceeds 300 C are capped at 300.
var slotTempMax = map[string]int{
	"PLA": 240, "PLA-CF": 250, "PETG": 270, "PETG-CF": 270, "PET-CF": 300,
	"ABS": 280, "ASA": 280, "PC": 300, "PA": 300, "PA-CF": 300,
	"PAHT-CF": 300, "PPA-CF": 300, "PPS": 300, "PPS-CF": 300, "TPU": 250,
	"PVA": 250, "BVOH": 250, "HIPS": 270, "SUPPORT": 250,
}

var (
	colorRe   = regexp.MustCompile(`^[0-9A-Fa-f]{8}$`)
	infoIdxRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)
	// amsOps are the ams_control ops the HMS action mapping needs (action ids 34/75 resume, 7 done, 51 abort).
	// pause and reset are deliberately absent: no verified use, and reset would clear AMS state.
	amsOps = map[string]bool{"resume": true, "done": true, "abort": true}
)

var amsSpecs = map[string]Spec{
	ActionAMSLoad:     {Public: true, Pre: preAMSIdleish, Check: checkAMSLoad, Prepare: prepareAMSLoad, Build: buildAMSLoad},
	ActionAMSUnload:   {Public: true, Pre: preAMSIdleish, Check: checkAMSUnload, Prepare: prepareAMSUnload, Build: buildAMSUnload},
	ActionAMSSlotSet:  {Public: true, Pre: preAMSStateKnown, Check: checkAMSSlotSet, Build: buildAMSSlotSet},
	ActionAMSDryStart: {Public: true, Pre: preAMSIdle, Check: checkAMSDryStart, Build: buildAMSDryStart},
	// Stopping a dryer must always work: a Safety action, exempt from Pre, Check and the staleness gate. Build still
	// validates the unit id.
	ActionAMSDryStop:  {Safety: true, Public: true, Build: buildAMSDryStop},
	ActionAMSRFIDRead: {Public: true, Pre: preAMSIdle, Check: checkAMSRFID, Build: buildAMSRFIDRead},
	// The single AMS control spec. Not public: only the HMS action endpoint reaches it (SendInternal). Pre needs an
	// active serious/fatal AMS-module message; Check ties op to the named message (see hmsAllowedIDs).
	ActionAMSControl: {Pre: preAMSError, Check: checkAMSControl, Build: buildAMSControl},
}

type amsSlotParams struct {
	AMSID    *int `json:"ams_id"`
	SlotID   *int `json:"slot_id"`
	Extruder *int `json:"extruder,omitempty"`
}

type amsUnloadParams struct {
	AMSID    *int `json:"ams_id"`
	Extruder *int `json:"extruder,omitempty"`
}

type amsSlotSetParams struct {
	AMSID   *int   `json:"ams_id"`
	SlotID  *int   `json:"slot_id"`
	Type    string `json:"tray_type"`
	Color   string `json:"color"`
	TempMin *int   `json:"temp_min"`
	TempMax *int   `json:"temp_max"`
	InfoIdx string `json:"info_idx,omitempty"`
}

type amsDryStartParams struct {
	AMSID    *int   `json:"ams_id"`
	Filament string `json:"filament"`
	TempC    *int   `json:"temp_c"`
	Hours    *int   `json:"hours"`
	Rotate   bool   `json:"rotate,omitempty"`
}

type amsDryStopParams struct {
	AMSID *int `json:"ams_id"`
}

type amsControlParams struct {
	hmsTarget
	Op              string `json:"op"`
	MCRemindDisable *bool  `json:"mc_remind_disable,omitempty"`
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidAction, fmt.Sprintf(format, args...))
}

func isExternal(id int) bool { return id == ExternalSpoolLeft || id == ExternalSpoolRight }

func isHT(id int) bool { return id >= amsHTFirst && id <= amsHTLast }

// checkSlot validates an ams/slot pair: AMS 0-3 slot 0-3, AMS HT 128-135 slot 0, external 254/255 slot 0.
func checkSlot(amsID, slot *int, external bool) error {
	if amsID == nil || slot == nil {
		return invalid("ams_id and slot_id are required")
	}
	switch {
	case *amsID >= 0 && *amsID <= amsLastRegular:
		if *slot < 0 || *slot > 3 {
			return invalid("slot_id must be 0-3")
		}
	case isHT(*amsID) || (external && isExternal(*amsID)):
		if *slot != 0 {
			return invalid("slot_id must be 0 for this unit")
		}
	default:
		return invalid("unknown ams_id")
	}
	return nil
}

func checkExtruder(e *int) error {
	if e != nil && *e != 0 && *e != 1 {
		return invalid("extruder must be 0 or 1")
	}
	return nil
}

// traySelector is the "target" field of ams_change_filament: ams*4+slot for AMS 0-3, else the unit id.
func traySelector(amsID, slot int) int {
	if amsID <= amsLastRegular && amsID*4+slot != 0 {
		return amsID*4 + slot
	}
	return amsID
}

func buildAMSLoad(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[amsSlotParams](raw)
	if err != nil {
		return nil, err
	}
	if err := checkSlot(p.AMSID, p.SlotID, true); err != nil {
		return nil, err
	}
	if err := checkExtruder(p.Extruder); err != nil {
		return nil, err
	}
	body := map[string]any{
		"ams_id": *p.AMSID, "slot_id": *p.SlotID, "target": traySelector(*p.AMSID, *p.SlotID),
		"curr_temp": -1, "tar_temp": -1,
	}
	if p.Extruder != nil {
		body["extruder_id"] = *p.Extruder
	}
	return envelope("print", "ams_change_filament", seq, body), nil
}

func buildAMSUnload(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[amsUnloadParams](raw)
	if err != nil {
		return nil, err
	}
	slot := 0 // the slot is irrelevant for unload
	if err := checkSlot(p.AMSID, &slot, true); err != nil {
		return nil, err
	}
	if err := checkExtruder(p.Extruder); err != nil {
		return nil, err
	}
	body := map[string]any{
		"ams_id": *p.AMSID, "slot_id": 255, "target": 255, "curr_temp": -1, "tar_temp": -1,
	}
	if p.Extruder != nil {
		body["extruder_id"] = *p.Extruder
	}
	return envelope("print", "ams_change_filament", seq, body), nil
}

func buildAMSSlotSet(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[amsSlotSetParams](raw)
	if err != nil {
		return nil, err
	}
	if err := checkSlot(p.AMSID, p.SlotID, true); err != nil {
		return nil, err
	}
	typ := strings.ToUpper(p.Type)
	defaultIdx, ok := trayTypes[typ]
	if !ok {
		return nil, invalid("tray_type is not in the allow-list")
	}
	if !MaterialAllowedOn(typ, *p.AMSID) {
		return nil, invalid("%s is only allowed on the right external spool", typ)
	}
	if !colorRe.MatchString(p.Color) {
		return nil, invalid("color must be RRGGBBAA hex")
	}
	if p.TempMin == nil || p.TempMax == nil {
		return nil, invalid("temp_min and temp_max are required")
	}
	lo, hi := *p.TempMin, *p.TempMax
	if lo < nozzleTempMin || hi > nozzleTempMax || lo > hi || hi-lo > nozzleTempSpan {
		return nil, invalid("temps must satisfy %d <= temp_min <= temp_max <= %d, span <= %d", nozzleTempMin, nozzleTempMax, nozzleTempSpan)
	}
	idx := p.InfoIdx
	if idx == "" {
		idx = defaultIdx
	}
	if idx == "" || !infoIdxRe.MatchString(idx) {
		return nil, invalid("info_idx is required for %s and must match [A-Za-z0-9_]{1,16}", typ)
	}
	trayID := *p.SlotID
	if isExternal(*p.AMSID) {
		trayID = ExternalSpoolLeft // Bambu Studio sends 254 for both external spools
	}
	return envelope("print", "ams_filament_setting", seq, map[string]any{
		"ams_id": *p.AMSID, "slot_id": *p.SlotID, "tray_id": trayID, "tray_info_idx": idx, "setting_id": "",
		"tray_color": strings.ToUpper(p.Color), "nozzle_temp_min": lo, "nozzle_temp_max": hi, "tray_type": typ,
	}), nil
}

func checkDryUnit(id *int) error {
	if id == nil {
		return invalid("ams_id is required")
	}
	if !(*id >= 0 && *id <= amsLastRegular) && !isHT(*id) {
		return invalid("ams_id must be an AMS unit (0-3 or 128-135)")
	}
	return nil
}

func buildAMSDryStart(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[amsDryStartParams](raw)
	if err != nil {
		return nil, err
	}
	if err := checkDryUnit(p.AMSID); err != nil {
		return nil, err
	}
	typ := strings.ToUpper(p.Filament)
	maxTemp, ok := dryMaterialMax[typ]
	if !ok {
		return nil, invalid("filament is not in the allow-list")
	}
	if p.TempC == nil || *p.TempC < dryTempMin || *p.TempC > dryTempMax {
		return nil, invalid("temp_c must be %d-%d", dryTempMin, dryTempMax)
	}
	if *p.TempC > maxTemp {
		return nil, invalid("temp_c above the %d C limit for %s", maxTemp, typ)
	}
	if p.Hours == nil || *p.Hours < dryHoursMin || *p.Hours > dryHoursMax {
		return nil, invalid("hours must be %d-%d", dryHoursMin, dryHoursMax)
	}
	return envelope("print", "ams_filament_drying", seq, map[string]any{
		"ams_id": *p.AMSID, "zone_id": 0, "mode": 1, "filament": typ, "temp": *p.TempC,
		"duration": *p.Hours, "humidity": 0, "rotate_tray": p.Rotate, "cooling_temp": dryCooling,
		"close_power_conflict": false,
	}), nil
}

func buildAMSDryStop(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[amsDryStopParams](raw)
	if err != nil {
		return nil, err
	}
	if err := checkDryUnit(p.AMSID); err != nil {
		return nil, err
	}
	return envelope("print", "ams_filament_drying", seq, map[string]any{
		"ams_id": *p.AMSID, "mode": 0, "filament": "", "temp": 0, "duration": 0, "humidity": 0,
		"rotate_tray": false, "cooling_temp": 0, "close_power_conflict": false,
	}), nil
}

func buildAMSRFIDRead(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[amsSlotParams](raw)
	if err != nil {
		return nil, err
	}
	if p.Extruder != nil {
		return nil, invalid("extruder is not accepted here")
	}
	if err := checkSlot(p.AMSID, p.SlotID, false); err != nil {
		return nil, err
	}
	return envelope("print", "ams_get_rfid", seq, map[string]any{"ams_id": *p.AMSID, "slot_id": *p.SlotID, "mode": 0}), nil
}

func buildAMSControl(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[amsControlParams](raw)
	if err != nil {
		return nil, err
	}
	if !amsOps[p.Op] {
		return nil, invalid("op must be resume, abort or done")
	}
	if err := p.hmsTarget.validate(); err != nil {
		return nil, err
	}
	body := map[string]any{"param": p.Op}
	if p.MCRemindDisable != nil {
		body["mc_remind_disable"] = *p.MCRemindDisable
	}
	return envelope("print", "ams_control", seq, body), nil
}
