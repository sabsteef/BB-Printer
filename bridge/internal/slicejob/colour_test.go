package slicejob

import (
	"bytes"
	"strings"
	"testing"
)

func TestPatchSetsSpoolColour(t *testing.T) {
	in := twoPlateFile(t)
	var out bytes.Buffer
	if err := Patch(bytes.NewReader(in), int64(len(in)), &out, PatchInput{Plate: 1, Colors: []string{"#F4EE2A"}}); err != nil {
		t.Fatal(err)
	}
	si := readZipEntries(t, out.Bytes())[sliceInfoName]
	if !strings.Contains(si, `color="#F4EE2A"`) || strings.Contains(si, `#FF0000`) {
		t.Errorf("colour not patched: %s", si)
	}
	out.Reset()
	if err := Patch(bytes.NewReader(in), int64(len(in)), &out, PatchInput{Plate: 1, Colors: []string{""}}); err != nil {
		t.Fatal(err)
	}
	if si := readZipEntries(t, out.Bytes())[sliceInfoName]; !strings.Contains(si, `color="#FF0000"`) {
		t.Errorf("empty colour must leave the slicer's: %s", si)
	}
}

func TestSpoolColours(t *testing.T) {
	state := map[string]any{"print": map[string]any{
		"ams": map[string]any{"ams": []any{map[string]any{"id": "0", "tray": []any{
			map[string]any{"id": "0", "tray_type": "PLA", "tray_color": "f4ee2aff", "state": 11.0},
			map[string]any{"id": "1", "tray_type": "PLA", "tray_color": "zz", "state": 11.0},
		}}}},
		"vir_slot": []any{map[string]any{"id": "254", "tray_type": "PETG", "tray_color": "FFFFFF80"}},
	}}
	choices := []FilamentChoice{
		{Index: 2, Tray: Tray{AMSID: 0, SlotID: 0}},
		{Index: 1, Tray: Tray{AMSID: 254, SlotID: 0}},
		{Index: 3, Tray: Tray{AMSID: 0, SlotID: 1}}, // bad colour
		{Index: 4, Tray: Tray{AMSID: 7, SlotID: 2}}, // unknown tray
		{Index: 9, Tray: Tray{AMSID: 0, SlotID: 0}}, // out of range
	}
	got := spoolColours(choices, 4, state)
	want := []string{"#FFFFFF", "#F4EE2A", "", ""}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := spoolColours(choices, 2, nil); strings.Join(got, ",") != "," {
		t.Errorf("no state: %v", got)
	}
}

func TestSingleColour(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{{nil, ""}, {[]string{""}, ""}, {[]string{"#FFFFFF"}, "#FFFFFF"}, {[]string{"#FFFFFF", "#000000"}, ""}} {
		if got := singleColour(c.in); got != c.want {
			t.Errorf("%v: %q, want %q", c.in, got, c.want)
		}
	}
}
