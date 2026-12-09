package printer

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

const caliFullReport = `{"print":{"command":"push_status","msg":0,"nozzle_diameter":"0.4","ams":{"ams":[{"id":"0","tray":[` +
	`{"id":"0","tray_info_idx":"GFG03","cali_idx":13},{"id":"1","tray_info_idx":"GFG96","cali_idx":-1}]}]}}}`

func syncClient(t *testing.T) (*Client, *fakePublisher, *time.Time) {
	t.Helper()
	c, pub, now := newTestClient(io.Discard)
	c.spawn = func(f func()) { f() }
	return c, pub, now
}

func caliRequests(pub *fakePublisher) int {
	n := 0
	for _, p := range pub.payloads {
		if strings.Contains(string(p), `"extrusion_cali_get"`) {
			n++
		}
	}
	return n
}

func TestCalibrationTableIsRequestedOnceTheTraysAreKnown(t *testing.T) {
	c, pub, now := syncClient(t)
	if err := c.HandleReport([]byte(`{"print":{"nozzle_temper":20}}`)); err != nil {
		t.Fatal(err)
	}
	if caliRequests(pub) != 0 {
		t.Fatal("asked before the full report")
	}
	if err := c.HandleReport([]byte(caliFullReport)); err != nil {
		t.Fatal(err)
	}
	if caliRequests(pub) != 1 {
		t.Fatalf("want 1 request, got %d", caliRequests(pub))
	}
	var body map[string]map[string]any
	if err := json.Unmarshal(pub.payloads[len(pub.payloads)-1], &body); err != nil {
		t.Fatal(err)
	}
	if body["print"]["filament_id"] != "" || body["print"]["sequence_id"] == nil {
		t.Fatalf("request body: %v", body)
	}

	// Same calibrations: no new request.
	*now = now.Add(time.Minute)
	_ = c.HandleReport([]byte(caliFullReport))
	if caliRequests(pub) != 1 {
		t.Fatal("asked again without a change")
	}
	// A tray got another calibration: ask again.
	_ = c.HandleReport([]byte(`{"print":{"ams":{"ams":[{"id":"0","tray":[{"id":"1","cali_idx":4}]}]}}}`))
	if caliRequests(pub) != 2 {
		t.Fatalf("want 2 requests, got %d", caliRequests(pub))
	}
	// A reconnect asks again on the next full report.
	c.forgetCalibrations()
	*now = now.Add(time.Minute)
	_ = c.HandleReport([]byte(caliFullReport))
	if caliRequests(pub) != 3 {
		t.Fatalf("want 3 requests, got %d", caliRequests(pub))
	}
}

func TestCalibrationRequestsAreThrottled(t *testing.T) {
	c, pub, now := syncClient(t)
	_ = c.HandleReport([]byte(caliFullReport))
	_ = c.HandleReport([]byte(`{"print":{"ams":{"ams":[{"id":"0","tray":[{"id":"1","cali_idx":4}]}]}}}`))
	if caliRequests(pub) != 1 {
		t.Fatalf("throttle: %d requests", caliRequests(pub))
	}
	*now = now.Add(caliAskGap)
	_ = c.HandleReport([]byte(`{"print":{"nozzle_temper":21}}`))
	if caliRequests(pub) != 2 {
		t.Fatal("the change inside the gap must be picked up later")
	}
}

func TestCalibrationReplyIsStoredApartFromTheReport(t *testing.T) {
	c, _, now := syncClient(t)
	_ = c.HandleReport([]byte(caliFullReport))
	before := c.store.Snapshot().UpdatedAt
	*now = now.Add(time.Minute)
	reply := `{"print":{"command":"extrusion_cali_get","sequence_id":"7","nozzle_diameter":"","result":"success","filaments":[` +
		`{"cali_idx":13,"name":"PETG Matte wit","k_value":"0.024","n_coef":"1.4","filament_id":"GFG03","setting_id":"GFSG03","extruder_id":1,"nozzle_diameter":"0.4","nozzle_id":"HS00-0.4","secret":"x"},` +
		`{"name":"no index"},` +
		`{"cali_idx":2,"name":"` + strings.Repeat("n", 200) + `","k_value":0.03}]}}`
	if err := c.HandleReport([]byte(reply)); err != nil {
		t.Fatal(err)
	}
	snap := c.store.Snapshot()
	if snap.UpdatedAt != before {
		t.Fatal("a calibration reply must not count as a fresh report")
	}
	if got := printSection(snap.State)["nozzle_diameter"]; got != "0.4" {
		t.Fatalf("reply overwrote the report: nozzle_diameter %v", got)
	}
	rows := asSlice(asMap(snap.State[caliStateKey])["filaments"])
	if len(rows) != 2 {
		t.Fatalf("want 2 rows, got %d: %v", len(rows), rows)
	}
	first := asMap(rows[0])
	if first["name"] != "PETG Matte wit" || first["k_value"] != "0.024" || first["cali_idx"] != float64(13) || first["extruder_id"] != float64(1) {
		t.Fatalf("row: %v", first)
	}
	if _, ok := first["secret"]; ok {
		t.Fatal("unknown field kept")
	}
	if len(asMap(rows[1])["name"].(string)) != maxCaliText {
		t.Fatal("name not bounded")
	}

	// A failed request keeps the table.
	_ = c.HandleReport([]byte(`{"print":{"command":"extrusion_cali_get","result":"fail","reason":"busy"}}`))
	if len(asSlice(asMap(c.store.Snapshot().State[caliStateKey])["filaments"])) != 2 {
		t.Fatal("failed reply dropped the table")
	}
}

func TestCalibrationTableIsBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"print":{"command":"extrusion_cali_get","filaments":[`)
	for i := range maxCaliRows + 10 {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"cali_idx":1}`)
	}
	b.WriteString(`]}}`)
	var report map[string]any
	if err := json.Unmarshal([]byte(b.String()), &report); err != nil {
		t.Fatal(err)
	}
	table, ok := caliTable(report, time.Unix(0, 0))
	if !ok || len(asSlice(table["filaments"])) != maxCaliRows {
		t.Fatalf("rows: %d", len(asSlice(table["filaments"])))
	}
}

func TestCalibrationActionIsNotPublic(t *testing.T) {
	spec, ok := Lookup(ActionCaliTable)
	if !ok || spec.Public {
		t.Fatal("cali_table must exist and stay internal")
	}
}

func TestReportCannotFillTheCalibrationTable(t *testing.T) {
	c, _, _ := syncClient(t)
	_ = c.HandleReport([]byte(`{"print":{"nozzle_temper":20},"pa_cali":{"filaments":[{"cali_idx":1,"name":"fake"}]}}`))
	if _, ok := c.store.Snapshot().State[caliStateKey]; ok {
		t.Fatal("an ordinary report filled pa_cali")
	}
}

func TestCalibrationSignatureCoversExternalSpools(t *testing.T) {
	base := caliSignature(map[string]any{"print": map[string]any{}})
	for name, p := range map[string]map[string]any{
		"vir_slot": {"vir_slot": []any{map[string]any{"id": "255", "tray_info_idx": "GFL99", "cali_idx": 3.0}}},
		"vt_tray":  {"vt_tray": map[string]any{"id": "254", "tray_info_idx": "GFL99", "cali_idx": 3.0}},
	} {
		if caliSignature(map[string]any{"print": p}) == base {
			t.Errorf("%s change not in the signature", name)
		}
	}
}
