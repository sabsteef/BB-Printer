package printer

import "testing"

func TestFirmwareVersion(t *testing.T) {
	st := map[string]any{"info": map[string]any{"command": "get_version", "module": []any{
		map[string]any{"name": "ap", "sw_ver": "01.00.00.00"},
		map[string]any{"name": "ota", "sw_ver": "01.02.03.04"},
	}}}
	if got := FirmwareVersion(st); got != "01.02.03.04" {
		t.Fatalf("%q", got)
	}
	for name, bad := range map[string]map[string]any{
		"empty":   {},
		"no ota":  {"info": map[string]any{"module": []any{map[string]any{"name": "ap", "sw_ver": "1"}}}},
		"hostile": {"info": map[string]any{"module": []any{map[string]any{"name": "ota", "sw_ver": "1.0\n<script>"}}}},
		"long":    {"info": map[string]any{"module": []any{map[string]any{"name": "ota", "sw_ver": "0123456789012345678901234567890123456789"}}}},
	} {
		if got := FirmwareVersion(bad); got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
}
