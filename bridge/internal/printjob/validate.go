package printjob

import (
	"errors"
	"math"
	"time"

	"bbprinter/internal/printer"
	"bbprinter/internal/threemf"
)

// modelByPrefix maps the first three serial characters to the printer_model_id a sliced 3MF carries.
// H2D: serial prefix 094, 3MF model O1D (protocol notes; LIVE-confirm with a real H2D file).
var modelByPrefix = map[string]string{"094": "O1D"}

const nozzleTolerance = 0.001

// Input is everything Validate looks at. Meta comes from the stored 3MF, Snap and Serial from the printer; nothing
// in it is trusted client data except Req.
type Input struct {
	Req    Request
	Snap   printer.Snapshot
	Now    time.Time
	Serial string
	Meta   threemf.Meta
	MD5    string // of the file; needed for the internal storage
}

// Plan is a validated print start.
type Plan struct {
	Params   printer.ProjectFileParams
	Warnings []Warning
	// Assignments lists "filament_id -> ams_id/slot_id" for the audit log.
	Assignments []MapEntry
}

// Gate runs checks 1 and 2: explicit bed confirmation, then a connected, fresh, idle printer without an error.
// The handler runs it before touching the file so a busy printer costs no storage traffic.
func Gate(req Request, snap printer.Snapshot, now time.Time) error {
	if !req.BedClearConfirm {
		return pre("bed_not_confirmed", "confirm that the print bed is clear")
	}
	return gateState(snap, now)
}

func gateState(snap printer.Snapshot, now time.Time) error {
	if r := printer.StateReason(snap, now); r != "" {
		return pre(r, "printer state is not available")
	}
	if err := printer.CheckPrintable(snap.State); err != nil {
		var pe *printer.PreconditionError
		if errors.As(err, &pe) {
			return pre(pe.Reason, "printer cannot start a print now")
		}
		return err
	}
	return nil
}

// findPlate returns the sliced plate of the meta. Order: file/plate exists (404), then sliced, then model.
func findPlate(meta threemf.Meta, n int) (threemf.Plate, error) {
	for _, p := range meta.Plates {
		if p.Index != n {
			continue
		}
		if !p.Sliced {
			return p, pre("not_sliced", "the plate has no sliced gcode")
		}
		return p, nil
	}
	return threemf.Plate{}, notFound("plate not found in the file")
}

func checkModel(meta threemf.Meta, serial string) error {
	want := ""
	if len(serial) >= 3 {
		want = modelByPrefix[serial[:3]]
	}
	if want == "" || meta.PrinterModel != want {
		return pre("wrong_printer_model", "the file was not sliced for this printer")
	}
	return nil
}

// Validate runs all checks in order; the first failure wins. The result is a Plan or a *Failure.
func Validate(in Input) (Plan, error) {
	if err := Gate(in.Req, in.Snap, in.Now); err != nil {
		return Plan{}, err
	}
	plate, err := findPlate(in.Meta, in.Req.Plate)
	if err != nil {
		return Plan{}, err
	}
	if len(plate.Filaments) == 0 {
		return Plan{}, pre("not_sliced", "the plate lists no filaments")
	}
	if err := checkModel(in.Meta, in.Serial); err != nil {
		return Plan{}, err
	}
	bedWarns, err := checkBedType(in.Req, plate)
	if err != nil {
		return Plan{}, err
	}
	trays := printer.Trays(in.Snap.State)
	entries, err := resolveEntries(in.Req.Mapping, plate, trays)
	if err != nil {
		return Plan{}, err
	}
	as, warns, err := checkAssignments(entries, plate, trays, in.Req.Options.AllowMaterialMismatch)
	if err != nil {
		return Plan{}, err
	}
	w, err := checkNozzles(in.Meta, as, in.Snap.State, in.Req.NozzleUnverifiedAck)
	if err != nil {
		return Plan{}, err
	}
	warns = append(warns, w...)
	warns = append(warns, bedWarns...)
	ix, f := buildIndices(as)
	if f != nil {
		return Plan{}, f
	}
	out := Plan{Warnings: warns}
	out.Params = buildParams(in.Req, in.MD5, plate, ix, as)
	for _, a := range as {
		out.Assignments = append(out.Assignments, MapEntry{FilamentID: a.fil.ID, AMSID: a.tray.AMSID, SlotID: a.tray.SlotID})
	}
	return out, nil
}

