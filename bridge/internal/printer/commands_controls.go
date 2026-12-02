package printer

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// Device-control actions (dashboard tiles): temperatures, fans, XYZ jog and home. The client only names an enum and a
// number; every MQTT payload and every G-code line is built here from fixed templates with validated values.
// Command formats follow Bambu Studio (AGPL, read only): set_nozzle_temp, set_bed_temp, set_ctt, M106 and G91/G1/G28
// via gcode_line. Anything not yet seen on the H2D is marked LIVE.
const (
	ActionNozzleTemp  = "nozzle_temp"
	ActionBedTemp     = "bed_temp"
	ActionChamberTemp = "chamber_temp"
	ActionFan         = "fan"
	ActionJog         = "jog"
	ActionHome        = "home"
	ActionExtrude     = "extrude"
)

// Reason codes of the control actions.
const (
	ReasonNotPrinting       = "printer_not_printing"
	ReasonTempRange         = "temperature_out_of_range"
	ReasonTempMaterial      = "temperature_exceeds_loaded_material"
	ReasonHeaterOffPrinting = "heater_off_during_print"
	ReasonNoChamberHeater   = "chamber_heater_unsupported"
	ReasonChamberMaterial   = "chamber_temp_exceeds_loaded_material"
	ReasonPlateClear        = "plate_clear_required"
	ReasonNotHomed          = "not_homed"
	ReasonTooFast           = "too_fast"
	ReasonTempDrop          = "temp_drop_during_print"
	ReasonFilamentChange    = "filament_change_active"
	ReasonNozzleCold        = "nozzle_cold"
	ReasonExtruderInactive  = "extruder_not_active"
)

const (
	bedTempMin     = 30
	bedTempMax     = 120 // H2D bed limit (LIVE)
	chamberTempMin = 40  // Bambu Studio: set_ctt below 40 is reset to 0 by the printer (errno -4)
	chamberTempMax = 65  // H2D chamber limit (LIVE)
	// chamberSoftLimit is the chamber target above which a heat-sensitive loaded filament is refused (Studio warns at
	// soft temperature - 5, 43 when unknown; this is the project-chosen conservative value).
	chamberSoftLimit = 40
	// unknownNozzleCap and unknownChamberCap apply when the material in an extruder is not known.
	unknownNozzleCap  = 240
	unknownChamberCap = chamberSoftLimit
	// maxDropDuringPrint is the largest allowed target decrease while a print runs.
	maxDropDuringPrint = 30
	// zMinusConfirmStep: Z minus raises the bed towards the nozzle; steps above this need plate_clear (Studio offers
	// 10 mm bed up, LIVE: minus = bed up).
	zMinusConfirmStep = 1.0
	fanStep           = 10
	feedXY            = 3000 // mm/min, Studio jog feedrates (LIVE)
	feedZ             = 1500
	// extrudeLength and feedE are fixed: manual extrude moves 10 mm of filament at 900 mm/min (Studio axis control for
	// E, LIVE: values from memory of the Studio template, unconfirmed on the H2D).
	extrudeLength = 10
	feedE         = 900
	// extrudeMinTemp is the lowest nozzle temperature (current, not target) that allows a manual extrude, further
	// raised to the minimum of the loaded material.
	extrudeMinTemp = 190
)

// fanIndex maps the API name to the M106 P index of Bambu Studio (1 part cooling, 2 aux, 3 chamber). LIVE: the H2D
// may prefer the newer set_fan fan_index/speed command; its speed unit is unconfirmed, so it is not used.
var fanIndex = map[string]int{"part": 1, "aux": 2, "chamber": 3}

// nozzleMinPrint is the lowest nozzle target allowed during a print per material family. Project-chosen
// conservative values (Studio has no fixed table), LIVE/verify against the filament profiles.
var nozzleMinPrint = map[string]int{
	"PLA": 190, "PLA-CF": 200, "PETG": 220, "PETG-CF": 220, "PET-CF": 260, "ABS": 240, "ASA": 240,
	"PC": 260, "PA": 260, "PA-CF": 270, "PAHT-CF": 280, "PPA-CF": 280, "PPS": 290, "PPS-CF": 290,
	"TPU": 200, "PVA": 190, "BVOH": 190, "HIPS": 220, "SUPPORT": 190,
}

// motionActions are throttled to one request per motionMinGap each.
var motionActions = map[string]bool{ActionJog: true, ActionHome: true, ActionExtrude: true}

