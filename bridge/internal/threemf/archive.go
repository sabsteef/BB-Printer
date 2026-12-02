package threemf

import (
	"archive/zip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// archive is a validated, in-memory view of a 3MF. Nothing is written to disk.
type archive struct {
	lim    Limits
	files  map[string]*zip.File
	budget int64 // remaining decompression budget
}

// openArchive validates every entry header up front: count, names, duplicate
// names, declared sizes and compression ratio. No entry body is read here.
func openArchive(r io.ReaderAt, size int64, lim Limits) (*archive, error) {
	lim = lim.withDefaults()
	// zip.NewReader sizes its entry slice from the declared count; refuse before it allocates.
	if err := checkDeclaredEntries(r, size, lim.MaxEntries); err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(r, size)
	if errors.Is(err, zip.ErrInsecurePath) {
		return nil, fmt.Errorf("%w: %v", ErrBadEntryName, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotZip, err)
	}
	if len(zr.File) > lim.MaxEntries {
		return nil, fmt.Errorf("%w: %d entries", ErrLimit, len(zr.File))
	}
	a := &archive{lim: lim, files: make(map[string]*zip.File, len(zr.File)), budget: lim.MaxReadBytes}
	for _, f := range zr.File {
		if err := a.admit(f); err != nil {
			return nil, err
		}
	}
	if err := checkOverlap(zr.File); err != nil {
		return nil, err
	}
	return a, nil
}

const (
	eocdLen       = 22
	eocdSig       = 0x06054b50
	zip64LocLen   = 20
	zip64LocSig   = 0x07064b50
	zip64EOCDSig  = 0x06064b50
	zip64EOCDMin  = 56
	maxEOCDSearch = eocdLen + 0xFFFF
	zip16Sentinel = 0xFFFF
)

// checkDeclaredEntries reads the end-of-central-directory record and rejects an entry count above max. A missing
// record is left for zip.NewReader to report.
func checkDeclaredEntries(r io.ReaderAt, size int64, max int) error {
	if size < eocdLen {
		return nil
	}
	n := min(size, maxEOCDSearch)
	tail := make([]byte, n)
	if _, err := r.ReadAt(tail, size-n); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: %v", ErrNotZip, err)
	}
	i := -1
	for j := len(tail) - eocdLen; j >= 0; j-- {
		if binary.LittleEndian.Uint32(tail[j:]) == eocdSig {
			i = j
			break
		}
	}
	if i < 0 {
		return nil
	}
	count := uint64(binary.LittleEndian.Uint16(tail[i+10:]))
	if count == zip16Sentinel && i >= zip64LocLen && binary.LittleEndian.Uint32(tail[i-zip64LocLen:]) == zip64LocSig {
		off := int64(binary.LittleEndian.Uint64(tail[i-zip64LocLen+8:]))
		if off < 0 || off > size-zip64EOCDMin {
			return nil
		}
		rec := make([]byte, zip64EOCDMin)
		if _, err := r.ReadAt(rec, off); err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("%w: %v", ErrNotZip, err)
		}
		if binary.LittleEndian.Uint32(rec) == zip64EOCDSig {
			count = binary.LittleEndian.Uint64(rec[32:])
		}
	}
	if count > uint64(max) {
		return fmt.Errorf("%w: %d entries declared", ErrLimit, count)
	}
	return nil
}

// minLocalHeader is the smallest possible zip local file header. The next
// entry's data must start at least this far past the previous entry's data.
const minLocalHeader = 30

// checkOverlap rejects archives where two entries share bytes, which is how
// zip-quine style bombs reuse one compressed stream under many names.
func checkOverlap(files []*zip.File) error {
	type span struct{ start, end uint64 }
	spans := make([]span, 0, len(files))
	for _, f := range files {
		off, err := f.DataOffset()
		if err != nil {
			return fmt.Errorf("%w: entry %q header: %v", ErrNotZip, truncate(f.Name), err)
		}
		spans = append(spans, span{uint64(off), uint64(off) + f.CompressedSize64})
	}
	slices.SortFunc(spans, func(x, y span) int {
		switch {
		case x.start < y.start:
			return -1
		case x.start > y.start:
			return 1
		}
		return 0
	})
	for i := 1; i < len(spans); i++ {
		if spans[i].start < spans[i-1].end+minLocalHeader {
			return fmt.Errorf("%w: entries share archive bytes", ErrOverlap)
		}
	}
	return nil
}

