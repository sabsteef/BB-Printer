package main

import (
	"testing"

	"bbprinter/internal/printer"
)

func TestStoragePresentReadsSdcardFlag(t *testing.T) {
	cases := []struct {
		name           string
		state          map[string]any
		present, known bool
	}{
		{"not reported", map[string]any{}, false, false},
		{"print without flag", map[string]any{"print": map[string]any{}}, false, false},
		{"wrong type", map[string]any{"print": map[string]any{"sdcard": "yes"}}, false, false},
		{"stick missing", map[string]any{"print": map[string]any{"sdcard": false}}, false, true},
		{"stick inserted", map[string]any{"print": map[string]any{"sdcard": true}}, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			present, known := storagePresent(printer.Snapshot{State: tc.state})
			if present != tc.present || known != tc.known {
				t.Fatalf("got present=%v known=%v", present, known)
			}
		})
	}
}

func TestPrintStateReadsTheRunningJob(t *testing.T) {
	pr := func(state string) map[string]any {
		return map[string]any{"print": map[string]any{"gcode_state": state, "gcode_file": "a.gcode.3mf", "subtask_name": "a", "mc_percent": 3.0}}
	}
	for _, tc := range []struct {
		name   string
		state  map[string]any
		active bool
	}{
		{"not reported", map[string]any{}, false},
		{"no state field", map[string]any{"print": map[string]any{"gcode_file": "a.gcode.3mf"}}, false},
		{"idle", pr("IDLE"), false},
		{"finished", pr("FINISH"), false},
		{"failed", pr("FAILED"), false},
		{"running", pr("RUNNING"), true},
		{"paused", pr("pause"), true},
		{"preparing", pr("PREPARE"), true},
		{"wrong types", map[string]any{"print": map[string]any{"gcode_state": 5, "gcode_file": 7}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := printState(printer.Snapshot{State: tc.state})
			if got.Active != tc.active {
				t.Fatalf("active = %v, want %v", got.Active, tc.active)
			}
			if tc.active && len(got.Files) != 2 {
				t.Fatalf("files = %v, want gcode_file and subtask_name", got.Files)
			}
		})
	}
}
