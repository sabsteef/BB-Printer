package slicejob

import (
	"sort"
	"strings"

	"bbprinter/internal/sliceproto"
	"bbprinter/internal/threemf"
)

// The hard allow-list. The image's manifest is intersected with it; the list here wins (spec section 2).
// Presets are matched on their name without the "@BBL ..." suffix, case-insensitively, and on the nozzle.

var allowedMachines = map[string]string{ // machine name -> nozzle
	"Bambu Lab H2D 0.4 nozzle": "0.4",
	"Bambu Lab H2D 0.8 nozzle": "0.8",
}

var allowedProcesses = map[string]map[string]bool{
	"0.8": set("0.24mm balanced quality", "0.32mm balanced strength", "0.40mm standard"),
	"0.4": set("0.12mm fine", "0.16mm balanced quality", "0.20mm standard", "0.20mm balanced strength", "0.24mm standard"),
}

// filamentRule is what the bridge itself knows about a filament: nozzle temperature band, tray_info_idx and the
// plates it may be printed on. None of it is read from the slicer's manifest, which the slicer container could
// have tampered with. LIVE: ids and bands follow the public Bambu profiles and must be re-checked against
// reference slicer output.
type filamentRule struct {
	id       string
	min, max int
	beds     []string
}

// Plates per filament follow the system presets: a plate temperature of 0 there means "not on this plate".
var (
	allBeds  = []string{threemf.BedCool, threemf.BedEng, threemf.BedHighTemp, threemf.BedTextured, threemf.BedSuperTack}
	petgBeds = []string{threemf.BedEng, threemf.BedHighTemp, threemf.BedTextured, threemf.BedSuperTack}
	warmBeds = []string{threemf.BedEng, threemf.BedHighTemp, threemf.BedTextured}
)

var filamentRules = map[string]filamentRule{
	"bambu pla basic":       {"GFA00", 190, 250, allBeds},
	"bambu pla matte":       {"GFA01", 190, 250, allBeds},
	"bambu petg basic":      {"GFG00", 220, 270, petgBeds},
	"bambu petg hf":         {"GFG02", 220, 270, petgBeds},
	"bambu petg matte":      {"GFG03", 230, 270, petgBeds},
	"bambu abs":             {"GFB00", 240, 290, warmBeds},
	"bambu asa":             {"GFB01", 240, 290, warmBeds},
	"bambu tpu 95a hf":      {"GFU00", 200, 250, []string{threemf.BedEng, threemf.BedTextured}},
	"bambu support for pla": {"GFS02", 190, 250, allBeds},
	// Generic presets, what a spool without a chip reports. Bands from the profiles (2026-12-09).
	"generic pla":     {"GFL99", 190, 240, allBeds},
	"generic petg":    {"GFG99", 220, 270, petgBeds},
	"generic petg hf": {"GFG96", 220, 270, petgBeds},
}

func ruleFor(p sliceproto.Preset) (filamentRule, bool) {
	if p.Kind != sliceproto.KindFilament {
		return filamentRule{}, false
	}
	r, ok := filamentRules[baseName(p.Name)]
	return r, ok
}

// TempBand is the nozzle temperature band of a filament preset; {0,0} when unknown.
func TempBand(p sliceproto.Preset) [2]int {
	r, _ := ruleFor(p)
	return [2]int{r.min, r.max}
}

// TrayInfoID is the tray_info_idx of a filament preset; "" when unknown.
func TrayInfoID(p sliceproto.Preset) string {
	r, _ := ruleFor(p)
	return r.id
}

// BedOK reports whether the filament may be printed on the plate.
func BedOK(p sliceproto.Preset, bed string) bool {
	r, ok := ruleFor(p)
	return ok && contains(r.beds, bed)
}

// externalOnlyFilaments cannot go through the AMS.
var externalOnlyFilaments = set("bambu tpu 95a hf")

// Defaults per nozzle.
var defaultProcess = map[string]string{"0.8": "0.40mm standard", "0.4": "0.20mm standard"}

// AllowedBedTypes are the plates a slice may be made for; the order is the order shown.
var AllowedBedTypes = []string{threemf.BedCool, threemf.BedEng, threemf.BedHighTemp, threemf.BedTextured, threemf.BedSuperTack}

// External spool trays (ams_id values of the right and left external spool in the print mapping).
const minExternalAMSID = 254

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, i := range items {
		m[i] = true
	}
	return m
}

// baseName is a preset name without its "@BBL ..." suffix, lowercased.
func baseName(name string) string {
	if i := strings.Index(name, " @"); i >= 0 {
		name = name[:i]
	}
	return strings.ToLower(strings.TrimSpace(name))
}

