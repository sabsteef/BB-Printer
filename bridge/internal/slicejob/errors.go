// Package slicejob runs "slice and print" jobs on the NAS slicer: it prepares clean geometry, hands one job at
// a time to the slicer container through the shared job volume, validates and patches what comes back and
// uploads it through the files service. It never starts a print.
package slicejob

import "fmt"

// Stable error codes shared with the API and the app.
const (
	CodeInvalid           = "invalid_request"
	CodeNotFound          = "not_found"
	CodeBusy              = "slicer_busy"
	CodeUnavailable       = "slicer_unavailable"
	CodeDiskFull          = "disk_full"
	CodeUnknownPreset     = "unknown_preset"
	CodeTooManyColours    = "too_many_colours"
	CodeColourLayout      = "unsupported_colour_layout"
	CodeInputInvalid      = "input_invalid"
	CodeSourceUnavailable = "source_unavailable"
	CodeTokenMissing      = "token_missing"
	CodeTooLarge          = "too_large"
	CodeValidationFailed  = "validation_failed"
	CodeTimeout           = "slice_timeout"
	CodeCanceled          = "canceled"
	CodeInternal          = "internal"
	CodeUploadFailed      = "upload_failed"
)

// Error is a failure with a stable code and a message safe to show.
type Error struct {
	Code string `json:"code"`
	Msg  string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Msg) }

func fail(code, format string, args ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...)}
}
