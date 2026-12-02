package hms

import "testing"

func TestVisibleLeavesOutMutedCodesUntilThePrinterPauses(t *testing.T) {
	none := func(Kind, string) string { return "" }
	state := func(gcode string) map[string]any {
		return map[string]any{"print": map[string]any{"gcode_state": gcode, "hms": []any{
			map[string]any{"attr": float64(0x07012000), "code": float64(0x00020025)},
			map[string]any{"attr": float64(0x07012000), "code": float64(0x00020024)},
		}}}
	}
	for gcode, want := range map[string]int{"IDLE": 1, "RUNNING": 1, "PREPARE": 1, "FAILED": 1, "PAUSE": 2} {
		if got := Visible(state(gcode), none); len(got) != want {
			t.Errorf("%s: %+v, want %d", gcode, got, want)
		}
	}
	if got := FromReport(state("IDLE"), none); len(got) != 2 {
		t.Errorf("FromReport must stay complete: %+v", got)
	}
	if !Muted("0701200000020025") || Muted("0701200000020024") {
		t.Error("only the one code is muted")
	}
}
