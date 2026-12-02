package printer

import "encoding/json"

// Safety options: door open check and idle heating protection. Facts from Bambu Studio (DeviceManager.cpp
// parse_new_info and command_set_door_open_check, DevPrintOptions.cpp), no code copied:
//   - door: print.cfg bits 20-21 (0 off, 1 warning, 2 pause print, 3 slow down); offered when print.fun bit 12 is
//     set; set with system.set_door_stat {config: 0..3}. Slow down needs fun2 bit 27 and is not offered here.
//   - idle heating protection: print.cfg bits 32-33, offered when print.fun bit 62 is set. The H2D (live,
//     fw 01.04.20.00) does not offer it, so only reading is implemented.
const (
	ActionDoorCheck = "door_check"

	DoorOff     = "off"
	DoorWarning = "warning"
	DoorPause   = "pause"

	cfgBitDoor        = 20
	cfgBitIdleHeating = 32
	funBitDoor        = 12
	funBitIdleHeating = 62
)

var doorModes = []string{DoorOff, DoorWarning, DoorPause}

// SafetySettings is the report view behind GET /api/v1/safety. A value is nil when the report does not show it.
type SafetySettings struct {
	Door        DoorSetting   `json:"door"`
	IdleHeating ToggleSetting `json:"idle_heating"`
}

type DoorSetting struct {
	Supported bool    `json:"supported"`
	Mode      *string `json:"mode"`
}

type ToggleSetting struct {
	Supported bool  `json:"supported"`
	Enabled   *bool `json:"enabled"`
}

func funFlags(pr map[string]any) (uint64, bool) {
	if _, np := cfgFlags(pr); !np {
		return 0, false
	}
	return parseHex(pr["fun"])
}

// SafetySettingsFromReport reads both safety options from a new-format report; an old report offers neither.
func SafetySettingsFromReport(state map[string]any) SafetySettings {
	pr := printSection(state)
	var out SafetySettings
	cfg, np := cfgFlags(pr)
	fun, funOK := funFlags(pr)
	if !np || !funOK {
		return out
	}
	if cfgBit(fun, funBitDoor) {
		out.Door.Supported = true
		if n := cfg >> cfgBitDoor & 3; int(n) < len(doorModes) {
			mode := doorModes[n]
			out.Door.Mode = &mode
		}
	}
	if cfgBit(fun, funBitIdleHeating) {
		out.IdleHeating.Supported = true
		on := cfg>>cfgBitIdleHeating&3 != 0
		out.IdleHeating.Enabled = &on
	}
	return out
}

type doorCheckParams struct {
	Mode string `json:"mode"`
}

func parseDoorCheck(raw json.RawMessage) (int, error) {
	p, err := decodeParams[doorCheckParams](raw)
	if err != nil {
		return 0, err
	}
	for i, m := range doorModes {
		if p.Mode == m {
			return i, nil
		}
	}
	return 0, invalid("mode must be off, warning or pause")
}

// preDoorCheck: idle only like the other settings, and only on a printer that offers it.
func preDoorCheck(state map[string]any) error {
	if err := preMotion(state); err != nil {
		return err
	}
	if !SafetySettingsFromReport(state).Door.Supported {
		return Precondition(ReasonOptionUnsupported)
	}
	return nil
}

func checkDoorCheck(_ map[string]any, raw json.RawMessage) error {
	_, err := parseDoorCheck(raw)
	return err
}

func buildDoorCheck(raw json.RawMessage, seq string) (map[string]any, error) {
	config, err := parseDoorCheck(raw)
	if err != nil {
		return nil, err
	}
	return envelope("system", "set_door_stat", seq, map[string]any{"config": config}), nil
}

var safetySpecs = map[string]Spec{
	ActionDoorCheck: {Pre: preDoorCheck, Check: checkDoorCheck, Build: buildDoorCheck},
}
