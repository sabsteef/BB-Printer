package sliceproto

import "testing"

func TestRequestNozzleVolumeTypes(t *testing.T) {
	base := Request{Version: Version, Input: FileIn3MF, Engine: EngineBS, Machine: "m", Process: "p", Filaments: []string{"f"}}
	for _, v := range [][]string{nil, {"High Flow", "Standard"}, {"TPU285", "E3D High Flow"}} {
		r := base
		r.NozzleVolumeTypes = v
		if err := r.Validate(); err != nil {
			t.Errorf("%v: %v", v, err)
		}
	}
	for _, v := range [][]string{{"High Flow"}, {"high flow", "Standard"}, {"x", "Standard"}, {"Standard", "Standard", "Standard"}} {
		r := base
		r.NozzleVolumeTypes = v
		if r.Validate() == nil {
			t.Errorf("%v accepted", v)
		}
	}
}
