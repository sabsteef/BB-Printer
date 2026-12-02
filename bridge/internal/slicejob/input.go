package slicejob

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"lanbridge/internal/sliceproto"
	"lanbridge/internal/threemf"
)

const (
	maxInputBytes  = 100 << 20
	maxSourceBytes = 128 << 20
	maxInputs      = 20
	inputTTL       = time.Hour
	maxTriangles   = 2_000_000
	maxNameRunes   = 200
)

// Input kinds.
const (
	KindSTL = "stl"
	Kind3MF = "3mf"
)

// FilamentLabel is what the setup screen shows for one filament.
type FilamentLabel struct {
	Type  string `json:"type"`
	Color string `json:"color"`
}

// PlateInfo is one plate of an input.
type PlateInfo struct {
	Index     int             `json:"index"`
	Filaments []FilamentLabel `json:"filaments"`
	// Used lists the 1-based filament numbers the objects on this plate use. Absent = every filament.
	Used []int `json:"used,omitempty"`
}

// Input is an uploaded, validated model waiting to be sliced. Only a geometry-only copy is kept.
type Input struct {
	ID        string      `json:"input_id"`
	Name      string      `json:"name"`
	Kind      string      `json:"kind"`
	Filaments int         `json:"filament_count"`
	Plates    []PlateInfo `json:"plates"`
	path      string
	created   time.Time
}

// AddInput validates an uploaded STL or 3MF and keeps a geometry-only copy for slicing. The body is spooled
// to the bridge's private directory under a size cap, validated, then rewritten; nothing hostile is kept.
func (s *Service) AddInput(ctx context.Context, name string, body io.Reader) (Input, *Error) {
	kind, title, err := classifyName(name)
	if err != nil {
		return Input{}, fail(CodeInvalid, "%v", err)
	}
	release, e := s.reserveDisk(3 * maxInputBytes)
	if e != nil {
		return Input{}, e
	}
	defer release()
	id, rerr := sliceproto.NewID()
	if rerr != nil {
		return Input{}, fail(CodeInternal, "internal error")
	}
	tmp, rerr := os.CreateTemp(s.tmpDir(), "in-*.part")
	if rerr != nil {
		return Input{}, fail(CodeInternal, "internal error")
	}
	defer func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }()
	n, rerr := io.Copy(tmp, io.LimitReader(&ctxReader{ctx: ctx, r: s.floorReader(body)}, maxInputBytes+1))
	switch {
	case errors.Is(rerr, errClientTooSlow):
		return Input{}, fail(CodeInvalid, "the upload is too slow")
	case ctx.Err() != nil:
		return Input{}, fail(CodeInvalid, "upload canceled")
	case rerr != nil:
		return Input{}, fail(CodeInvalid, "the upload was interrupted")
	case n > maxInputBytes:
		return Input{}, fail(CodeTooLarge, "the file is too large")
	case n == 0:
		return Input{}, fail(CodeInputInvalid, "the file is empty")
	}
	if !s.acquirePrep(ctx) {
		return Input{}, fail(CodeInvalid, "upload canceled")
	}
	defer s.releasePrep()
	in := Input{ID: id, Name: title, Kind: kind, created: s.now()}
	dst := filepath.Join(s.inputDir(), id+"."+kind)
	switch kind {
	case KindSTL:
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return Input{}, fail(CodeInternal, "internal error")
		}
		if _, err := threemf.ValidateSTL(tmp, n, maxTriangles); err != nil {
			return Input{}, fail(CodeInputInvalid, "the STL file is not valid")
		}
		if err := os.Rename(tmp.Name(), dst); err != nil {
			return Input{}, fail(CodeInternal, "internal error")
		}
		in.Filaments, in.Plates = 1, []PlateInfo{{Index: 1, Filaments: []FilamentLabel{{}}}}
	case Kind3MF:
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return Input{}, fail(CodeInternal, "internal error")
		}
		g, gerr := threemf.ExtractGeometry(tmp, n, out, s.limits, threemf.GeometryLimits{})
		if cerr := out.Close(); gerr == nil {
			gerr = cerr
		}
		if gerr != nil {
			_ = os.Remove(dst)
			return Input{}, geometryError(gerr)
		}
		in.Filaments, in.Plates = g.Filaments, platesOf(g)
	}
	in.path = dst
	s.keepInput(in)
	return in, nil
}