// checkBedType refuses a build plate that differs from the sliced one unless the request acknowledges it.
// An unknown sliced type (nothing readable in the file) cannot mismatch.
func checkBedType(req Request, plate threemf.Plate) ([]Warning, error) {
	if req.BedType == "" || plate.BedType == "" || req.BedType == plate.BedType {
		return nil, nil
	}
	if !req.BedTypeMismatchAck {
		return nil, pre("bed_type_mismatch", "the chosen build plate differs from the one the file was sliced for; confirm explicitly to continue")
	}
	return []Warning{{Code: "bed_type_mismatch"}}, nil
}

// resolveEntries applies check 5: exactly one entry per plate filament. An omitted mapping is only allowed for a
// single-filament plate whose extruder has a loaded external spool.
func resolveEntries(given []MapEntry, plate threemf.Plate, trays []printer.Tray) ([]MapEntry, error) {
	if len(given) == 0 {
		if len(plate.Filaments) != 1 {
			return nil, mapping("mapping_required", "mapping_required", "a mapping is required for this plate")
		}
		f := plate.Filaments[0]
		ext := externalFor(f.Extruder)
		if t, ok := findTray(trays, ext, 0); !ok || !t.Loaded || (f.Extruder != 0 && f.Extruder != 1) {
			return nil, mapping("mapping_required", "mapping_required", "load the external spool or map a tray")
		}
		return []MapEntry{{FilamentID: f.ID, AMSID: ext}}, nil
	}
	known := map[int]bool{}
	for _, f := range plate.Filaments {
		known[f.ID] = true
	}
	seen := map[int]bool{}
	for _, m := range given {
		switch {
		case !known[m.FilamentID]:
			return nil, mapping("mapping_incomplete", "unknown_filament", "mapping names a filament the plate does not use")
		case seen[m.FilamentID]:
			return nil, mapping("mapping_incomplete", "duplicate_filament", "a filament is mapped twice")
		}
		seen[m.FilamentID] = true
	}
	for _, f := range plate.Filaments {
		if !seen[f.ID] {
			return nil, mapping("mapping_incomplete", "missing_filament", "every plate filament needs a tray")
		}
	}
	return given, nil
}

func findTray(trays []printer.Tray, ams, slot int) (printer.Tray, bool) {
	for _, t := range trays {
		if t.AMSID == ams && t.SlotID == slot {
			return t, true
		}
	}
	return printer.Tray{}, false
}

