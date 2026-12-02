package threemf

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
)

// checkPNGHead validates the signature and the mandatory first IHDR chunk in
// the first pngHeadLen bytes: chunk length 13, type IHDR, matching CRC, and
// bounded width, height and pixel count. It is all Parse needs to flag a
// thumbnail without decompressing it.
func checkPNGHead(name string, b []byte) error {
	if len(b) < pngHeadLen || string(b[:len(pngSignature)]) != string(pngSignature) {
		return fmt.Errorf("%w: %q", ErrNotPNG, truncate(name))
	}
	if binary.BigEndian.Uint32(b[8:12]) != 13 || string(b[12:16]) != "IHDR" {
		return fmt.Errorf("%w: %q first chunk is not a 13-byte IHDR", ErrNotPNG, truncate(name))
	}
	if binary.BigEndian.Uint32(b[29:33]) != crc32.ChecksumIEEE(b[12:29]) {
		return fmt.Errorf("%w: %q IHDR checksum", ErrNotPNG, truncate(name))
	}
	w, h := binary.BigEndian.Uint32(b[16:20]), binary.BigEndian.Uint32(b[20:24])
	if w == 0 || h == 0 || w > maxPNGDim || h > maxPNGDim || uint64(w)*uint64(h) > maxPNGPixels {
		return fmt.Errorf("%w: %q dimensions %dx%d out of range", ErrNotPNG, truncate(name), w, h)
	}
	return nil
}

// checkPNGFull additionally walks every chunk: lengths must fit, every CRC must
// match, IEND must be last and nothing may follow it. Pixel data is not decoded.
func checkPNGFull(name string, b []byte) error {
	if err := checkPNGHead(name, b); err != nil {
		return err
	}
	bad := func(why string) error { return fmt.Errorf("%w: %q %s", ErrNotPNG, truncate(name), why) }
	for pos := len(pngSignature); ; {
		if len(b)-pos < 12 {
			return bad("truncated chunk")
		}
		n := int64(binary.BigEndian.Uint32(b[pos:]))
		end := int64(pos) + 12 + n
		if end > int64(len(b)) {
			return bad("chunk length exceeds file")
		}
		if binary.BigEndian.Uint32(b[end-4:]) != crc32.ChecksumIEEE(b[pos+4:end-4]) {
			return bad("chunk checksum")
		}
		if string(b[pos+4:pos+8]) == "IEND" {
			if end != int64(len(b)) {
				return bad("data after IEND")
			}
			return nil
		}
		pos = int(end)
	}
}
