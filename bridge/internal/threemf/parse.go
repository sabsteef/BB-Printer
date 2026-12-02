package threemf

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
)

const (
	sliceInfoPath     = "Metadata/slice_info.config"
	modelSettingsPath = "Metadata/model_settings.config"
	projectSettings   = "Metadata/project_settings.config"
)

// Parse reads 3MF metadata from r. Structural violations (not a zip, unsafe
// names, overlapping entries, limits) return an error wrapping the Err*
// sentinels; missing or malformed metadata files only leave fields empty and
// add a Warning. Thumbnails are only header-checked (see Thumbnail for the
// full validation).
func Parse(r io.ReaderAt, size int64, lim Limits) (Meta, error) {
	a, err := openArchive(r, size, lim)
	if err != nil {
		return Meta{}, err
	}
	b := newBuilder()
	soft := func(name string, err error) error {
		if isFatal(err) {
			return err
		}
		b.warn("%s: %v", name, err)
		return nil
	}

	b.discover(a)
	// Fallbacks first, authoritative sources overwrite them.
	for _, n := range b.plateNumbers() {
		data, err := a.read(plateJSON(n), min(a.lim.MaxEntryBytes, maxPlateJSONBytes))
		if err == nil && data != nil {
			err = b.plateJSON(n, data)
		}
		if err != nil {
			if e := soft(plateJSON(n), err); e != nil {
				return Meta{}, e
			}
		}
	}
	for _, step := range []struct {
		path  string
		apply func([]byte) error
	}{
		{projectSettings, func(d []byte) error { return b.projectSettings(d) }},
		{modelSettingsPath, func(d []byte) error { return b.modelSettings(d, a.lim) }},
		{sliceInfoPath, func(d []byte) error { return b.sliceInfo(d, a.lim) }},
	} {
		b.src = step.path
		data, err := a.read(step.path, a.lim.MaxEntryBytes)
		if err == nil && data != nil {
			err = step.apply(data)
		}
		if err != nil {
			if e := soft(step.path, err); e != nil {
				return Meta{}, e
			}
		}
	}
	for _, n := range b.plateNumbers() {
		for _, p := range [...]struct {
			name  string
			small bool
		}{{plateFile(n, ".png"), false}, {plateFile(n, "_small.png"), true}} {
			found, err := a.checkPNGHeader(p.name)
			if err != nil {
				if e := soft(p.name, err); e != nil {
					return Meta{}, e
				}
				continue
			}
			if found {
				b.setThumb(n, p.small)
			}
		}
	}
	if b.tooMany {
		return Meta{}, fmt.Errorf("%w: more than %d plates", ErrLimit, maxPlates)
	}
	m := b.meta()
	m.Warnings = b.warnings
	return m, nil
}

// Thumbnail returns the PNG bytes of a plate (the small variant when small is
// true). It returns ErrNoThumbnail when absent and ErrNotPNG when the entry is
// not a well-formed PNG (signature, IHDR, chunk checksums, IEND, bounded
// dimensions); pixel data is not decoded.
func Thumbnail(r io.ReaderAt, size int64, lim Limits, plate int, small bool) ([]byte, error) {
	if plate < 1 || plate > maxPlateNo {
		return nil, ErrNoThumbnail
	}
	a, err := openArchive(r, size, lim)
	if err != nil {
		return nil, err
	}
	suffix := ".png"
	if small {
		suffix = "_small.png"
	}
	data, err := a.readPNG(plateFile(plate, suffix))
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, ErrNoThumbnail
	}
	return data, nil
}

func isFatal(err error) bool {
	return errors.Is(err, ErrLimit)
}

func plateFile(n int, suffix string) string { return "Metadata/plate_" + strconv.Itoa(n) + suffix }
func plateJSON(n int) string                { return plateFile(n, ".json") }

