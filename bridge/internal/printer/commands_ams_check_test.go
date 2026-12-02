package printer

import (
	"errors"
	"strconv"
	"testing"
)

func dryReq(t *testing.T, ams int, filament string, temp int) Request {
	return Request{Action: ActionAMSDryStart, Params: rawParams(t, map[string]any{
		"ams_id": ams, "filament": filament, "temp_c": temp, "hours": 6})}
}

// unitWith returns an idle report with one AMS unit holding the given trays. The tray list is padded with empty
// trays to the complete size of the unit type (4 for AMS 2 Pro, 1 for AMS HT) and tray_exist_bits marks which
// trays hold a spool (any tray with a type).
func unitWith(id string, info string, types ...string) map[string]any {
	n := len(types)
	switch info[len(info)-1] {
	case '3':
		n = max(n, 4)
	case '4':
		n = max(n, 1)
	}
	trays := []any{}
	bits := 0
	for i := range n {
		typ := ""
		if i < len(types) {
			typ = types[i]
		}
		if typ != "" {
			bits |= 1 << i
		}
		trays = append(trays, map[string]any{"id": strconv.Itoa(i), "tray_type": typ})
	}
	return h2dState("IDLE", func(pr map[string]any) {
		pr["ams"].(map[string]any)["ams"] = []any{map[string]any{
			"id": id, "info": info, "tray_exist_bits": strconv.FormatInt(int64(bits), 16), "tray": trays}}
	})
}

func TestDryStartChecksLoadedMaterials(t *testing.T) {
	// AMS 2 Pro (id 2) with PLA + PETG: the lowest loaded cap (PLA 55) governs.
	mixed := unitWith("2", "0003", "PLA", "PETG")
	if err := checkReq(mixed, dryReq(t, 2, "PLA", 55)); err != nil {
		t.Errorf("PLA at 55 on PLA+PETG: %v", err)
	}
	mustReason(t, checkReq(mixed, dryReq(t, 2, "PETG", 60)), ReasonDryTempLoaded)

	pla := unitWith("2", "0003", "PLA")
	mustReason(t, checkReq(pla, dryReq(t, 2, "ABS", 50)), ReasonDryMaterialMismatch)
	if err := checkReq(pla, dryReq(t, 2, "PLA", 50)); err != nil {
		t.Errorf("matching material: %v", err)
	}
	// a cooler recipe is compatible with a hotter loaded material
	petg := unitWith("2", "0003", "PETG")
	if err := checkReq(petg, dryReq(t, 2, "PLA", 50)); err != nil {
		t.Errorf("PLA recipe on PETG tray is cooler than its cap: %v", err)
	}
	// sub-brand strings use the family
	if err := checkReq(unitWith("2", "0003", "PLA Matte"), dryReq(t, 2, "PLA", 50)); err != nil {
		t.Errorf("PLA Matte family: %v", err)
	}
	mustReason(t, checkReq(unitWith("2", "0003", "WOOD"), dryReq(t, 2, "PLA", 50)), ReasonDryMaterialUnknown)
	if err := checkReq(unitWith("2", "0003", "", ""), dryReq(t, 2, "ABS", 70)); err == nil {
		// ABS 70 on an AMS 2 Pro exceeds the unit cap of 65
		t.Error("unit cap must still apply to an empty unit")
	}
}

func TestDryStartUnitCaps(t *testing.T) {
	ht := unitWith("128", "0004", "PA-CF")
	if err := checkReq(ht, dryReq(t, 128, "PA-CF", 85)); err != nil {
		t.Errorf("HT at 85: %v", err)
	}
	pro := unitWith("2", "0003", "PA-CF")
	mustReason(t, checkReq(pro, dryReq(t, 2, "PA-CF", 66)), ReasonDryTempUnit)
	if err := checkReq(pro, dryReq(t, 2, "PA-CF", 65)); err != nil {
		t.Errorf("AMS 2 Pro at 65: %v", err)
	}
	mustReason(t, checkReq(unitWith("0", "0001", "PLA"), dryReq(t, 0, "PLA", 50)), ReasonNotDryer)
	mustReason(t, checkReq(ht, dryReq(t, 129, "PLA", 50)), ReasonUnitUnknown)
	// Check re-validates params itself, it does not rely on Build having run
	if err := checkReq(ht, dryReq(t, 128, "WOOD", 50)); !errors.Is(err, ErrInvalidAction) {
		t.Errorf("unknown filament: %v", err)
	}
	if err := checkReq(ht, dryReq(t, 128, "PLA", 56)); !errors.Is(err, ErrInvalidAction) {
		t.Errorf("PLA material cap: %v", err)
	}
}

func slotReq(t *testing.T, typ string, ams, slot, lo, hi int) Request {
	return Request{Action: ActionAMSSlotSet, Params: rawParams(t, map[string]any{
		"ams_id": ams, "slot_id": slot, "tray_type": typ, "color": "FFFFFFFF", "temp_min": lo, "temp_max": hi, "info_idx": "GFX01"})}
}

