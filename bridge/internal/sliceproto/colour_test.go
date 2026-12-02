package sliceproto

import "testing"

func TestRequestFilamentColour(t *testing.T) {
	base := Request{Version: Version, Input: FileIn3MF, Engine: EngineOrca, Machine: "m", Process: "p", Filaments: []string{"f"}, Plate: 1}
	for colour, ok := range map[string]bool{"": true, "#FFFFFF": true, "#b9d9eb": false, "#FFF": false, "FFFFFF": false, "#FFFFFF;--x": false, "#FFFFFF\n": false} {
		r := base
		r.FilamentColour = colour
		if (r.Validate() == nil) != ok {
			t.Errorf("%q: want ok=%v", colour, ok)
		}
	}
	r := base
	r.Filaments, r.FilamentColour = []string{"f", "g"}, "#FFFFFF"
	if r.Validate() == nil {
		t.Error("a colour with several filaments would change the purge volumes")
	}
}