// plateEntry splits "Metadata/plate_3_small.png" into (3, "_small.png").
func plateEntry(name string) (int, string, bool) {
	rest, ok := strings.CutPrefix(name, "Metadata/plate_")
	if !ok {
		return 0, "", false
	}
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i == 0 || i > 4 {
		return 0, "", false
	}
	n, _ := strconv.Atoi(rest[:i])
	// canonical numbers only: "plate_01" must not name plate 1, or two entries would compete for one plate
	if n < 1 || n > maxPlateNo || strconv.Itoa(n) != rest[:i] {
		return 0, "", false
	}
	return n, rest[i:], true
}

// ---- builder: merges all sources into plates keyed by index ----

type builder struct {
	model, profile string
	bed            string // project-wide curr_bed_type, canonical
	nozzles        []float64
	plates         map[int]*Plate
	objNames       map[string]string // model_settings object id -> name
	warnings       []string
	namesCapped    bool
	tooMany        bool            // more than maxPlates plates were named
	src            string          // name of the source being applied
	owned          map[string]bool // "obj:N"/"fil:N": a later source already replaced the fallback
}

func newBuilder() *builder {
	return &builder{plates: map[int]*Plate{}, objNames: map[string]string{}, owned: map[string]bool{}}
}

// warn records a non-fatal problem, bounded so hostile input cannot grow it.
func (b *builder) warn(format string, args ...any) {
	if len(b.warnings) < maxWarnings {
		b.warnings = append(b.warnings, fmt.Sprintf(format, args...))
	}
}

// objectID parses an identify_id. Only positive integers are accepted.
func (b *builder) objectID(src, s string) (int, bool) {
	id, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || id < 1 {
		b.warn("%s: dropped object with invalid object id %q", src, truncate(s))
		return 0, false
	}
	return id, true
}

func (b *builder) plate(n int) *Plate {
	if n < 1 || n > maxPlateNo {
		return nil
	}
	p, ok := b.plates[n]
	if !ok {
		if len(b.plates) >= maxPlates {
			b.tooMany = true
			return nil
		}
		p = &Plate{Index: n, Objects: []Object{}, Filaments: []Filament{}}
		b.plates[n] = p
	}
	return p
}

func (b *builder) plateNumbers() []int {
	ns := make([]int, 0, len(b.plates))
	for n := range b.plates {
		ns = append(ns, n)
	}
	sort.Ints(ns)
	return ns
}

func (b *builder) discover(a *archive) {
	for name, f := range a.files {
		n, suffix, ok := plateEntry(name)
		if !ok || f.FileInfo().IsDir() {
			continue
		}
		p := b.plate(n) // any plate_N.* entry makes the plate exist
		if p == nil {
			continue
		}
		if suffix == ".gcode" {
			p.Sliced = true
			p.Gcode = name
		}
	}
}

// claim is called by each source before it appends objects or filaments to a
// plate; the first call per (plate, kind, source) clears the previous source's
// fallback values.
func (b *builder) claim(p *Plate, kind string) {
	key := kind + ":" + strconv.Itoa(p.Index) + ":" + b.src
	if b.owned[key] {
		return
	}
	b.owned[key] = true
	if kind == "obj" {
		p.Objects = []Object{}
	} else {
		p.Filaments = []Filament{}
	}
}

func (b *builder) setThumb(n int, small bool) {
	if p := b.plate(n); p != nil {
		if small {
			p.HasSmallThumbnail = true
		} else {
			p.HasThumbnail = true
		}
	}
}

func (b *builder) meta() Meta {
	m := Meta{PrinterModel: b.model, PrinterProfile: b.profile, NozzleDiameters: b.nozzles, Plates: []Plate{}}
	if m.NozzleDiameters == nil {
		m.NozzleDiameters = []float64{}
	}
	for _, n := range b.plateNumbers() {
		p := *b.plates[n]
		if p.BedType == "" {
			p.BedType = b.bed
		}
		m.Plates = append(m.Plates, p)
	}
	return m
}

// ---- source parsers ----

type bboxObject struct {
	ID   json.Number `json:"id"`
	Name string      `json:"name"`
}

