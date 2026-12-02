package printjob

import "testing"

func TestURLForEMMCStorage(t *testing.T) {
	in := baseInput()
	in.Req.Storage, in.MD5 = "emmc", "0123456789abcdef0123456789abcdef"
	plan, err := Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Params.URL != "brtc://emmc/benchy.gcode.3mf" {
		t.Fatal(plan.Params.URL)
	}
	if plan.Params.File != "benchy.gcode.3mf" || plan.Params.MD5 != "0123456789ABCDEF0123456789ABCDEF" {
		t.Errorf("file %q md5 %q", plan.Params.File, plan.Params.MD5)
	}
	if _, err := Build(plan); err != nil {
		t.Fatal(err)
	}
}

func TestEMMCHasNoSubdirectories(t *testing.T) {
	if _, err := NewRequest("emmc", "model", "benchy.gcode.3mf", 1); err == nil {
		t.Fatal("emmc with a sub-directory accepted")
	}
	if _, err := NewRequest("emmc", "", "benchy.gcode.3mf", 1); err != nil {
		t.Fatal(err)
	}
}
