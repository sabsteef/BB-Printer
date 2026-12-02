package threemf

import "strings"

// Canonical build plate types, the strings print.project_file takes as bed_type (as the official
// app uses them; LIVE: the printer's acceptance is unconfirmed).
const (
	BedCool     = "cool_plate"
	BedEng      = "eng_plate"
	BedHighTemp = "hot_plate"
	BedTextured = "textured_plate"
	// BedSuperTack is the cool plate with the SuperTack coating (config name
	// "cool_plate_supertack", gcode "supertack_plate").
	BedSuperTack = "supertack_plate"
)

// bedAliases maps the spellings found in 3MF files to a canonical type. plate_N.json carries the gcode
// strings (LIVE: "bed_type"), project_settings.config the display names (LIVE: "curr_bed_type", e.g.
// "Textured PEI Plate"). Other plates (3D effect, textured cool) are deliberately absent: they map to "" (unknown).
var bedAliases = map[string]string{
	"cool_plate": BedCool, "smooth_cool_plate": BedCool,
	"engineering_plate": BedEng, "eng_plate": BedEng,
	"high_temp_plate": BedHighTemp, "hot_plate": BedHighTemp,
	"smooth_pei_plate": BedHighTemp, "smooth_pei_plate_high_temp_plate": BedHighTemp,
	"textured_pei_plate": BedTextured, "textured_plate": BedTextured,
	"supertack_plate": BedSuperTack, "cool_plate_supertack": BedSuperTack,
}

// NormalizeBedType returns the canonical plate type of a 3MF value, or "" when it is not one of the known plates.
func NormalizeBedType(s string) string {
	var b strings.Builder
	sep := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if sep && b.Len() > 0 {
				b.WriteByte('_')
			}
			sep = false
			b.WriteRune(r)
		} else {
			sep = true
		}
	}
	return bedAliases[b.String()]
}
