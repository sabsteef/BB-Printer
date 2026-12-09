// Package sliceproto is the contract between the bridge and the slicer watcher (cmd/slicerd). They share one
// volume and nothing else: the slicer container has no network and never sees /data.
//
// Job directory protocol (every write is tmp + fsync + rename, every read refuses symlinks):
//
//	bridge:  mkdir <root>/<id>; in.3mf|in.stl; request.json; READY (last)
//	watcher: READY -> CLAIMED (rename); status.json heartbeat; out.gcode.3mf; result.json; DONE (last)
//	bridge:  CANCEL (any time) asks the watcher to kill the engine process group
//
// Besides job directories the volume root holds manifest.json (copied there by the watcher at start) and
// watcher.json (the watcher's heartbeat).
package sliceproto

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// Version is the protocol version carried in every document.
const Version = 1

// File names inside a job directory. Fixed: user strings never name files.
const (
	FileIn3MF    = "in.3mf"
	FileInSTL    = "in.stl"
	FileRequest  = "request.json"
	FileReady    = "READY"
	FileClaimed  = "CLAIMED"
	FileCancel   = "CANCEL"
	FileStatus   = "status.json"
	FileOutput   = "out.gcode.3mf"
	FileResult   = "result.json"
	FileDone     = "DONE"
	DirWork      = "work"
	FileManifest = "manifest.json" // volume root
	FileWatcher  = "watcher.json"  // volume root
)

// Document size caps, applied before decoding.
const (
	MaxRequestBytes  = 8 << 10
	MaxStatusBytes   = 8 << 10
	MaxResultBytes   = 16 << 10
	MaxWatcherBytes  = 4 << 10
	MaxManifestBytes = 4 << 20
)

// MaxFilaments bounds the filament list of one request.
const MaxFilaments = 8

// Engines.
const (
	EngineBS   = "bs"
	EngineOrca = "orca"
)

// Preset kinds.
const (
	KindMachine  = "machine"
	KindProcess  = "process"
	KindFilament = "filament"
)

// Status states.
const (
	StateClaimed   = "claimed"
	StatePreparing = "preparing"
	StateSlicing   = "slicing"
	StateFinishing = "finishing"
	StateDone      = "done"
	StateFailed    = "failed"
	StateCanceled  = "canceled"
)

// Result codes.
const (
	CodeInvalidRequest     = "invalid_request"
	CodeUnknownPreset      = "unknown_preset"
	CodeEngineUnavailable  = "engine_unavailable"
	CodeInputInvalid       = "input_invalid"
	CodePresetIncompatible = "preset_incompatible"
	CodeBedFilamentMatch   = "bed_filament_mismatch"
	CodeSliceFailed        = "slice_failed"
	CodeUnprintableArea    = "unprintable_area"
	CodeEngineCrash        = "engine_crash"
	CodeSliceTimeout       = "slice_timeout"
	CodeCanceled           = "canceled"
	CodeWatcherRestarted   = "watcher_restarted"
	CodeInternal           = "internal"
)

// Bed types the bridge may request, mapped to the plate names the engines take in curr_bed_type.
var BedTypeNames = map[string]string{
	"cool_plate":      "Cool Plate",
	"eng_plate":       "Engineering Plate",
	"hot_plate":       "High Temp Plate",
	"textured_plate":  "Textured PEI Plate",
	"supertack_plate": "Supertack Plate",
}

// NozzleVolumeTypes are the nozzle flow types the slicer takes in nozzle_volume_type (closed set).
var NozzleVolumeTypes = []string{"Standard", "High Flow", "TPU High Flow", "TPU285", "E3D High Flow"}

// NozzleExtruders is the number of extruders (and so nozzle_volume_type entries) of the H2D.
const NozzleExtruders = 2

// Request is request.json. It names presets by manifest id only; the watcher resolves files itself.
type Request struct {
	Version int    `json:"version"`
	Input   string `json:"input"`  // FileIn3MF or FileInSTL
	Engine  string `json:"engine"` // EngineBS or EngineOrca
	// Fallback lets the watcher retry once with the other engine after an engine crash or -100.
	Fallback  bool     `json:"fallback,omitempty"`
	Machine   string   `json:"machine"`
	Process   string   `json:"process"`
	Filaments []string `json:"filaments"`
	BedType   string   `json:"bed_type,omitempty"` // empty keeps the process preset's plate
	Plate     int      `json:"plate"`              // 1-based; ignored (all plates) for STL input
	// NozzleVolumeTypes is nozzle_volume_type in slicer extruder order (1 = left, 2 = right); empty keeps the preset's.
	NozzleVolumeTypes []string `json:"nozzle_volume_types,omitempty"`
	// FilamentColour ("#RRGGBB") is the spool the plate preview is drawn in. Only with one filament: with more, the
	// slicer also derives the purge volumes from the colours.
	FilamentColour string `json:"filament_colour,omitempty"`
	// Support turns on the process preset's support (enable_support); false keeps the preset's own setting.
	Support bool `json:"support,omitempty"`
}

var colourPattern = regexp.MustCompile(`\A#[0-9A-F]{6}\z`)

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidPresetID reports whether s can be a manifest preset id.
func ValidPresetID(s string) bool { return idPattern.MatchString(s) }

