package printer

import "strings"

// External spool holders as AMS ids in printer reports: 255 feeds the right extruder, 254 the left.
const (
	ExternalSpoolRight = 255
	ExternalSpoolLeft  = 254
)

// MaterialFamily normalizes a filament type to its base family, e.g. "PLA Matte" -> "PLA".
func MaterialFamily(material string) string {
	fields := strings.Fields(strings.ToUpper(material))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// MaterialAllowedOn reports whether a filament may be fed from the given AMS unit.
// Flexible TPU is only allowed on the right external spool.
func MaterialAllowedOn(material string, amsID int) bool {
	if IsFlexible(material) {
		return amsID == ExternalSpoolRight
	}
	return true
}

// IsFlexible reports TPU and its relatives (TPE, PEBA and variants such as "TPU-AMS"), which only the right
// external spool may feed.
func IsFlexible(material string) bool {
	f := MaterialFamily(material)
	for _, p := range []string{"TPU", "TPE", "PEBA"} {
		if strings.HasPrefix(f, p) {
			return true
		}
	}
	return false
}

// tempBands groups material families by nozzle temperature class (1 about 190-230 C, 2 about 230-270 C, 3 above).
// Project-chosen from the generic Bambu profiles as recalled, not re-fetched: LIVE/verify.
var tempBands = map[string]int{
	"PLA": 1, "PVA": 1, "BVOH": 1, "SUPPORT": 1,
	"PETG": 2, "PET": 2, "HIPS": 2, "ABS": 2, "ASA": 2,
	"PC": 3, "PA": 3, "PAHT": 3, "PPA": 3, "PPS": 3,
}

// TempBand returns the nozzle temperature class of a material, 0 when unknown. Flexible filaments and carbon or
// glass filled variants are unknown on purpose: they are never interchangeable.
func TempBand(material string) int {
	return tempBands[MaterialFamily(material)]
}
