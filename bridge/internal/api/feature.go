package api

// Feature is implemented by every optional backend. A nil option, or one whose Enabled reports
// false, keeps the feature's routes off; an empty interface could not express that rule.
// Each feature adds its own methods to its service interface when it registers routes.
type Feature interface {
	Enabled() bool
}

// enabled reports whether a backend is set and switched on.
func enabled(f Feature) bool {
	return f != nil && f.Enabled()
}
