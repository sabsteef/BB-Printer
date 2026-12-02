package threemf

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// walkXML streams start elements to fn with their slash-joined path, e.g.
// "config/plate/filament". Directives (DOCTYPE/ENTITY) are rejected; Go's
// decoder never fetches external entities, and unknown entities are errors.
func walkXML(data []byte, lim Limits, fn func(path string, se xml.StartElement)) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	var stack []string
	for tokens := 0; ; tokens++ {
		if tokens > lim.MaxXMLTokens {
			return fmt.Errorf("%w: xml tokens", ErrLimit)
		}
		tok, err := dec.RawToken()
		if errors.Is(err, io.EOF) {
			if len(stack) > 0 {
				return fmt.Errorf("xml: truncated document, %d unclosed elements", len(stack))
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			stack = append(stack, t.Name.Local)
			if len(stack) > maxXMLDepth {
				return fmt.Errorf("%w: xml depth", ErrLimit)
			}
			fn(strings.Join(stack, "/"), t)
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1] != t.Name.Local {
				return errors.New("xml: mismatched end element")
			}
			stack = stack[:len(stack)-1]
		case xml.Directive:
			return errors.New("xml: directive not allowed")
		}
	}
}

func attr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return truncate(a.Value)
		}
	}
	return ""
}