// heatSensitive materials must not sit in a heated chamber (families, upper case).
var heatSensitive = map[string]bool{"PLA": true, "TPU": true, "PVA": true, "BVOH": true, "SUPPORT": true}

var jogSteps = map[string]map[float64]bool{
	"x": {1: true, 10: true},
	"y": {1: true, 10: true},
	"z": {0.1: true, 1: true, 10: true},
}

type nozzleTempParams struct {
	Extruder *int `json:"extruder"` // 0 right (main), 1 left
	Temp     *int `json:"temp"`
}

type homeParams struct {
	PlateClear *bool `json:"plate_clear"` // the operator confirmed the plate is empty
}

type extrudeParams struct {
	Extruder *int   `json:"extruder"` // 0 right (main), 1 left
	Dir      string `json:"dir"`      // in (feed), out (retract)
}

type tempParams struct {
	Temp *int `json:"temp"`
}

type fanParams struct {
	Fan     string `json:"fan"`
	Percent *int   `json:"percent"`
}

type jogParams struct {
	Axis string   `json:"axis"` // x, y, z
	Dir  string   `json:"dir"`  // plus, minus: printer coordinates (Z plus = bed down, LIVE)
	Step *float64 `json:"step"`
	// PlateClear is the operator's confirmation that the plate is empty; required for Z minus above zMinusConfirmStep.
	PlateClear *bool `json:"plate_clear"`
}

var controlSpecs = map[string]Spec{
	ActionNozzleTemp:  {Public: true, Pre: preControl, Check: checkNozzleTemp, Build: buildNozzleTemp},
	ActionBedTemp:     {Public: true, Pre: preControl, Check: checkBedTemp, Build: buildBedTemp},
	ActionChamberTemp: {Public: true, Pre: preControl, Check: checkChamberTemp, Build: buildChamberTemp},
	ActionFan:         {Public: true, Pre: preControl, Build: buildFan},
	ActionJog:         {Public: true, Pre: preMotion, Check: checkJog, Build: buildJog},
	ActionHome:        {Public: true, Pre: preMotion, Check: checkHome, Build: buildHome},
	ActionExtrude:     {Public: true, Pre: preMotion, Check: checkExtrude, Build: buildExtrude},
}

// FilamentChangeActive reports a filament change in progress: print.ams_status high byte 1 (0x1xx, e.g. 258, 263).
// The H2D keeps a nozzle hot while it waits for the user; 0x300 (seen idle after an interrupted change) is not
// active. LIVE finding.
func FilamentChangeActive(state map[string]any) bool {
	n, ok := asInt(printSection(state)["ams_status"])
	return ok && (n>>8)&0xFF == 1
}

// preControl: state known and no filament change running.
func preControl(state map[string]any) error {
	if err := preAMSStateKnown(state); err != nil {
		return err
	}
	if FilamentChangeActive(state) {
		return Precondition(ReasonFilamentChange)
	}
	return nil
}

// preMotion: idle printer and no filament change running.
func preMotion(state map[string]any) error {
	if err := preAMSIdle(state); err != nil {
		return err
	}
	if FilamentChangeActive(state) {
		return Precondition(ReasonFilamentChange)
	}
	return nil
}

// preSpeed allows a speed level change only while a print runs or is paused.
func preSpeed(state map[string]any) error {
	switch gcodeState(state) {
	case "":
		return Precondition(ReasonStateUnknown)
	case "RUNNING", "PAUSE":
		return nil
	}
	return Precondition(ReasonNotPrinting)
}

// printActive is true while the printer prepares, prints or is paused.
func printActive(state map[string]any) bool {
	s := gcodeState(state)
	return s != "" && !isIdleState(s)
}

func tempValue(p *int, lo, hi int) (int, error) {
	if p == nil {
		return 0, invalid("temp is required")
	}
	if *p != 0 && (*p < lo || *p > hi) {
		return 0, invalid("temp must be 0 (off) or %d-%d", lo, hi)
	}
	return *p, nil
}

func buildNozzleTemp(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[nozzleTempParams](raw)
	if err != nil {
		return nil, err
	}
	if p.Extruder == nil || *p.Extruder < 0 || *p.Extruder > 1 {
		return nil, invalid("extruder must be 0 (right) or 1 (left)")
	}
	t, err := tempValue(p.Temp, nozzleTempMin, nozzleTempMax)
	if err != nil {
		return nil, err
	}
	return envelope("print", "set_nozzle_temp", seq, map[string]any{"extruder_index": *p.Extruder, "target_temp": t}), nil
}

