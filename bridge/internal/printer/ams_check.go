package printer

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
)

// The Check functions below run inside Client.Send on the same report snapshot as Pre. They re-validate their own
// params (Build runs afterwards but a Check must not rely on it).

func checkAMSLoad(state map[string]any, raw json.RawMessage) error {
	p, err := decodeParams[amsSlotParams](raw)
	if err != nil || p.AMSID == nil || p.SlotID == nil {
		return invalid("ams_id and slot_id are required")
	}
	u, ok := findUnit(state, *p.AMSID)
	if !ok {
		return Precondition(ReasonUnitUnknown)
	}
	tray, ok := u.trays[*p.SlotID]
	if !ok {
		return Precondition(ReasonSlotUnknown)
	}
	typ, _ := tray["tray_type"].(string)
	if typ == "" {
		return Precondition(ReasonSlotEmpty)
	}
	if !MaterialAllowedOn(typ, *p.AMSID) {
		return Precondition(ReasonMaterialPlace) // TPU only via the right external spool (255)
	}
	return checkExtruderTarget(state, u, p.Extruder)
}

func checkAMSRFID(state map[string]any, raw json.RawMessage) error {
	p, err := decodeParams[amsSlotParams](raw)
	if err != nil || p.AMSID == nil || p.SlotID == nil {
		return invalid("ams_id and slot_id are required")
	}
	u, ok := findUnit(state, *p.AMSID)
	if !ok {
		return Precondition(ReasonUnitUnknown)
	}
	if _, ok := u.trays[*p.SlotID]; !ok {
		return Precondition(ReasonSlotUnknown)
	}
	return nil
}

func checkAMSUnload(state map[string]any, raw json.RawMessage) error {
	p, err := decodeParams[amsUnloadParams](raw)
	if err != nil || p.AMSID == nil {
		return invalid("ams_id is required")
	}
	u, ok := findUnit(state, *p.AMSID)
	if !ok {
		return Precondition(ReasonUnitUnknown)
	}
	if err := checkExtruderTarget(state, u, p.Extruder); err != nil {
		return err
	}
	return checkLoadedFromUnit(state, u, *p.AMSID)
}

// checkAMSSlotSet refuses the tray that feeds a running print and caps the nozzle temperatures per material.
func checkAMSSlotSet(state map[string]any, raw json.RawMessage) error {
	p, err := decodeParams[amsSlotSetParams](raw)
	if err != nil || p.AMSID == nil || p.SlotID == nil || p.TempMin == nil || p.TempMax == nil {
		return invalid("ams_id, slot_id, temp_min and temp_max are required")
	}
	if _, ok := findUnit(state, *p.AMSID); !ok {
		return Precondition(ReasonUnitUnknown)
	}
	if trayInUse(state, *p.AMSID, *p.SlotID) {
		return Precondition(ReasonTrayInUse)
	}
	typ := strings.ToUpper(p.Type)
	limit, ok := slotTempMax[typ]
	if !ok {
		return invalid("tray_type is not in the allow-list")
	}
	limit = min(limit, nozzleTempMax)
	if *p.TempMax > limit || *p.TempMin > limit {
		return invalid("temperatures above the %d C limit for %s", limit, typ)
	}
	return nil
}

// checkAMSDryStart is the drying safety gate. The temperature must respect, all at once: the unit cap, the cap of
// the requested filament, and the lowest cap among the materials currently loaded in the unit. A loaded material
// that needs a lower cap than the requested filament (e.g. ABS requested, PLA loaded) is refused as a mismatch.
func checkAMSDryStart(state map[string]any, raw json.RawMessage) error {
	p, err := decodeParams[amsDryStartParams](raw)
	if err != nil || p.AMSID == nil || p.TempC == nil || p.Hours == nil {
		return invalid("ams_id, temp_c and hours are required")
	}
	if err := checkDryUnit(p.AMSID); err != nil {
		return err
	}
	typ := strings.ToUpper(p.Filament)
	reqCap, ok := dryMaterialMax[typ]
	if !ok {
		return invalid("filament is not in the allow-list")
	}
	if *p.Hours < dryHoursMin || *p.Hours > dryHoursMax {
		return invalid("hours must be %d-%d", dryHoursMin, dryHoursMax)
	}
	if *p.TempC < dryTempMin || *p.TempC > dryTempMax {
		return invalid("temp_c must be %d-%d", dryTempMin, dryTempMax)
	}
	u, ok := findUnit(state, *p.AMSID)
	if !ok {
		return Precondition(ReasonUnitUnknown)
	}
	if !unitTypeMatchesID(u.typ, *p.AMSID) {
		return Precondition(ReasonUnitTypeMismatch)
	}
	unitCap, capable := amsDryUnitMax[u.typ]
	if !capable {
		return Precondition(ReasonNotDryer)
	}
	if *p.TempC > unitCap {
		return Precondition(ReasonDryTempUnit)
	}
	if *p.TempC > reqCap {
		return invalid("temp_c above the %d C limit for %s", reqCap, typ)
	}
	loadedCap, err := loadedDryCap(u)
	if err != nil {
		return err
	}
	switch {
	case *p.TempC > loadedCap:
		return Precondition(ReasonDryTempLoaded)
	case loadedCap < reqCap:
		return Precondition(ReasonDryMaterialMismatch)
	}
	return nil
}

