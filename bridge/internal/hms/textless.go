package hms

import (
	"encoding/json"
	"strings"
	"sync/atomic"
)

// The text package lists codes whose text is empty in every language. Nobody can read or resolve such a message, so
// it shows but does not block a print start (the user's choice, 2026-12-02). It can still be a real fault: the H2D
// raised 0500030000020010 at every print start it gave up on. Only the main board/system (05) and camera (0C)
// modules count; heating and motion (03), the AMS families, fatal codes and codes of unknown severity always block.
// Without a loaded package every code blocks.
var textlessModules = map[string]bool{"05": true, "0C": true}

var textlessCheck atomic.Pointer[func(ecode string) bool]

// SetTextless sets the check behind Textless; nil means no code is. Textless must not run while a lock the check
// needs is held.
func SetTextless(fn func(ecode string) bool) {
	if fn == nil {
		textlessCheck.Store(nil)
		return
	}
	textlessCheck.Store(&fn)
}

// Textless reports whether an active HMS code has no text the user could act on.
func Textless(ecode string) bool {
	fn := textlessCheck.Load()
	return fn != nil && (*fn)(ecode)
}

// Textless reports whether the package lists an HMS code of a model without a text.
func (c *Catalog) Textless(model, ecode string) bool {
	ecode = strings.ToUpper(ecode)
	if len(ecode) != 16 || !textlessModules[ecode[:2]] {
		return false
	}
	switch ecode[8:12] {
	case "0002", "0003", "0004":
	default:
		return false
	}
	return c.silentCodes(model)[ecode]
}

// silentCodes returns the codes of a model without a text in any language; a broken package yields none.
func (c *Catalog) silentCodes(model string) map[string]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t, ok := c.silent[model]; ok {
		return t
	}
	out := map[string]bool{}
	if pkg, err := c.readModel(model); err == nil {
		out = textlessCodes(pkg.Data.DeviceHMS)
	}
	c.silent[model] = out
	return out
}

// Textless is Catalog.Textless on the loaded package; false while none is loaded.
func (s *Store) Textless(model, ecode string) bool {
	cat := s.Catalog()
	return cat != nil && cat.Textless(model, ecode)
}

func textlessCodes(sec section) map[string]bool {
	out := map[string]bool{}
	hasText := map[string]bool{}
	for lang, raw := range sec {
		if lang == "ver" {
			continue
		}
		var entries []entry
		if json.Unmarshal(raw, &entries) != nil {
			return map[string]bool{} // the unreadable language may hold the text
		}
		for _, e := range entries {
			code := strings.ToUpper(e.Ecode)
			if strings.TrimSpace(e.Intro) != "" {
				hasText[code] = true
				delete(out, code)
			} else if !hasText[code] {
				out[code] = true
			}
		}
	}
	return out
}
