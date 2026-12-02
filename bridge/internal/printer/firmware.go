package printer

import "regexp"

var versionText = regexp.MustCompile(`^[0-9A-Za-z._-]{1,32}$`)

// FirmwareVersion reads the printer firmware from the info.get_version response (info.module[] entry "ota",
// field sw_ver), merged into the state. "" when the printer has not answered yet or the value looks odd.
// LIVE: the "ota" module name is from Bambu Studio and the official app, not yet seen on the H2D.
func FirmwareVersion(state map[string]any) string {
	for _, m := range asList(asMap(state["info"])["module"]) {
		mod := asMap(m)
		if name, _ := mod["name"].(string); name != "ota" {
			continue
		}
		if v, _ := mod["sw_ver"].(string); versionText.MatchString(v) {
			return v
		}
	}
	return ""
}
