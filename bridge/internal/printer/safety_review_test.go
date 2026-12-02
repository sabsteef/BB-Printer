package printer

import (
	"io"
	"testing"
	"time"
)

// rawUnitState is an idle report with exactly one AMS unit, given as raw JSON-like data.
func rawUnitState(unit map[string]any, mut func(am map[string]any)) map[string]any {
	return h2dState("IDLE", func(pr map[string]any) {
		am := pr["ams"].(map[string]any)
		am["ams"] = []any{unit}
		if mut != nil {
			mut(am)
		}
	})
}

func fourTrays(types ...string) []any {
	out := []any{}
	for i := range 4 {
		typ := ""
		if i < len(types) {
			typ = types[i]
		}
		out = append(out, map[string]any{"id": float64(i), "tray_type": typ})
	}
	return out
}

func TestDryStartRefusesOccupiedTrayWithUnknownType(t *testing.T) {
	// third-party spool: tray_exist_bits says tray 1 is occupied but tray_type is empty
	bits := rawUnitState(map[string]any{"id": "2", "info": "0003", "tray_exist_bits": "3", "tray": fourTrays("PLA", "")}, nil)
	mustReason(t, checkReq(bits, dryReq(t, 2, "PLA", 50)), ReasonDryMaterialUnknown)

	// the per-tray state alone (11 = loaded) also counts as occupied
	trays := fourTrays("PLA")
	for _, tr := range trays {
		tr.(map[string]any)["state"] = float64(trayStateEmpty)
	}
	trays[2].(map[string]any)["state"] = float64(11)
	byState := rawUnitState(map[string]any{"id": "2", "info": "0003", "tray": trays}, nil)
	mustReason(t, checkReq(byState, dryReq(t, 2, "PLA", 50)), ReasonDryMaterialUnknown)

	// the global mask of print.ams applies to units 0-3
	global := rawUnitState(map[string]any{"id": "2", "info": "0003", "tray": fourTrays("PLA")},
		func(am map[string]any) { am["tray_exist_bits"] = "900" }) // bit 8 + bit 11 = tray 0 and 3 of unit 2
	mustReason(t, checkReq(global, dryReq(t, 2, "PLA", 50)), ReasonDryMaterialUnknown)

	// HT with an occupied tray of unknown type
	ht := rawUnitState(map[string]any{"id": "128", "info": "0004", "tray_exist_bits": "1", "tray": fourTrays("")[:1]}, nil)
	mustReason(t, checkReq(ht, dryReq(t, 128, "PLA", 50)), ReasonDryMaterialUnknown)

	// all trays known empty: drying is allowed
	empty := rawUnitState(map[string]any{"id": "2", "info": "0003", "tray_exist_bits": "0", "tray": fourTrays()}, nil)
	if err := checkReq(empty, dryReq(t, 2, "PLA", 50)); err != nil {
		t.Errorf("known-empty unit: %v", err)
	}
}

func TestDryStartRefusesIncompleteState(t *testing.T) {
	cases := map[string]map[string]any{
		"no tray key":     {"id": "2", "info": "0003", "tray_exist_bits": "0"},
		"tray not a list": {"id": "2", "info": "0003", "tray_exist_bits": "0", "tray": "x"},
		"only two trays":  {"id": "2", "info": "0003", "tray_exist_bits": "3", "tray": fourTrays("PLA", "PLA")[:2]},
		"gap in the tray ids": {"id": "2", "info": "0003", "tray_exist_bits": "f", "tray": []any{
			map[string]any{"id": "0", "tray_type": "PLA"}, map[string]any{"id": "1", "tray_type": "PLA"},
			map[string]any{"id": "2", "tray_type": "PLA"}, map[string]any{"id": "7", "tray_type": "PLA"}}},
		"HT without trays": {"id": "128", "info": "0004", "tray_exist_bits": "0"},
		// empty type, no tray_exist_bits and no tray state: presence is unknown
		"no presence signal": {"id": "2", "info": "0003", "tray": fourTrays("PLA")},
	}
	for name, unit := range cases {
		id := 2
		if unit["id"] == "128" {
			id = 128
		}
		mustReason(t, checkReq(rawUnitState(unit, nil), dryReq(t, id, "PLA", 50)), ReasonStateIncomplete)
		t.Log("ok:", name)
	}
}