// Allowed reports whether a manifest preset passes the allow-list.
func Allowed(p sliceproto.Preset) bool {
	switch p.Kind {
	case sliceproto.KindMachine:
		n, ok := allowedMachines[p.Name]
		return ok && n == p.Nozzle
	case sliceproto.KindProcess:
		return allowedProcesses[p.Nozzle][baseName(p.Name)]
	case sliceproto.KindFilament:
		_, nozzleOK := allowedProcesses[p.Nozzle]
		_, known := ruleFor(p)
		return nozzleOK && known
	}
	return false
}

// ExternalOnly reports whether a filament preset must be fed from an external spool.
func ExternalOnly(p sliceproto.Preset) bool {
	return p.Kind == sliceproto.KindFilament && (p.ExternalOnly || externalOnlyFilaments[baseName(p.Name)])
}

// IsExternalTray reports whether an ams_id names an external spool.
func IsExternalTray(amsID int) bool { return amsID >= minExternalAMSID }

// Catalog is the manifest after the allow-list.
type Catalog struct {
	Machines  []sliceproto.Preset
	Processes []sliceproto.Preset
	Filaments []sliceproto.Preset
}

// Filter intersects a manifest with the allow-list.
func Filter(m sliceproto.Manifest) Catalog {
	var c Catalog
	for _, p := range m.Presets {
		if !Allowed(p) {
			continue
		}
		switch p.Kind {
		case sliceproto.KindMachine:
			c.Machines = append(c.Machines, p)
		case sliceproto.KindProcess:
			c.Processes = append(c.Processes, p)
		case sliceproto.KindFilament:
			p.ExternalOnly = ExternalOnly(p)
			c.Filaments = append(c.Filaments, p)
		}
	}
	for _, s := range [][]sliceproto.Preset{c.Machines, c.Processes, c.Filaments} {
		sort.SliceStable(s, func(i, j int) bool { return s[i].Name < s[j].Name })
	}
	return c
}

// Find returns an allowed preset of a kind by id.
func (c Catalog) Find(kind, id string) (sliceproto.Preset, bool) {
	var list []sliceproto.Preset
	switch kind {
	case sliceproto.KindMachine:
		list = c.Machines
	case sliceproto.KindProcess:
		list = c.Processes
	case sliceproto.KindFilament:
		list = c.Filaments
	}
	for _, p := range list {
		if p.ID == id {
			return p, true
		}
	}
	return sliceproto.Preset{}, false
}

// MachineFor returns the machine of a nozzle size.
func (c Catalog) MachineFor(nozzle string) (sliceproto.Preset, bool) {
	for _, m := range c.Machines {
		if m.Nozzle == nozzle {
			return m, true
		}
	}
	return sliceproto.Preset{}, false
}

// View is the list the presets endpoint returns: processes and filaments (the machine follows the nozzle).
type View struct {
	Presets   []PresetView `json:"presets"`
	BedTypes  []string     `json:"bed_types"`
	Engines   []string     `json:"engines"`
	Available bool         `json:"available"`
}

// PresetView is one selectable preset.
type PresetView struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"`
	Name         string   `json:"name"`
	Nozzle       string   `json:"nozzle,omitempty"`
	LayerHeight  float64  `json:"layer_height,omitempty"`
	Quality      string   `json:"quality,omitempty"`
	FilamentType string   `json:"filament_type,omitempty"`
	FilamentID   string   `json:"filament_id,omitempty"`
	ExternalOnly bool     `json:"external_only,omitempty"`
	Default      bool     `json:"default,omitempty"`
	BedTypesOK   []string `json:"bed_types_ok,omitempty"`
}

// BuildView renders the catalog for the app. Only nozzles with a machine are offered.
func (c Catalog) BuildView() View {
	v := View{Presets: []PresetView{}, BedTypes: append([]string{}, AllowedBedTypes...), Engines: []string{}}
	have := map[string]bool{}
	for _, m := range c.Machines {
		have[m.Nozzle] = true
	}
	add := func(p sliceproto.Preset) {
		if !have[p.Nozzle] {
			return
		}
		pv := PresetView{ID: p.ID, Kind: p.Kind, Name: p.Name, Nozzle: p.Nozzle, LayerHeight: p.LayerHeight, Quality: p.Quality,
			FilamentType: p.FilamentType, ExternalOnly: p.ExternalOnly, Default: p.Default}
		if r, ok := ruleFor(p); ok {
			pv.FilamentID, pv.BedTypesOK = r.id, r.beds
		}
		if p.Kind == sliceproto.KindProcess && !p.Default && baseName(p.Name) == defaultProcess[p.Nozzle] {
			pv.Default = true
		}
		v.Presets = append(v.Presets, pv)
	}
	for _, p := range c.Processes {
		add(p)
	}
	for _, p := range c.Filaments {
		add(p)
	}
	return v
}
