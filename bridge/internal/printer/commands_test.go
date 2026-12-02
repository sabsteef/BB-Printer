package printer

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func rawParams(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// withSpecs adds specs to the registry for one test and restores it afterwards. Tests using it must not run in parallel.
func withSpecs(t *testing.T, specs map[string]Spec) {
	t.Helper()
	registryMu.Lock()
	defer registryMu.Unlock()
	prev := registry
	merged, err := mergeSpecs(prev, specs)
	if err != nil {
		t.Fatal(err)
	}
	registry = merged
	t.Cleanup(func() {
		registryMu.Lock()
		defer registryMu.Unlock()
		registry = prev
	})
}

func TestRegistryNoDuplicateKeys(t *testing.T) {
	if _, err := mergeSpecs(coreSpecs, amsSpecs, hmsSpecs, printSpecs, controlSpecs); err != nil {
		t.Fatalf("registry sets overlap: %v", err)
	}
	dup := map[string]Spec{ActionPause: {}}
	if _, err := mergeSpecs(coreSpecs, dup); err == nil {
		t.Fatal("expected duplicate action to be rejected")
	}
}

func TestRegistrySpecsAreComplete(t *testing.T) {
	for name, spec := range registry {
		if name == "" || spec.Build == nil {
			t.Errorf("action %q has no builder", name)
		}
	}
}

func TestCoreSpecFlags(t *testing.T) {
	cases := []struct {
		action         string
		safety, public bool
	}{
		{ActionRefresh, false, true},
		{ActionVersion, false, true},
		{ActionPause, true, true},
		{ActionResume, false, true},
		{ActionStop, true, true},
		{ActionSpeed, false, true},
		{ActionLight, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			spec, ok := Lookup(tc.action)
			if !ok {
				t.Fatal("not registered")
			}
			if spec.Safety != tc.safety || spec.Public != tc.public {
				t.Fatalf("flags = safety:%v public:%v", spec.Safety, spec.Public)
			}
		})
	}
}

func TestBuildCorePayloads(t *testing.T) {
	cases := []struct {
		name   string
		action string
		params any
		want   map[string]any
	}{
		{"refresh", ActionRefresh, nil, map[string]any{"pushing": map[string]any{
			"sequence_id": "7", "command": "pushall", "version": 1, "push_target": 1}}},
		{"version", ActionVersion, nil, map[string]any{"info": map[string]any{
			"sequence_id": "7", "command": "get_version"}}},
		{"pause", ActionPause, nil, map[string]any{"print": map[string]any{
			"sequence_id": "7", "command": "pause"}}},
		{"resume with empty params", ActionResume, map[string]any{}, map[string]any{"print": map[string]any{
			"sequence_id": "7", "command": "resume"}}},
		{"stop", ActionStop, nil, map[string]any{"print": map[string]any{
			"sequence_id": "7", "command": "stop"}}},
		{"speed", ActionSpeed, map[string]any{"level": 3}, map[string]any{"print": map[string]any{
			"sequence_id": "7", "command": "print_speed", "param": "3"}}},
		{"light off", ActionLight, map[string]any{"node": "chamber_light", "on": false}, map[string]any{"system": map[string]any{
			"sequence_id": "7", "command": "ledctrl", "led_node": "chamber_light", "led_mode": "off",
			"led_on_time": 500, "led_off_time": 500, "loop_times": 0, "interval_time": 0}}},
		{"light on", ActionLight, map[string]any{"node": "heatbed_light", "on": true}, map[string]any{"system": map[string]any{
			"sequence_id": "7", "command": "ledctrl", "led_node": "heatbed_light", "led_mode": "on",
			"led_on_time": 500, "led_off_time": 500, "loop_times": 0, "interval_time": 0}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := Request{Action: tc.action}
			if tc.params != nil {
				req.Params = rawParams(t, tc.params)
			}
			got, err := Build(req, 7)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Build() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildRejectsInvalidRequests(t *testing.T) {
	cases := map[string]Request{
		"unknown action":       {Action: "gcode_line"},
		"empty action":         {},
		"speed too high":       {Action: ActionSpeed, Params: json.RawMessage(`{"level":5}`)},
		"speed missing":        {Action: ActionSpeed},
		"speed wrong type":     {Action: ActionSpeed, Params: json.RawMessage(`{"level":"3"}`)},
		"unknown light":        {Action: ActionLight, Params: json.RawMessage(`{"node":"laser","on":true}`)},
		"light without on":     {Action: ActionLight, Params: json.RawMessage(`{"node":"chamber_light"}`)},
		"unknown param field":  {Action: ActionPause, Params: json.RawMessage(`{"gcode":"G28"}`)},
		"params not an object": {Action: ActionSpeed, Params: json.RawMessage(`[3]`)},
		"trailing data":        {Action: ActionSpeed, Params: json.RawMessage(`{"level":3}{"level":4}`)},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Build(req, 1); !errors.Is(err, ErrInvalidAction) {
				t.Fatalf("expected ErrInvalidAction, got %v", err)
			}
		})
	}
}

func TestPreconditionErrorCarriesReason(t *testing.T) {
	err := Precondition("printer_busy")
	if !errors.Is(err, ErrPrecondition) {
		t.Fatal("must match ErrPrecondition")
	}
	var pe *PreconditionError
	if !errors.As(err, &pe) || pe.Reason != "printer_busy" {
		t.Fatalf("reason not preserved: %v", err)
	}
}