func (b *builder) plateJSON(n int, data []byte) error {
	var (
		nozzle  float64
		bed     string
		fids    []int
		colors  []string
		objects []bboxObject
	)
	err := streamObject(data, map[string]func(*json.Decoder) error{
		"nozzle_diameter": func(d *json.Decoder) error { return d.Decode(&nozzle) },
		"bed_type":        func(d *json.Decoder) error { return d.Decode(&bed) },
		"filament_ids": func(d *json.Decoder) (err error) {
			fids, err = decodeArray[int](d, maxFilaments)
			return
		},
		"filament_colors": func(d *json.Decoder) (err error) {
			colors, err = decodeArray[string](d, maxFilaments)
			return
		},
		"bbox_objects": func(d *json.Decoder) (err error) {
			objects, err = decodeArray[bboxObject](d, maxJSONObjects)
			return
		},
	})
	if err != nil {
		return err
	}
	p := b.plate(n)
	if p == nil {
		return nil
	}
	if nozzle > 0 && len(b.nozzles) == 0 {
		b.nozzles = []float64{clean(nozzle)}
	}
	p.BedType = NormalizeBedType(truncate(bed))
	for _, o := range objects {
		if len(p.Objects) >= maxObjects {
			break
		}
		if id, ok := b.objectID(plateJSON(n), o.ID.String()); ok {
			p.Objects = append(p.Objects, Object{ID: id, Name: truncate(o.Name)})
		}
	}
	for i, id := range fids {
		if id < 0 {
			b.warn("%s: dropped filament with invalid filament id %d", plateJSON(n), id)
			continue
		}
		f := Filament{ID: id + 1, Index: id} // plate_N.json ids are 0-based; slice_info ids are 1-based
		if i < len(colors) {
			f.Color = normColor(colors[i])
		}
		p.Filaments = append(p.Filaments, f)
	}
	return nil
}

func (b *builder) projectSettings(data []byte) error {
	var model, profile, bed string
	var nozzle []string
	err := streamObject(data, map[string]func(*json.Decoder) error{
		"printer_model":       func(d *json.Decoder) error { return d.Decode(&model) },
		"printer_settings_id": func(d *json.Decoder) error { return d.Decode(&profile) },
		"curr_bed_type":       func(d *json.Decoder) error { return d.Decode(&bed) },
		"nozzle_diameter": func(d *json.Decoder) (err error) {
			nozzle, err = decodeArray[string](d, maxNozzles)
			return
		},
	})
	if err != nil {
		return err
	}
	b.profile = truncate(profile)
	b.bed = NormalizeBedType(truncate(bed))
	if b.model == "" {
		b.model = truncate(model)
	}
	if len(nozzle) > 0 {
		b.nozzles = parseFloats(nozzle)
	}
	return nil
}

func (b *builder) modelSettings(data []byte, lim Limits) error {
	var curObj string
	var plate *Plate
	var inst map[string]string
	flush := func() {
		if plate == nil || inst == nil {
			return
		}
		if raw := inst["identify_id"]; raw != "" && len(plate.Objects) < maxObjects {
			if id, ok := b.objectID(modelSettingsPath, raw); ok {
				b.claim(plate, "obj")
				plate.Objects = append(plate.Objects, Object{ID: id, Name: b.objNames[inst["object_id"]]})
			}
		}
		inst = nil
	}
	err := walkXML(data, lim, func(path string, se xml.StartElement) {
		switch path {
		case "config/object":
			flush()
			curObj = attr(se, "id")
		case "config/object/metadata":
			if attr(se, "key") == "name" && curObj != "" {
				if _, known := b.objNames[curObj]; known || len(b.objNames) < maxObjNames {
					b.objNames[curObj] = attr(se, "value")
				} else if !b.namesCapped {
					b.namesCapped = true
					b.warn("%s: more than %d objects, extra names ignored", modelSettingsPath, maxObjNames)
				}
			}
		case "config/plate":
			flush()
			plate = nil
		case "config/plate/metadata":
			k, v := attr(se, "key"), attr(se, "value")
			if k == "plater_id" {
				plate = nil
				if n, e := strconv.Atoi(v); e == nil {
					plate = b.plate(n)
				}
				if plate == nil {
					b.warn("%s: ignored plate with invalid plater_id %q", modelSettingsPath, truncate(v))
				}
			}
			if plate != nil && k == "plater_name" {
				plate.Name = v
			}
		case "config/plate/model_instance":
			flush()
			inst = map[string]string{}
		case "config/plate/model_instance/metadata":
			if inst != nil {
				inst[attr(se, "key")] = attr(se, "value")
			}
		}
	})
	flush()
	return err
}

