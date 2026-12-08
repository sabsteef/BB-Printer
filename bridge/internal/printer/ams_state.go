package printer

import (
	"strconv"

	"bbprinter/internal/hms"
)

// --- Report access and preconditions -------------------------------------------------------

func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

func asList(v any) []any { l, _ := v.([]any); return l }

// asInt reads a JSON number or numeric string.
func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case string:
		i, err := strconv.Atoi(n)
		return i, err == nil
	}
	return 0, false
}

func printSection(state map[string]any) map[string]any { return asMap(state["print"]) }

func gcodeState(state map[string]any) string {
	s, _ := printSection(state)["gcode_state"].(string)
	return s
}

func isIdleState(s string) bool { return s == "IDLE" || s == "FINISH" || s == "FAILED" }

// amsErrorModules are the HMS module ids (first two hex digits of the ecode, attr>>24 or print_error>>24) of the
// AMS families: 0x07, 0x12, 0x18.
var amsErrorModules = map[string]bool{"07": true, "12": true, "18": true}

// activeMessages lists the print_error and hms[] entries of the report.
func activeMessages(state map[string]any) []hms.Message {
	return hms.FromReport(state, func(hms.Kind, string) string { return "" })
}

func isAMSModule(m hms.Message) bool { return len(m.Code) >= 2 && amsErrorModules[m.Code[:2]] }

func isSerious(m hms.Message) bool {
	return m.Severity == hms.SeveritySerious || m.Severity == hms.SeverityFatal
}

// amsErrorActive reports an active serious or fatal message from an AMS module. A print_error or HMS entry from
// any other module, or an AMS one of common/info severity, does not count.
func amsErrorActive(state map[string]any) bool {
	for _, m := range activeMessages(state) {
		if isAMSModule(m) && isSerious(m) {
			return true
		}
	}
	return false
}

func preAMSStateKnown(state map[string]any) error {
	if gcodeState(state) == "" {
		return Precondition(ReasonStateUnknown)
	}
	return nil
}

// preAMSIdle allows an action only while the printer is idle, finished or failed.
func preAMSIdle(state map[string]any) error {
	s := gcodeState(state)
	switch {
	case s == "":
		return Precondition(ReasonStateUnknown)
	case !isIdleState(s):
		return Precondition(ReasonBusy)
	}
	return nil
}

// preAMSIdleish also allows a paused print that is waiting on an AMS error (filament change).
func preAMSIdleish(state map[string]any) error {
	if s := gcodeState(state); s == "PAUSE" && amsErrorActive(state) {
		return nil
	}
	return preAMSIdle(state)
}

func preAMSError(state map[string]any) error {
	if !amsErrorActive(state) {
		return Precondition(ReasonNoAMSError)
	}
	return nil
}

// amsUnit is a typed view of one entry of print.ams.ams[] or print.vir_slot[].
type amsUnit struct {
	typ      int // from ams[].info low nibble; 0 = unknown
	extruder int // from ams[].info bits 8-11; -1 = unknown or shared
	trays    map[int]map[string]any
	// existBits is the tray_exist_bits mask of this unit (bit n = tray n holds a spool); hasBits is false when the
	// report carries no mask for it.
	existBits uint64
	hasBits   bool
}

// trayState values of tray.state that mean "no spool" (see the protocol note, LIVE-confirm).
const trayStateEmpty = 10

// presence reports whether tray id holds a spool. known is false when the report gives no presence signal at all
// (no tray_exist_bits for the unit and no tray state); any signal that says "occupied" wins over one saying empty.
func (u amsUnit) presence(id int) (occupied, known bool) {
	if u.hasBits {
		known = true
		occupied = u.existBits&(1<<uint(id)) != 0
	}
	if st, ok := asInt(u.trays[id]["state"]); ok {
		known = true
		occupied = occupied || st != trayStateEmpty
	}
	return occupied, known
}

// parseBits reads a tray_exist_bits value: a hex string (as sent by the printer) or a JSON number.
func parseBits(v any) (uint64, bool) {
	switch b := v.(type) {
	case string:
		n, err := strconv.ParseUint(b, 16, 64)
		return n, err == nil
	case float64:
		return uint64(b), b >= 0
	}
	return 0, false
}

