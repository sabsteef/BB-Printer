package sliceproto

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path"
	"strings"
)

// DecodeStrict decodes exactly one JSON value: size capped, unknown fields rejected, no trailing data.
func DecodeStrict(data []byte, max int, v any) error {
	if len(data) > max {
		return errors.New("document too large")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON value")
	}
	return nil
}

// SafeRelPath reports whether p is a clean relative path that cannot leave its root and cannot break the
// engines' ';'-separated file lists.
func SafeRelPath(p string) bool {
	if p == "" || len(p) > 300 || strings.ContainsAny(p, ";\x00\\") || strings.HasPrefix(p, "/") {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return path.Clean(p) == p && p != "." && !strings.HasPrefix(p, "../") && p != ".."
}
