package slicejob

import (
	"archive/zip"
	"bufio"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"lanbridge/internal/threemf"
)

// Expect is what the slice was asked for; the output must say the same.
type Expect struct {
	Machine   string   // machine preset name, e.g. "Bambu Lab H2D 0.8 nozzle"
	Nozzle    float64  // 0.4 or 0.8
	Process   string   // process preset name
	Filaments []string // filament preset names, filament 1 first
	Bands     [][2]int // per filament nozzle temperature band from allow.go
	NozzleMax int      // highest nozzle temperature any M104/M109 may ask for
	Bed       string   // canonical bed type of the request
	// VolumeTypes is the requested nozzle_volume_type in slicer extruder order; nil = not requested.
	VolumeTypes []string
	Plate       int    // 1-based
	Used        []bool // per filament: used on the plate; nil = all. Unused slots skip name and band checks
}

// Report is what a valid output holds.
type Report struct {
	Meta         threemf.Meta
	Gcode        string // zip entry of the plate's gcode
	FilamentMaps []int  // slicer extruder per filament, from slice_info.config
}

const (
	maxGcodeBytes = 1 << 30
	maxSliceInfo  = 16 << 20
	maxHeaderLine = 64 << 10
)

// headerKeys are the gcode header keys read; true = required: a file that does not say what it was sliced
// with is not trusted. nozzle_volume_type is required only when the request named one.
var headerKeys = map[string]bool{
	"printer_model": true, "nozzle_diameter": true, "printer_settings_id": true,
	"print_settings_id": true, "filament_settings_id": true, "nozzle_temperature": true, "curr_bed_type": true,
	"nozzle_volume_type": false,
}

func invalid(format string, args ...any) *Error { return fail(CodeValidationFailed, format, args...) }

// ValidateOutput treats the slicer's output as hostile: size cap, full 3MF hardening via threemf.Parse, a
// printable plate, the gcode's own md5, and a gcode header that matches the request (printer, nozzle, presets,
// temperatures).
func ValidateOutput(r io.ReaderAt, size, maxBytes int64, e Expect) (Report, *Error) {
	if size <= 0 || size > maxBytes {
		return Report{}, fail(CodeTooLarge, "the sliced file is too large for the printer")
	}
	lim := threemf.DefaultLimits()
	lim.MaxSkipBytes = maxGcodeBytes
	meta, err := threemf.Parse(r, size, lim)
	if err != nil {
		return Report{}, invalid("the sliced file was rejected: %v", err)
	}
	var plate *threemf.Plate
	for i := range meta.Plates {
		if meta.Plates[i].Index == e.Plate && meta.Plates[i].Sliced {
			plate = &meta.Plates[i]
		}
	}
	if plate == nil || plate.Gcode == "" {
		return Report{}, invalid("the sliced file has no gcode for plate %d", e.Plate)
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return Report{}, invalid("the sliced file is not a zip")
	}
	byName := map[string]*zip.File{}
	for _, f := range zr.File {
		byName[f.Name] = f
	}
	g, ok := byName[plate.Gcode]
	if !ok || g.UncompressedSize64 > maxGcodeBytes {
		return Report{}, invalid("the gcode entry is missing or too large")
	}
	hdr, sum, err := scanGcode(g, gcodeLimits{nozzleMax: e.NozzleMax})
	var verr *Error
	if errors.As(err, &verr) {
		return Report{}, verr
	}
	if err != nil {
		return Report{}, invalid("the gcode could not be read: %v", err)
	}
	if md5f, ok := byName[plate.Gcode+".md5"]; ok {
		want, err := readSmall(md5f, 128)
		if err != nil || !strings.EqualFold(strings.TrimSpace(string(want)), sum) {
			return Report{}, invalid("the gcode checksum does not match")
		}
	} else {
		return Report{}, invalid("the gcode checksum is missing")
	}
	if e := checkHeader(hdr, e); e != nil {
		return Report{}, e
	}
	rep := Report{Meta: meta, Gcode: plate.Gcode}
	if si, ok := byName["Metadata/slice_info.config"]; ok && si.UncompressedSize64 <= maxSliceInfo {
		if data, err := readSmall(si, maxSliceInfo); err == nil {
			rep.FilamentMaps = ParseFilamentMaps(data, e.Plate)
		}
	}
	return rep, nil
}

