package printer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

var (
	ErrInvalidAction = errors.New("invalid action")
	ErrNotPublic     = errors.New("action is not available on this endpoint")
	ErrPrecondition  = errors.New("precondition failed")
)

// PreconditionError reports that live printer state does not allow an action.
// Reason is a stable machine-readable code such as "printer_busy".
type PreconditionError struct{ Reason string }

func (e *PreconditionError) Error() string        { return "precondition failed: " + e.Reason }
func (e *PreconditionError) Is(target error) bool { return target == ErrPrecondition }

func Precondition(reason string) error { return &PreconditionError{Reason: reason} }

// Request is an allow-listed printer action with action-specific params. Arbitrary G-code is deliberately not supported.
type Request struct {
	Action string          `json:"action"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Spec describes one allow-listed action.
type Spec struct {
	// Safety actions are never rate limited (stop, pause).
	Safety bool
	// Public actions are accepted on POST /api/v1/commands; others only via a validating endpoint.
	Public bool
	// Pre checks the merged printer report before building; nil means no precondition.
	Pre func(state map[string]any) error
	// Check validates the request params against the same report snapshot Pre saw (unit exists, slot occupied,
	// caps, ...). Client.Send runs Pre, then Check, then Build, so the decision uses one consistent state.
	// Every action that takes params and touches heaters, dryers, filament or error handling must set it.
	Check func(state map[string]any, params json.RawMessage) error
	// Prepare runs after Check on the same snapshot and may return rewritten params (e.g. a derived extruder).
	// Optional; nil means the params are used as sent.
	Prepare func(state map[string]any, params json.RawMessage) (json.RawMessage, error)
	// Build validates params and returns the MQTT payload for device/{SN}/request.
	Build func(params json.RawMessage, seq string) (map[string]any, error)
}

// registry is the fixed set of actions; each feature contributes its own map.
var registry = mustMergeSpecs(coreSpecs, amsSpecs, hmsSpecs, printSpecs, controlSpecs, optionSpecs, skipSpecs, deviceSettingSpecs, safetySpecs, caliSpecs)

// registryMu lets tests swap the registry safely while other goroutines still call Lookup.
var registryMu sync.RWMutex

func Lookup(action string) (Spec, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	spec, ok := registry[action]
	return spec, ok
}

// Build turns a request into the MQTT payload. It does not check preconditions.
func Build(r Request, seq uint64) (map[string]any, error) {
	spec, ok := Lookup(r.Action)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrInvalidAction, r.Action)
	}
	return spec.Build(r.Params, strconv.FormatUint(seq, 10))
}

func mergeSpecs(sets ...map[string]Spec) (map[string]Spec, error) {
	out := map[string]Spec{}
	for _, set := range sets {
		for name, spec := range set {
			if _, dup := out[name]; dup {
				return nil, fmt.Errorf("action %q registered twice", name)
			}
			out[name] = spec
		}
	}
	return out, nil
}

func mustMergeSpecs(sets ...map[string]Spec) map[string]Spec {
	out, err := mergeSpecs(sets...)
	if err != nil {
		panic(err)
	}
	return out
}

// decodeParams strictly decodes action params: unknown fields, trailing data and non-objects are rejected.
// Missing or null params decode to the zero value.
func decodeParams[T any](raw json.RawMessage) (T, error) {
	var out T
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return out, nil
	}
	if trimmed[0] != '{' {
		return out, fmt.Errorf("%w: params must be an object", ErrInvalidAction)
	}
	if err := rejectAmbiguousKeys(trimmed); err != nil {
		return out, err
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return out, fmt.Errorf("%w: params: %v", ErrInvalidAction, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return out, fmt.Errorf("%w: params: trailing data", ErrInvalidAction)
	}
	return out, nil
}

// rejectAmbiguousKeys refuses a top-level object with a duplicate key or two keys that differ only in case. The
// struct decoder matches keys case-insensitively and lets the last one win, which would let a check and a later
// decode of the same bytes disagree.
func rejectAmbiguousKeys(obj []byte) error {
	dec := json.NewDecoder(bytes.NewReader(obj))
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("%w: params: %v", ErrInvalidAction, err)
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("%w: params: %v", ErrInvalidAction, err)
		}
		key, _ := tok.(string)
		folded := strings.ToLower(key)
		if seen[folded] {
			return fmt.Errorf("%w: params: duplicate key %q", ErrInvalidAction, key)
		}
		seen[folded] = true
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return fmt.Errorf("%w: params: %v", ErrInvalidAction, err)
		}
	}
	return nil
}

func envelope(group, command, seq string, params map[string]any) map[string]any {
	body := map[string]any{"sequence_id": seq, "command": command}
	for k, v := range params {
		body[k] = v
	}
	return map[string]any{group: body}
}
