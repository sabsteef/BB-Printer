// Package threemf extracts print metadata from Bambu Studio / Orca 3MF
// projects and sliced .gcode.3mf files. It is pure: it reads an in-memory
// archive, never touches the disk or network, and treats the input as hostile.
//
// Open point: Object.ID is taken from the identify_id attributes of
// slice_info.config and model_settings.config, on the assumption that this is
// the value the printer's print.skip_objects command expects. That assumption
// comes from public slicer output and has not been confirmed against a real
// H2D export. Until it is, treat object ids as unverified before sending them
// to a printer.
package threemf

// Meta is the parsed metadata of a 3MF. Missing source files leave fields empty.
type Meta struct {
	PrinterModel    string    `json:"printer_model,omitempty"`   // slice_info printer_model_id, e.g. "C12"
	PrinterProfile  string    `json:"printer_profile,omitempty"` // project_settings printer_settings_id
	NozzleDiameters []float64 `json:"nozzle_diameters"`
	Plates          []Plate   `json:"plates"`
	Warnings        []string  `json:"warnings,omitempty"` // non-fatal parse problems
}

// Printable reports whether at least one plate carries gcode.
func (m Meta) Printable() bool {
	for _, p := range m.Plates {
		if p.Sliced {
			return true
		}
	}
	return false
}

// Plate describes one build plate.
type Plate struct {
	// Index is 1-based and matches the plate_N entry names (Metadata/plate_1.gcode).
	Index       int     `json:"index"`
	Name        string  `json:"name,omitempty"`
	Sliced      bool    `json:"sliced"`
	Gcode       string  `json:"gcode,omitempty"` // entry path when sliced
	PredictionS int     `json:"prediction_s"`
	WeightG     float64 `json:"weight_g"`
	// BedType is the canonical plate type the plate was sliced for ("" unknown), see NormalizeBedType.
	BedType           string     `json:"bed_type,omitempty"`
	HasThumbnail      bool       `json:"has_thumbnail"`
	HasSmallThumbnail bool       `json:"has_small_thumbnail"`
	Objects           []Object   `json:"objects"`
	Filaments         []Filament `json:"filaments"`
}

// Object is a printable object on a plate. ID is Bambu's identify_id, believed
// to be the value used by print.skip_objects (see the package doc: unconfirmed
// on a real H2D export). It is always a positive integer; objects whose
// identify_id is anything else are dropped with a warning.
type Object struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Filament is one filament used by a plate. Color is "#RRGGBBAA".
//
// ID is the 1-based index of the filament in the project's filament list, as
// slice_info.config numbers it. It is NOT an AMS slot or tray number; which
// slot feeds a filament is decided at print time. Index is the same value
// 0-based (ID-1), the form ams_mapping expects as array position.
type Filament struct {
	ID       int     `json:"id"`
	Index    int     `json:"index"`
	Type     string  `json:"type"`
	Color    string  `json:"color"`
	UsedG    float64 `json:"used_g"`
	UsedM    float64 `json:"used_m"`
	Extruder int     `json:"extruder"`
}
