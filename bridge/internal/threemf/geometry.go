package threemf

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Geometry errors. ExtractGeometry wraps these, so use errors.Is.
var (
	// ErrNoGeometry means the archive holds no triangles.
	ErrNoGeometry = errors.New("threemf: no geometry")
	// ErrColourLayout means painted or assigned filament ids cannot be mapped to 1..N.
	ErrColourLayout = errors.New("threemf: unsupported colour layout")
)

// GeometryLimits bound ExtractGeometry on top of Limits.
type GeometryLimits struct {
	MaxBytes     int64 // uncompressed model bytes written
	MaxTriangles int
	MaxVertices  int
}

// DefaultGeometryLimits returns the production limits (spec section 3).
func DefaultGeometryLimits() GeometryLimits {
	return GeometryLimits{MaxBytes: 256 << 20, MaxTriangles: 2_000_000, MaxVertices: 4_000_000}
}

const (
	maxModelEntries  = 64
	maxRelsBytes     = 1 << 20
	maxSettingsBytes = 4 << 20
	maxGeoObjects    = maxObjects
	defaultModel     = "3D/3dmodel.model"

	contentTypes = `<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
		`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Default Extension="model" ContentType="application/vnd.ms-package.3dmanufacturing-3dmodel+xml"/>` +
		`<Default Extension="config" ContentType="text/xml"/></Types>`
)

// Geometry describes what ExtractGeometry kept.
type Geometry struct {
	Triangles int
	Vertices  int
	Plates    int // plates in model_settings, 1 when synthesised
	Filaments int // N: contiguous filament ids 1..N after remapping
	// ExtruderMap[i] is the original id of new filament i+1.
	ExtruderMap []int
	Colors      []string // per new filament, "" when the project said nothing
	Types       []string
	Painted     bool
	// PlateUsed[i] lists the new filament ids (1..N, ascending) the objects on plate i+1 use. Nil when the
	// settings do not say, which callers treat as every filament.
	PlateUsed [][]int
}

// ExtractGeometry writes a geometry-only 3MF to w: the models, a generated content-types and root relationship
// part, and a model_settings.config with extruder ids remapped to 1..N (synthesised when missing). Everything
// else (thumbnails, project settings, slice data, gcode) is dropped. The input is hostile: entry headers are
// validated up front, models are streamed under byte, triangle and vertex caps and never held in memory.
// On error the output is incomplete and must be discarded.
func ExtractGeometry(r io.ReaderAt, size int64, w io.Writer, lim Limits, gl GeometryLimits) (Geometry, error) {
	d := DefaultGeometryLimits()
	if gl.MaxBytes <= 0 {
		gl.MaxBytes = d.MaxBytes
	}
	if gl.MaxTriangles <= 0 {
		gl.MaxTriangles = d.MaxTriangles
	}
	if gl.MaxVertices <= 0 {
		gl.MaxVertices = d.MaxVertices
	}
	lim = lim.withDefaults()
	lim.MaxSkipBytes = max(lim.MaxSkipBytes, gl.MaxBytes)
	lim.MaxReadBytes = max(lim.MaxReadBytes, 64<<20)
	a, err := openArchive(r, size, lim)
	if err != nil {
		return Geometry{}, err
	}
	main, err := mainModel(a)
	if err != nil {
		return Geometry{}, err
	}
	models := modelNames(a, main)
	zw := zip.NewWriter(w)
	if err := addEntry(zw, "[Content_Types].xml", []byte(contentTypes)); err != nil {
		return Geometry{}, err
	}
	rels := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
		`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		`<Relationship Target="/` + main + `" Id="rel-1" Type="http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"/></Relationships>`
	if err := addEntry(zw, "_rels/.rels", []byte(rels)); err != nil {
		return Geometry{}, err
	}
	sc := &modelScan{gl: gl, painted: map[int]bool{}}
	for _, name := range models {
		if err := a.streamModel(zw, name, sc, name == main); err != nil {
			return Geometry{}, err
		}
	}
	if sc.triangles == 0 {
		return Geometry{}, ErrNoGeometry
	}
	for _, name := range relsNames(a) {
		data, err := a.read(name, maxRelsBytes)
		if err != nil {
			return Geometry{}, err
		}
		if err := addEntry(zw, name, data); err != nil {
			return Geometry{}, err
		}
	}
	settings, err := a.read(modelSettingsPath, min(a.lim.MaxEntryBytes, maxSettingsBytes))
	if err != nil {
		return Geometry{}, err
	}
	g := Geometry{Triangles: sc.triangles, Vertices: sc.vertices, Painted: len(sc.painted) > 0}
	out, err := buildModelSettings(settings, sc, a.lim, &g)
	if err != nil {
		return Geometry{}, err
	}
	g.Colors, g.Types = a.filamentLabels(g.ExtruderMap)
	if err := addEntry(zw, modelSettingsPath, out); err != nil {
		return Geometry{}, err
	}
	if err := zw.Close(); err != nil {
		return Geometry{}, err
	}
	return g, nil
}

