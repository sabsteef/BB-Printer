package makerworld

import (
	"errors"

	"lanbridge/internal/files"
)

// errText maps an import failure to a short English message and a stable code. Details of upstream
// failures stay in the log, not in the job.
func errText(err error) (msg, code string) {
	switch {
	case errors.Is(err, ErrTokenRejected):
		return "MakerWorld rejected the access token", "token_rejected"
	case errors.Is(err, ErrNotFound):
		return "profile not found on MakerWorld", "not_found"
	case errors.Is(err, ErrRateLimited):
		return "MakerWorld is rate limiting; try again later", "rate_limited"
	case errors.Is(err, ErrTooLarge), errors.Is(err, files.ErrTooLarge):
		return "file too large", "too_large"
	case errors.Is(err, ErrBadFile), errors.Is(err, files.ErrNotSliced), errors.Is(err, files.ErrUnsupported), errors.Is(err, files.ErrBadArchive):
		return "this profile has no sliced 3MF that can be printed from storage", "not_printable"
	case errors.Is(err, files.ErrExists):
		return "a file with this name already exists on the printer", "conflict"
	case errors.Is(err, files.ErrNoStorage):
		return "no storage inserted in the printer", "no_storage"
	case errors.Is(err, files.ErrBusy):
		return "printer storage is busy", "busy"
	case errors.Is(err, files.ErrNotConfigured):
		return "printer is not configured", "not_configured"
	case errors.Is(err, files.ErrUnavailable), errors.Is(err, files.ErrTooSlow):
		return "printer storage is not reachable", "printer_unavailable"
	}
	return "MakerWorld download failed", "upstream"
}

// ErrorCode exposes the stable code for an error from Resolve or StartImport.
func ErrorCode(err error) string { _, c := errText(err); return c }
