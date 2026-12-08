package slicejob

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"bbprinter/internal/threemf"
)

// PrinterModelID is the id the H2D reports in a GUI-made slice_info.config (spike 2; LIVE: firmware acceptance
// of the CLI output is unconfirmed).
const PrinterModelID = "O1D"

const (
	sliceInfoName   = "Metadata/slice_info.config"
	contentTypesXML = "[Content_Types].xml"
	maxPatchXML     = 16 << 20
)

// PatchInput says what to repair in a sliced file.
type PatchInput struct {
	Plate     int
	TrayInfo  []string // tray_info_idx per filament id (index 0 = filament 1); "" = leave
	Extruders []int    // printjob extruder per filament (index 0 = filament 1); -1 = leave
	Colors    []string // "#RRGGBB" of the chosen spool per filament (index 0 = filament 1); "" = leave
}

// Patch rewrites a sliced 3MF: the gcode and every other entry are copied byte for byte (raw, no
// decompression), only slice_info.config and [Content_Types].xml are edited and missing plate thumbnails added.
func Patch(r io.ReaderAt, size int64, w io.Writer, in PatchInput) error {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return err
	}
	have := map[string]*zip.File{}
	for _, f := range zr.File {
		have[f.Name] = f
	}
	si, ok := have[sliceInfoName]
	if !ok {
		return errors.New("slice_info.config missing")
	}
	siData, err := readSmall(si, maxPatchXML)
	if err != nil {
		return err
	}
	patchedInfo, err := patchSliceInfo(siData, in)
	if err != nil {
		return fmt.Errorf("slice_info: %w", err)
	}
	thumbs := missingThumbs(have, in.Plate)
	zw := zip.NewWriter(w)
	for _, f := range zr.File {
		if otherPlate(f.Name, in.Plate) {
			continue // only the plate that was asked for goes to the printer
		}
		switch f.Name {
		case sliceInfoName:
			err = addBytes(zw, f.Name, patchedInfo)
		case contentTypesXML:
			var ct []byte
			if ct, err = readSmall(f, maxPatchXML); err == nil {
				err = addBytes(zw, f.Name, withPNGType(ct))
			}
		default:
			err = zw.Copy(f)
		}
		if err != nil {
			return err
		}
	}
	for _, t := range thumbs {
		if err := addBytes(zw, t.name, placeholderPNG(t.side)); err != nil {
			return err
		}
	}
	if _, ok := have[contentTypesXML]; !ok && len(thumbs) > 0 {
		return errors.New("[Content_Types].xml missing")
	}
	return zw.Close()
}

