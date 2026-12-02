package threemf

import (
	"errors"
	"math"
)

// Sentinel errors. Parse and Thumbnail wrap these, so use errors.Is.
var (
	// ErrNotZip means the input is not a readable ZIP archive.
	ErrNotZip = errors.New("threemf: not a zip archive")
	// ErrLimit means a size, count, ratio or token limit was exceeded.
	ErrLimit = errors.New("threemf: limit exceeded")
	// ErrBadEntryName means an entry name is unsafe (traversal, absolute, duplicate).
	ErrBadEntryName = errors.New("threemf: unsafe entry name")
	// ErrNoThumbnail means the requested plate thumbnail does not exist.
	ErrNoThumbnail = errors.New("threemf: thumbnail not found")
	// ErrOverlap means two entries share bytes in the archive.
	ErrOverlap = errors.New("threemf: overlapping entries")
	// ErrNotPNG means a thumbnail entry does not carry a PNG signature.
	ErrNotPNG = errors.New("threemf: thumbnail is not a png")
)

// Limits bound the work done on an untrusted archive. Zero fields are replaced
// by the DefaultLimits value.
type Limits struct {
	MaxEntries    int   // entries in the archive
	MaxEntryBytes int64 // uncompressed bytes of an entry that is read (XML, JSON)
	MaxSkipBytes  int64 // declared uncompressed bytes of an entry never read (gcode, models)
	MaxReadBytes  int64 // total uncompressed bytes actually decompressed per call
	MaxPNGBytes   int64 // uncompressed bytes of a thumbnail
	MaxRatio      int   // uncompressed:compressed ratio, checked on entries above ratioFloor
	MaxXMLTokens  int   // tokens decoded per XML document
}

// DefaultLimits returns the production limits.
func DefaultLimits() Limits {
	return Limits{
		MaxEntries:    2000,
		MaxEntryBytes: 16 << 20,
		MaxSkipBytes:  512 << 20,
		MaxReadBytes:  64 << 20,
		MaxPNGBytes:   8 << 20,
		MaxRatio:      200,
		MaxXMLTokens:  500_000,
	}
}

const (
	ratioFloor   = 64 << 10 // ratio check ignores entries smaller than this
	maxXMLDepth  = 32
	maxStringLen = 256
	maxObjects   = 1000
	maxFilaments = 64
	maxPlateNo   = 9999
	maxPlates    = 64 // plates kept per archive; more is refused

	maxObjNames       = 10000   // model_settings object id -> name entries
	maxJSONObjects    = 10000   // bbox_objects array length in plate_N.json
	maxNozzles        = 16      // nozzle_diameter array length in project_settings
	maxPlateJSONBytes = 4 << 20 // per-entry cap for plate_N.json
	maxWarnings       = 64
	maxIntField       = math.MaxInt32 // clamp for float -> int conversions

	// PNG limits: a plate thumbnail is at most a few hundred pixels square.
	maxPNGDim    = 2048
	maxPNGPixels = 2_500_000
	pngHeadLen   = 33 // signature + IHDR chunk (length, type, 13 data bytes, crc)
)

func (l Limits) withDefaults() Limits {
	d := DefaultLimits()
	if l.MaxEntries > 0 {
		d.MaxEntries = l.MaxEntries
	}
	if l.MaxEntryBytes > 0 {
		d.MaxEntryBytes = l.MaxEntryBytes
	}
	if l.MaxSkipBytes > 0 {
		d.MaxSkipBytes = l.MaxSkipBytes
	}
	if l.MaxReadBytes > 0 {
		d.MaxReadBytes = l.MaxReadBytes
	}
	if l.MaxPNGBytes > 0 {
		d.MaxPNGBytes = l.MaxPNGBytes
	}
	if l.MaxRatio > 0 {
		d.MaxRatio = l.MaxRatio
	}
	if l.MaxXMLTokens > 0 {
		d.MaxXMLTokens = l.MaxXMLTokens
	}
	return d
}
