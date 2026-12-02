package threemf

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
)

// ErrBadSTL means an STL file is malformed or over its limits.
var ErrBadSTL = errors.New("threemf: invalid stl")

// STLInfo describes a validated STL.
type STLInfo struct {
	Binary    bool
	Triangles int
}

const (
	stlHeader    = 80
	stlRecord    = 50
	stlMaxLine   = 4096
	stlMaxTokens = 40_000_000
)

// ValidateSTL checks an STL stream of known size without keeping it: binary files must satisfy
// size == 84 + 50*triangles with finite coordinates, ASCII files must be well-formed facets under line and
// token caps. At most maxTriangles triangles are accepted.
func ValidateSTL(r io.Reader, size int64, maxTriangles int) (STLInfo, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	head, err := br.Peek(stlHeader + 4)
	if err != nil {
		if size <= 0 || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			head, _ = br.Peek(br.Buffered())
			return validateASCII(br, head, maxTriangles)
		}
		return STLInfo{}, err
	}
	n := int64(binary.LittleEndian.Uint32(head[stlHeader:]))
	if size == stlHeader+4+n*stlRecord { // the size equation decides: many binary files start with "solid"
		if n == 0 || n > int64(maxTriangles) {
			return STLInfo{}, fmt.Errorf("%w: %d triangles", ErrBadSTL, n)
		}
		return validateBinary(br, int(n))
	}
	if !bytes.HasPrefix(bytes.TrimLeft(head, " \t\r\n"), []byte("solid")) {
		return STLInfo{}, fmt.Errorf("%w: neither binary nor ascii", ErrBadSTL)
	}
	return validateASCII(br, head, maxTriangles)
}

func validateBinary(br *bufio.Reader, n int) (STLInfo, error) {
	if _, err := br.Discard(stlHeader + 4); err != nil {
		return STLInfo{}, err
	}
	rec := make([]byte, stlRecord)
	for i := range n {
		if _, err := io.ReadFull(br, rec); err != nil {
			return STLInfo{}, fmt.Errorf("%w: truncated at triangle %d", ErrBadSTL, i)
		}
		for k := 0; k < 48; k += 4 {
			f := math.Float32frombits(binary.LittleEndian.Uint32(rec[k:]))
			if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
				return STLInfo{}, fmt.Errorf("%w: non-finite coordinate in triangle %d", ErrBadSTL, i)
			}
		}
	}
	if _, err := br.ReadByte(); !errors.Is(err, io.EOF) {
		return STLInfo{}, fmt.Errorf("%w: data after last triangle", ErrBadSTL)
	}
	return STLInfo{Binary: true, Triangles: n}, nil
}

// validateASCII walks "facet normal / outer loop / 3 vertices / endloop / endfacet" lines.
func validateASCII(br *bufio.Reader, _ []byte, maxTriangles int) (STLInfo, error) {
	var tri, tokens, vertices int
	state := 0 // 0 solid, 1 in solid, 2 in facet, 3 in loop
	sawEnd := false
	for {
		line, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			return STLInfo{}, fmt.Errorf("%w: line too long", ErrBadSTL)
		}
		if len(line) > stlMaxLine {
			return STLInfo{}, fmt.Errorf("%w: line too long", ErrBadSTL)
		}
		fields := bytes.Fields(line)
		if tokens += len(fields); tokens > stlMaxTokens {
			return STLInfo{}, fmt.Errorf("%w: too many tokens", ErrBadSTL)
		}
		if len(fields) > 0 {
			key := string(bytes.ToLower(fields[0]))
			switch {
			case key == "solid" && state == 0:
				state = 1
			case key == "facet" && state == 1 && len(fields) >= 5 && string(bytes.ToLower(fields[1])) == "normal":
				state = 2
			case key == "outer" && state == 2:
				state, vertices = 3, 0
			case key == "vertex" && state == 3 && len(fields) == 4 && finiteFields(fields[1:]):
				vertices++
			case key == "endloop" && state == 3 && vertices == 3:
				state = 2
			case key == "endfacet" && state == 2:
				if tri++; tri > maxTriangles {
					return STLInfo{}, fmt.Errorf("%w: more than %d triangles", ErrBadSTL, maxTriangles)
				}
				state = 1
			case key == "endsolid" && state == 1:
				sawEnd = true
				state = 4
			case state == 4:
				return STLInfo{}, fmt.Errorf("%w: data after endsolid", ErrBadSTL)
			default:
				return STLInfo{}, fmt.Errorf("%w: unexpected %q", ErrBadSTL, truncate(key))
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return STLInfo{}, err
		}
	}
	if !sawEnd || tri == 0 {
		return STLInfo{}, fmt.Errorf("%w: no complete solid", ErrBadSTL)
	}
	return STLInfo{Triangles: tri}, nil
}

func finiteFields(fs [][]byte) bool {
	for _, f := range fs {
		v, err := parseSTLFloat(string(f))
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

func parseSTLFloat(s string) (float64, error) {
	if len(s) > 40 {
		return 0, errors.New("number too long")
	}
	return strconv.ParseFloat(s, 64)
}
