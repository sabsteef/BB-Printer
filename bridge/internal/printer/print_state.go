package printer

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"lanbridge/internal/hms"
)

// Tray states of print.ams.ams[].tray[].state that mean a spool is loaded (protocol note, LIVE-confirm).
const (
	trayStateLoaded    = 11
	trayStateLoadedAlt = 27
)

// Tray is a typed view of one filament holder (AMS slot or external spool) in a report.
type Tray struct {
	AMSID, SlotID int
	Type          string // tray_type as reported, e.g. "PLA Matte"
	Color         string // "RRGGBBAA", upper case, "" when unknown
	Loaded        bool
	Extruder      int // 0 right, 1 left, -1 unknown or shared
}

// Trays lists every tray the report knows, AMS units first (by report order), then the external spools.
func Trays(state map[string]any) []Tray {
	pr := printSection(state)
	amsSec := asMap(pr["ams"])
	var out []Tray
	for _, a := range asList(amsSec["ams"]) {
		am := asMap(a)
		id, ok := asInt(am["id"])
		if !ok {
			continue
		}
		u := parseAMSUnit(am, amsSec["tray_exist_bits"])
		slots := make([]int, 0, len(u.trays))
		for s := range u.trays {
			slots = append(slots, s)
		}
		slices.Sort(slots)
		for _, s := range slots {
			out = append(out, makeTray(id, s, u.trays[s], u.extruder, u))
		}
	}
	for _, v := range asList(pr["vir_slot"]) {
		vm := asMap(v)
		id, ok := asInt(vm["id"])
		if !ok || !isExternal(id) {
			continue
		}
		ext := 0
		if id == ExternalSpoolLeft {
			ext = 1
		}
		out = append(out, makeTray(id, 0, vm, ext, amsUnit{}))
	}
	return out
}

func makeTray(amsID, slot int, m map[string]any, extruder int, u amsUnit) Tray {
	typ, _ := m["tray_type"].(string)
	typ = strings.TrimSpace(typ)
	color, _ := m["tray_color"].(string)
	st, hasState := asInt(m["state"])
	loaded := hasState && (st == trayStateLoaded || st == trayStateLoadedAlt)
	if !loaded && typ != "" {
		occupied, known := u.presence(slot)
		loaded = !known || occupied
	}
	return Tray{AMSID: amsID, SlotID: slot, Type: typ, Color: strings.ToUpper(color), Loaded: loaded, Extruder: extruder}
}

// NozzleDiameter reads the mounted nozzle diameter of an extruder from print.device.nozzle.info[].
// LIVE: the field names are taken from community reports; ok is false when the report lacks them.
func NozzleDiameter(state map[string]any, extruder int) (float64, bool) {
	for _, n := range asList(asMap(asMap(printSection(state)["device"])["nozzle"])["info"]) {
		nm := asMap(n)
		if id, ok := asInt(nm["id"]); !ok || id != extruder {
			continue
		}
		switch d := nm["diameter"].(type) {
		case float64:
			return d, d > 0
		case string:
			f, err := strconv.ParseFloat(d, 64)
			return f, err == nil && f > 0
		}
	}
	return 0, false
}

// StateReason says why the snapshot cannot back a control decision: "not_connected", "state_stale", or "" when fine.
func StateReason(snap Snapshot, now time.Time) string {
	switch {
	case !snap.Connected:
		return "not_connected"
	case !snap.Baseline || snap.UpdatedAt.IsZero() || now.Sub(snap.UpdatedAt) > maxStateAge:
		return ReasonStale
	}
	return ""
}

// ReasonPrintError is the reason when the printer still shows an unresolved error.
const ReasonPrintError = "print_error_active"

// hmsBlocks reports an active HMS or print_error message that is serious, fatal or of unknown severity. Not strict
// skips the HMS codes nobody can read (hms.Textless) and those the user muted (hms.Muted).
func hmsBlocks(state map[string]any, strict bool) bool {
	for _, m := range activeMessages(state) {
		if !strict && m.Kind == hms.KindHMS && (hms.Textless(m.Code) || hms.Muted(m.Code)) {
			continue
		}
		if isSerious(m) || m.Severity == hms.SeverityUnknown {
			return true
		}
	}
	return false
}

// ReasonHMSError is the reason when an HMS message blocks a print start.
const ReasonHMSError = "hms_error_active"

// CheckPrintable allows a print start only while the printer is idle, finished or failed and shows no error.
func CheckPrintable(state map[string]any) error {
	if err := preAMSIdle(state); err != nil {
		return err
	}
	if n, ok := asInt(printSection(state)["print_error"]); ok && n != 0 {
		return Precondition(ReasonPrintError)
	}
	if hmsBlocks(state, false) {
		return Precondition(ReasonHMSError)
	}
	return nil
}