func TestDryStartUnitTypeMustMatchIDRange(t *testing.T) {
	mk := func(id, info string, n int) map[string]any {
		trays := fourTrays()[:n]
		return rawUnitState(map[string]any{"id": id, "info": info, "tray_exist_bits": "0", "tray": trays}, nil)
	}
	// id 0-3 reporting the HT type, id 128-135 reporting a regular type, unknown type
	mustReason(t, checkReq(mk("2", "0004", 1), dryReq(t, 2, "PLA", 50)), ReasonUnitTypeMismatch)
	mustReason(t, checkReq(mk("128", "0003", 4), dryReq(t, 128, "PLA", 50)), ReasonUnitTypeMismatch)
	mustReason(t, checkReq(mk("130", "0001", 4), dryReq(t, 130, "PLA", 50)), ReasonUnitTypeMismatch)
	mustReason(t, checkReq(mk("2", "0000", 4), dryReq(t, 2, "PLA", 50)), ReasonUnitTypeMismatch)
	// matching pairs pass
	if err := checkReq(mk("2", "0003", 4), dryReq(t, 2, "PLA", 50)); err != nil {
		t.Errorf("AMS 2 Pro on id 2: %v", err)
	}
	if err := checkReq(mk("129", "0004", 1), dryReq(t, 129, "PLA", 50)); err != nil {
		t.Errorf("HT on id 129: %v", err)
	}
}

func TestDryStartLowercaseFilamentAndLoadedType(t *testing.T) {
	st := unitWith("2", "0003", "pla", "petg")
	if err := checkReq(st, dryReq(t, 2, "pla", 50)); err != nil {
		t.Errorf("lowercase requested and loaded: %v", err)
	}
	mustReason(t, checkReq(st, dryReq(t, 2, "petg", 60)), ReasonDryTempLoaded)
	mustReason(t, checkReq(unitWith("2", "0003", "pla"), dryReq(t, 2, "abs", 50)), ReasonDryMaterialMismatch)
}

func TestDeltaWithPartialUnitsKeepsTrays(t *testing.T) {
	store := NewStore()
	now := time.Unix(1000, 0)
	store.ApplyReport(h2dState("IDLE", func(pr map[string]any) {
		pr["ams"].(map[string]any)["ams"] = []any{
			map[string]any{"id": "2", "info": "0003", "tray_exist_bits": "9", "tray": fourTrays("PLA", "", "", "PETG")},
			map[string]any{"id": "128", "info": "0004", "tray_exist_bits": "1", "tray": fourTrays("PLA")[:1]},
		}
	}), now)

	// delta lists the unit without trays: trays must survive
	store.ApplyReport(map[string]any{"print": map[string]any{"ams": map[string]any{
		"ams": []any{map[string]any{"id": "2", "info": "0003"}}}}}, now)
	st := store.Snapshot().State
	u, ok := findUnit(st, 2)
	if !ok || len(u.trays) != 4 || u.trays[3]["tray_type"] != "PETG" {
		t.Fatalf("delta erased trays: %+v", u.trays)
	}
	if err := checkReq(st, dryReq(t, 2, "PLA", 50)); err != nil {
		t.Errorf("unit with merged trays: %v", err)
	}

	// delta with one changed tray updates that tray only, and keeps other units
	store.ApplyReport(map[string]any{"print": map[string]any{"ams": map[string]any{
		"ams": []any{map[string]any{"id": "2", "tray": []any{map[string]any{"id": "0", "tray_type": "ABS"}}}}}}}, now)
	u, _ = findUnit(store.Snapshot().State, 2)
	if u.trays[0]["tray_type"] != "ABS" || u.trays[3]["tray_type"] != "PETG" || u.typ != amsTypeN3F {
		t.Fatalf("tray merge by id failed: %+v typ %d", u.trays, u.typ)
	}
	if _, ok := findUnit(store.Snapshot().State, 128); !ok {
		t.Error("units absent from the delta must be kept")
	}
	// a full report is authoritative and replaces the unit list
	store.ApplyReport(rawUnitState(map[string]any{"id": "0", "info": "0001", "tray": fourTrays("PLA")}, nil), now)
	if _, ok := findUnit(store.Snapshot().State, 2); ok {
		t.Error("a full report must drop units it no longer lists")
	}
}