func buildBedTemp(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[tempParams](raw)
	if err != nil {
		return nil, err
	}
	t, err := tempValue(p.Temp, bedTempMin, bedTempMax)
	if err != nil {
		return nil, err
	}
	return envelope("print", "set_bed_temp", seq, map[string]any{"temp": t}), nil
}

func buildChamberTemp(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[tempParams](raw)
	if err != nil {
		return nil, err
	}
	t, err := tempValue(p.Temp, chamberTempMin, chamberTempMax)
	if err != nil {
		return nil, err
	}
	return envelope("print", "set_ctt", seq, map[string]any{"ctt_val": t}), nil
}

func buildFan(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[fanParams](raw)
	if err != nil {
		return nil, err
	}
	idx, ok := fanIndex[p.Fan]
	if !ok {
		return nil, invalid("fan must be part, aux or chamber")
	}
	if p.Percent == nil || *p.Percent < 0 || *p.Percent > 100 || *p.Percent%fanStep != 0 {
		return nil, invalid("percent must be 0-100 in steps of %d", fanStep)
	}
	pwm := (*p.Percent*255 + 50) / 100
	line := fmt.Sprintf("M106 P%d S%d \n", idx, pwm)
	return envelope("print", "gcode_line", seq, map[string]any{"param": line}), nil
}

func buildJog(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[jogParams](raw)
	if err != nil {
		return nil, err
	}
	steps, ok := jogSteps[p.Axis]
	if !ok {
		return nil, invalid("axis must be x, y or z")
	}
	sign := ""
	switch p.Dir {
	case "plus":
	case "minus":
		sign = "-"
	default:
		return nil, invalid("dir must be plus or minus")
	}
	if p.Step == nil || !steps[*p.Step] {
		return nil, invalid("step is not allowed for this axis")
	}
	if p.Axis == "z" && p.Dir == "minus" && *p.Step > zMinusConfirmStep && (p.PlateClear == nil || !*p.PlateClear) {
		return nil, Precondition(ReasonPlateClear)
	}
	feed := feedXY
	if p.Axis == "z" {
		feed = feedZ
	}
	// Soft limits stay on (M211 X1 Y1 Z1) so the firmware clamps the move; R restores them. Template from Studio.
	line := fmt.Sprintf("M211 S \nM211 X1 Y1 Z1\nM1002 push_ref_mode\nG91 \nG1 %s%s%s F%d\nM1002 pop_ref_mode\nM211 R\n",
		upperAxis(p.Axis), sign, strconv.FormatFloat(*p.Step, 'f', 1, 64), feed)
	return envelope("print", "gcode_line", seq, map[string]any{"param": line}), nil
}

func buildHome(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[homeParams](raw)
	if err != nil {
		return nil, err
	}
	if p.PlateClear == nil || !*p.PlateClear {
		return nil, invalid("plate_clear must be true")
	}
	return envelope("print", "gcode_line", seq, map[string]any{"param": "G28 \n"}), nil
}

// checkHome refuses homing unless the operator confirmed an empty plate (the toolhead drops towards the bed).
func checkHome(_ map[string]any, raw json.RawMessage) error {
	p, err := decodeParams[homeParams](raw)
	if err != nil {
		return err
	}
	if p.PlateClear == nil || !*p.PlateClear {
		return Precondition(ReasonPlateClear)
	}
	return nil
}

// homedMask is bits 0-2 of print.home_flag: X, Y, Z homed (Bambu Studio DevAxis.h). The report value is a signed
// 32-bit integer (an idle printer showed a negative number), so it is read as uint32.
const homedMask = 0b111

// Homed reports whether all three axes are homed. A missing or unreadable flag counts as not homed; Studio treats
// 0 as "unknown, assume homed", which is not safe enough for motion here.
func Homed(state map[string]any) bool {
	n, ok := asInt(printSection(state)["home_flag"])
	return ok && uint32(n)&homedMask == homedMask
}

func checkJog(state map[string]any, raw json.RawMessage) error {
	if _, err := buildJog(raw, "0"); err != nil {
		return err
	}
	if !Homed(state) {
		return Precondition(ReasonNotHomed)
	}
	return nil
}

func upperAxis(a string) string { return map[string]string{"x": "X", "y": "Y", "z": "Z"}[a] }

