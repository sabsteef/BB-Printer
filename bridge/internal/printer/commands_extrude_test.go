package printer

import "testing"

// extrudeState: extruder 0 (right, PLA) and 1 (left, TPU) with the given active id and current temperatures.
func extrudeState(gcode string, active, cur0, cur1 int, mut func(pr map[string]any)) map[string]any {
	return ctrlState(gcode, func(pr map[string]any) {
		ext := asMap(asMap(pr["device"])["extruder"])
		ext["state"] = float64(0x8002 | active<<4)
		info := ext["info"].([]any)
		asMap(info[0])["temp"] = float64(250<<16 | cur0)
		asMap(info[1])["temp"] = float64(250<<16 | cur1)
		if mut != nil {
			mut(pr)
		}
	})
}

func TestExtrudeTemplate(t *testing.T) {
	if g := gcodeOf(t, ActionExtrude, map[string]any{"extruder": 0, "dir": "in"}); g != "M83 \nG1 E10.0 F900\n" {
		t.Errorf("in: %q", g)
	}
	if g := gcodeOf(t, ActionExtrude, map[string]any{"extruder": 1, "dir": "out"}); g != "M83 \nG1 E-10.0 F900\n" {
		t.Errorf("out: %q", g)
	}
}

func TestExtrudeBuildRejects(t *testing.T) {
	bad := map[string]any{
		"no params":       nil,
		"no dir":          map[string]any{"extruder": 0},
		"no extruder":     map[string]any{"dir": "in"},
		"extruder 2":      map[string]any{"extruder": 2, "dir": "in"},
		"extruder -1":     map[string]any{"extruder": -1, "dir": "in"},
		"bad dir":         map[string]any{"extruder": 0, "dir": "up"},
		"length field":    map[string]any{"extruder": 0, "dir": "in", "length": 100},
		"feedrate field":  map[string]any{"extruder": 0, "dir": "in", "feed": 9000},
		"gcode field":     map[string]any{"extruder": 0, "dir": "in", "gcode": "M104 S300"},
		"string extruder": map[string]any{"extruder": "0", "dir": "in"},
	}
	for name, params := range bad {
		if _, err := build(t, ActionExtrude, params); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestExtrudeSpecFlags(t *testing.T) {
	spec, ok := Lookup(ActionExtrude)
	if !ok || !spec.Public || spec.Safety || spec.Pre == nil || spec.Check == nil || !motionActions[ActionExtrude] {
		t.Fatalf("%+v", spec)
	}
}

func TestExtrudePreconditions(t *testing.T) {
	spec, _ := Lookup(ActionExtrude)
	right := map[string]any{"extruder": 0, "dir": "in"}
	left := map[string]any{"extruder": 1, "dir": "out"}
	run := func(state map[string]any, params map[string]any) error {
		if err := spec.Pre(state); err != nil {
			return err
		}
		return spec.Check(state, rawParams(t, params))
	}
	cases := []struct {
		name   string
		state  map[string]any
		params map[string]any
		want   string // empty = accepted
	}{
		{"right active hot", extrudeState("IDLE", 0, 231, 40, nil), right, ""},
		{"left active hot (TPU min 200)", extrudeState("FINISH", 1, 40, 205, nil), left, ""},
		{"exactly 190 PLA", extrudeState("IDLE", 0, 190, 40, nil), right, ""},
		{"right cold", extrudeState("IDLE", 0, 189, 40, nil), right, ReasonNozzleCold},
		{"TPU below material min", extrudeState("IDLE", 1, 40, 195, nil), left, ReasonNozzleCold},
		{"inactive chosen", extrudeState("IDLE", 1, 231, 231, nil), right, ReasonExtruderInactive},
		{"active state missing", extrudeState("IDLE", 0, 231, 231, func(pr map[string]any) {
			delete(asMap(asMap(pr["device"])["extruder"]), "state")
		}), right, ReasonExtruderInactive},
		{"printing", extrudeState("RUNNING", 0, 231, 40, nil), right, ReasonBusy},
		{"paused", extrudeState("PAUSE", 0, 231, 40, nil), right, ReasonBusy},
		{"state unknown", map[string]any{"print": map[string]any{}}, right, ReasonStateUnknown},
		{"filament change", extrudeState("IDLE", 0, 231, 40, func(pr map[string]any) { pr["ams_status"] = float64(258) }), right, ReasonFilamentChange},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := run(c.state, c.params)
			if c.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			mustReason(t, err, c.want)
		})
	}
}

func TestExtrudeSingleNozzleReport(t *testing.T) {
	spec, _ := Lookup(ActionExtrude)
	single := map[string]any{"print": map[string]any{"gcode_state": "IDLE", "nozzle_temper": float64(220)}}
	if err := spec.Check(single, rawParams(t, map[string]any{"extruder": 0, "dir": "in"})); err != nil {
		t.Fatal(err)
	}
	mustReason(t, spec.Check(single, rawParams(t, map[string]any{"extruder": 1, "dir": "in"})), ReasonExtruderUnknown)
	cold := map[string]any{"print": map[string]any{"gcode_state": "IDLE", "nozzle_temper": float64(80)}}
	mustReason(t, spec.Check(cold, rawParams(t, map[string]any{"extruder": 0, "dir": "in"})), ReasonNozzleCold)
}
