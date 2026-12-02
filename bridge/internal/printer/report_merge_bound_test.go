package printer

import (
	"strings"
	"testing"
	"time"
)

func TestIDLessListEntriesDoNotAccumulate(t *testing.T) {
	s := NewStore()
	delta := map[string]any{"print": map[string]any{"vir_slot": []any{map[string]any{"tray_color": "FF0000FF"}}}}
	for range 10_000 {
		s.ApplyReport(delta, time.Now())
	}
	slots := asList(asMap(s.Snapshot().State["print"])["vir_slot"])
	if len(slots) > maxMergedList {
		t.Fatalf("vir_slot grew to %d entries", len(slots))
	}
}

func TestMergedListIsCappedPerReport(t *testing.T) {
	s := NewStore()
	var units []any
	for i := range maxMergedList * 4 {
		units = append(units, map[string]any{"id": float64(i)})
	}
	s.ApplyReport(map[string]any{"print": map[string]any{"ams": map[string]any{"ams": units}}}, time.Now())
	got := asList(asMap(asMap(s.Snapshot().State["print"])["ams"])["ams"])
	if len(got) > maxMergedList {
		t.Fatalf("ams grew to %d entries", len(got))
	}
}

func TestOversizedReportRefused(t *testing.T) {
	c, _, _ := newTestClient(nil)
	big := `{"print":{"x":"` + strings.Repeat("a", maxReportBytes) + `"}}`
	if err := c.HandleReport([]byte(big)); err == nil {
		t.Fatal("oversized report accepted")
	}
}