func TestIsFullReport(t *testing.T) {
	if !isFullReport(h2dState("IDLE", nil)) {
		t.Error("report with state, ams and vir_slot is full")
	}
	if !isFullReport(map[string]any{"print": map[string]any{"msg": float64(0)}}) {
		t.Error("msg 0 is full")
	}
	for _, r := range []map[string]any{
		{}, {"print": map[string]any{"gcode_state": "IDLE"}},
		{"print": map[string]any{"msg": float64(1), "ams": map[string]any{"ams": []any{}}}},
	} {
		if isFullReport(r) {
			t.Errorf("delta treated as full: %v", r)
		}
	}
}

func TestDryStopNeverBlocked(t *testing.T) {
	stop := Request{Action: ActionAMSDryStop, Params: rawParams(t, map[string]any{"ams_id": 128})}

	c, pub, now := newTestClient(io.Discard) // offline, no report at all
	if err := c.Send(stop); err != nil {
		t.Fatalf("offline: %v", err)
	}
	c.store.SetConnected(true)
	c.store.ApplyReport(dryState(), *now)
	*now = now.Add(10 * maxStateAge) // stale
	if err := c.Send(stop); err != nil {
		t.Fatalf("stale: %v", err)
	}
	c.store.ClearBaseline() // reconnect without a full report
	if err := c.Send(stop); err != nil {
		t.Fatalf("no baseline: %v", err)
	}
	// even while printing
	c.store.ApplyReport(h2dState("RUNNING", nil), *now)
	if err := c.Send(stop); err != nil {
		t.Fatalf("running: %v", err)
	}
	if len(pub.payloads) != 4 {
		t.Fatalf("published %d, want 4", len(pub.payloads))
	}
	// Build still validates the id
	for _, bad := range []string{`{"ams_id":5}`, `{}`, `{"ams_id":2,"x":1}`} {
		if err := c.Send(Request{Action: ActionAMSDryStop, Params: []byte(bad)}); err == nil {
			t.Errorf("params %s must be rejected by Build", bad)
		}
	}
	if len(pub.payloads) != 4 {
		t.Fatal("invalid dry stop must not publish")
	}
}

func TestPublicResumeNeedsPausedFreshState(t *testing.T) {
	spec, _ := Lookup(ActionResume)
	if spec.Safety || spec.Pre == nil {
		t.Fatalf("resume must be gated: safety=%v pre=%v", spec.Safety, spec.Pre != nil)
	}
	for _, gs := range []string{"RUNNING", "IDLE", "FINISH", "FAILED", "PREPARE"} {
		c, pub, _ := freshClient(t, h2dState(gs, nil))
		mustReason(t, c.Send(Request{Action: ActionResume}), ReasonNotPaused)
		if len(pub.payloads) != 0 {
			t.Errorf("%s: resume published", gs)
		}
	}
	mustReason(t, spec.Pre(map[string]any{}), ReasonStateUnknown)

	c, pub, now := freshClient(t, h2dState("PAUSE", nil))
	if err := c.Send(Request{Action: ActionResume}); err != nil || len(pub.payloads) != 1 {
		t.Fatalf("paused fresh: %v", err)
	}
	*now = now.Add(maxStateAge + time.Second)
	mustReason(t, c.Send(Request{Action: ActionResume}), ReasonStale)
	off, _, _ := newTestClient(io.Discard)
	mustReason(t, off.Send(Request{Action: ActionResume}), ReasonOffline)
}

