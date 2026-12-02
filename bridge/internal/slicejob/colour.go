package slicejob

import (
	"regexp"

	"lanbridge/internal/printer"
)

// The slicer writes the filament preset's colour into slice_info; the file detail should show the spool the user
// picked instead. The colour comes from the printer report (tray_color "RRGGBBAA"), never from the request.
var trayColourRe = regexp.MustCompile(`^[0-9A-F]{6}([0-9A-F]{2})?$`)

func (s *Service) spoolColoursNow(p plan) []string {
	var state map[string]any
	if s.o.PrinterState != nil {
		state = s.o.PrinterState()
	}
	return spoolColours(p.req.Filaments, len(p.filaments), state)
}

// spoolColours returns "#RRGGBB" per filament (index 0 = filament 1), "" when the tray or its colour is unknown.
func spoolColours(choices []FilamentChoice, n int, state map[string]any) []string {
	out := make([]string, n)
	if state == nil {
		return out
	}
	trays := printer.Trays(state)
	for _, c := range choices {
		if c.Index < 1 || c.Index > n {
			continue
		}
		for _, t := range trays {
			if t.AMSID == c.Tray.AMSID && t.SlotID == c.Tray.SlotID && trayColourRe.MatchString(t.Color) {
				out[c.Index-1] = "#" + t.Color[:6]
				break
			}
		}
	}
	return out
}

// singleColour is the preview colour for the slicer, "" unless there is exactly one filament with a known colour.
func singleColour(colours []string) string {
	if len(colours) != 1 {
		return ""
	}
	return colours[0]
}