// extruderMaterial returns the material family loaded in the given extruder (from its snow tray ref).
func extruderMaterial(state map[string]any, extruder int) (string, bool) {
	for _, e := range asList(asMap(asMap(printSection(state)["device"])["extruder"])["info"]) {
		em := asMap(e)
		if id, ok := asInt(em["id"]); !ok || id != extruder {
			continue
		}
		snow, ok := asInt(em["snow"])
		if !ok {
			return "", false
		}
		ref := decodeTrayRef(snow)
		for _, t := range Trays(state) {
			if t.AMSID == ref[0] && t.SlotID == ref[1] && t.Type != "" {
				return MaterialFamily(t.Type), true
			}
		}
	}
	return "", false
}

// extruderIDs lists the extruders the report knows; a report without the device section has extruder 0 only.
func extruderIDs(state map[string]any) []int {
	ids := []int{}
	for _, e := range asList(asMap(asMap(printSection(state)["device"])["extruder"])["info"]) {
		if id, ok := asInt(asMap(e)["id"]); ok {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return []int{0}
	}
	return ids
}

func hasExtruder(state map[string]any, id int) bool {
	info := asList(asMap(asMap(printSection(state)["device"])["extruder"])["info"])
	if len(info) == 0 {
		return id == 0 // single-nozzle report without the device section
	}
	for _, e := range info {
		if n, ok := asInt(asMap(e)["id"]); ok && n == id {
			return true
		}
	}
	return false
}

func checkNozzleTemp(state map[string]any, raw json.RawMessage) error {
	p, err := decodeParams[nozzleTempParams](raw)
	if err != nil || p.Extruder == nil || p.Temp == nil {
		return invalid("extruder and temp are required")
	}
	if !hasExtruder(state, *p.Extruder) {
		return Precondition(ReasonExtruderUnknown)
	}
	if err := checkTempRange(*p.Temp, nozzleTempMin, nozzleTempMax); err != nil {
		return err
	}
	if *p.Temp == 0 && printActive(state) {
		return Precondition(ReasonHeaterOffPrinting)
	}
	fam, known := extruderMaterial(state, *p.Extruder)
	if !known && *p.Temp > unknownNozzleCap {
		return Precondition(ReasonTempMaterial) // unknown loaded material: stay conservative
	}
	if limit, ok := slotTempMax[fam]; known && ok && *p.Temp > limit {
		return Precondition(ReasonTempMaterial)
	}
	if printActive(state) {
		if min, ok := nozzleMinPrint[fam]; known && ok && *p.Temp < min {
			return Precondition(ReasonTempDrop)
		}
		if dropsTooFar(*p.Temp, nozzleTarget(state, *p.Extruder)) {
			return Precondition(ReasonTempDrop)
		}
	}
	return nil
}

// dropsTooFar reports a new target more than maxDropDuringPrint below the current non-zero target.
func dropsTooFar(next, current int) bool { return current > 0 && next < current-maxDropDuringPrint }

// nozzleTarget reads the current target of an extruder (device.extruder.info[].temp = target<<16 | current).
func nozzleTarget(state map[string]any, extruder int) int {
	for _, e := range asList(asMap(asMap(printSection(state)["device"])["extruder"])["info"]) {
		em := asMap(e)
		if id, ok := asInt(em["id"]); ok && id == extruder {
			packed, _ := asInt(em["temp"])
			return int(uint32(packed)>>16) & 0xFFFF
		}
	}
	if extruder == 0 {
		t, _ := asInt(printSection(state)["nozzle_target_temper"])
		return t
	}
	return 0
}

func checkBedTemp(state map[string]any, raw json.RawMessage) error {
	p, err := decodeParams[tempParams](raw)
	if err != nil || p.Temp == nil {
		return invalid("temp is required")
	}
	if err := checkTempRange(*p.Temp, bedTempMin, bedTempMax); err != nil {
		return err
	}
	if *p.Temp == 0 && printActive(state) {
		return Precondition(ReasonHeaterOffPrinting)
	}
	if printActive(state) {
		target, _ := asInt(printSection(state)["bed_target_temper"])
		if dropsTooFar(*p.Temp, target) {
			return Precondition(ReasonTempDrop)
		}
	}
	return nil
}

func checkChamberTemp(state map[string]any, raw json.RawMessage) error {
	p, err := decodeParams[tempParams](raw)
	if err != nil || p.Temp == nil {
		return invalid("temp is required")
	}
	if !ChamberHeaterSupported(state) {
		return Precondition(ReasonNoChamberHeater)
	}
	if err := checkTempRange(*p.Temp, chamberTempMin, chamberTempMax); err != nil {
		return err
	}
	if *p.Temp > unknownChamberCap {
		for _, id := range extruderIDs(state) {
			// an unknown material counts as heat sensitive
			if fam, ok := extruderMaterial(state, id); !ok || heatSensitive[fam] {
				return Precondition(ReasonChamberMaterial)
			}
		}
	}
	return nil
}

func checkTempRange(t, lo, hi int) error {
	if t != 0 && (t < lo || t > hi) {
		return Precondition(ReasonTempRange)
	}
	return nil
}

// ChamberHeaterSupported reports an active chamber heater: the report carries print.device.ctc (LIVE: key name from
// community reports, not yet seen on the H2D).
func ChamberHeaterSupported(state map[string]any) bool {
	return asMap(asMap(printSection(state)["device"])["ctc"]) != nil
}

// Warnings lists stable codes the app should show next to an accepted command.
func Warnings(r Request, state map[string]any) []string {
	switch r.Action {
	case ActionNozzleTemp, ActionBedTemp, ActionChamberTemp:
		if printActive(state) {
			return []string{"temperature_change_during_print"}
		}
	}
	return nil
}

func decodeExtrude(raw json.RawMessage) (extrudeParams, error) {
	p, err := decodeParams[extrudeParams](raw)
	if err != nil {
		return p, err
	}
	if p.Extruder == nil || *p.Extruder < 0 || *p.Extruder > 1 {
		return p, invalid("extruder must be 0 (right) or 1 (left)")
	}
	if p.Dir != "in" && p.Dir != "out" {
		return p, invalid("dir must be in or out")
	}
	return p, nil
}

// buildExtrude: relative extrusion of a fixed length. The extruder is not part of the line: the printer extrudes
// with its active extruder, which checkExtrude requires to be the chosen one. LIVE: Studio selects the extruder of
// a dual-nozzle printer first (select_extruder); unconfirmed here, so the bridge never switches it.
func buildExtrude(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeExtrude(raw)
	if err != nil {
		return nil, err
	}
	sign := ""
	if p.Dir == "out" {
		sign = "-"
	}
	line := fmt.Sprintf("M83 \nG1 E%s%d.0 F%d\n", sign, extrudeLength, feedE)
	return envelope("print", "gcode_line", seq, map[string]any{"param": line}), nil
}

// activeExtruder reads the active extruder from device.extruder.state: (state >> 4) & 0xF. A report without the
// device section is a single-nozzle printer whose only extruder is active.
func activeExtruder(state map[string]any) (int, bool) {
	ext := asMap(asMap(printSection(state)["device"])["extruder"])
	if len(asList(ext["info"])) == 0 {
		return 0, true
	}
	n, ok := asInt(ext["state"])
	return (n >> 4) & 0xF, ok
}

// nozzleCurrent reads the current temperature of an extruder (device.extruder.info[].temp low 16 bits).
func nozzleCurrent(state map[string]any, extruder int) (int, bool) {
	for _, e := range asList(asMap(asMap(printSection(state)["device"])["extruder"])["info"]) {
		em := asMap(e)
		if id, ok := asInt(em["id"]); ok && id == extruder {
			packed, ok := asInt(em["temp"])
			return int(uint32(packed) & 0xFFFF), ok
		}
	}
	if extruder == 0 {
		if f, ok := printSection(state)["nozzle_temper"].(float64); ok {
			return int(f), true
		}
	}
	return 0, false
}

// checkExtrude: the nozzle must exist, be the active one and be hot enough for the loaded material.
func checkExtrude(state map[string]any, raw json.RawMessage) error {
	p, err := decodeExtrude(raw)
	if err != nil {
		return err
	}
	if !hasExtruder(state, *p.Extruder) {
		return Precondition(ReasonExtruderUnknown)
	}
	if active, ok := activeExtruder(state); !ok || active != *p.Extruder {
		return Precondition(ReasonExtruderInactive)
	}
	min := extrudeMinTemp
	if fam, known := extruderMaterial(state, *p.Extruder); known {
		if m, ok := nozzleMinPrint[fam]; ok && m > min {
			min = m
		}
	}
	if cur, ok := nozzleCurrent(state, *p.Extruder); !ok || cur < min {
		return Precondition(ReasonNozzleCold)
	}
	return nil
}
