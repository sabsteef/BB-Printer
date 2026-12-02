package printjob

import (
	"testing"
	"time"

	"lanbridge/internal/printer"
	"lanbridge/internal/threemf"
)

var testNow = time.Unix(1_000_000, 0)

const testSerial = "0948AB123456789"

func tray(id, typ, color string) map[string]any {
	return map[string]any{"id": id, "tray_type": typ, "tray_color": color, "state": 11}
}

func emptyTray(id string) map[string]any { return map[string]any{"id": id, "state": 10} }

// baseState: AMS 0 on the right extruder (PLA red, PETG blue, empty, empty), AMS 1 on the left (PLA green),
// external right holds TPU, external left is empty; both nozzles 0.4.
func baseState() map[string]any {
	return map[string]any{"print": map[string]any{
		"gcode_state": "IDLE",
		"ams": map[string]any{"ams": []any{
			map[string]any{"id": "0", "info": "3", "tray": []any{
				tray("0", "PLA", "FF0000FF"), tray("1", "PETG", "0000FFFF"), emptyTray("2"), emptyTray("3")}},
			map[string]any{"id": "1", "info": "103", "tray": []any{
				tray("0", "PLA Matte", "00FF00FF"), emptyTray("1"), emptyTray("2"), emptyTray("3")}},
		}},
		"vir_slot": []any{
			map[string]any{"id": "255", "tray_type": "TPU", "tray_color": "FFFFFFFF", "state": 11},
			map[string]any{"id": "254", "tray_type": "", "state": 10},
		},
		"device": map[string]any{"nozzle": map[string]any{"info": []any{
			map[string]any{"id": 0, "diameter": 0.4}, map[string]any{"id": 1, "diameter": "0.4"}}}},
	}}
}

func snap(state map[string]any) printer.Snapshot {
	return printer.Snapshot{Connected: true, Baseline: true, UpdatedAt: testNow.Add(-time.Second), State: state}
}

// baseMeta: plate 1 is sliced for the H2D with PLA (right) and PETG (right); plate 2 is not sliced.
func baseMeta() threemf.Meta {
	return threemf.Meta{
		PrinterModel: "O1D", NozzleDiameters: []float64{0.4, 0.4},
		Plates: []threemf.Plate{
			{Index: 1, Sliced: true, Gcode: "Metadata/plate_1.gcode", Filaments: []threemf.Filament{
				{ID: 1, Index: 0, Type: "PLA", Color: "#FF0000FF", Extruder: 0},
				{ID: 2, Index: 1, Type: "PETG", Color: "#0000FFFF", Extruder: 0},
			}},
			{Index: 2, Sliced: false},
		},
	}
}

func baseReq() Request {
	return Request{
		Name: "benchy.gcode.3mf", Plate: 1, BedClearConfirm: true,
		Mapping: []MapEntry{{FilamentID: 1, AMSID: 0, SlotID: 0}, {FilamentID: 2, AMSID: 0, SlotID: 1}},
	}
}

func baseInput() Input {
	return Input{Req: baseReq(), Snap: snap(baseState()), Now: testNow, Serial: testSerial, Meta: baseMeta()}
}

func mustFail(t *testing.T, err error) *Failure {
	t.Helper()
	f, ok := IsFailure(err)
	if !ok {
		t.Fatalf("want *Failure, got %v", err)
	}
	return f
}

func prState(in *Input) map[string]any { return in.Snap.State["print"].(map[string]any) }

func trays(state map[string]any) []printer.Tray { return printer.Trays(state) }
