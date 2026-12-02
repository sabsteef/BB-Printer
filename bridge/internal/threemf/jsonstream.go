package threemf

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// errTooMany marks an array longer than its cap. It is deliberately not an
// ErrLimit: the document is dropped with a warning, the parse continues.
var errTooMany = errors.New("too many array elements")

// streamObject decodes a top-level JSON object token by token. Keys without a
// handler are skipped without being materialised.
func streamObject(data []byte, handlers map[string]func(*json.Decoder) error) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return errors.New("json: top level is not an object")
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return fmt.Errorf("json: %w", err)
		}
		key, _ := kt.(string)
		if h, ok := handlers[key]; ok {
			if err := h(dec); err != nil {
				return fmt.Errorf("json %q: %w", truncate(key), err)
			}
			continue
		}
		if err := skipValue(dec); err != nil {
			return fmt.Errorf("json: %w", err)
		}
	}
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("json: %w", err)
	}
	return nil
}

func skipValue(dec *json.Decoder) error {
	t, err := dec.Token()
	if err != nil {
		return err
	}
	d, ok := t.(json.Delim)
	if !ok || d == '}' || d == ']' {
		return nil
	}
	for depth := 1; depth > 0; {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := t.(json.Delim); ok {
			if d == '{' || d == '[' {
				depth++
			} else {
				depth--
			}
		}
	}
	return nil
}

// decodeArray decodes a JSON array, failing with errTooMany as soon as the
// element after max is seen, before it is decoded or stored.
func decodeArray[T any](dec *json.Decoder, max int) ([]T, error) {
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return nil, errors.New("not an array")
	}
	var out []T
	for dec.More() {
		if len(out) >= max {
			return nil, fmt.Errorf("%w (max %d)", errTooMany, max)
		}
		var v T
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return out, nil
}
