package hms

// mutedCodes are alerts the user switched off; the H2D has no setting for them (2026-12-02).
var mutedCodes = map[string]bool{
	"0701200000020025": true, // feed resistance of AMS B slot 1 too high
}

// Muted reports whether the user switched an HMS code off.
func Muted(code string) bool { return mutedCodes[code] }

// Visible is FromReport without the muted codes. While the printer is paused everything shows: the pause may be
// because of such a code, and its recovery actions must stay reachable.
func Visible(state map[string]any, lookup Lookup) []Message {
	all := FromReport(state, lookup)
	print, _ := state["print"].(map[string]any)
	if s, _ := print["gcode_state"].(string); s == "PAUSE" {
		return all
	}
	var out []Message
	for _, m := range all {
		if m.Kind == KindHMS && Muted(m.Code) {
			continue
		}
		out = append(out, m)
	}
	return out
}
