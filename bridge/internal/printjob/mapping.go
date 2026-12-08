package printjob

import (
	"math"
	"strconv"
	"strings"

	"bbprinter/internal/printer"
	"bbprinter/internal/threemf"
)

const (
	amsHTFirst = 128
	amsHTLast  = 135
	// colorMismatchDist is the RGB distance (max about 441) above which a tray colour differs visibly from the plate's.
	colorMismatchDist = 80.0
)

func isHT(id int) bool { return id >= amsHTFirst && id <= amsHTLast }
func isExternal(id int) bool {
	return id == printer.ExternalSpoolLeft || id == printer.ExternalSpoolRight
}

// legacyIndex is the ams_mapping value of a tray: ams*4+slot for AMS 0-3, 254/255 for external spools and -1 for
// an AMS HT, which the legacy index cannot express (ams_mapping2 carries it; LIVE).
func legacyIndex(ams, slot int) int {
	switch {
	case ams >= 0 && ams <= 3:
		return ams*4 + slot
	case isExternal(ams):
		return ams
	}
	return -1
}

// ref is the ams_mapping2 value of a tray.
func ref(ams, slot int) printer.AMSRef {
	if isExternal(ams) || isHT(ams) {
		slot = printer.ExternalSpoolSlot
	}
	return printer.AMSRef{AMSID: ams, SlotID: slot}
}

// externalFor returns the external spool that feeds an extruder: 255 right (0), 254 left (1).
func externalFor(extruder int) int {
	if extruder == 1 {
		return printer.ExternalSpoolLeft
	}
	return printer.ExternalSpoolRight
}

// Indices builds the per-project-filament arrays. Position i is the 0-based project filament index; filaments the
// plate does not use stay -1 / {255,255}.
type Indices struct {
	AMSMapping  []int
	AMSMapping2 []printer.AMSRef
	UseAMS      bool
}

type assignment struct {
	fil  threemf.Filament
	tray printer.Tray
}

func buildIndices(as []assignment) (Indices, *Failure) {
	n := 0
	for _, a := range as {
		n = max(n, a.fil.Index+1)
	}
	if n < 1 || n > maxFilament {
		return Indices{}, mapping("mapping_incomplete", "too_many_filaments", "plate filament index out of range")
	}
	ix := Indices{AMSMapping: make([]int, n), AMSMapping2: make([]printer.AMSRef, n)}
	for i := range n {
		ix.AMSMapping[i] = -1
		ix.AMSMapping2[i] = printer.AMSRef{AMSID: printer.Unused, SlotID: printer.Unused}
	}
	for _, a := range as {
		i := a.fil.Index
		ix.AMSMapping[i] = legacyIndex(a.tray.AMSID, a.tray.SlotID)
		ix.AMSMapping2[i] = ref(a.tray.AMSID, a.tray.SlotID)
		if !isExternal(a.tray.AMSID) {
			ix.UseAMS = true
		}
	}
	return ix, nil
}

// compatible reports whether a tray can feed a filament by extruder, material placement and material family.
func compatible(f threemf.Filament, t printer.Tray) bool {
	return t.Loaded && !isHT(t.AMSID) && t.Extruder == f.Extruder &&
		printer.MaterialAllowedOn(f.Type, t.AMSID) && printer.MaterialAllowedOn(t.Type, t.AMSID) &&
		printer.MaterialFamily(f.Type) == printer.MaterialFamily(t.Type)
}

// colorDist is the RGB distance between two colours ("#RRGGBBAA" or "RRGGBBAA"); unknown colours are far apart.
func colorDist(a, b string) float64 {
	ar, ag, ab, ok1 := rgb(a)
	br, bg, bb, ok2 := rgb(b)
	if !ok1 || !ok2 {
		return math.MaxFloat64
	}
	return math.Sqrt(sq(ar-br) + sq(ag-bg) + sq(ab-bb))
}

func sq(x float64) float64 { return x * x }

func rgb(s string) (r, g, b float64, ok bool) {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 && len(s) != 8 {
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(s[:6], 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return float64(v >> 16 & 0xFF), float64(v >> 8 & 0xFF), float64(v & 0xFF), true
}

// Warning is a non-blocking finding about a mapping.
type Warning struct {
	Code       string `json:"code"`
	FilamentID int    `json:"filament_id,omitempty"`
}

// Suggestion is the pre-filled mapping of a plate.
type Suggestion struct {
	Plate    int        `json:"plate"`
	Mapping  []MapEntry `json:"mapping"`
	Warnings []Warning  `json:"warnings"`
	// BedType is the plate type the file was sliced for ("" unknown); BedTypes lists the allowed choices.
	BedType  string   `json:"bed_type"`
	BedTypes []string `json:"bed_types"`
}

// Suggest matches plate filaments to loaded trays by material, extruder and nearest colour. A filament without a
// compatible tray stays unmapped and gets a no_match warning.
func Suggest(plate threemf.Plate, trays []printer.Tray) Suggestion {
	s := Suggestion{Plate: plate.Index, Mapping: []MapEntry{}, Warnings: []Warning{}, BedType: plate.BedType, BedTypes: printer.BedTypes}
	used := map[[2]int]bool{}
	for _, f := range plate.Filaments {
		best, bestDist := -1, math.MaxFloat64
		for i, t := range trays {
			if used[[2]int{t.AMSID, t.SlotID}] || !compatible(f, t) {
				continue
			}
			if d := colorDist(f.Color, t.Color); best < 0 || d < bestDist {
				best, bestDist = i, d
			}
		}
		if best < 0 {
			s.Warnings = append(s.Warnings, Warning{Code: "no_match", FilamentID: f.ID})
			continue
		}
		t := trays[best]
		used[[2]int{t.AMSID, t.SlotID}] = true
		s.Mapping = append(s.Mapping, MapEntry{FilamentID: f.ID, AMSID: t.AMSID, SlotID: t.SlotID})
		if bestDist > colorMismatchDist {
			s.Warnings = append(s.Warnings, Warning{Code: "color_mismatch", FilamentID: f.ID})
		}
	}
	return s
}