func parseAMSUnit(m map[string]any, globalBits any) amsUnit {
	u := amsUnit{extruder: -1, trays: map[int]map[string]any{}}
	u.existBits, u.hasBits = parseBits(m["tray_exist_bits"])
	if !u.hasBits {
		// print.ams.tray_exist_bits is one mask over AMS 0-3 (bit = unit*4+tray); HT units have no slot in it.
		if id, ok := asInt(m["id"]); ok && id >= 0 && id <= amsLastRegular {
			if g, ok := parseBits(globalBits); ok {
				u.existBits, u.hasBits = (g>>(uint(id)*4))&0xF, true
			}
		}
	}
	if info, ok := m["info"].(string); ok {
		if v, err := strconv.ParseUint(info, 16, 64); err == nil {
			u.typ = int(v & amsTypeMask)
			if e := int((v >> 8) & 0xF); e == 0 || e == 1 {
				u.extruder = e
			}
		}
	}
	for _, t := range asList(m["tray"]) {
		if tm := asMap(t); tm != nil {
			if id, ok := asInt(tm["id"]); ok {
				u.trays[id] = tm
			}
		}
	}
	return u
}

// findUnit returns the unit with the given id from the merged report.
func findUnit(state map[string]any, id int) (amsUnit, bool) {
	pr := printSection(state)
	if isExternal(id) {
		for _, v := range asList(pr["vir_slot"]) {
			vm := asMap(v)
			if n, ok := asInt(vm["id"]); ok && n == id {
				u := amsUnit{extruder: 0, trays: map[int]map[string]any{0: vm}}
				if id == ExternalSpoolLeft {
					u.extruder = 1
				}
				return u, true
			}
		}
		return amsUnit{}, false
	}
	for _, a := range asList(asMap(pr["ams"])["ams"]) {
		am := asMap(a)
		if n, ok := asInt(am["id"]); ok && n == id {
			return parseAMSUnit(am, asMap(pr["ams"])["tray_exist_bits"]), true
		}
	}
	return amsUnit{}, false
}

// trayInUse reports whether a running print currently feeds from the slot.
func trayInUse(state map[string]any, amsID, slot int) bool {
	if isIdleState(gcodeState(state)) {
		return false
	}
	pr := printSection(state)
	wantAMS, wantSlot := amsID, slot
	if isExternal(amsID) {
		wantSlot = 0
	}
	for _, e := range asList(asMap(asMap(pr["device"])["extruder"])["info"]) {
		if snow, ok := asInt(asMap(e)["snow"]); ok && decodeTrayRef(snow) == [2]int{wantAMS, wantSlot} {
			return true
		}
	}
	now, ok := asInt(asMap(pr["ams"])["tray_now"])
	return ok && decodeTrayRef(now) == [2]int{wantAMS, wantSlot}
}

// decodeTrayRef turns a snow or tray_now value into {ams id, slot}; {-1, -1} when it names no tray.
//   - above 0xFF: snow encoding ams_id<<8 | slot (0xFF00 = external 255, 0xFE00 = external 254); slot 0xFF means
//     nothing is loaded (live 2026-12-08: idle extruders report 0xFFFF and 0xFEFF);
//   - 0-15: legacy tray_now for AMS 0-3, ams*4+slot;
//   - 128-135: AMS HT unit id (single tray); 254/255: external spool, the id itself.
//
// Never read a small value as an AMS id: tray_now 1 is unit 0 slot 1, not unit 1. LIVE-confirm the H2D encoding.
func decodeTrayRef(n int) [2]int {
	switch {
	case n > 0xFF:
		ams, slot := n>>8, n&0xFF
		if slot == 0xFF {
			return [2]int{-1, -1}
		}
		if isExternal(ams) || isHT(ams) {
			slot = 0
		}
		return [2]int{ams, slot}
	case n >= 0 && n <= 15:
		return [2]int{n / 4, n % 4}
	case isHT(n), isExternal(n):
		return [2]int{n, 0}
	}
	return [2]int{-1, -1}
}
