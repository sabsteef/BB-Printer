package tunnel

import (
	"errors"
	"fmt"
)

// Sentinels. Callers match with errors.Is; none of them ever carries the access code.
var (
	// ErrNotConfigured means no printer is configured.
	ErrNotConfigured = errors.New("tunnel: printer not configured")
	// ErrNotPinned means the printer certificate has no pin yet (from MQTT); the tunnel never pins on first use.
	ErrNotPinned = errors.New("tunnel: printer certificate not pinned")
	// ErrAuth means the printer rejected the access code.
	ErrAuth = errors.New("tunnel: login rejected")
	// ErrProtocol means the peer sent something the protocol does not allow.
	ErrProtocol = errors.New("tunnel: protocol error")
	// ErrFrameTooLarge is a frame longer than MaxFrame (a kind of protocol error).
	ErrFrameTooLarge = fmt.Errorf("%w: frame too large", ErrProtocol)
	// ErrInvalid is a request refused locally before anything is sent.
	ErrInvalid = errors.New("tunnel: invalid request")
	// ErrExists is result 19: the file name is taken. Uploads never overwrite.
	ErrExists = errors.New("tunnel: file exists")
	// ErrNoSpace is result 20.
	ErrNoSpace = errors.New("tunnel: not enough space on the printer")
	// ErrStorageUnavailable is result 17.
	ErrStorageUnavailable = errors.New("tunnel: storage unavailable")
	// ErrBusy is result 5.
	ErrBusy = errors.New("tunnel: printer busy")
	// ErrChecksum is result 23: the printer's md5 of the stored file differs.
	ErrChecksum = errors.New("tunnel: md5 mismatch")
	// ErrRemote is any other non-success result code.
	ErrRemote = errors.New("tunnel: printer refused the request")
)

// Result codes the tunnel returns (PrinterFileSystem.h).
const (
	resultSuccess            = 0
	resultContinue           = 1
	resultBusy               = 5
	resultStorageUnavailable = 17
	resultFileExist          = 19
	resultSpaceNotEnough     = 20
	resultMD5Mismatch        = 23
)

// ResultError is a non-success result code of the printer.
type ResultError struct{ Code int }

func (e *ResultError) Error() string { return fmt.Sprintf("tunnel: printer result %d", e.Code) }

func (e *ResultError) Unwrap() error {
	switch e.Code {
	case resultBusy:
		return ErrBusy
	case resultStorageUnavailable:
		return ErrStorageUnavailable
	case resultFileExist:
		return ErrExists
	case resultSpaceNotEnough:
		return ErrNoSpace
	case resultMD5Mismatch:
		return ErrChecksum
	}
	return ErrRemote
}

// FrameError is a tunnel-level error frame (header byte 6 = 3) carrying a u32 code.
type FrameError struct{ Code uint32 }

func (e *FrameError) Error() string { return fmt.Sprintf("tunnel: error frame %d", e.Code) }
func (e *FrameError) Unwrap() error { return ErrProtocol }
