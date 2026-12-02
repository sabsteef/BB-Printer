package printer

import (
	"encoding/json"
	"testing"
)

// A duplicate or case-variant key must never let Check approve one value while Build sends another.
func TestAMSParamsRejectDuplicateAndCaseVariantKeys(t *testing.T) {
	st := liveH2D(nil)
	cases := []struct{ name, action, raw string }{
		{"load dup", ActionAMSLoad, `{"ams_id":0,"slot_id":0,"slot_id":1}`},
		{"load case variant", ActionAMSLoad, `{"ams_id":0,"slot_id":0,"SLOT_ID":3}`},
		{"load case variant first", ActionAMSLoad, `{"AMS_ID":1,"ams_id":0,"slot_id":0}`},
		{"unload case variant", ActionAMSUnload, `{"ams_id":0,"Ams_Id":1}`},
		{"unload dup extruder", ActionAMSUnload, `{"ams_id":0,"extruder":1,"extruder":0}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec, _ := Lookup(tc.action)
			raw := json.RawMessage(tc.raw)
			if err := spec.Check(st, raw); err == nil {
				t.Fatal("check accepted ambiguous params")
			}
			if _, err := spec.Build(raw, "1"); err == nil {
				t.Fatal("build accepted ambiguous params")
			}
		})
	}
}

func TestPreparedAMSParamsAreCanonical(t *testing.T) {
	st := liveH2D(nil)
	spec, _ := Lookup(ActionAMSLoad)
	out, err := spec.Prepare(st, json.RawMessage(`{"ams_id":0,"slot_id":0}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeParams[amsSlotParams](out); err != nil {
		t.Fatal(err)
	}
	if _, err := spec.Prepare(st, json.RawMessage(`{"ams_id":0,"slot_id":0,"x":1}`)); err == nil {
		t.Fatal("prepare accepted unknown field")
	}
}
