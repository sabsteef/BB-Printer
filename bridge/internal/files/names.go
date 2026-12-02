package files

import (
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Storage names a storage medium: the H2D's USB stick (FTPS) or its internal eMMC (file tunnel; upload,
// listing of the bridge's own record and print only).
type Storage string

const (
	StorageUSB  Storage = "usb"
	StorageEMMC Storage = "emmc"
)

// ParseStorage accepts only storage names the bridge can serve.
func ParseStorage(s string) (Storage, error) {
	if st := Storage(s); st == StorageUSB || st == StorageEMMC {
		return st, nil
	}
	return "", fmt.Errorf("%w: unknown storage", ErrInvalid)
}

// Dir is a named remote directory. Clients send the name, never a path.
type Dir string

const (
	DirRoot      Dir = "root"
	DirCache     Dir = "cache"
	DirTimelapse Dir = "timelapse"
	DirModel     Dir = "model"
)

// dirPaths maps directory names to FTPS paths. LIVE: the layout on a printer with a USB stick is unconfirmed.
var dirPaths = map[Dir]string{
	DirRoot:      "/",
	DirCache:     "/cache",
	DirTimelapse: "/timelapse",
	DirModel:     "/model",
}

// deletable lists the directories files may be deleted from.
var deletable = map[Dir]bool{DirRoot: true, DirCache: true, DirTimelapse: true}

// ParseDir accepts only directory names in the table.
func ParseDir(s string) (Dir, error) {
	d := Dir(s)
	if _, ok := dirPaths[d]; !ok {
		return "", fmt.Errorf("%w: unknown directory", ErrInvalid)
	}
	return d, nil
}

const maxNameBytes = 128

// reserved are device names Windows and some FAT drivers refuse; a stick may be read there.
var reserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true}

// ValidateName checks a client-supplied file name. It must be one safe path segment: a name
// that passes can neither leave its directory nor inject FTP commands.
func ValidateName(name string) error {
	switch {
	case name == "" || len(name) > maxNameBytes:
		return fmt.Errorf("%w: name must be 1-%d bytes", ErrInvalid, maxNameBytes)
	case !utf8.ValidString(name):
		return fmt.Errorf("%w: name is not valid UTF-8", ErrInvalid)
	case name[0] == '.' || name[0] == ' ' || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " "):
		return fmt.Errorf("%w: name must not start with a dot or space or end with a dot or space", ErrInvalid)
	}
	for _, r := range name {
		if !allowedRune(r) {
			return fmt.Errorf("%w: name has a disallowed character", ErrInvalid)
		}
	}
	stem, _, _ := strings.Cut(name, ".")
	if isReserved(stem) {
		return fmt.Errorf("%w: reserved name", ErrInvalid)
	}
	return nil
}

// allowedRune permits letters, digits, combining marks (needed by many scripts) and " ._-()+[]".
// Everything else, including controls, format characters (bidi overrides), separators, slashes
// and look-alike punctuation, is refused.
func allowedRune(r rune) bool {
	if r == utf8.RuneError || r > unicode.MaxRune {
		return false
	}
	switch r {
	case ' ', '.', '_', '-', '(', ')', '+', '[', ']':
		return true
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.M, r)
}

func isReserved(stem string) bool {
	up := strings.ToUpper(strings.TrimRight(stem, " "))
	if reserved[up] {
		return true
	}
	return len(up) == 4 && (strings.HasPrefix(up, "COM") || strings.HasPrefix(up, "LPT")) && up[3] >= '1' && up[3] <= '9'
}

// ValidateUploadName additionally requires the 3MF extension (also covers .gcode.3mf).
func ValidateUploadName(name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	if !strings.HasSuffix(strings.ToLower(name), ".3mf") || len(name) <= len(".3mf") {
		return fmt.Errorf("%w: only .3mf files can be uploaded", ErrInvalid)
	}
	return nil
}

// RemotePath builds the FTPS path of name in dir and re-checks that it stays there.
func RemotePath(dir Dir, name string) (string, error) {
	base, ok := dirPaths[dir]
	if !ok {
		return "", fmt.Errorf("%w: unknown directory", ErrInvalid)
	}
	if err := ValidateName(name); err != nil {
		return "", err
	}
	p := path.Join(base, name)
	if path.Dir(p) != base || path.Base(p) != name {
		return "", fmt.Errorf("%w: name escapes its directory", ErrInvalid)
	}
	return p, nil
}

// Kind classifies a file for the client by extension.
func Kind(name string) string {
	l := strings.ToLower(name)
	switch {
	case strings.HasSuffix(l, ".3mf"):
		return "3mf"
	case strings.HasSuffix(l, ".gcode"):
		return "gcode"
	case strings.HasSuffix(l, ".avi"):
		return "avi"
	case strings.HasSuffix(l, ".mp4"):
		return "mp4"
	}
	return "other"
}

// ContentType picks a response type from a fixed allow-list, never from file contents.
func ContentType(name string) string {
	switch Kind(name) {
	case "3mf":
		return "model/3mf"
	case "mp4":
		return "video/mp4"
	}
	return "application/octet-stream"
}
