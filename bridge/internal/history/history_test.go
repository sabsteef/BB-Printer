package history

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"bbprinter/internal/printer"
)

var t0 = time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

func snap(gcode string, at time.Time, extra map[string]any) printer.Snapshot {
	pr := map[string]any{"gcode_state": gcode, "subtask_name": "benchy", "gcode_file": "/data/Metadata/plate_2.gcode"}
	for k, v := range extra {
		pr[k] = v
	}
	return printer.Snapshot{Connected: true, Baseline: true, UpdatedAt: at, State: map[string]any{"print": pr}}
}

func newRec(t *testing.T) (*Recorder, *Store) {
	t.Helper()
	s := Open(t.TempDir(), nil2(), time.Now)
	r := NewRecorder(s, nil)
	n := 0
	r.newID = func() string { n++; return "id" + strconv.Itoa(n) }
	return r, s
}

func TestRecordsOutcomes(t *testing.T) {
	cases := []struct{ end, want string }{{"FINISH", ResultSuccess}, {"FAILED", ResultFailed}, {"IDLE", ResultStopped}}
	for _, c := range cases {
		r, s := newRec(t)
		r.Handle(snap("IDLE", t0, nil))
		r.Handle(snap("RUNNING", t0.Add(time.Minute), nil))
		r.Handle(snap("PAUSE", t0.Add(2*time.Minute), nil))
		r.Handle(snap(c.end, t0.Add(11*time.Minute), nil))
		got := s.List()
		if len(got) != 1 {
			t.Fatalf("%s: %d entries", c.end, len(got))
		}
		e := got[0]
		if e.Result != c.want || e.File != "benchy" || e.Plate != 2 || e.DurationSec != 600 {
			t.Fatalf("%s: entry %+v", c.end, e)
		}
	}
}

func TestMidPrintStartRecordsNothing(t *testing.T) {
	r, s := newRec(t)
	r.Handle(snap("RUNNING", t0, nil))
	r.Handle(snap("FINISH", t0.Add(time.Hour), nil))
	if len(s.List()) != 0 {
		t.Fatal("print seen only mid-way must not be recorded")
	}
}

func TestDisconnectDisarms(t *testing.T) {
	r, s := newRec(t)
	r.Handle(snap("IDLE", t0, nil))
	r.Handle(snap("RUNNING", t0, nil))
	off := snap("RUNNING", t0, nil)
	off.Connected = false
	r.Handle(off)
	r.Handle(snap("FINISH", t0.Add(time.Hour), nil))
	if len(s.List()) != 0 {
		t.Fatal("job interrupted by a reconnect must not be recorded")
	}
}

func TestFilamentsDeduped(t *testing.T) {
	r, s := newRec(t)
	ams := map[string]any{"tray_now": "0", "ams": []any{map[string]any{
		"id": "0", "tray": []any{map[string]any{"id": "0", "tray_type": "PLA", "tray_color": "ff0000ff", "state": float64(11)}},
	}}}
	r.Handle(snap("IDLE", t0, nil))
	r.Handle(snap("RUNNING", t0, map[string]any{"ams": ams}))
	r.Handle(snap("RUNNING", t0, map[string]any{"ams": ams}))
	r.Handle(snap("FINISH", t0.Add(time.Minute), nil))
	f := s.List()[0].Filaments
	if len(f) != 1 || f[0].Type != "PLA" || f[0].Color != "FF0000FF" {
		t.Fatalf("filaments %+v", f)
	}
}

func TestCapAndOrder(t *testing.T) {
	s := Open(t.TempDir(), nil2(), time.Now)
	for i := 0; i < MaxEntries+5; i++ {
		if err := s.Add(Entry{ID: strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	l := s.List()
	if len(l) != MaxEntries || l[0].ID != strconv.Itoa(MaxEntries+4) || l[len(l)-1].ID != "5" {
		t.Fatalf("len %d first %s last %s", len(l), l[0].ID, l[len(l)-1].ID)
	}
	if _, ok := s.Get("5"); !ok {
		t.Fatal("get")
	}
	if _, ok := s.Get("0"); ok {
		t.Fatal("dropped entry still found")
	}
}

func TestPersistenceAndPermissions(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir, nil2(), time.Now)
	if err := s.Add(Entry{ID: "a", File: "x"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, fileName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v err %v", info, err)
	}
	if got := Open(dir, nil2(), time.Now).List(); len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("reload %+v", got)
	}
}

func TestCorruptFileDoesNotStopBridge(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte("{nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Open(dir, nil2(), func() time.Time { return t0 })
	if len(s.List()) != 0 {
		t.Fatal("must start empty")
	}
	if err := s.Add(Entry{ID: "a"}); err != nil {
		t.Fatalf("store must stay usable: %v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, fileName+".corrupt-*"))
	if len(matches) != 1 {
		t.Fatalf("corrupt file not set aside: %v", matches)
	}
}

func TestCleanName(t *testing.T) {
	if got := CleanName("a\x00b\n\x1b[31mc\u202ed"); got != "ab[31mc\u202ed" && got != "ab[31mcd" {
		// control characters are removed; format characters are not control and stay
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("é", 300)
	if n := utf8.RuneCountInString(CleanName(long)); n != MaxNameRunes {
		t.Fatalf("runes %d", n)
	}
}

func TestRecorderCleansJobName(t *testing.T) {
	r, s := newRec(t)
	r.Handle(snap("IDLE", t0, nil))
	r.Handle(snap("RUNNING", t0, map[string]any{"subtask_name": "bad\x07name" + strings.Repeat("x", 200)}))
	r.Handle(snap("FINISH", t0.Add(time.Minute), nil))
	f := s.List()[0].File
	if strings.ContainsRune(f, 7) || utf8.RuneCountInString(f) != MaxNameRunes {
		t.Fatalf("file %q", f)
	}
}
