package printer

import (
	"reflect"
	"testing"
	"time"
)

func TestMergeDeepMergesObjectsAndReplacesArrays(t *testing.T) {
	dst := map[string]any{
		"print": map[string]any{"bed_temper": 60.0, "ams": []any{"a"}, "stg": 1.0},
		"info":  map[string]any{"module": []any{}},
	}
	src := map[string]any{
		"print": map[string]any{"bed_temper": 65.0, "ams": []any{"b", "c"}},
	}

	got := Merge(dst, src)

	want := map[string]any{
		"print": map[string]any{"bed_temper": 65.0, "ams": []any{"b", "c"}, "stg": 1.0},
		"info":  map[string]any{"module": []any{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Merge() = %v, want %v", got, want)
	}
}

func TestMergeDoesNotMutateInputs(t *testing.T) {
	dst := map[string]any{"print": map[string]any{"a": 1.0}}
	src := map[string]any{"print": map[string]any{"b": 2.0}}

	_ = Merge(dst, src)

	if _, ok := dst["print"].(map[string]any)["b"]; ok {
		t.Fatal("dst was mutated")
	}
	if len(src["print"].(map[string]any)) != 1 {
		t.Fatal("src was mutated")
	}
}

func TestStoreNotifiesSubscribersWithLatestSnapshot(t *testing.T) {
	store := NewStore()
	ch, cancel := store.Subscribe()
	defer cancel()

	store.ApplyReport(map[string]any{"print": map[string]any{"mc_percent": 10.0}}, time.Unix(1, 0))
	store.ApplyReport(map[string]any{"print": map[string]any{"mc_percent": 20.0}}, time.Unix(2, 0))

	select {
	case snap := <-ch:
		got := snap.State["print"].(map[string]any)["mc_percent"]
		if got != 20.0 {
			t.Fatalf("listener got %v, want latest 20", got)
		}
	case <-time.After(time.Second):
		t.Fatal("no snapshot received")
	}
}

func TestCancelClosesChannelAndIsIdempotent(t *testing.T) {
	store := NewStore()
	ch, cancel := store.Subscribe()
	cancel()
	cancel()
	if _, open := <-ch; open {
		t.Fatal("channel should be closed after cancel")
	}
	store.SetConnected(true)
}