func addBytes(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

var plateEntry = regexp.MustCompile(`^Metadata/(?:plate|top|pick)_([^/]*?)(?:_small)?\.(?:gcode(?:\.md5)?|png|json)$`)

// otherPlate reports whether name is a per-plate entry (gcode, checksum, thumbnails, json) of another plate.
func otherPlate(name string, plate int) bool {
	m := plateEntry.FindStringSubmatch(name)
	if m == nil || plate <= 0 {
		return false
	}
	n, err := strconv.Atoi(m[1])
	return err != nil || n != plate || strconv.Itoa(n) != m[1] // non-canonical spellings never survive
}

type thumb struct {
	name string
	side int
}

func missingThumbs(have map[string]*zip.File, plate int) []thumb {
	n := strconv.Itoa(plate)
	var out []thumb
	for _, t := range []thumb{
		{"Metadata/plate_" + n + ".png", 512}, {"Metadata/plate_" + n + "_small.png", 128},
		{"Metadata/top_" + n + ".png", 512}, {"Metadata/pick_" + n + ".png", 512},
	} {
		if _, ok := have[t.name]; !ok {
			out = append(out, t)
		}
	}
	return out
}

// withPNGType makes sure the content types declare .png.
func withPNGType(ct []byte) []byte {
	if bytes.Contains(bytes.ToLower(ct), []byte(`extension="png"`)) {
		return ct
	}
	i := bytes.Index(ct, []byte("<Types"))
	if i < 0 {
		return ct
	}
	j := bytes.IndexByte(ct[i:], '>')
	if j < 0 || ct[i+j-1] == '/' {
		return ct
	}
	at := i + j + 1
	out := append([]byte{}, ct[:at]...)
	out = append(out, `<Default Extension="png" ContentType="image/png"/>`...)
	return append(out, ct[at:]...)
}

// patchSliceInfo sets printer_model_id when empty or absent, tray_info_idx when empty, and extruder when
// missing on every filament of the plate.
func patchSliceInfo(data []byte, in PatchInput) ([]byte, error) {
	hasModel := false
	err := walkInfo(data, func(path string, se xml.StartElement) {
		if path == "config/plate/metadata" && attrVal(se, "key") == "printer_model_id" {
			hasModel = true
		}
	})
	if err != nil {
		return nil, err
	}
	indexOf := plateIndexes(data)
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	var out bytes.Buffer
	enc := xml.NewEncoder(&out)
	var stack []string
	ordinal := 0
	for tokens := 0; ; tokens++ {
		if tokens > 500_000 {
			return nil, errors.New("too many xml tokens")
		}
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.Directive:
			return nil, errors.New("directive not allowed")
		case xml.StartElement:
			if t.Name.Local == "plate" && len(stack) == 1 && stack[0] == "config" {
				ordinal++
				if in.Plate > 0 && indexOf[ordinal] != in.Plate {
					if err := dec.Skip(); err != nil {
						return nil, err
					}
					continue
				}
			}
			stack = append(stack, t.Name.Local)
			path := strings.Join(stack, "/")
			switch path {
			case "config/plate/metadata":
				if attrVal(t, "key") == "printer_model_id" && attrVal(t, "value") == "" {
					t = setAttr(t, "value", PrinterModelID)
				}
			case "config/plate/filament":
				t = patchFilament(t, in)
			}
			if err := enc.EncodeToken(t); err != nil {
				return nil, err
			}
			if path == "config/plate" && !hasModel {
				hasModel = true
				m := xml.StartElement{Name: xml.Name{Local: "metadata"}, Attr: []xml.Attr{{Name: xml.Name{Local: "key"}, Value: "printer_model_id"}, {Name: xml.Name{Local: "value"}, Value: PrinterModelID}}}
				if err := enc.EncodeToken(m); err != nil {
					return nil, err
				}
				if err := enc.EncodeToken(m.End()); err != nil {
					return nil, err
				}
			}
			continue
		case xml.EndElement:
			stack = stack[:len(stack)-1]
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

// plateIndexes maps the n-th <plate> of slice_info.config to its index metadata (or n when it has none).
func plateIndexes(data []byte) map[int]int {
	idx := map[int]int{}
	n := 0
	_ = walkInfo(data, func(path string, se xml.StartElement) {
		switch path {
		case "config/plate":
			n++
			idx[n] = n
		case "config/plate/metadata":
			if attrVal(se, "key") == "index" {
				if v, err := strconv.Atoi(attrVal(se, "value")); err == nil && n > 0 {
					idx[n] = v
				}
			}
		}
	})
	return idx
}

func patchFilament(t xml.StartElement, in PatchInput) xml.StartElement {
	id, err := strconv.Atoi(attrVal(t, "id"))
	if err != nil || id < 1 {
		return t
	}
	if id-1 < len(in.TrayInfo) && in.TrayInfo[id-1] != "" && attrVal(t, "tray_info_idx") == "" {
		t = setAttr(t, "tray_info_idx", in.TrayInfo[id-1])
	}
	if id-1 < len(in.Extruders) && in.Extruders[id-1] >= 0 {
		t = setAttr(t, "extruder", strconv.Itoa(in.Extruders[id-1]))
	}
	if id-1 < len(in.Colors) && in.Colors[id-1] != "" {
		t = setAttr(t, "color", in.Colors[id-1])
	}
	return t
}

func attrVal(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// setAttr returns se with the attribute set (replaced or appended) without touching the original slice.
func setAttr(se xml.StartElement, name, val string) xml.StartElement {
	attrs := append([]xml.Attr{}, se.Attr...)
	for i := range attrs {
		if attrs[i].Name.Local == name {
			attrs[i].Value = val
			se.Attr = attrs
			return se
		}
	}
	se.Attr = append(attrs, xml.Attr{Name: xml.Name{Local: name}, Value: val})
	return se
}

func walkInfo(data []byte, fn func(path string, se xml.StartElement)) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	var stack []string
	for tokens := 0; ; tokens++ {
		if tokens > 500_000 {
			return errors.New("too many xml tokens")
		}
		tok, err := dec.RawToken()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			stack = append(stack, t.Name.Local)
			fn(strings.Join(stack, "/"), t)
		case xml.EndElement:
			if len(stack) == 0 {
				return errors.New("mismatched end element")
			}
			stack = stack[:len(stack)-1]
		case xml.Directive:
			return errors.New("directive not allowed")
		}
	}
}

// Verify re-parses a patched file and requires a sliced plate with the printer model set.
func Verify(r io.ReaderAt, size int64, plate int) error {
	lim := threemf.DefaultLimits()
	lim.MaxSkipBytes = maxGcodeBytes
	m, err := threemf.Parse(r, size, lim)
	if err != nil {
		return err
	}
	sliced := 0
	match := false
	for _, p := range m.Plates {
		if p.Sliced {
			sliced++
			match = match || p.Index == plate
		}
	}
	if sliced != 1 || !match || m.PrinterModel != PrinterModelID {
		return errors.New("patched file is not exactly one printable plate for the H2D")
	}
	return nil
}
