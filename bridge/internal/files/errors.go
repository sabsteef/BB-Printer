package files

import "errors"

// Sentinel errors. The API layer maps them to status codes; messages never reach clients unless
// they wrap ErrInvalid, whose text is written for them.
var (
	ErrInvalid       = errors.New("invalid request")
	ErrNotFound      = errors.New("file not found")
	ErrExists        = errors.New("file already exists")
	ErrTooLarge      = errors.New("file too large")
	ErrUnsupported   = errors.New("not a 3MF archive")
	ErrNotSliced     = errors.New("3MF has no sliced plate")
	ErrBadArchive    = errors.New("3MF archive rejected")
	ErrBusy          = errors.New("busy")
	ErrNoStorage     = errors.New("no storage inserted")
	ErrFetching      = errors.New("fetching from printer")
	ErrNotConfigured = errors.New("printer not configured")
	ErrUnavailable   = errors.New("printer unavailable")
	// ErrInUse means the printer is printing the file, so it must not be deleted or replaced.
	ErrInUse = errors.New("file is in use by the current print")
	// ErrTooSlow means a transfer with the printer ran past its deadline or under its throughput floor.
	ErrTooSlow = errors.New("transfer with the printer too slow")
	// ErrClientTooSlow means an upload body arrived too slowly; the upload slot is released.
	ErrClientTooSlow = errors.New("upload too slow")
)
