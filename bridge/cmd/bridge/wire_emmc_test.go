package main

import (
	"testing"

	"bbprinter/internal/printer"
)

func TestEMMCCapableReadsFun2Bit0(t *testing.T) {
	for _, tc := range []struct {
		fun2 any
		want bool
	}{{"1", true}, {"0x1", true}, {"3", true}, {"2", false}, {"0", false}, {"zz", false}, {"", false}, {5, false}, {nil, false}} {
		st := map[string]any{"print": map[string]any{"fun2": tc.fun2}}
		if got := emmcCapable(printer.Snapshot{State: st}); got != tc.want {
			t.Errorf("%v: got %v", tc.fun2, got)
		}
	}
	if emmcCapable(printer.Snapshot{State: map[string]any{}}) {
		t.Error("no report counts as capable")
	}
}
