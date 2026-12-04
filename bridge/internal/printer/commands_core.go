package printer

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"lanbridge/internal/hms"
)

const (
	ActionRefresh = "refresh"
	ActionVersion = "version"
	ActionPause   = "pause"
	ActionResume  = "resume"
	ActionStop    = "stop"
	ActionSpeed   = "speed"
	ActionLight   = "light"
)

var lightNodes = map[string]bool{"chamber_light": true, "chamber_light2": true, "heatbed_light": true}

type noParams struct{}

type speedParams struct {
	Level int `json:"level"`
}

type lightParams struct {
	Node string `json:"node"`
	On   *bool  `json:"on"`
}

var coreSpecs = map[string]Spec{
	ActionRefresh: {Public: true, Build: fixed("pushing", "pushall", map[string]any{"version": 1, "push_target": 1})},
	ActionVersion: {Public: true, Build: fixed("info", "get_version", nil)},
	ActionPause:   {Safety: true, Public: true, Build: fixed("print", "pause", nil)},
	// resume is not a Safety action: it needs a fresh report that shows the printer paused.
	ActionResume: {Public: true, Pre: preResume, Build: fixed("print", "resume", nil)},
	ActionStop:   {Safety: true, Public: true, Build: fixed("print", "stop", nil)},
	ActionSpeed:  {Public: true, Pre: preSpeed, Build: buildSpeed},
	ActionLight:  {Public: true, Build: buildLight},
}

// fixed builds a parameterless command; any params other than {} are rejected.
func fixed(group, command string, extra map[string]any) func(json.RawMessage, string) (map[string]any, error) {
	return func(raw json.RawMessage, seq string) (map[string]any, error) {
		if _, err := decodeParams[noParams](raw); err != nil {
			return nil, err
		}
		return envelope(group, command, seq, extra), nil
	}
}

func buildSpeed(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[speedParams](raw)
	if err != nil {
		return nil, err
	}
	if p.Level < 1 || p.Level > 4 {
		return nil, fmt.Errorf("%w: speed level must be 1-4", ErrInvalidAction)
	}
	return envelope("print", "print_speed", seq, map[string]any{"param": strconv.Itoa(p.Level)}), nil
}

func buildLight(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[lightParams](raw)
	if err != nil {
		return nil, err
	}
	if !lightNodes[p.Node] || p.On == nil {
		return nil, fmt.Errorf("%w: light needs a known node and on=true|false", ErrInvalidAction)
	}
	mode := "off"
	if *p.On {
		mode = "on"
	}
	return envelope("system", "ledctrl", seq, map[string]any{
		"led_node": p.Node, "led_mode": mode,
		"led_on_time": 500, "led_off_time": 500, "loop_times": 0, "interval_time": 0,
	}), nil
}

// preResume only allows resuming a paused print.
func preResume(state map[string]any) error {
	switch gcodeState(state) {
	case "":
		return Precondition(ReasonStateUnknown)
	case "PAUSE":
		return preResumeError(state)
	}
	return Precondition(ReasonNotPaused)
}

// ReasonErrorRequiresStop is the reason a resume is refused while a print_error whose policy is stop-only is active.
const ReasonErrorRequiresStop = "error_requires_stop"

// xcamModule is the HMS module of the camera (AI) detections: nozzle clog, spaghetti, first layer. The printer pauses
// for them so a person can look; its own screen offers resume, so the plain resume does too.
const xcamModule = "0C"

// preResumeError applies the HMS stop-only policy to the plain resume: a print_error of a thermal, heater, motion or
// unknown module may only be stopped, exactly as hms_resume would be refused for it. AMS and camera print_errors
// keep their resume path.
func preResumeError(state map[string]any) error {
	for _, m := range activeMessages(state) {
		if m.Kind == hms.KindPrintError && !isAMSModule(m) && !strings.HasPrefix(m.Code, xcamModule) {
			return Precondition(ReasonErrorRequiresStop)
		}
	}
	return nil
}
