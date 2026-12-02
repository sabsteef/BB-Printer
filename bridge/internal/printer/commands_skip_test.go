package printer

import (
	"encoding/json"
	"errors"
	"testing"
)

func skipRaw(ids ...int) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"ids": ids})
	return b
}

func TestSkipObjectsBuild(t *testing.T) {
	spec, ok := Lookup(ActionSkipObjects)
	if !ok || spec.Public || spec.Safety {
		t.Fatalf("skip_objects must be registered, internal and not a safety action: %+v %v", spec, ok)
	}
	got, err := spec.Build(skipRaw(3, 17), "9")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	want := `{"print":{"command":"skip_objects","obj_list":[3,17],"sequence_id":"9"}}`
	if string(b) != want {
		t.Fatalf("got %s want %s", b, want)
	}
}

func TestSkipObjectsRejectsBadIDs(t *testing.T) {
	spec, _ := Lookup(ActionSkipObjects)
	many := make([]int, maxSkipIDs+1)
	for i := range many {
		many[i] = i + 1
	}
	for name, raw := range map[string]json.RawMessage{
		"empty": skipRaw(), "zero": skipRaw(0), "negative": skipRaw(-4), "dup": skipRaw(2, 2),
		"too many": skipRaw(many...), "no params": nil, "extra field": json.RawMessage(`{"ids":[1],"x":1}`),
		"string id": json.RawMessage(`{"ids":["1"]}`),
	} {
		if _, err := spec.Build(raw, "1"); !errors.Is(err, ErrInvalidAction) {
			t.Errorf("%s: want invalid action, got %v", name, err)
		}
	}
}

func TestSkipObjectsOnlyWhilePrinting(t *testing.T) {
	spec, _ := Lookup(ActionSkipObjects)
	for _, gs := range []string{"RUNNING", "PAUSE"} {
		if err := spec.Pre(ctrlState(gs, nil)); err != nil {
			t.Errorf("%s: %v", gs, err)
		}
	}
	for _, gs := range []string{"IDLE", "FINISH", "FAILED", "PREPARE"} {
		mustReason(t, spec.Pre(ctrlState(gs, nil)), ReasonNotPrinting)
	}
	mustReason(t, spec.Pre(map[string]any{"print": map[string]any{}}), ReasonStateUnknown)
}

func TestCurrentJob(t *testing.T) {
	st := map[string]any{"print": map[string]any{"subtask_name": "Benchy", "gcode_file": "/data/Metadata/plate_2.gcode", "s_obj": []any{float64(5), "7"}}}
	name, plate := CurrentJob(st)
	if name != "Benchy" || plate != 2 {
		t.Fatalf("%q %d", name, plate)
	}
	if got := SkippedObjects(st); len(got) != 2 || got[0] != 5 || got[1] != 7 {
		t.Fatalf("%v", got)
	}
	if n, p := CurrentJob(map[string]any{"print": map[string]any{"subtask_name": "x"}}); n != "x" || p != 1 {
		t.Fatalf("plate defaults to 1: %q %d", n, p)
	}
	if n, _ := CurrentJob(map[string]any{}); n != "" {
		t.Fatalf("no job: %q", n)
	}
}

func TestSkipObjectsCapFollowsPlateSize(t *testing.T) {
	ids := func(n int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = i + 1
		}
		return out
	}
	if _, err := buildSkipObjects(raw(t, map[string]any{"ids": ids(200)}), "1"); err != nil {
		t.Fatalf("200 ids: %v", err)
	}
	if _, err := buildSkipObjects(raw(t, map[string]any{"ids": ids(maxSkipIDs + 1)}), "1"); err == nil {
		t.Fatal("over the cap must fail")
	}
}
