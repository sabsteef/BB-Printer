// Package printjob validates a print start against live printer state and 3MF metadata and turns it into a
// printer project_file request. Everything the printer receives is derived here from validated state and
// metadata; a client only chooses the file, plate, tray mapping and options.
package printjob

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"bbprinter/internal/files"
	"bbprinter/internal/printer"
)

const (
	MaxPlate    = 64
	MaxMapping  = 32
	maxFilament = 32
)

// Kind classifies a Failure so the API layer can pick the status code.
type Kind int

const (
	KindInvalid      Kind = iota // 400 invalid_request
	KindNotFound                 // 404 not_found
	KindPrecondition             // 412 precondition_failed with Reason
	KindMapping                  // 422 with Code mapping_required or mapping_incomplete
)

// Failure is a validation result with a stable machine-readable reason.
type Failure struct {
	Kind   Kind
	Code   string // KindMapping only
	Reason string
	Msg    string
}

func (f *Failure) Error() string { return f.Msg }

func invalid(format string, args ...any) *Failure {
	return &Failure{Kind: KindInvalid, Msg: fmt.Sprintf(format, args...)}
}

func notFound(msg string) *Failure { return &Failure{Kind: KindNotFound, Msg: msg} }

func pre(reason, msg string) *Failure {
	return &Failure{Kind: KindPrecondition, Reason: reason, Msg: msg}
}

func mapping(code, reason, msg string) *Failure {
	return &Failure{Kind: KindMapping, Code: code, Reason: reason, Msg: msg}
}

// MapEntry assigns a plate filament (1-based id from the 3MF) to a tray.
type MapEntry struct {
	FilamentID int `json:"filament_id"`
	AMSID      int `json:"ams_id"`
	SlotID     int `json:"slot_id"`
}

// Options are the print options a client may choose. Nil or empty values take the default.
type Options struct {
	BedLeveling           string `json:"bed_leveling"`
	FlowCalibration       string `json:"flow_calibration"`
	VibrationCalibration  *bool  `json:"vibration_calibration"`
	FirstLayerInspection  *bool  `json:"first_layer_inspection"`
	Timelapse             bool   `json:"timelapse"`
	NozzleOffsetCalibrate string `json:"nozzle_offset_calibration"`
	AllowMaterialMismatch bool   `json:"allow_material_mismatch"`
}

// Request is the body of POST /api/v1/prints.
type Request struct {
	Storage         string     `json:"storage"`
	Dir             string     `json:"dir"`
	Name            string     `json:"name"`
	Plate           int        `json:"plate"`
	Mapping         []MapEntry `json:"mapping"`
	Options         Options    `json:"options"`
	BedClearConfirm bool       `json:"bed_clear_confirmed"`
	// ConfirmToken is the single-use token a preview issued for this file and plate (see Tokens).
	ConfirmToken string `json:"confirm_token"`
	// NozzleUnverifiedAck accepts a print whose nozzle diameter the bridge could not verify.
	NozzleUnverifiedAck bool `json:"nozzle_unverified_ack"`
	// BedType is the build plate in the printer ("" takes the type the file was sliced for). One of printer.BedTypes.
	BedType string `json:"bed_type"`
	// BedTypeMismatchAck accepts a BedType that differs from the sliced one.
	BedTypeMismatchAck bool `json:"bed_type_mismatch_ack"`
}

// Parse decodes and shape-checks a request body: unknown fields, trailing data and out-of-range values are
// refused. It does not look at printer state.
func Parse(body []byte) (Request, error) {
	var r Request
	if err := strictKeys(body, reflect.TypeOf(r)); err != nil {
		return Request{}, invalid("invalid request body")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return Request{}, invalid("invalid request body")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Request{}, invalid("invalid request body")
	}
	return r, r.check()
}

