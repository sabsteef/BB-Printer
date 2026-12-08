package slicejob

import (
	"bbprinter/internal/sliceproto"
)

// MaxFilaments is the v1 colour limit (spec section 4).
const MaxFilaments = 2

// usedMask turns a plate's used filament numbers (1-based) into a per-filament mask. Nil when the list is
// empty or names nothing in range: every filament counts then.
func usedMask(n int, used []int) []bool {
	mask := make([]bool, n)
	any := false
	for _, u := range used {
		if u >= 1 && u <= n {
			mask[u-1], any = true, true
		}
	}
	if !any {
		return nil
	}
	return mask
}

func isUsed(mask []bool, i int) bool { return mask == nil || (i < len(mask) && mask[i]) }

func usedCount(mask []bool, n int) int {
	c := 0
	for i := 0; i < n; i++ {
		if isUsed(mask, i) {
			c++
		}
	}
	return c
}

// engineCount is the filament count the engine choice sees: a model with more than MaxFilaments slots but
// few used ones still needs a multi-filament engine, never the single-filament one.
func engineCount(n int) int { return min(n, MaxFilaments) }

// Choice is the engine plan for one job.
type Choice struct {
	Engine   string
	Fallback bool // the watcher may retry once with Orca after a crash or -100
}

// ChooseEngine implements spec section 4: one filament goes to Bambu Studio (fast, fills tray_info_idx) with
// one fallback to Orca, two go to Orca, more are refused. Every preset used must support the engine, and the
// engine must be enabled in the watcher.
func ChooseEngine(filaments int, avail []string, used []sliceproto.Preset) (Choice, *Error) {
	if filaments < 1 {
		return Choice{}, fail(CodeInputInvalid, "the model uses no filament")
	}
	if filaments > MaxFilaments {
		return Choice{}, fail(CodeTooManyColours, "at most %d colours are supported", MaxFilaments)
	}
	can := func(e string) bool {
		on := false
		for _, a := range avail {
			on = on || a == e
		}
		if !on {
			return false
		}
		for _, p := range used {
			if !p.SupportsEngine(e) {
				return false
			}
		}
		return true
	}
	switch {
	case filaments == 1 && can(sliceproto.EngineBS):
		return Choice{Engine: sliceproto.EngineBS, Fallback: can(sliceproto.EngineOrca)}, nil
	case can(sliceproto.EngineOrca):
		return Choice{Engine: sliceproto.EngineOrca}, nil
	}
	return Choice{}, fail(CodeUnavailable, "no slicer engine can handle this combination of presets")
}
