package printer

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func TestHMSSpecsAreNotPublic(t *testing.T) {
	for name, spec := range hmsSpecs {
		if spec.Public {
			t.Errorf("%s must not be public", name)
		}
		if _, err := Build(Request{Action: name}, 1); err != nil && !errors.Is(err, ErrInvalidAction) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// tgt adds the message target every HMS action carries.
func tgt(extra map[string]any) map[string]any {
	m := map[string]any{"kind": "print_error", "code": "0502C03D"}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func TestHMSPayloads(t *testing.T) {
	cases := []struct {
		name   string
		action string
		params any
		want   map[string]any
	}{
		{"ams done", ActionAMSControl, map[string]any{"op": "done", "kind": "hms", "code": "0700200000010001"},
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "ams_control", "param": "done"}}},
		{"ams resume remind", ActionAMSControl, map[string]any{"op": "resume", "mc_remind_disable": true, "kind": "hms", "code": "0700200000010001"},
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "ams_control", "param": "resume", "mc_remind_disable": true}}},
		{"resume", ActionHMSResume, tgt(nil),
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "resume"}}},
		{"buzzer", ActionHMSBuzzerOff, tgt(nil),
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "buzzer_ctrl", "mode": 0}}},
		{"air filt", ActionHMSCloseAirFilt, tgt(nil),
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "close_air_filt"}}},
		{"nozzle", ActionHMSRefreshNozzle, tgt(nil),
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "refresh_nozzle"}}},
		{"ignore", ActionHMSIgnore, tgt(map[string]any{"err": "84066365", "job_id": "42"}),
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "ignore", "err": "84066365", "job_id": "42"}}},
		{"idle ignore", ActionHMSIdleIgnore, tgt(map[string]any{"err": 84066365}),
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "idle_ignore", "type": 0, "err": 84066365}}},
		{"clean", ActionHMSCleanPrintErr, tgt(map[string]any{"subtask_id": "9", "print_error": 84066365}),
			map[string]any{"print": map[string]any{"sequence_id": "7", "command": "clean_print_error", "subtask_id": "9", "print_error": 84066365}}},
		{"close dialog", ActionHMSCloseErrDialog, tgt(map[string]any{"err": "0502c03d"}),
			map[string]any{"system": map[string]any{"sequence_id": "7", "command": "uiop", "name": "print_error", "action": "close", "err": "0502c03d", "source": 2, "type": "dialog"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw := rawParams(t, c.params)
			got, err := Build(Request{Action: c.action, Params: raw}, 7)
			if err != nil {
				t.Fatal(err)
			}
			// round-trip through JSON so number types match the wire form
			b, _ := json.Marshal(got)
			var norm, want map[string]any
			wb, _ := json.Marshal(c.want)
			_ = json.Unmarshal(b, &norm)
			_ = json.Unmarshal(wb, &want)
			if !reflect.DeepEqual(norm, want) {
				t.Fatalf("got %s want %s", b, wb)
			}
		})
	}
}

func TestHMSBuildRejectsBadParams(t *testing.T) {
	bad := []Request{
		{Action: ActionAMSControl, Params: rawParams(t, map[string]any{"op": "pause", "kind": "hms", "code": "0700200000010001"})},
		{Action: ActionAMSControl},
		{Action: ActionHMSIgnore, Params: rawParams(t, tgt(map[string]any{"err": "1", "job_id": "0"}))},
		{Action: ActionHMSIgnore, Params: rawParams(t, tgt(map[string]any{"err": "", "job_id": "5"}))},
		{Action: ActionHMSIdleIgnore, Params: rawParams(t, tgt(nil))},
		{Action: ActionHMSCleanPrintErr, Params: rawParams(t, tgt(nil))},
		{Action: ActionHMSCloseErrDialog, Params: rawParams(t, tgt(map[string]any{"err": "0502C03D"}))},
		{Action: ActionHMSBuzzerOff, Params: rawParams(t, tgt(map[string]any{"mode": 1}))},
		{Action: ActionHMSBuzzerOff}, // no target
	}
	for _, r := range bad {
		if _, err := Build(r, 1); !errors.Is(err, ErrInvalidAction) {
			t.Errorf("%s %s: err %v, want ErrInvalidAction", r.Action, r.Params, err)
		}
	}
}
