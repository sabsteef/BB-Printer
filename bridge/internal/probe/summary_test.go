package probe

import (
	"slices"
	"strings"
	"testing"
)

func TestInterestingSelectsRedactsAndTruncates(t *testing.T) {
	state := map[string]any{
		"print": map[string]any{
			"mc_percent":  12.0,
			"bed_temper":  60.0,
			"ipcam":       map[string]any{"rtsp_url": "rtsps://x", "ipcam_dev": "1"},
			"security":    map[string]any{"printer_cert": "MIIB..."},
			"lan_task_id": strings.Repeat("z", 100),
			"gcode_state": "RUNNING",
			"access_code": "Ab12Cd34",
		},
	}

	got := Interesting(state)

	for _, want := range []string{
		"print.mc_percent = 12",
		"print.ipcam.rtsp_url = rtsps://x",
		"print.security.printer_cert = <redacted>",
		"print.gcode_state = RUNNING",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %q in %v", want, got)
		}
	}
	for _, line := range got {
		if strings.HasPrefix(line, "print.bed_temper") {
			t.Errorf("uninteresting key included: %s", line)
		}
		if strings.HasPrefix(line, "print.lan_task_id") && !strings.HasSuffix(line, "...") {
			t.Errorf("long value not truncated: %s", line)
		}
	}
}

func TestParseRTSPStatus(t *testing.T) {
	cases := map[string]int{"RTSP/1.0 200 OK\r\n": 200, "RTSP/1.0 401 Unauthorized": 401}
	for line, want := range cases {
		got, err := ParseRTSPStatus(line)
		if err != nil || got != want {
			t.Errorf("ParseRTSPStatus(%q) = %d, %v; want %d", line, got, err, want)
		}
	}
	for _, bad := range []string{"HTTP/1.1 200 OK", "", "garbage"} {
		if _, err := ParseRTSPStatus(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestInterestingEscapesControlCharacters(t *testing.T) {
	state := map[string]any{"print": map[string]any{
		"gcode_state":   "RUN\x1b[2J\x07",
		"state\x1b[31m": "x",
	}}
	for _, line := range Interesting(state) {
		for _, r := range line {
			if r < 0x20 || r == 0x7f {
				t.Errorf("raw control character %q in %q", r, line)
			}
		}
	}
	if got := safe("plain value"); got != "plain value" {
		t.Errorf("plain text changed: %q", got)
	}
}
