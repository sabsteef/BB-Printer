package hms

import "regexp"

// feedResistance matches "AMS <unit> slot <n> feed resistance is too high" for every AMS (module 07, units A-D,
// slots 1-4) and AMS HT (module 18, units A-H). The user switched these off; the H2D has no setting for them
// (2026-12-02, widened to all slots 2026-12-04).
var feedResistance = regexp.MustCompile(`^(070[0-3]2[0-3]|180[0-7]20)0000020025$`)

// Muted reports whether the user switched an HMS code off.
func Muted(code string) bool { return feedResistance.MatchString(code) }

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