func (b *builder) sliceInfo(data []byte, lim Limits) error {
	var cur *Plate
	ordinal := 0
	err := walkXML(data, lim, func(path string, se xml.StartElement) {
		switch path {
		case "config/plate":
			ordinal++
			cur = nil
		case "config/plate/metadata":
			k, v := attr(se, "key"), attr(se, "value")
			if k == "index" {
				if n, e := strconv.Atoi(v); e == nil {
					cur = b.plate(n)
				}
				return
			}
			if cur == nil {
				cur = b.plate(ordinal)
			}
			if cur == nil {
				return
			}
			switch k {
			case "prediction":
				cur.PredictionS = toInt(parseFloat(v))
			case "weight":
				cur.WeightG = clean(parseFloat(v))
			case "printer_model_id":
				if v != "" {
					b.model = v
				}
			case "nozzle_diameters":
				if len(b.nozzles) == 0 {
					b.nozzles = parseFloats(strings.Split(v, ","))
				}
			}
		case "config/plate/object":
			if cur == nil {
				cur = b.plate(ordinal)
			}
			if cur != nil && len(cur.Objects) < maxObjects {
				if id, ok := b.objectID(sliceInfoPath, attr(se, "identify_id")); ok {
					b.claim(cur, "obj")
					cur.Objects = append(cur.Objects, Object{ID: id, Name: attr(se, "name")})
				}
			}
		case "config/plate/filament":
			if cur == nil {
				cur = b.plate(ordinal)
			}
			if cur != nil && len(cur.Filaments) < maxFilaments {
				id, err := strconv.Atoi(attr(se, "id"))
				if err != nil || id < 1 {
					b.warn("%s: dropped filament with invalid filament id %q", sliceInfoPath, attr(se, "id"))
					return
				}
				b.claim(cur, "fil")
				ext, err := strconv.Atoi(attr(se, "extruder"))
				if err != nil {
					ext = -1 // missing or garbled: never guess an extruder
				}
				cur.Filaments = append(cur.Filaments, Filament{
					ID: id, Index: id - 1, Type: attr(se, "type"), Color: normColor(attr(se, "color")),
					UsedG: clean(parseFloat(attr(se, "used_g"))), UsedM: clean(parseFloat(attr(se, "used_m"))),
					Extruder: ext,
				})
			}
		}
	})
	return err
}

func parseFloat(s string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f
}

func parseFloats(ss []string) []float64 {
	out := make([]float64, 0, len(ss))
	for _, s := range ss {
		if f := clean(parseFloat(s)); f > 0 {
			out = append(out, f)
		}
	}
	return out
}

// toInt converts a float to a non-negative int, clamping NaN, negatives and
// anything above maxIntField so the conversion can never overflow.
func toInt(f float64) int {
	f = clean(f)
	if f > maxIntField {
		return maxIntField
	}
	return int(f)
}

// clean maps NaN, Inf and negatives to 0 so JSON encoding cannot fail.
func clean(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0
	}
	return f
}

// normColor upper-cases and ensures "#RRGGBBAA"; unparseable input is returned empty.
func normColor(c string) string {
	c = strings.ToUpper(strings.TrimSpace(c))
	if !strings.HasPrefix(c, "#") || (len(c) != 7 && len(c) != 9) {
		return ""
	}
	for _, r := range c[1:] {
		if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'F') {
			return ""
		}
	}
	if len(c) == 7 {
		c += "FF"
	}
	return c
}
