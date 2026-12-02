package printer

import (
	"encoding/json"
	"regexp"
	"strings"
)

// ActionSkipObjects skips objects of the running print (Bambu Studio: part skip). Not public:
// only the validating endpoint in internal/api sends it, after checking the ids against the objects of the 3MF
// being printed. Payload {"print":{"command":"skip_objects","obj_list":[ids]}} is what the official
// app uses. LIVE: never sent to a real H2D. Unconfirmed: whether obj_list must be cumulative (already
// skipped plus new, which is what the API sends) and whether the id is slice_info identify_id.
const ActionSkipObjects = "skip_objects"

// maxSkipIDs caps the cumulative list; the API layer also bounds it by the objects of the plate.
const maxSkipIDs = 512

type skipParams struct {
	IDs []int `json:"ids"`
}

// Reasons of the skip endpoint.
const (
	ReasonWouldSkipAll     = "would_skip_all"
	ReasonJobFileAmbiguous = "job_file_ambiguous"
)

// RejectAmbiguousKeys refuses a JSON object with duplicate or case-variant keys (see rejectAmbiguousKeys).
func RejectAmbiguousKeys(body []byte) error { return rejectAmbiguousKeys(body) }

var skipSpecs = map[string]Spec{
	ActionSkipObjects: {Pre: preSpeed, Build: buildSkipObjects},
}

func buildSkipObjects(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[skipParams](raw)
	if err != nil {
		return nil, err
	}
	if len(p.IDs) == 0 || len(p.IDs) > maxSkipIDs {
		return nil, invalid("ids must hold 1-%d object ids", maxSkipIDs)
	}
	seen := map[int]bool{}
	for _, id := range p.IDs {
		if id < 1 || seen[id] {
			return nil, invalid("object ids must be unique positive integers")
		}
		seen[id] = true
	}
	return envelope("print", "skip_objects", seq, map[string]any{"obj_list": p.IDs}), nil
}

var plateEntry = regexp.MustCompile(`plate_(\d{1,3})\.gcode`)

// CurrentJob reads the running job from a report: the printer's subtask_name (the file name without .3mf) and the
// 1-based plate from gcode_file. The plate is 1 when the report does not say.
func CurrentJob(state map[string]any) (name string, plate int) {
	pr := printSection(state)
	name, _ = pr["subtask_name"].(string)
	name = strings.TrimSpace(name)
	plate = 1
	if g, _ := pr["gcode_file"].(string); g != "" {
		if m := plateEntry.FindStringSubmatch(g); m != nil {
			if n, ok := asInt(m[1]); ok && n > 0 {
				plate = n
			}
		}
	}
	return name, plate
}

// SkippedObjects lists the object ids the printer reports as already skipped (print.s_obj).
func SkippedObjects(state map[string]any) []int {
	var out []int
	for _, v := range asList(printSection(state)["s_obj"]) {
		if id, ok := asInt(v); ok && id > 0 {
			out = append(out, id)
		}
	}
	return out
}
