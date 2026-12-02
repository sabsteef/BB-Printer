package slicejob

import (
	"bytes"
	"math"
	"strconv"
)

// The gcode runs on a machine with heaters and persistent settings, and it comes from a container we do not
// fully trust. Every M command must be on the allow-list, and every heater command must stay under a ceiling
// the bridge computed itself.
//
// The allow-list is the union of the codes in reference H2D outputs of the pinned slicers (LIVE 2026-11-30 on
// the NAS: Bambu Studio 0.4/0.8 cube, Orca 2-colour MakerWorld 3MF). They come from the machine presets' own
// start/end gcode: motion limits (M201/M203/M205, runtime only), motor current (M17/M18), soft endstops around
// homing (M211), sound (M1006), detection switches (M1015.x), cutter and AMS steps (M481, M620-M630). Never
// allow the persistent or calibration-writing codes (M500 family, M92, M851, M906/M907) or file and firmware
// commands. A slicer bump that adds a code fails closed until it is checked and added here.
var allowedMCodes = func() map[int]bool {
	m := map[int]bool{}
	for _, c := range []int{73, 82, 83, 84, 104, 106, 107, 109, 140, 141, 142, 145, 190, 191, 204, 220, 221, 400, 412,
		481, 620, 621, 622, 623, 624, 625, 628, 629, 630, 900, 901, 960, 991, 992, 993, 1002, 1003, 1004, 1006, 1009,
		1012, 1015, 1026} {
		m[c] = true
	}
	for c := 970; c <= 985; c++ {
		m[c] = true
	}
	return m
}()

// dottedOK lists the codes that may carry a ".N" sub-command (Bambu's M620.1, M620.10, ...).
var dottedOK = map[int]bool{73: true, 145: true, 201: true, 620: true, 621: true, 622: true, 623: true, 970: true,
	982: true, 983: true, 1012: true, 1015: true}

// exactForms are codes that change motion limits, motor current, soft endstops or stored state. They are allowed
// only with exactly the arguments the machine presets' start/end gcode uses (normalised: upper case, single
// spaces, comment removed), so a hostile slicer cannot raise a limit or disable an endstop on its own terms.
var exactForms = map[string]map[string]bool{
	"M17":    set("", "D", "R", "S", "X0.8 Y0.8 Z0.5", "Z0.4"),
	"M18":    set(""),
	"M201":   set("X20000 Y20000 Z500 E5000"),
	"M201.2": set("K1.0"),
	"M203":   set("X1000 Y1000 Z30 E50"),
	"M205":   set("X9.00 Y9.00 Z3.00 E2.50"),
	"M211":   set("X0 Y0 Z0", "Z1"),
	"M500":   set("D1"),
	// Orca wraps the multi-extruder preheat of the idle nozzle in these at each tool change
	"M632": set("S0 W", "S1 W"),
	"M633": set(""),
}

const (
	bedCeiling     = 120 // H2D heated bed
	chamberCeiling = 65  // H2D chamber heater
)

type gcodeLimits struct{ nozzleMax int }

// checkGcodeLine judges one physical line. long reports a line that overflowed the read buffer (64 KiB): its tail
// is unseen and a legitimate slicer never writes one, so it is refused outright, comment or not.
func checkGcodeLine(line []byte, long bool, lim gcodeLimits) *Error {
	if long {
		return invalid("the gcode has a line that is too long to check")
	}
	// \r ends a command for some firmwares: judge each part
	for _, part := range bytes.FieldsFunc(line, func(r rune) bool { return r == '\r' || r == '\n' }) {
		if e := checkGcodeCommand(part, lim); e != nil {
			return e
		}
	}
	return nil
}

func checkGcodeCommand(cmd []byte, lim gcodeLimits) *Error {
	if i := bytes.IndexByte(cmd, ';'); i >= 0 {
		cmd = cmd[:i]
	}
	f := bytes.Fields(bytes.ToUpper(cmd))
	if len(f) == 0 {
		return nil
	}
	first := f[0]
	switch first[0] {
	case 'N', '*': // line numbers and checksums are not used by the slicers
		return invalid("the gcode uses line numbers")
	case 'G', 'T', 'X', 'Y', 'Z', 'E', 'F', 'S':
		return nil
	case 'M':
	default:
		return invalid("the gcode contains an unknown command")
	}
	if forms, exact := exactForms[string(first)]; exact {
		if !forms[string(bytes.Join(f[1:], []byte(" ")))] {
			return invalid("the gcode contains a command that is not allowed (M%s)", safeDigits(first[1:]))
		}
		return nil
	}
	num, dotted, ok := parseMCode(first[1:])
	if !ok || !allowedMCodes[num] || (dotted && !dottedOK[num]) {
		return invalid("the gcode contains a command that is not allowed (M%s)", safeDigits(first[1:]))
	}
	var ceiling float64
	switch num {
	case 104, 109:
		ceiling = float64(lim.nozzleMax)
	case 140, 190:
		ceiling = bedCeiling
	case 141, 191:
		ceiling = chamberCeiling
	default:
		return nil
	}
	for _, p := range f[1:] {
		if (num == 104 || num == 109) && string(p) == "A" {
			continue // bare flag in the H2D start gcode ("M109 S140 A"); carries no temperature
		}
		// One letter and one number, nothing glued: "T0S999" would hide an S word from the check.
		v, err := strconv.ParseFloat(string(p[1:]), 64)
		if p[0] < 'A' || p[0] > 'Z' || err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return invalid("the gcode has a heater parameter that is not a letter and a number (M%d)", num)
		}
		if p[0] != 'S' && p[0] != 'R' {
			continue
		}
		if v < 0 || v > ceiling {
			return invalid("the gcode asks for a temperature outside the allowed range (M%d)", num)
		}
	}
	return nil
}

// parseMCode reads "620" or "620.10".
func parseMCode(b []byte) (num int, dotted, ok bool) {
	head, tail, has := bytes.Cut(b, []byte("."))
	n, err := strconv.Atoi(string(head))
	if err != nil || n < 0 || len(head) > 5 {
		return 0, false, false
	}
	if has {
		if _, err := strconv.Atoi(string(tail)); err != nil {
			return 0, false, false
		}
	}
	return n, has, true
}

func safeDigits(b []byte) string {
	out := make([]byte, 0, 8)
	for _, c := range b {
		if len(out) < 8 && (c >= '0' && c <= '9' || c == '.') {
			out = append(out, c)
		}
	}
	return string(out)
}