func addEntry(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// mainModel finds the model the root relationships point at.
func mainModel(a *archive) (string, error) {
	data, err := a.read("_rels/.rels", maxRelsBytes)
	if err != nil {
		return "", err
	}
	target := defaultModel
	if data != nil {
		_ = walkXML(data, a.lim, func(path string, se xml.StartElement) {
			if path == "Relationships/Relationship" && strings.HasSuffix(attr(se, "Type"), "/3dmodel") {
				target = strings.TrimPrefix(attr(se, "Target"), "/")
			}
		})
	}
	if !safeName(target) || !strings.HasSuffix(target, ".model") || !a.has(target) {
		return "", fmt.Errorf("%w: main model %q missing", ErrNoGeometry, truncate(target))
	}
	return target, nil
}

// modelNames lists the main model first, then the other 3D/**.model entries in name order.
func modelNames(a *archive, main string) []string {
	names := []string{main}
	var rest []string
	for n := range a.files {
		if n != main && strings.HasPrefix(n, "3D/") && strings.HasSuffix(n, ".model") && a.has(n) {
			rest = append(rest, n)
		}
	}
	sort.Strings(rest)
	return append(names, rest[:min(len(rest), maxModelEntries-1)]...)
}

func relsNames(a *archive) []string {
	var out []string
	for n := range a.files {
		if strings.HasPrefix(n, "3D/_rels/") && strings.HasSuffix(n, ".rels") && a.has(n) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out[:min(len(out), maxModelEntries)]
}

// modelScan accumulates what the model XML says while it streams through.
type modelScan struct {
	gl        GeometryLimits
	triangles int
	vertices  int
	written   int64
	painted   map[int]bool // filament ids from paint attributes (state >= 1)
	objects   []string     // resource object ids of the main model, in order
	items     []string     // build item object ids of the main model
}

// countingWriter caps what is written into the output archive.
type countingTee struct {
	r  io.Reader
	sc *modelScan
	// sinceToken counts bytes read since the decoder last returned a token; one token may not buffer more.
	sinceToken int64
}

// maxXMLTokenBytes bounds what the decoder may buffer for a single token (text, comment, attribute).
const maxXMLTokenBytes = 1 << 20

func (c *countingTee) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.sc.written += int64(n)
	if c.sinceToken += int64(n); c.sinceToken > maxXMLTokenBytes+4096 {
		return n, fmt.Errorf("%w: xml token size", ErrLimit)
	}
	if c.sc.written > c.sc.gl.MaxBytes {
		return n, fmt.Errorf("%w: geometry bytes", ErrLimit)
	}
	return n, err
}

// streamModel copies one model entry into zw while scanning it. The scan reads to EOF, so the tee has
// written every byte when it returns.
func (a *archive) streamModel(zw *zip.Writer, name string, sc *modelScan, isMain bool) error {
	f := a.files[name]
	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("open %q: %w", truncate(name), err)
	}
	defer rc.Close()
	ow, err := zw.Create(name)
	if err != nil {
		return err
	}
	src := &countingTee{r: io.TeeReader(io.LimitReader(rc, sc.gl.MaxBytes+1), ow), sc: sc}
	dec := xml.NewDecoder(src)
	dec.Strict = true
	maxTokens := 4*(sc.gl.MaxTriangles+sc.gl.MaxVertices) + a.lim.MaxXMLTokens
	depth := 0
	for tokens := 0; ; tokens++ {
		if tokens > maxTokens {
			return fmt.Errorf("%w: xml tokens", ErrLimit)
		}
		tok, err := dec.RawToken()
		src.sinceToken = 0
		if errors.Is(err, io.EOF) {
			if depth != 0 {
				return errors.New("xml: truncated model")
			}
			return nil
		}
		if err != nil {
			if errors.Is(err, ErrLimit) {
				return err
			}
			return fmt.Errorf("model %q: %w", truncate(name), err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth++; depth > maxXMLDepth {
				return fmt.Errorf("%w: xml depth", ErrLimit)
			}
			if err := sc.element(t, isMain); err != nil {
				return err
			}
		case xml.EndElement:
			depth--
		case xml.Directive:
			return errors.New("xml: directive not allowed")
		}
	}
}

func (sc *modelScan) element(t xml.StartElement, isMain bool) error {
	switch t.Name.Local {
	case "triangle":
		if sc.triangles++; sc.triangles > sc.gl.MaxTriangles {
			return fmt.Errorf("%w: more than %d triangles", ErrLimit, sc.gl.MaxTriangles)
		}
		for _, at := range t.Attr {
			if at.Name.Local == "paint_color" || at.Name.Local == "mmu_segmentation" {
				states, ok := paintStates(at.Value)
				if !ok {
					return fmt.Errorf("%w: unreadable paint value", ErrColourLayout)
				}
				for _, s := range states {
					if s >= 1 {
						sc.painted[s] = true
					}
				}
				if len(sc.painted) > maxFilaments {
					return fmt.Errorf("%w: too many painted filaments", ErrColourLayout)
				}
			}
		}
	case "vertex":
		if sc.vertices++; sc.vertices > sc.gl.MaxVertices {
			return fmt.Errorf("%w: more than %d vertices", ErrLimit, sc.gl.MaxVertices)
		}
	case "object":
		if isMain && len(sc.objects) < maxGeoObjects && attrOf(t, "type") != "support" {
			sc.objects = append(sc.objects, attrOf(t, "id"))
		}
	case "item":
		if isMain && len(sc.items) < maxGeoObjects {
			sc.items = append(sc.items, attrOf(t, "objectid"))
		}
	}
	return nil
}

func attrOf(se xml.StartElement, name string) string { return attr(se, name) }

// paintStates decodes a BS paint_color / mmu_segmentation value (hex nibbles, last nibble first, a split
// tree) into the filament states of its leaves. ok is false for malformed values.
func paintStates(s string) (states []int, ok bool) {
	if s == "" || len(s) > 4096 {
		return nil, false
	}
	nib := make([]int, 0, len(s))
	for i := len(s) - 1; i >= 0; i-- {
		v, err := strconv.ParseUint(string(s[i]), 16, 8)
		if err != nil {
			return nil, false
		}
		nib = append(nib, int(v))
	}
	pos := 0
	var walk func(depth int) bool
	walk = func(depth int) bool {
		if pos >= len(nib) || depth > 16 {
			return false
		}
		n := nib[pos]
		pos++
		if split := n & 3; split != 0 {
			for range split + 1 {
				if !walk(depth + 1) {
					return false
				}
			}
			return true
		}
		state := n >> 2
		if state == 3 {
			if pos >= len(nib) {
				return false
			}
			state = 3 + nib[pos]
			pos++
		}
		states = append(states, state)
		return true
	}
	if !walk(0) || pos != len(nib) {
		return nil, false
	}
	return states, true
}

// settingsInfo is what a first pass over model_settings.config learns.
type settingsInfo struct {
	plates   int
	objects  int
	extruder map[int]bool     // effective extruder ids in use
	objExt   map[string][]int // object id -> effective extruder ids
	plateObj [][]string       // per plate, the object ids with an instance on it
}

func scanSettings(data []byte, lim Limits) (settingsInfo, error) {
	si := settingsInfo{extruder: map[int]bool{}, objExt: map[string][]int{}}
	type obj struct {
		id    string
		ext   int
		parts []int // 0 = unset
	}
	var cur *obj
	var objs []*obj
	err := walkXML(data, lim, func(path string, se xml.StartElement) {
		switch path {
		case "config/plate":
			si.plates++
			if si.plates <= maxPlates {
				si.plateObj = append(si.plateObj, nil)
			}
		case "config/plate/model_instance/metadata":
			if n := len(si.plateObj); n > 0 && si.plates <= maxPlates && attr(se, "key") == "object_id" && len(si.plateObj[n-1]) < maxGeoObjects {
				si.plateObj[n-1] = append(si.plateObj[n-1], attr(se, "value"))
			}
		case "config/object":
			cur = &obj{id: attr(se, "id")}
			objs = append(objs, cur)
		case "config/object/metadata":
			if cur != nil && attr(se, "key") == "extruder" {
				cur.ext, _ = strconv.Atoi(attr(se, "value"))
			}
		case "config/object/part":
			if cur != nil {
				cur.parts = append(cur.parts, 0)
			}
		case "config/object/part/metadata":
			if cur != nil && len(cur.parts) > 0 && attr(se, "key") == "extruder" {
				cur.parts[len(cur.parts)-1], _ = strconv.Atoi(attr(se, "value"))
			}
		}
	})
	if err != nil {
		return si, err
	}
	si.objects = len(objs)
	eff := func(v, fallback int) int {
		if v > 0 {
			return v
		}
		if fallback > 0 {
			return fallback
		}
		return 1
	}
	for _, o := range objs {
		add := func(e int) {
			si.extruder[e] = true
			si.objExt[o.id] = append(si.objExt[o.id], e)
		}
		if len(o.parts) == 0 {
			add(eff(0, o.ext))
		}
		for _, p := range o.parts {
			add(eff(p, o.ext))
		}
	}
	return si, nil
}

// buildModelSettings returns the new model_settings.config and fills g.
func buildModelSettings(orig []byte, sc *modelScan, lim Limits, g *Geometry) ([]byte, error) {
	used := map[int]bool{}
	synth := orig == nil
	var si settingsInfo
	if !synth {
		var err error
		si, err = scanSettings(orig, lim)
		if si.plates > maxPlates {
			return nil, fmt.Errorf("%w: %d plates", ErrLimit, si.plates)
		}
		if err != nil || si.objects == 0 {
			synth = true // unreadable or empty settings: start clean rather than guess
		}
	}
	ids := sc.items
	if len(ids) == 0 {
		ids = sc.objects
	}
	if synth {
		used[1] = true
		g.Plates = 1
	} else {
		maps := si.extruder
		for k := range maps {
			used[k] = true
		}
		if len(ids) > si.objects {
			used[1] = true // model objects the settings do not list default to extruder 1
		}
		g.Plates = max(si.plates, 1)
	}
	remap, err := planRemap(used, sc.painted)
	if err != nil {
		return nil, err
	}
	g.ExtruderMap = remap.order
	g.Filaments = len(remap.order)
	if synth {
		return synthSettings(ids), nil
	}
	g.PlateUsed = plateUsed(si, g.Plates, remap, sc.painted)
	return rewriteSettings(orig, remap.to, lim)
}

// plateUsed derives the filaments each plate uses from the objects instanced on it. Painted triangles are not
// tracked per object, so painted ids count on every plate. A plate without instance data yields nil (= all).
func plateUsed(si settingsInfo, plates int, remap remapPlan, painted map[int]bool) [][]int {
	if len(si.plateObj) != plates {
		return nil
	}
	out := make([][]int, plates)
	for i, objs := range si.plateObj {
		set := map[int]bool{}
		for k := range painted {
			set[remap.to[k]] = true
		}
		for _, id := range objs {
			exts, ok := si.objExt[id]
			if !ok {
				exts = []int{1}
			}
			for _, e := range exts {
				if n, ok := remap.to[e]; ok {
					set[n] = true
				}
			}
		}
		if len(objs) == 0 {
			continue // nothing known about this plate: nil = all
		}
		for k := 1; k <= len(remap.order); k++ {
			if set[k] {
				out[i] = append(out[i], k)
			}
		}
	}
	return out
}

type remapPlan struct {
	order []int       // new i+1 -> original id
	to    map[int]int // original -> new
}

// planRemap maps the extruder ids in use onto 1..N. Painted triangles keep their ids (the model is copied
// verbatim), so with paint the ids must already be 1..N.
func planRemap(used, painted map[int]bool) (remapPlan, error) {
	all := map[int]bool{}
	for k := range used {
		all[k] = true
	}
	for k := range painted {
		all[k] = true
	}
	order := make([]int, 0, len(all))
	for k := range all {
		if k < 1 || k > maxFilaments {
			return remapPlan{}, fmt.Errorf("%w: extruder %d", ErrColourLayout, k)
		}
		order = append(order, k)
	}
	slices.Sort(order)
	if len(painted) > 0 {
		for i, k := range order {
			if k != i+1 {
				return remapPlan{}, fmt.Errorf("%w: painted ids are not contiguous", ErrColourLayout)
			}
		}
	}
	p := remapPlan{order: order, to: map[int]int{}}
	for i, k := range order {
		p.to[k] = i + 1
	}
	return p, nil
}

func synthSettings(ids []string) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n<config>\n")
	var valid []string
	for _, id := range ids {
		if n, err := strconv.Atoi(id); err == nil && n > 0 {
			valid = append(valid, id)
		}
	}
	for _, id := range valid {
		fmt.Fprintf(&b, `  <object id="%s">`+"\n"+`    <metadata key="name" value="Object%s"/>`+"\n"+`    <metadata key="extruder" value="1"/>`+"\n  </object>\n", id, id)
	}
	b.WriteString("  <plate>\n    <metadata key=\"plater_id\" value=\"1\"/>\n    <metadata key=\"plater_name\" value=\"\"/>\n    <metadata key=\"locked\" value=\"false\"/>\n")
	for i, id := range valid {
		fmt.Fprintf(&b, `    <model_instance>`+"\n"+`      <metadata key="object_id" value="%s"/>`+"\n"+`      <metadata key="instance_id" value="0"/>`+"\n"+`      <metadata key="identify_id" value="%d"/>`+"\n    </model_instance>\n", id, 100+i)
	}
	b.WriteString("  </plate>\n</config>\n")
	return b.Bytes()
}