func readSmall(f *zip.File, max int64) ([]byte, error) {
	if f.UncompressedSize64 > uint64(max) {
		return nil, errors.New("entry too large")
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, max+1))
	if err != nil || int64(len(data)) > max {
		return nil, errors.New("entry unreadable")
	}
	return data, nil
}

// scanGcode streams the gcode once: md5 over every byte, header values from "; key = value" lines.
func scanGcode(f *zip.File, lim gcodeLimits) (map[string]string, string, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, "", err
	}
	defer rc.Close()
	h := md5.New()
	src := io.TeeReader(&capReader{r: rc, left: maxGcodeBytes}, h)
	br := bufio.NewReaderSize(src, maxHeaderLine)
	hdr := map[string]string{}
	for {
		line, err := br.ReadSlice('\n')
		full := errors.Is(err, bufio.ErrBufferFull)
		if verr := checkGcodeLine(line, full, lim); verr != nil {
			return nil, "", verr
		}
		if len(line) > 4 && line[0] == ';' && line[1] == ' ' {
			if k, v, ok := strings.Cut(string(line[2:]), " = "); ok && isHeaderKey(k) {
				if _, seen := hdr[k]; !seen {
					hdr[k] = strings.TrimSpace(v)
				}
			}
		}
		if full { // a very long line: hash the rest, keep nothing
			for full {
				_, err = br.ReadSlice('\n')
				full = errors.Is(err, bufio.ErrBufferFull)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, "", err
		}
	}
	return hdr, hex.EncodeToString(h.Sum(nil)), nil
}

type capReader struct {
	r    io.Reader
	left int64
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.left <= 0 {
		return 0, errors.New("gcode larger than the cap")
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, err
}

func checkHeader(h map[string]string, e Expect) *Error {
	for k, required := range headerKeys {
		if _, ok := h[k]; required && !ok {
			return invalid("the sliced file lacks %s", k)
		}
	}
	if len(e.VolumeTypes) > 0 {
		got := strings.Split(h["nozzle_volume_type"], ",")
		for i := range got {
			got[i] = unquote(got[i])
		}
		if !slices.Equal(got, e.VolumeTypes) {
			return invalid("the sliced file used another nozzle flow type")
		}
	}
	if threemf.NormalizeBedType(h["curr_bed_type"]) != e.Bed || e.Bed == "" {
		return invalid("the sliced file is for another build plate")
	}
	wantModel := e.Machine
	if i := strings.LastIndex(wantModel, " "+strconv.FormatFloat(e.Nozzle, 'f', -1, 64)+" nozzle"); i > 0 {
		wantModel = wantModel[:i]
	}
	if h["printer_model"] != wantModel {
		return invalid("the sliced file is for another printer")
	}
	noz := floats(h["nozzle_diameter"])
	if len(noz) == 0 {
		return invalid("the sliced file names no nozzle")
	}
	for _, n := range noz {
		if math.Abs(n-e.Nozzle) > 0.001 {
			return invalid("the sliced file is for another nozzle size")
		}
	}
	if unquote(h["printer_settings_id"]) != e.Machine {
		return invalid("the sliced file used another machine preset")
	}
	if unquote(h["print_settings_id"]) != e.Process {
		return invalid("the sliced file used another process preset")
	}
	have := map[string]bool{}
	for _, n := range strings.Split(h["filament_settings_id"], ";") {
		have[unquote(n)] = true
	}
	for i, want := range e.Filaments {
		if isUsed(e.Used, i) && !have[want] {
			return invalid("the sliced file used another filament preset")
		}
	}
	temps := floats(h["nozzle_temperature"])
	for i, b := range e.Bands {
		if !isUsed(e.Used, i) {
			continue
		}
		if b[1] == 0 || i >= len(temps) || temps[i] < float64(b[0]) || temps[i] > float64(b[1]) {
			return invalid("the nozzle temperature of filament %d is outside its allowed band", i+1)
		}
	}
	return nil
}

func unquote(s string) string { return strings.Trim(strings.TrimSpace(s), `"`) }

func floats(s string) []float64 {
	var out []float64
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' }) {
		v, err := strconv.ParseFloat(strings.TrimSpace(f), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
		out = append(out, v)
	}
	return out
}

func isHeaderKey(k string) bool { _, ok := headerKeys[k]; return ok }
