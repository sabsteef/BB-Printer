package api

import "testing"

// Live H2D report shape (2026-11-30): nozzles live under print.device.nozzle.info.
func TestMountedNozzlesReadsPrintDevice(t *testing.T) {
	state := map[string]any{"print": map[string]any{
		"device": map[string]any{"nozzle": map[string]any{"info": []any{
			map[string]any{"id": 0.0, "diameter": 0.8}, map[string]any{"id": 1.0, "diameter": 0.8},
		}}},
	}}
	if got := mountedNozzles(state); len(got) != 2 || got[0] != 0.8 {
		t.Fatalf("got %v", got)
	}
	fallback := map[string]any{"print": map[string]any{"nozzle_diameter": "0.4"}}
	if got := mountedNozzles(fallback); len(got) != 1 || got[0] != 0.4 {
		t.Fatalf("fallback got %v", got)
	}
	if got := mountedNozzles(map[string]any{}); len(got) != 0 {
		t.Fatalf("empty got %v", got)
	}
}
