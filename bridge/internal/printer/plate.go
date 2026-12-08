package printer

import "fmt"

// plateState is the build plate the printer detects (print.device.plate). The meaning of the ids is not documented;
// the bridge logs every change so the codes can be matched to the plates on the printer.
type plateState struct {
	CurID, TarID string
	Base, Mat    string
}

// plateInReport reads print.device.plate from one report; ok is false when the report does not carry it.
func plateInReport(report map[string]any) (plateState, bool) {
	raw, present := asMap(asMap(printSection(report)["device"]))["plate"]
	plate := asMap(raw)
	if !present || plate == nil {
		return plateState{}, false
	}
	return plateState{
		CurID: plateField(plate["cur_id"]), TarID: plateField(plate["tar_id"]),
		Base: plateField(plate["base"]), Mat: plateField(plate["mat"]),
	}, true
}

// plateField keeps short scalar values only, so a malformed report cannot flood the log.
func plateField(v any) string {
	const maxLen = 32
	var s string
	switch t := v.(type) {
	case string:
		s = t
	case float64:
		s = fmt.Sprintf("%g", t)
	default:
		return ""
	}
	if len(s) > maxLen {
		return s[:maxLen]
	}
	return s
}

// notePlate logs the detected plate when it differs from the last one seen.
func (c *Client) notePlate(report map[string]any) {
	plate, ok := plateInReport(report)
	if !ok {
		return
	}
	c.mu.Lock()
	changed := c.plate == nil || *c.plate != plate
	c.plate = &plate
	c.mu.Unlock()
	if changed {
		c.log.Info("printer plate", "cur_id", plate.CurID, "tar_id", plate.TarID, "base", plate.Base, "mat", plate.Mat)
	}
}
