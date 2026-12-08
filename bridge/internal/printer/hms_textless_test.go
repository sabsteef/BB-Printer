package printer

import (
	"testing"

	"bbprinter/internal/hms"
)

func TestTextlessMessageDoesNotBlockAPrint(t *testing.T) {
	st := idleReport(map[string]any{"hms": []any{map[string]any{"attr": float64(0x05000300), "code": float64(0x00020010)}}})
	mustReason(t, CheckPrintable(st), ReasonHMSError)
	hms.SetTextless(func(code string) bool { return code == "0500030000020010" })
	t.Cleanup(func() { hms.SetTextless(nil) })
	if err := CheckPrintable(st); err != nil {
		t.Errorf("a message without text blocks a print: %v", err)
	}
	if !hmsBlocks(st, true) {
		t.Error("a calibration stays blocked")
	}
	st = idleReport(map[string]any{"hms": []any{
		map[string]any{"attr": float64(0x05000300), "code": float64(0x00020010)},
		map[string]any{"attr": float64(0x05000300), "code": float64(0x00020070)},
	}})
	mustReason(t, CheckPrintable(st), ReasonHMSError)
}

func TestMutedMessageDoesNotBlockAPrint(t *testing.T) {
	muted := map[string]any{"attr": float64(0x07012000), "code": float64(0x00020025)}
	st := idleReport(map[string]any{"hms": []any{muted}})
	if err := CheckPrintable(st); err != nil {
		t.Errorf("muted message blocks a print: %v", err)
	}
	if !hmsBlocks(st, true) {
		t.Error("a calibration stays blocked")
	}
	other := map[string]any{"attr": float64(0x07012000), "code": float64(0x00020024)}
	mustReason(t, CheckPrintable(idleReport(map[string]any{"hms": []any{muted, other}})), ReasonHMSError)
}
