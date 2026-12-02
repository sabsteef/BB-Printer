package api

import "testing"

type stubFeature bool

func (s stubFeature) Enabled() bool { return bool(s) }

func TestEnabledRequiresBackendThatReportsEnabled(t *testing.T) {
	var none FileService
	if enabled(none) {
		t.Fatal("nil backend must keep routes off")
	}
	if enabled(stubFeature(false)) {
		t.Fatal("disabled backend must keep routes off")
	}
	if !enabled(stubFeature(true)) {
		t.Fatal("enabled backend should turn routes on")
	}
}
