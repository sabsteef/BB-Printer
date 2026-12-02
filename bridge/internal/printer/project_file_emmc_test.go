package printer

import (
	"encoding/json"
	"testing"
)

const testMD5 = "0123456789ABCDEF0123456789ABCDEF"

func emmcParams() ProjectFileParams {
	p := goodParams()
	p.URL, p.File, p.MD5 = "brtc://emmc/a.gcode.3mf", "a.gcode.3mf", testMD5
	return p
}

func TestProjectFileEMMCNamesTheFile(t *testing.T) {
	raw, err := json.Marshal(emmcParams())
	if err != nil {
		t.Fatal(err)
	}
	msg, err := buildProjectFile(raw, "1")
	if err != nil {
		t.Fatal(err)
	}
	pr := msg["print"].(map[string]any)
	if pr["file"] != "a.gcode.3mf" || pr["md5"] != testMD5 {
		t.Errorf("file %v md5 %v", pr["file"], pr["md5"])
	}
}

func TestProjectFileEMMCRefusesAMismatch(t *testing.T) {
	for name, edit := range map[string]func(*ProjectFileParams){
		"no file":     func(p *ProjectFileParams) { p.File = "" },
		"other file":  func(p *ProjectFileParams) { p.File = "b.gcode.3mf" },
		"no md5":      func(p *ProjectFileParams) { p.MD5 = "" },
		"lower md5":   func(p *ProjectFileParams) { p.MD5 = "0123456789abcdef0123456789abcdef" },
		"file on usb": func(p *ProjectFileParams) { p.URL = "file:///sdcard/a.gcode.3mf"; p.MD5 = "" },
		"md5 on usb":  func(p *ProjectFileParams) { p.URL = "file:///sdcard/a.gcode.3mf"; p.File = "" },
	} {
		p := emmcParams()
		edit(&p)
		if validProjectFile(p) == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestProjectFileUSBStaysAsItWas(t *testing.T) {
	raw, _ := json.Marshal(goodParams())
	msg, err := buildProjectFile(raw, "1")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"file", "md5"} {
		if _, ok := msg["print"].(map[string]any)[k]; ok {
			t.Errorf("%s must be left out for USB", k)
		}
	}
}

// These fields made the H2D software hang and restart (LIVE 2026-12-02).
func TestProjectFileLeavesOutWhatHangsTheH2D(t *testing.T) {
	for _, p := range []ProjectFileParams{goodParams(), emmcParams()} {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		msg, err := buildProjectFile(raw, "1")
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"nozzle_mapping", "plate_idx", "job_type"} {
			if _, ok := msg["print"].(map[string]any)[k]; ok {
				t.Errorf("%s must not be sent", k)
			}
		}
	}
}
