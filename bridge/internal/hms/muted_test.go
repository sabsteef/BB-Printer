package hms

import "testing"

func TestVisibleLeavesOutMutedCodesUntilThePrinterPauses(t *testing.T) {
	none := func(Kind, string) string { return "" }
	state := func(gcode string) map[string]any {
		return map[string]any{"print": map[string]any{"gcode_state": gcode, "hms": []any{
			map[string]any{"attr": float64(0x07012000), "code": float64(0x00020025)},
			map[string]any{"attr": float64(0x07012000), "code": float64(0x00020024)},
			map[string]any{"attr": float64(0x0C000300), "code": float64(0x0002000E)},
		}}}
	}
	for gcode, want := range map[string]int{"IDLE": 1, "RUNNING": 1, "PREPARE": 1, "FAILED": 1, "PAUSE": 3} {
		if got := Visible(state(gcode), none); len(got) != want {
			t.Errorf("%s: %+v, want %d", gcode, got, want)
		}
	}
	if got := FromReport(state("IDLE"), none); len(got) != 3 {
		t.Errorf("FromReport must stay complete: %+v", got)
	}
}

// The 24 feed resistance codes of the H2D text package, and look-alikes that must stay visible.
func TestMutedCoversEveryFeedResistanceCodeOnly(t *testing.T) {
	for _, unit := range []string{"00", "01", "02", "03"} {
		for _, slot := range []string{"20", "21", "22", "23"} {
			if code := "07" + unit + slot + "0000020025"; !Muted(code) {
				t.Errorf("%s not muted", code)
			}
		}
	}
	for _, unit := range []string{"00", "01", "02", "03", "04", "05", "06", "07"} {
		if code := "18" + unit + "200000020025"; !Muted(code) {
			t.Errorf("%s not muted", code)
		}
	}
	for _, code := range []string{"0701200000020024", "0701200000020026", "0704200000020025", "0701240000020025",
		"1800210000020025", "1808200000020025", "0501200000020025", "0701200000010025", "0701200100020025", "07012000000200250", ""} {
		if Muted(code) {
			t.Errorf("%q muted", code)
		}
	}
}
