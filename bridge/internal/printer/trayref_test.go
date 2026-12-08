package printer

import "testing"

// snow names the spool loaded in an extruder: ams<<8 | slot. Slot 0xFF means nothing is loaded; live 2026-12-08 the
// idle left extruder of an H2D reported 0xFEFF and the idle right one 0xFFFF, while a loaded external spool is 0xFF00.
func TestDecodeTrayRefSnow(t *testing.T) {
	for n, want := range map[int][2]int{
		0xFF00: {255, 0}, 0xFE00: {254, 0}, 0x0102: {1, 2}, 0x8000: {128, 0},
		0xFFFF: {-1, -1}, 0xFEFF: {-1, -1}, 0x01FF: {-1, -1}, 0x80FF: {-1, -1},
	} {
		if got := decodeTrayRef(n); got != want {
			t.Errorf("decodeTrayRef(%#x) = %v, want %v", n, got, want)
		}
	}
}
