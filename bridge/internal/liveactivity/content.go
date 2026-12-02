package liveactivity

import (
	"strconv"
	"time"

	"lanbridge/internal/hms"
)

// Content-state values of the contract (notes/architecture/2026-11-30-live-activity-push.md).
const (
	StatePrinting  = "printing"
	StatePaused    = "paused"
	StatePreparing = "preparing"
	StateFinished  = "finished"
	StateFailed    = "failed"
	StateError     = "error"

	sevNone    = "none"
	sevWarning = "warning"
	sevError   = "error"
)

// stageText is the short Dutch stage line per state.
var stageText = map[string]string{
	StatePrinting:  "Bezig met printen",
	StatePaused:    "Gepauzeerd",
	StatePreparing: "Voorbereiden",
	StateFinished:  "Klaar",
	StateFailed:    "Mislukt",
	StateError:     "Fout",
}

// ContentState is the shared Live Activity state; the JSON matches the app's Codable type.
type ContentState struct {
	State        string `json:"state"`
	Progress     int    `json:"progress"`
	RemainingMin int    `json:"remaining_min"`
	Layer        int    `json:"layer"`
	TotalLayers  int    `json:"total_layers"`
	EndsAt       int64  `json:"ends_at"`
	Stage        string `json:"stage,omitempty"`
	ActiveNozzle string `json:"active_nozzle,omitempty"`
	HMSSeverity  string `json:"hms_severity"`
}

// Attributes are the static activity attributes.
type Attributes struct {
	PrinterName string `json:"printer_name"`
	JobName     string `json:"job_name"`
}

// phase classifies a gcode_state for the tracker.
type phase int

const (
	phaseIdle phase = iota
	phaseActive
	phaseDone
	phaseFailed
)

func phaseOf(gcode string) phase {
	switch gcode {
	case "PREPARE", "RUNNING", "PAUSE":
		return phaseActive
	case "FINISH":
		return phaseDone
	case "FAILED":
		return phaseFailed
	}
	return phaseIdle
}

// observation is what the tracker reads from a snapshot.
type observation struct {
	phase phase
	cs    ContentState
	job   string
}

// observe builds the content state of a snapshot at time now.
func observe(state map[string]any, now time.Time) observation {
	pr, _ := state["print"].(map[string]any)
	gcode, _ := pr["gcode_state"].(string)
	ph := phaseOf(gcode)
	sev := severity(state)

	cs := ContentState{HMSSeverity: sev, ActiveNozzle: activeNozzle(pr)}
	switch gcode {
	case "PREPARE":
		cs.State = StatePreparing
	case "PAUSE":
		cs.State = StatePaused
		if sev == sevError {
			cs.State = StateError
		}
	case "FINISH":
		cs.State = StateFinished
	case "FAILED":
		cs.State = StateFailed
	default:
		cs.State = StatePrinting
	}
	cs.Stage = stageText[cs.State]
	cs.Progress = clamp(intOf(pr["mc_percent"]), 0, 100)
	cs.RemainingMin = max(intOf(pr["mc_remaining_time"]), 0)
	cs.Layer = max(intOf(pr["layer_num"]), 0)
	cs.TotalLayers = max(intOf(pr["total_layer_num"]), 0)
	if cs.State == StateFinished {
		cs.Progress, cs.RemainingMin = 100, 0
	}
	cs.EndsAt = now.Add(time.Duration(cs.RemainingMin) * time.Minute).Unix()

	job, _ := pr["subtask_name"].(string)
	if job == "" {
		job, _ = pr["gcode_file"].(string)
	}
	return observation{phase: ph, cs: cs, job: job}
}

// severity maps the active HMS and print_error messages to none, warning or error.
func severity(state map[string]any) string {
	out := sevNone
	for _, m := range hms.Visible(state, func(hms.Kind, string) string { return "" }) {
		switch m.Severity {
		case hms.SeverityFatal, hms.SeveritySerious:
			return sevError
		case hms.SeverityCommon:
			out = sevWarning
		}
	}
	return out
}

// activeNozzle reads the active extruder from device.extruder.state: (state >> 4) & 0xF, 0 right, 1 left.
func activeNozzle(pr map[string]any) string {
	dev, _ := pr["device"].(map[string]any)
	ext, _ := dev["extruder"].(map[string]any)
	v, ok := ext["state"]
	if !ok {
		return ""
	}
	switch (intOf(v) >> 4) & 0xF {
	case 0:
		return "right"
	case 1:
		return "left"
	}
	return ""
}

func intOf(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case string:
		i, _ := strconv.Atoi(n)
		return i
	}
	return 0
}

func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }

// routineEqual reports whether two states differ in nothing a routine update would show.
func routineEqual(a, b ContentState) bool {
	return a.Progress == b.Progress && a.Layer == b.Layer && a.RemainingMin == b.RemainingMin
}