// checkAssignments applies checks 5 (shared trays), 6 loaded, 7 extruder, 8 TPU and 9 material, each across all
// filaments before the next, so the reported reason is stable.
func checkAssignments(entries []MapEntry, plate threemf.Plate, trays []printer.Tray, allowMismatch bool) ([]assignment, []Warning, error) {
	byID := map[int]MapEntry{}
	for _, e := range entries {
		byID[e.FilamentID] = e
	}
	as := make([]assignment, 0, len(plate.Filaments))
	for _, f := range plate.Filaments {
		e := byID[f.ID]
		t, ok := findTray(trays, e.AMSID, e.SlotID)
		if isHT(e.AMSID) {
			return nil, nil, pre("ams_ht_unsupported", "AMS HT trays cannot be used for printing yet")
		}
		if !ok || !t.Loaded {
			return nil, nil, pre("tray_empty", "a mapped tray is empty or unknown")
		}
		as = append(as, assignment{fil: f, tray: t})
	}
	if err := checkSharedTrays(as); err != nil {
		return nil, nil, err
	}
	for _, a := range as {
		if a.fil.Extruder != 0 && a.fil.Extruder != 1 {
			return nil, nil, mapping("mapping_incomplete", "extruder_unknown", "the file does not name a valid extruder")
		}
		if a.tray.Extruder < 0 {
			return nil, nil, pre("tray_extruder_unknown", "the extruder of a mapped tray is not known")
		}
		if a.tray.Extruder != a.fil.Extruder {
			return nil, nil, pre("tray_wrong_extruder", "a mapped tray feeds the other extruder")
		}
	}
	for _, a := range as {
		if !printer.MaterialAllowedOn(a.fil.Type, a.tray.AMSID) || !printer.MaterialAllowedOn(a.tray.Type, a.tray.AMSID) {
			return nil, nil, pre("tpu_not_allowed", "TPU is only allowed on the right external spool")
		}
	}
	var warns []Warning
	for _, a := range as {
		if printer.MaterialFamily(a.fil.Type) != printer.MaterialFamily(a.tray.Type) {
			if !allowMismatch {
				return nil, nil, pre("material_mismatch", "a tray holds another material than the plate needs")
			}
			if !printer.SameTempBand(a.fil.Type, a.tray.Type) {
				return nil, nil, pre("material_band_mismatch", "the materials need different nozzle temperatures")
			}
			warns = append(warns, Warning{Code: "material_mismatch", FilamentID: a.fil.ID})
		}
		if colorDist(a.fil.Color, a.tray.Color) > colorMismatchDist {
			warns = append(warns, Warning{Code: "color_mismatch", FilamentID: a.fil.ID})
		}
	}
	return as, warns, nil
}

// checkSharedTrays refuses one tray feeding filaments of different materials.
func checkSharedTrays(as []assignment) error {
	family := map[[2]int]string{}
	for _, a := range as {
		k := [2]int{a.tray.AMSID, a.tray.SlotID}
		f := printer.MaterialFamily(a.fil.Type)
		if prev, ok := family[k]; ok && prev != f {
			return mapping("mapping_incomplete", "duplicate_tray", "one tray is mapped to different materials")
		}
		family[k] = f
	}
	return nil
}

// checkNozzles applies check 10 for every extruder the plate uses. The mounted nozzle comes from the report, the
// wanted one from the 3MF; a value that cannot be read on either side is refused unless the request acknowledges it (LIVE: report field names and the
// 3MF extruder order are unconfirmed).
func checkNozzles(meta threemf.Meta, as []assignment, state map[string]any, ack bool) ([]Warning, error) {
	var warns []Warning
	done := map[int]bool{}
	for _, a := range as {
		e := a.fil.Extruder
		if done[e] {
			continue
		}
		done[e] = true
		want, wok := wantedNozzle(meta.NozzleDiameters, e)
		have, hok := printer.NozzleDiameter(state, e)
		switch {
		case !wok || !hok:
			if !ack {
				return nil, pre("nozzle_unverified", "the nozzle diameter could not be verified; confirm explicitly to continue")
			}
			warns = append(warns, Warning{Code: "nozzle_unverified"})
		case math.Abs(want-have) > nozzleTolerance:
			return nil, pre("nozzle_mismatch", "the mounted nozzle differs from the sliced one")
		}
	}
	return warns, nil
}

func wantedNozzle(d []float64, extruder int) (float64, bool) {
	switch {
	case len(d) == 1:
		return d[0], true
	case extruder >= 0 && extruder < len(d):
		return d[extruder], true
	}
	return 0, false
}

// PreviewInput is what Preview needs.
type PreviewInput struct {
	Plate int
	Snap  printer.Snapshot
	Now   time.Time
	Meta  threemf.Meta
}

// Preview suggests a mapping for a plate. It has no side effects and does not require an idle printer.
func Preview(in PreviewInput) (Suggestion, error) {
	if r := printer.StateReason(in.Snap, in.Now); r != "" {
		return Suggestion{}, pre(r, "printer state is not available")
	}
	plate, err := findPlate(in.Meta, in.Plate)
	if err != nil {
		return Suggestion{}, err
	}
	return Suggest(plate, printer.Trays(in.Snap.State)), nil
}

// IsFailure unwraps a *Failure.
func IsFailure(err error) (*Failure, bool) {
	var f *Failure
	ok := errors.As(err, &f)
	return f, ok
}