func TestBaselineNeededAfterReconnect(t *testing.T) {
	c, _, now := freshClient(t, h2dState("IDLE", nil))
	if err := c.Send(loadReq(t)); err != nil {
		t.Fatal(err)
	}
	c.store.ClearBaseline() // what onConnect does
	// deltas keep arriving but do not restore trust
	c.store.ApplyReport(map[string]any{"print": map[string]any{"nozzle_temper": float64(20)}}, *now)
	mustReason(t, c.Send(loadReq(t)), ReasonStale)
	// the pushall response does
	c.store.ApplyReport(h2dState("IDLE", nil), *now)
	if err := c.Send(loadReq(t)); err != nil {
		t.Fatalf("after full report: %v", err)
	}
	// connection state changes keep the baseline of the current session
	c.store.SetConnected(false)
	c.store.SetConnected(true)
	if !c.store.Snapshot().Baseline {
		t.Error("SetConnected must not touch the baseline")
	}
}

func TestTrayInUseDecoding(t *testing.T) {
	printing := func(tn string, snow ...float64) map[string]any {
		return h2dState("RUNNING", func(pr map[string]any) {
			pr["ams"].(map[string]any)["tray_now"] = tn
			info := []any{}
			for i, s := range snow {
				info = append(info, map[string]any{"id": float64(i), "snow": s})
			}
			pr["device"] = map[string]any{"extruder": map[string]any{"info": info}}
		})
	}
	cases := []struct {
		name    string
		st      map[string]any
		ams, tr int
		inUse   bool
	}{
		{"tray_now 1 is unit 0 slot 1, not unit 1", printing("1", 0xFF00), 1, 0, false},
		{"tray_now 1 is unit 0 slot 1", printing("1", 0xFF00), 0, 1, true},
		{"tray_now 6 is unit 1 slot 2", printing("6", 0xFF00), 1, 2, true},
		{"tray_now 6 is not unit 1 slot 0", printing("6", 0xFF00), 1, 0, false},
		{"tray_now 3 is not unit 3", printing("3", 0xFF00), 3, 0, false},
		{"tray_now HT id", printing("128", 0xFF00), 128, 0, true},
		{"tray_now HT id is not unit 0", printing("128", 0xFF00), 0, 0, false},
		{"tray_now external right", printing("255"), 255, 0, true},
		{"tray_now external left", printing("254"), 254, 0, true},
		{"tray_now unrelated", printing("9", 0xFF00), 254, 0, false},
		{"snow unit 1 slot 2", printing("255", float64(1<<8|2)), 1, 2, true},
		{"snow unit 1 slot 2 not slot 1", printing("255", float64(1<<8|2)), 1, 1, false},
		{"snow HT", printing("", float64(128<<8)), 128, 0, true},
		{"snow external left", printing("", float64(0xFE00)), 254, 0, true},
		{"idle printer", h2dState("IDLE", nil), 0, 0, false},
	}
	for _, c := range cases {
		if got := trayInUse(c.st, c.ams, c.tr); got != c.inUse {
			t.Errorf("%s: got %v want %v", c.name, got, c.inUse)
		}
	}
}

func TestCloseDialogMustBeTheDismissedError(t *testing.T) {
	closeDlg := hmsReq(ActionHMSCloseErrDialog, map[string]any{"err": "0502c03d"})
	mk := func(gs string, pe float64) map[string]any {
		return hmsPaused(func(pr map[string]any) { pr["gcode_state"] = gs; pr["print_error"] = pe })
	}
	// still the same error: fine, and cleared: fine
	if err := checkReq(mk("FAILED", 0x0502C03D), closeDlg(t, "print_error", pErrCode)); err != nil {
		t.Errorf("same error: %v", err)
	}
	if err := checkReq(mk("FAILED", 0), closeDlg(t, "print_error", pErrCode)); err != nil {
		t.Errorf("cleared: %v", err)
	}
	// a different print_error is active now: must not be dismissed by this request
	mustReason(t, checkReq(mk("FAILED", 0x07008011), closeDlg(t, "print_error", pErrCode)), ReasonActionNotAllowed)
	// never during pause, even for the matching error
	mustReason(t, checkReq(mk("PAUSE", 0x0502C03D), closeDlg(t, "print_error", pErrCode)), ReasonBusy)
	clean := hmsReq(ActionHMSCleanPrintErr, map[string]any{"print_error": 84066365})
	mustReason(t, checkReq(mk("PAUSE", 0x0502C03D), clean(t, "print_error", pErrCode)), ReasonBusy)
}