// Validate checks the request shape. Whether the ids exist is the manifest's business.
func (r Request) Validate() error {
	switch {
	case r.Version != Version:
		return errors.New("unsupported version")
	case r.Input != FileIn3MF && r.Input != FileInSTL:
		return errors.New("bad input name")
	case r.Engine != EngineBS && r.Engine != EngineOrca:
		return errors.New("bad engine")
	case !ValidPresetID(r.Machine) || !ValidPresetID(r.Process):
		return errors.New("bad preset id")
	case len(r.Filaments) < 1 || len(r.Filaments) > MaxFilaments:
		return errors.New("bad filament count")
	case r.Plate < 0 || r.Plate > 99:
		return errors.New("bad plate")
	}
	for _, f := range r.Filaments {
		if !ValidPresetID(f) {
			return errors.New("bad preset id")
		}
	}
	if r.BedType != "" {
		if _, ok := BedTypeNames[r.BedType]; !ok {
			return errors.New("bad bed type")
		}
	}
	if r.FilamentColour != "" && (len(r.Filaments) != 1 || !colourPattern.MatchString(r.FilamentColour)) {
		return errors.New("bad filament colour")
	}
	if n := len(r.NozzleVolumeTypes); n != 0 && n != NozzleExtruders {
		return errors.New("bad nozzle volume type count")
	}
	for _, v := range r.NozzleVolumeTypes {
		if !slices.Contains(NozzleVolumeTypes, v) {
			return errors.New("bad nozzle volume type")
		}
	}
	return nil
}

// Status is status.json, rewritten every heartbeat while a job runs.
type Status struct {
	Version     int    `json:"version"`
	State       string `json:"state"`
	Stage       string `json:"stage,omitempty"`
	Engine      string `json:"engine,omitempty"`
	StartedUnix int64  `json:"started_unix"`
	UpdatedUnix int64  `json:"updated_unix"`
	ElapsedMS   int64  `json:"elapsed_ms"`
}

// Result is result.json, written before DONE.
type Result struct {
	Version    int    `json:"version"`
	OK         bool   `json:"ok"`
	Code       string `json:"code,omitempty"`
	Message    string `json:"message,omitempty"` // short, printable ASCII; hostile until the bridge sanitises it
	Engine     string `json:"engine,omitempty"`
	FellBack   bool   `json:"fell_back,omitempty"`
	ReturnCode int    `json:"return_code"`
	ElapsedMS  int64  `json:"elapsed_ms"`
}

// WatcherStatus is watcher.json at the volume root: proof the watcher is alive even with no job.
type WatcherStatus struct {
	Version     int      `json:"version"`
	PID         int      `json:"pid"`
	UpdatedUnix int64    `json:"updated_unix"`
	Engines     []string `json:"engines"`
	Busy        bool     `json:"busy"`
}

// Manifest is manifest.json: the presets the image was built with.
type Manifest struct {
	Version int      `json:"version"`
	Presets []Preset `json:"presets"`
}

// Preset is one machine, process or filament preset.
type Preset struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"`
	Name         string   `json:"name"`
	Nozzle       string   `json:"nozzle,omitempty"`        // "0.4", "0.8"
	PrinterModel string   `json:"printer_model,omitempty"` // machine presets: "Bambu Lab H2D"
	Engines      []string `json:"engines"`
	LayerHeight  float64  `json:"layer_height,omitempty"`
	Quality      string   `json:"quality,omitempty"`
	FilamentType string   `json:"filament_type,omitempty"` // PLA, PETG, ...
	FilamentID   string   `json:"filament_id,omitempty"`   // tray_info_idx, e.g. GFA00
	TempMin      int      `json:"temp_min,omitempty"`
	TempMax      int      `json:"temp_max,omitempty"`
	BedTypesOK   []string `json:"bed_types_ok,omitempty"`  // canonical bed types, empty = any
	Default      bool     `json:"default,omitempty"`       // image's default process / machine
	ExternalOnly bool     `json:"external_only,omitempty"` // filament that must not go through the AMS (TPU)
	// Files maps an engine to the preset file, relative to the config root (/cfg). Without an entry the
	// file is <kind>/<name>.json.
	Files map[string]string `json:"files,omitempty"`
}

// SupportsEngine reports whether the preset can be used with the engine.
func (p Preset) SupportsEngine(e string) bool {
	for _, x := range p.Engines {
		if x == e {
			return true
		}
	}
	return false
}

// Validate checks the manifest shape: unique ids, known kinds and engines, safe relative file paths.
func (m Manifest) Validate() error {
	if m.Version != Version {
		return errors.New("unsupported manifest version")
	}
	seen := map[string]bool{}
	for _, p := range m.Presets {
		if !ValidPresetID(p.ID) || seen[p.ID] {
			return fmt.Errorf("bad or duplicate preset id %q", p.ID)
		}
		seen[p.ID] = true
		if p.Kind != KindMachine && p.Kind != KindProcess && p.Kind != KindFilament {
			return fmt.Errorf("preset %q: bad kind", p.ID)
		}
		if p.Name == "" || len(p.Name) > 200 {
			return fmt.Errorf("preset %q: bad name", p.ID)
		}
		for _, e := range p.Engines {
			if e != EngineBS && e != EngineOrca {
				return fmt.Errorf("preset %q: bad engine", p.ID)
			}
		}
		for e, f := range p.Files {
			if (e != EngineBS && e != EngineOrca) || !SafeRelPath(f) {
				return fmt.Errorf("preset %q: bad file entry", p.ID)
			}
		}
	}
	return nil
}

// Find returns the preset with the id.
func (m Manifest) Find(id string) (Preset, bool) {
	for _, p := range m.Presets {
		if p.ID == id {
			return p, true
		}
	}
	return Preset{}, false
}
