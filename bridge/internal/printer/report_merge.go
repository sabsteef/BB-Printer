package printer

import (
	"reflect"
	"slices"
)

// A full report (the pushall response) lists every AMS unit with all trays; a delta lists only what changed, and
// Merge replaces arrays. mergeAMSByID keeps units and trays that a delta does not mention instead of erasing them.

// isFullReport recognises the pushall response: print.msg == 0, or a print section that carries the complete
// baseline keys (gcode_state, ams.ams and vir_slot). LIVE-confirm which marker the H2D really sends.
func isFullReport(report map[string]any) bool {
	pr := asMap(report["print"])
	if pr == nil {
		return false
	}
	if n, ok := asInt(pr["msg"]); ok && n == 0 {
		return true
	}
	_, hasState := pr["gcode_state"].(string)
	return hasState && asMap(pr["ams"])["ams"] != nil && pr["vir_slot"] != nil
}

// maxMergedList caps merged lists (AMS units, trays, virtual slots); a real printer has a handful of entries.
const maxMergedList = 64

// mergeAMSByID returns report with print.ams.ams and print.vir_slot merged by id into the current state. The inputs
// are not modified.
func mergeAMSByID(cur, report map[string]any) map[string]any {
	pr := asMap(report["print"])
	if pr == nil {
		return report
	}
	curPr := asMap(cur["print"])
	newPr := make(map[string]any, len(pr))
	for k, v := range pr {
		newPr[k] = v
	}
	if ams := asMap(pr["ams"]); ams != nil {
		if units, ok := ams["ams"].([]any); ok {
			newAms := make(map[string]any, len(ams))
			for k, v := range ams {
				newAms[k] = v
			}
			newAms["ams"] = mergeListByID(asList(asMap(curPr["ams"])["ams"]), units, "tray")
			newPr["ams"] = newAms
		}
	}
	if slots, ok := pr["vir_slot"].([]any); ok {
		newPr["vir_slot"] = mergeListByID(asList(curPr["vir_slot"]), slots, "")
	}
	out := make(map[string]any, len(report))
	for k, v := range report {
		out[k] = v
	}
	out["print"] = newPr
	return out
}

// mergeListByID deep-merges src entries over dst entries with the same id and keeps dst entries src lacks. When
// nested is not empty, that child list is merged by id as well. Entries without a usable id are appended unless an
// identical one is already there. The result never exceeds maxMergedList entries.
func mergeListByID(dst, src []any, nested string) []any {
	out := append([]any{}, dst...)
	for _, s := range src {
		sm := asMap(s)
		id, ok := asInt(sm["id"])
		if sm == nil || !ok {
			if len(out) < maxMergedList && !slices.ContainsFunc(out, func(d any) bool { return reflect.DeepEqual(d, s) }) {
				out = append(out, s)
			}
			continue
		}
		idx := -1
		for i, d := range out {
			if n, ok := asInt(asMap(d)["id"]); ok && n == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			if len(out) < maxMergedList {
				out = append(out, s)
			}
			continue
		}
		dm := asMap(out[idx])
		merged := Merge(dm, sm)
		if nested != "" {
			if kids, ok := sm[nested].([]any); ok {
				merged[nested] = mergeListByID(asList(dm[nested]), kids, "")
			}
		}
		out[idx] = merged
	}
	return out
}