// unitTypeMatchesID is the sanity check between the unit id range and the reported type: ids 0-3 are AMS 1/Lite/2 Pro
// (types 1-3), ids 128-135 are AMS HT (type 4). A report that disagrees is not trusted for dryer caps.
func unitTypeMatchesID(typ, id int) bool {
	switch {
	case id >= 0 && id <= amsLastRegular:
		return typ >= 1 && typ <= amsTypeN3F
	case isHT(id):
		return typ == amsTypeN3S
	}
	return false
}

// amsTrayCount is the number of trays a complete report lists for a unit type: 4 for AMS 2 Pro, 1 for AMS HT.
var amsTrayCount = map[int]int{amsTypeN3F: 4, amsTypeN3S: 1}

// loadedDryCap returns the lowest drying cap among the materials loaded in the unit (MaxInt for an empty unit). The
// unit must report its full tray list. A tray that holds a spool but has no known type (third-party spool without
// RFID) or a type outside the drying table makes the loaded material unknown. A tray with an empty type and no
// presence signal cannot be judged, so the state counts as incomplete.
func loadedDryCap(u amsUnit) (int, error) {
	want, ok := amsTrayCount[u.typ]
	if !ok {
		return 0, Precondition(ReasonNotDryer)
	}
	for id := range want {
		if _, ok := u.trays[id]; !ok {
			return 0, Precondition(ReasonStateIncomplete)
		}
	}
	loadedCap := math.MaxInt
	ids := make([]int, 0, len(u.trays))
	for id := range u.trays {
		ids = append(ids, id)
	}
	slices.Sort(ids) // deterministic reason when several trays are problematic
	for _, id := range ids {
		tray := u.trays[id]
		loaded, _ := tray["tray_type"].(string)
		if strings.TrimSpace(loaded) == "" {
			occupied, known := u.presence(id)
			switch {
			case occupied:
				return 0, Precondition(ReasonDryMaterialUnknown)
			case !known:
				return 0, Precondition(ReasonStateIncomplete)
			}
			continue
		}
		c, known := dryMaterialMax[MaterialFamily(loaded)]
		if !known {
			return 0, Precondition(ReasonDryMaterialUnknown)
		}
		loadedCap = min(loadedCap, c)
	}
	return loadedCap, nil
}

// checkExtruderAttach rejects an explicit extruder that contradicts the unit's reported attach point.
func checkExtruderAttach(u amsUnit, extruder *int) error {
	if extruder != nil && u.extruder >= 0 && *extruder != u.extruder {
		return Precondition(ReasonExtruderMismatch)
	}
	return nil
}

// extruderInfos lists print.device.extruder.info[].
func extruderInfos(state map[string]any) []any {
	return asList(asMap(asMap(printSection(state)["device"])["extruder"])["info"])
}

// isDualExtruder is true when the report lists two extruders (H2D). Only then is extruder_id sent.
func isDualExtruder(state map[string]any) bool { return len(extruderInfos(state)) == 2 }

// checkExtruderTarget validates the extruder of a load/unload. On a dual-extruder printer the extruder is derived
// from the unit attachment: an unknown attachment is refused, a contradicting client value is refused.
func checkExtruderTarget(state map[string]any, u amsUnit, extruder *int) error {
	if isDualExtruder(state) && u.extruder < 0 {
		return Precondition(ReasonExtruderUnknown)
	}
	return checkExtruderAttach(u, extruder)
}

// checkLoadedFromUnit refuses an unload when the extruder fed by the unit does not hold filament from that unit
// (extruder snow = ams<<8 | slot). Single-extruder reports are not judged.
func checkLoadedFromUnit(state map[string]any, u amsUnit, amsID int) error {
	if !isDualExtruder(state) {
		return nil
	}
	for _, e := range extruderInfos(state) {
		em := asMap(e)
		if id, ok := asInt(em["id"]); !ok || id != u.extruder {
			continue
		}
		snow, ok := asInt(em["snow"])
		if !ok || snow == 0xFFFF {
			break
		}
		if ref := decodeTrayRef(snow); ref[0] == amsID {
			return nil
		}
		break
	}
	return Precondition(ReasonNotLoadedFrom)
}

// prepareAMSLoad and prepareAMSUnload decode the params once (strict), derive the extruder on a dual-extruder
// printer and return the canonical encoding of that typed value. Build decodes exactly these bytes.
func prepareAMSLoad(state map[string]any, raw json.RawMessage) (json.RawMessage, error) {
	p, err := decodeParams[amsSlotParams](raw)
	if err != nil {
		return nil, err
	}
	if err := deriveExtruder(state, p.AMSID, &p.Extruder); err != nil {
		return nil, err
	}
	return json.Marshal(p)
}

func prepareAMSUnload(state map[string]any, raw json.RawMessage) (json.RawMessage, error) {
	p, err := decodeParams[amsUnloadParams](raw)
	if err != nil {
		return nil, err
	}
	if err := deriveExtruder(state, p.AMSID, &p.Extruder); err != nil {
		return nil, err
	}
	return json.Marshal(p)
}

// deriveExtruder sets the extruder from the unit attachment on a dual-extruder printer. Check ran first, so the
// unit exists and any client value agrees with the attachment.
func deriveExtruder(state map[string]any, amsID *int, extruder **int) error {
	if !isDualExtruder(state) {
		return nil
	}
	if amsID == nil {
		return invalid("ams_id is required")
	}
	u, found := findUnit(state, *amsID)
	if !found {
		return Precondition(ReasonUnitUnknown)
	}
	if u.extruder < 0 {
		return Precondition(ReasonExtruderUnknown)
	}
	e := u.extruder
	*extruder = &e
	return nil
}