func TestSlotSetMaterialTempCaps(t *testing.T) {
	st := h2dState("IDLE", nil)
	for typ, cap := range slotTempMax {
		if cap > nozzleTempMax {
			t.Errorf("%s cap %d above the global %d", typ, cap, nozzleTempMax)
		}
		if _, ok := trayTypes[typ]; !ok {
			t.Errorf("%s in cap table but not in the tray allow-list", typ)
		}
	}
	for typ := range trayTypes {
		if _, ok := slotTempMax[typ]; !ok {
			t.Errorf("%s allowed but has no temperature cap", typ)
		}
	}
	if err := checkReq(st, slotReq(t, "PLA", 0, 0, 190, slotTempMax["PLA"])); err != nil {
		t.Errorf("PLA at its cap: %v", err)
	}
	if err := checkReq(st, slotReq(t, "PLA", 0, 0, 200, slotTempMax["PLA"]+1)); !errors.Is(err, ErrInvalidAction) {
		t.Errorf("PLA above cap: %v", err)
	}
	if err := checkReq(st, slotReq(t, "PA-CF", 0, 0, 250, 300)); err != nil {
		t.Errorf("PA-CF at 300: %v", err)
	}
	if err := checkReq(st, slotReq(t, "pla", 0, 0, 240, 290)); !errors.Is(err, ErrInvalidAction) {
		t.Errorf("lower-case type must use the same cap: %v", err)
	}
}

func TestSlotSetRefusedOnTrayInUseWhilePrinting(t *testing.T) {
	st := h2dState("RUNNING", func(pr map[string]any) {
		pr["device"] = map[string]any{"extruder": map[string]any{"info": []any{map[string]any{"id": float64(1), "snow": float64(1<<8 | 0)}}}}
	})
	mustReason(t, checkReq(st, slotReq(t, "PETG", 1, 0, 230, 250)), ReasonTrayInUse)
	if err := checkReq(st, slotReq(t, "PETG", 0, 0, 230, 250)); err != nil {
		t.Errorf("unused tray: %v", err)
	}
}

func TestLoadRejectsTPUFromAnyAMSSlot(t *testing.T) {
	st := h2dState("IDLE", func(pr map[string]any) {
		am := pr["ams"].(map[string]any)["ams"].([]any)
		am[2].(map[string]any)["tray"] = []any{map[string]any{"id": "0", "tray_type": "TPU 95A"}}
	})
	mustReason(t, checkReq(st, Request{Action: ActionAMSLoad, Params: rawParams(t, map[string]any{"ams_id": 128, "slot_id": 0})}), ReasonMaterialPlace)
	mustReason(t, checkReq(st, Request{Action: ActionAMSLoad, Params: rawParams(t, map[string]any{"ams_id": 0, "slot_id": 1})}), ReasonSlotEmpty)
	mustReason(t, checkReq(st, Request{Action: ActionAMSLoad, Params: rawParams(t, map[string]any{"ams_id": 3, "slot_id": 0})}), ReasonUnitUnknown)
}

func TestAMSErrorActiveOnlyCountsSeriousAMSModules(t *testing.T) {
	cases := []struct {
		name string
		mut  func(pr map[string]any)
		want bool
	}{
		{"none", func(pr map[string]any) {}, false},
		{"non-AMS print_error 0502C03D", func(pr map[string]any) { pr["print_error"] = float64(0x0502C03D) }, false},
		{"AMS print_error 07008011", func(pr map[string]any) { pr["print_error"] = float64(0x07008011) }, true},
		{"AMS HMS serious", func(pr map[string]any) {
			pr["hms"] = []any{map[string]any{"attr": float64(0x07002000), "code": float64(0x00020001)}}
		}, true},
		{"AMS HMS fatal", func(pr map[string]any) {
			pr["hms"] = []any{map[string]any{"attr": float64(0x12002000), "code": float64(0x00010001)}}
		}, true},
		{"AMS HMS common is ignored", func(pr map[string]any) {
			pr["hms"] = []any{map[string]any{"attr": float64(0x07002000), "code": float64(0x00030001)}}
		}, false},
		{"AMS HMS info is ignored", func(pr map[string]any) {
			pr["hms"] = []any{map[string]any{"attr": float64(0x18002000), "code": float64(0x00040001)}}
		}, false},
		{"non-AMS HMS fatal", func(pr map[string]any) {
			pr["hms"] = []any{map[string]any{"attr": float64(0x05000300), "code": float64(0x00010070)}}
		}, false},
	}
	for _, c := range cases {
		if got := amsErrorActive(h2dState("PAUSE", c.mut)); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestOnlyOneAMSControlSpec(t *testing.T) {
	if _, ok := Lookup("hms_ams_control"); ok {
		t.Fatal("hms_ams_control must be removed in favour of ams_control")
	}
	if len(amsOps) != 3 || !amsOps["resume"] || !amsOps["done"] || !amsOps["abort"] {
		t.Fatalf("ams_control ops: %v", amsOps)
	}
}