func (r Request) check() error {
	if _, _, err := r.Target(); err != nil {
		return invalid("%v", err)
	}
	if err := files.ValidateName(r.Name); err != nil || files.Kind(r.Name) != "3mf" {
		return invalid("name must be a safe .3mf file name")
	}
	// LIVE: how the printer decodes file URLs is unconfirmed, so only names that need no escaping can be printed.
	if !urlSafeName.MatchString(r.Name) || strings.Contains(r.Name, "..") {
		return invalid("name has characters that cannot be printed yet (letters, digits, dot, dash, underscore, parentheses only)")
	}
	if r.Plate < 1 || r.Plate > MaxPlate {
		return invalid("plate must be 1-%d", MaxPlate)
	}
	if len(r.Mapping) > MaxMapping {
		return invalid("mapping has more than %d entries", MaxMapping)
	}
	for _, m := range r.Mapping {
		if m.FilamentID < 1 || m.FilamentID > maxFilament || !validTray(m.AMSID, m.SlotID) {
			return invalid("mapping entry out of range")
		}
	}
	if r.BedType != "" && !slices.Contains(printer.BedTypes, r.BedType) {
		return invalid("bed_type must be one of %s", strings.Join(printer.BedTypes, ", "))
	}
	for _, v := range []string{r.Options.BedLeveling, r.Options.FlowCalibration, r.Options.NozzleOffsetCalibrate} {
		if _, ok := triState(v); !ok {
			return invalid("options must be auto, on or off")
		}
	}
	return nil
}

// Target resolves the storage and directory; empty values select usb and root.
func (r Request) Target() (files.Storage, files.Dir, error) {
	st, dir := r.Storage, r.Dir
	if st == "" {
		st = string(files.StorageUSB)
	}
	if dir == "" {
		dir = string(files.DirRoot)
	}
	s, err := files.ParseStorage(st)
	if err != nil {
		return "", "", err
	}
	d, err := files.ParseDir(dir)
	if err == nil && s == files.StorageEMMC && d != files.DirRoot {
		return "", "", errors.New("internal storage has no sub-directories")
	}
	return s, d, err
}

// validTray accepts AMS 0-3 slot 0-3, AMS HT 128-135 and external 254/255 with slot 0.
func validTray(ams, slot int) bool {
	switch {
	case ams >= 0 && ams <= 3:
		return slot >= 0 && slot <= 3
	case isHT(ams) || isExternal(ams):
		return slot == 0
	}
	return false
}

// triState maps auto|on|off ("" counts as auto) to the printer value: off 0, on 1, auto 2 (LIVE).
func triState(s string) (int, bool) {
	switch s {
	case "", "auto":
		return 2, true
	case "on":
		return 1, true
	case "off":
		return 0, true
	}
	return 0, false
}

// NewRequest builds a shape-checked request from query values, for the read-only preview.
func NewRequest(storage, dir, name string, plate int) (Request, error) {
	r := Request{Storage: storage, Dir: dir, Name: name, Plate: plate}
	return r, r.check()
}

var urlSafeName = regexp.MustCompile(`^[A-Za-z0-9._()-]+$`)

// strictKeys rejects duplicate object keys and keys that do not match a field name exactly: encoding/json would
// silently take the last duplicate and match names case-insensitively.
func strictKeys(body []byte, t reflect.Type) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := walk(dec, t); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data")
	}
	return nil
}

func jsonFields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := range t.NumField() {
		f := t.Field(i)
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" && name != "-" {
			out[name] = f.Type
		}
	}
	return out
}

// walk consumes one JSON value; t is its expected Go type (nil when unconstrained).
func walk(dec *json.Decoder, t reflect.Type) error {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	if d == '[' {
		var elem reflect.Type
		if t != nil && t.Kind() == reflect.Slice {
			elem = t.Elem()
		}
		for dec.More() {
			if err := walk(dec, elem); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	}
	var fields map[string]reflect.Type
	if t != nil && t.Kind() == reflect.Struct {
		fields = jsonFields(t)
	}
	seen := map[string]bool{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := kt.(string)
		if seen[key] {
			return errors.New("duplicate key")
		}
		seen[key] = true
		var ft reflect.Type
		if fields != nil {
			if ft = fields[key]; ft == nil {
				return errors.New("unknown or differently cased key")
			}
		}
		if err := walk(dec, ft); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}