// settingsElements and settingsKeys are everything a geometry-only model_settings.config may carry. The file is
// untrusted and can override process settings (per-object wall loops, support, sequence, spiral mode, bed type,
// custom gcode), so anything not named here is dropped, not filtered out by a deny-list.
var settingsElements = map[string]bool{
	"config": true, "object": true, "part": true, "plate": true, "model_instance": true, "metadata": true,
	"mesh_stat": true, "assemble": true, "assemble_item": true,
}

var settingsKeys = map[string]bool{
	"name": true, "extruder": true, "matrix": true, "face_count": true,
	"plater_id": true, "plater_name": true, "locked": true,
	"object_id": true, "instance_id": true, "identify_id": true,
}

func settingsKeyOK(k string) bool { return settingsKeys[k] || strings.HasPrefix(k, "source_") }

// rewriteSettings copies model_settings.config through the allow-lists above, remapping extruder metadata.
func rewriteSettings(data []byte, to map[int]int, lim Limits) ([]byte, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	var out bytes.Buffer
	enc := xml.NewEncoder(&out)
	for tokens := 0; ; tokens++ {
		if tokens > lim.MaxXMLTokens {
			return nil, fmt.Errorf("%w: xml tokens", ErrLimit)
		}
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("model_settings: %w", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return nil, errors.New("xml: directive not allowed")
		case xml.StartElement:
			if !settingsElements[t.Name.Local] {
				if err := dec.Skip(); err != nil {
					return nil, err
				}
				continue
			}
			if t.Name.Local == "metadata" {
				key := attr(t, "key")
				if !settingsKeyOK(key) {
					if err := dec.Skip(); err != nil {
						return nil, err
					}
					continue
				}
				for i, at := range t.Attr {
					if at.Name.Local == "value" && key != "extruder" {
						t.Attr[i].Value = plainText(at.Value)
					}
				}
				if key == "extruder" {
					for i, at := range t.Attr {
						if at.Name.Local == "value" {
							old, _ := strconv.Atoi(at.Value)
							nv, ok := to[old]
							if !ok {
								nv = 1
							}
							t.Attr[i].Value = strconv.Itoa(nv)
						}
					}
				}
			}
			tok = t
		}
		if err := enc.EncodeToken(tok); err != nil {
			return nil, err
		}
	}
	if err := enc.Flush(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// filamentLabels reads display colours and types for the new filaments from the original project settings.
// Failures leave empty labels: they only decorate the app's setup screen.
func (a *archive) filamentLabels(order []int) (colors, types []string) {
	colors, types = make([]string, len(order)), make([]string, len(order))
	data, err := a.read(projectSettings, a.lim.MaxEntryBytes)
	if err != nil || data == nil {
		return
	}
	var cols, typs []string
	_ = streamObject(data, map[string]func(*json.Decoder) error{
		"filament_colour": func(d *json.Decoder) (err error) { cols, err = decodeArray[string](d, maxFilaments*4); return },
		"filament_type":   func(d *json.Decoder) (err error) { typs, err = decodeArray[string](d, maxFilaments*4); return },
	})
	for i, orig := range order {
		if orig-1 < len(cols) {
			colors[i] = normColor(truncate(cols[orig-1]))
		}
		if orig-1 < len(typs) {
			types[i] = truncate(typs[orig-1])
		}
	}
	return
}

// plainText drops control characters (a name with a newline would split a gcode comment line) and bounds length.
func plainText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0x20 && r != 0x7f && b.Len() < 256 {
			b.WriteRune(r)
		}
	}
	return b.String()
}