func (a *archive) admit(f *zip.File) error {
	if !safeName(f.Name) {
		return fmt.Errorf("%w: %q", ErrBadEntryName, truncate(f.Name))
	}
	if _, dup := a.files[f.Name]; dup {
		return fmt.Errorf("%w: duplicate %q", ErrBadEntryName, truncate(f.Name))
	}
	a.files[f.Name] = f
	if f.UncompressedSize64 > uint64(a.lim.MaxSkipBytes) {
		return fmt.Errorf("%w: entry %q declares %d bytes", ErrLimit, truncate(f.Name), f.UncompressedSize64)
	}
	if f.UncompressedSize64 > ratioFloor {
		if f.CompressedSize64 == 0 || f.UncompressedSize64/f.CompressedSize64 > uint64(a.lim.MaxRatio) {
			return fmt.Errorf("%w: entry %q compression ratio", ErrLimit, truncate(f.Name))
		}
	}
	return nil
}

// safeName rejects absolute paths, drive letters, backslashes, NUL, and any
// "." or ".." segment.
func safeName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\\x00") {
		return false
	}
	if len(name) >= 2 && name[1] == ':' {
		return false
	}
	for _, seg := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		if seg == "." || seg == ".." || seg == "" {
			return false
		}
	}
	return true
}

func (a *archive) has(name string) bool {
	f, ok := a.files[name]
	return ok && !f.FileInfo().IsDir()
}

// read returns the decompressed entry, enforcing the given cap and the shared
// budget regardless of what the header declares. Missing entry returns (nil, nil).
func (a *archive) read(name string, max int64) ([]byte, error) {
	f, ok := a.files[name]
	if !ok || f.FileInfo().IsDir() {
		return nil, nil
	}
	if f.UncompressedSize64 > uint64(max) {
		return nil, fmt.Errorf("%w: entry %q declares %d bytes", ErrLimit, truncate(name), f.UncompressedSize64)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", truncate(name), err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, max+1))
	// Charge what was actually decompressed before looking at errors, so
	// corrupt or over-limit entries cannot be read for free.
	if cerr := a.charge(int64(len(data))); cerr != nil {
		return nil, cerr
	}
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", truncate(name), err)
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("%w: entry %q exceeds %d bytes", ErrLimit, truncate(name), max)
	}
	return data, nil
}

func (a *archive) charge(n int64) error {
	a.budget -= n
	if a.budget < 0 {
		return fmt.Errorf("%w: total decompressed bytes", ErrLimit)
	}
	return nil
}

// readPNG returns the whole entry after full validation (signature, IHDR,
// every chunk checksum, IEND). Missing entry returns (nil, nil).
func (a *archive) readPNG(name string) ([]byte, error) {
	data, err := a.read(name, a.lim.MaxPNGBytes)
	if err != nil || data == nil {
		return nil, err
	}
	if err := checkPNGFull(name, data); err != nil {
		return nil, err
	}
	return data, nil
}

// checkPNGHeader validates only the first pngHeadLen bytes of a thumbnail and
// charges just those bytes to the budget. Missing entry returns (false, nil).
func (a *archive) checkPNGHeader(name string) (bool, error) {
	f, ok := a.files[name]
	if !ok || f.FileInfo().IsDir() {
		return false, nil
	}
	if f.UncompressedSize64 > uint64(a.lim.MaxPNGBytes) {
		return false, fmt.Errorf("%w: entry %q declares %d bytes", ErrLimit, truncate(name), f.UncompressedSize64)
	}
	rc, err := f.Open()
	if err != nil {
		return false, fmt.Errorf("open %q: %w", truncate(name), err)
	}
	defer rc.Close()
	head := make([]byte, pngHeadLen)
	n, err := io.ReadFull(rc, head)
	if cerr := a.charge(int64(n)); cerr != nil {
		return false, cerr
	}
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read %q: %w", truncate(name), err)
	}
	return true, checkPNGHead(name, head[:n])
}

func truncate(s string) string {
	if len(s) > maxStringLen {
		s = s[:maxStringLen]
	}
	return strings.ToValidUTF8(s, "?")
}
