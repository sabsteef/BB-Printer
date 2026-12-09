package printer

import (
	"fmt"
	"strings"
	"time"
)

// Flow dynamics (pressure advance) calibrations. Every tray reports the index of the calibration the printer uses for
// it (print.ams.ams[].tray[].cali_idx, -1 = none). The names and K values live in a table the printer only sends on
// request: extrusion_cali_get with an empty filament_id returns the whole table on a multi-extruder printer (Bambu
// Studio DeviceManager.cpp command_get_pa_calibration_tab, DevCalib.cpp ExtrusionCalibGetTableParse). Read-only.
//
// The bridge asks for the table whenever the set of tray calibrations changes (also after every reconnect) and keeps
// the answer under the top-level state key "pa_cali", apart from "print": the reply is a print message whose other
// fields (nozzle_diameter, ...) must not overwrite the live report.

// ActionCaliTable asks the printer for its calibration table. Not public: only the bridge sends it.
const ActionCaliTable = "cali_table"

const (
	caliStateKey = "pa_cali"
	// caliAskGap throttles the request; a change inside the gap is picked up by a later report.
	caliAskGap = 5 * time.Second
	// maxCaliRows and maxCaliText bound what a reply can put into the state.
	maxCaliRows = 256
	maxCaliText = 64
)

var caliSpecs = map[string]Spec{
	ActionCaliTable: {Build: fixed("print", "extrusion_cali_get", map[string]any{"filament_id": ""})},
}

// caliTextFields and caliNumberFields are the row fields kept from a reply (DevCalib.cpp from_json PACalibResult).
// nozzle_sn (a hardware serial) is left out on purpose.
var (
	caliTextFields   = []string{"name", "filament_id", "setting_id", "nozzle_id"}
	caliNumberFields = []string{"cali_idx", "k_value", "n_coef", "extruder_id", "nozzle_diameter", "ams_id", "slot_id", "tray_id", "nozzle_pos", "confidence"}
)

// isCaliReply reports whether a report is the answer to extrusion_cali_get.
func isCaliReply(report map[string]any) bool {
	cmd, _ := printSection(report)["command"].(string)
	return cmd == "extrusion_cali_get"
}

// caliTable turns a reply into the bounded value stored under caliStateKey; ok is false for a failed request or a
// reply without a table, which keeps the previous table.
func caliTable(report map[string]any, at time.Time) (map[string]any, bool) {
	p := printSection(report)
	if result, _ := p["result"].(string); strings.EqualFold(result, "fail") {
		return nil, false
	}
	list, ok := p["filaments"].([]any)
	if !ok {
		return nil, false
	}
	rows := make([]any, 0, min(len(list), maxCaliRows))
	for _, item := range list {
		if len(rows) == maxCaliRows {
			break
		}
		if row := caliRow(asMap(item)); row != nil {
			rows = append(rows, row)
		}
	}
	return map[string]any{"filaments": rows, "received_at": at.UTC().Format(time.RFC3339)}, true
}

func caliRow(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	row := map[string]any{}
	for _, k := range caliTextFields {
		if s, ok := src[k].(string); ok {
			row[k] = truncate(s, maxCaliText)
		}
	}
	for _, k := range caliNumberFields {
		switch v := src[k].(type) {
		case float64:
			row[k] = v
		case string:
			row[k] = truncate(v, maxCaliText) // the printer sends some numbers as text ("0.020", "0.4")
		}
	}
	if _, ok := row["cali_idx"]; !ok {
		return nil
	}
	return row
}

func asSlice(v any) []any { l, _ := v.([]any); return l }

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// caliSignature lists every tray's filament and calibration index; a change means the table may have changed.
func caliSignature(state map[string]any) string {
	var b strings.Builder
	p := printSection(state)
	for _, unit := range asSlice(asMap(p["ams"])["ams"]) {
		u := asMap(unit)
		for _, tray := range asSlice(u["tray"]) {
			t := asMap(tray)
			fmt.Fprintf(&b, "%v/%v:%v:%v;", u["id"], t["id"], t["tray_info_idx"], t["cali_idx"])
		}
	}
	external := append(asSlice(p["vir_slot"]), asSlice(p["vt_tray"])...)
	if one := asMap(p["vt_tray"]); one != nil {
		external = append(external, one) // single external spool, older reports
	}
	for _, tray := range external {
		t := asMap(tray)
		fmt.Fprintf(&b, "ext%v:%v:%v;", t["id"], t["tray_info_idx"], t["cali_idx"])
	}
	return b.String()
}

// noteCalibrations asks for the calibration table when the trays' calibrations changed since the last request.
func (c *Client) noteCalibrations() {
	snap := c.store.Snapshot()
	if !snap.Baseline {
		return // wait for the full report after a (re)connect
	}
	sig := caliSignature(snap.State)
	now := c.now()
	c.mu.Lock()
	ask := sig != c.caliSig && now.Sub(c.caliAskedAt) >= caliAskGap
	if ask {
		c.caliSig, c.caliAskedAt = sig, now
	}
	c.mu.Unlock()
	if !ask {
		return
	}
	c.spawn(func() {
		if err := c.Send(Request{Action: ActionCaliTable}); err != nil {
			c.log.Warn("calibration table request failed", "err", err)
			c.mu.Lock()
			c.caliSig = "" // ask again on a later report
			c.mu.Unlock()
		}
	})
}

// forgetCalibrations makes the next full report ask for the table again (after a reconnect).
func (c *Client) forgetCalibrations() {
	c.mu.Lock()
	c.caliSig, c.caliAskedAt = "", time.Time{}
	c.mu.Unlock()
}