func platesOf(g threemf.Geometry) []PlateInfo {
	labels := make([]FilamentLabel, g.Filaments)
	for i := range labels {
		labels[i] = FilamentLabel{Type: g.Types[i], Color: g.Colors[i]}
	}
	plates := make([]PlateInfo, g.Plates)
	for i := range plates {
		plates[i] = PlateInfo{Index: i + 1, Filaments: labels}
		if i < len(g.PlateUsed) {
			plates[i].Used = g.PlateUsed[i]
		}
	}
	return plates
}

// geometryError maps an extraction failure to the codes the app knows.
func geometryError(err error) *Error {
	switch {
	case errors.Is(err, threemf.ErrColourLayout):
		return fail(CodeColourLayout, "the model paints colours in a layout that cannot be sliced here")
	case errors.Is(err, threemf.ErrLimit):
		return fail(CodeTooLarge, "the model is too large to slice")
	}
	return fail(CodeInputInvalid, "the 3MF file could not be used")
}

// classifyName returns the kind and a display title for an upload name.
func classifyName(name string) (kind, title string, err error) {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	lower := strings.ToLower(base)
	switch {
	case strings.HasSuffix(lower, ".stl"):
		kind = KindSTL
	case strings.HasSuffix(lower, ".3mf"):
		kind = Kind3MF
	default:
		return "", "", errors.New("only .stl and .3mf files can be sliced")
	}
	title = cleanTitle(strings.TrimSuffix(base, base[len(base)-len(kind)-1:]))
	if title == "" {
		title = "model"
	}
	return kind, title, nil
}

// cleanTitle keeps printable characters, drops everything a file name must not hold, bounds the length.
func cleanTitle(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		switch {
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`/\:*?"<>|;`, r):
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
		if n++; n >= maxNameRunes {
			break
		}
	}
	return strings.Trim(strings.TrimSpace(b.String()), "._ ")
}

// Receive floor, the same numbers the files upload uses: a client must sustain minReceiveRate averaged over each
// receiveWindow, and the whole body must fit the time that rate allows for the size cap.
const (
	minReceiveRate = 128 << 10
	receiveWindow  = 30 * time.Second
)

var errClientTooSlow = errors.New("client too slow")

// floorReader fails with errClientTooSlow when the body arrives below the floor. The caller's body must return
// from Read within a bounded time (the API arms a read deadline per read).
func (s *Service) floorReader(r io.Reader) io.Reader {
	start := s.now()
	return &floorBody{
		r: r, s: s, winStart: start,
		deadline: start.Add(time.Duration(maxInputBytes/minReceiveRate+1)*time.Second + receiveWindow),
	}
}

type floorBody struct {
	r        io.Reader
	s        *Service
	winStart time.Time
	winBytes int64
	deadline time.Time
}

func (f *floorBody) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	f.winBytes += int64(n)
	if err != nil {
		return n, err
	}
	now := f.s.now()
	if now.After(f.deadline) {
		return n, errClientTooSlow
	}
	if el := now.Sub(f.winStart); el >= receiveWindow {
		slow := float64(f.winBytes) < float64(minReceiveRate)*el.Seconds()
		f.winStart, f.winBytes = now, 0
		if slow {
			return n, errClientTooSlow
		}
	}
	return n, nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (s *Service) keepInput(in Input) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropStaleInputsLocked()
	s.inputs[in.ID] = in
	for len(s.inputs) > maxInputs {
		var oldest *Input
		for _, v := range s.inputs {
			if oldest == nil || v.created.Before(oldest.created) {
				v := v
				oldest = &v
			}
		}
		_ = os.Remove(oldest.path)
		delete(s.inputs, oldest.ID)
	}
}

func (s *Service) dropStaleInputsLocked() {
	for id, in := range s.inputs {
		if s.now().Sub(in.created) > inputTTL {
			_ = os.Remove(in.path)
			delete(s.inputs, id)
		}
	}
}

func (s *Service) input(id string) (Input, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropStaleInputsLocked()
	in, ok := s.inputs[id]
	return in, ok
}

func (s *Service) sortedInputIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.inputs))
	for id := range s.inputs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
