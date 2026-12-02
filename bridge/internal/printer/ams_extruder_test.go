package printer

import (
	"encoding/json"
	"testing"
)

// liveH2D mirrors the live idle values: unit 0 info 51001101 (left), unit 1 info 50001003 (right),
// snow left = AMS 0 slot 0, snow right = external 255.
func liveH2D(mut func(pr map[string]any)) map[string]any {
	return h2dState("IDLE", func(pr map[string]any) {
		pr["ams"] = map[string]any{"ams": []any{
			map[string]any{"id": "0", "info": "51001101", "tray": []any{
				map[string]any{"id": "0", "tray_type": "PETG"}}},
			map[string]any{"id": "1", "info": "50001003", "tray": []any{
				map[string]any{"id": "0", "tray_type": "PLA"}}},
		}}
		pr["device"] = map[string]any{"extruder": map[string]any{"info": []any{
			map[string]any{"id": float64(0), "snow": float64(0xFF00)},
			map[string]any{"id": float64(1), "snow": float64(0)},
		}}}
		if mut != nil {
			mut(pr)
		}
	})
}

func prep(t *testing.T, st map[string]any, action string, params map[string]any) (map[string]any, error) {
	t.Helper()
	spec, _ := Lookup(action)
	raw := rawParams(t, params)
	if err := spec.Check(st, raw); err != nil {
		return nil, err
	}
	out, err := spec.Prepare(st, raw)
	if err != nil {
		return nil, err
	}
	m := map[string]any{}
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	return m, nil
}

func TestExtruderDerivedFromAttachment(t *testing.T) {
	st := liveH2D(nil)
	cases := []struct {
		name   string
		action string
		params map[string]any
		want   float64
	}{
		{"load A1 left", ActionAMSLoad, map[string]any{"ams_id": 0, "slot_id": 0}, 1},
		{"load B1 right", ActionAMSLoad, map[string]any{"ams_id": 1, "slot_id": 0}, 0},
		{"unload unit 0 left", ActionAMSUnload, map[string]any{"ams_id": 0}, 1},
		{"unload external right", ActionAMSUnload, map[string]any{"ams_id": 255}, 0},
		{"explicit matching", ActionAMSUnload, map[string]any{"ams_id": 0, "extruder": 1}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := prep(t, st, tc.action, tc.params)
			if err != nil {
				t.Fatal(err)
			}
			if got["extruder"] != tc.want {
				t.Fatalf("extruder %v want %v", got["extruder"], tc.want)
			}
		})
	}
}

func TestExtruderMismatchAndUnknown(t *testing.T) {
	st := liveH2D(nil)
	_, err := prep(t, st, ActionAMSUnload, map[string]any{"ams_id": 0, "extruder": 0})
	mustReason(t, err, ReasonExtruderMismatch)
	_, err = prep(t, st, ActionAMSLoad, map[string]any{"ams_id": 1, "slot_id": 0, "extruder": 1})
	mustReason(t, err, ReasonExtruderMismatch)
	unk := liveH2D(func(pr map[string]any) {
		pr["ams"].(map[string]any)["ams"].([]any)[0].(map[string]any)["info"] = "51000f01"
	})
	_, err = prep(t, unk, ActionAMSLoad, map[string]any{"ams_id": 0, "slot_id": 0})
	mustReason(t, err, ReasonExtruderUnknown)
}

func TestUnloadRefusedWhenNotLoadedFromUnit(t *testing.T) {
	// Right extruder holds external 255, not unit 1: unloading unit 1 must be refused.
	_, err := prep(t, liveH2D(nil), ActionAMSUnload, map[string]any{"ams_id": 1})
	mustReason(t, err, ReasonNotLoadedFrom)
	// Left extruder holds external 255: unit 0 unload refused.
	st := liveH2D(func(pr map[string]any) {
		pr["device"].(map[string]any)["extruder"].(map[string]any)["info"].([]any)[1].(map[string]any)["snow"] = float64(0xFF00)
	})
	_, err = prep(t, st, ActionAMSUnload, map[string]any{"ams_id": 0})
	mustReason(t, err, ReasonNotLoadedFrom)
	// Idle sentinel.
	st = liveH2D(func(pr map[string]any) {
		pr["device"].(map[string]any)["extruder"].(map[string]any)["info"].([]any)[1].(map[string]any)["snow"] = float64(0xFFFF)
	})
	_, err = prep(t, st, ActionAMSUnload, map[string]any{"ams_id": 0})
	mustReason(t, err, ReasonNotLoadedFrom)
}

func TestSingleExtruderParamsUntouched(t *testing.T) {
	st := liveH2D(func(pr map[string]any) {
		pr["device"] = map[string]any{"extruder": map[string]any{"info": []any{map[string]any{"id": float64(0)}}}}
	})
	got, err := prep(t, st, ActionAMSLoad, map[string]any{"ams_id": 0, "slot_id": 0})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["extruder"]; ok {
		t.Fatal("extruder must not be added on single-extruder reports")
	}
}
