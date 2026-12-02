package printer

import (
	"strings"
	"testing"
)

func TestProjectFileURLForms(t *testing.T) {
	for url, ok := range map[string]bool{
		"file:///sdcard/a.gcode.3mf":    true,
		"brtc://emmc/a.gcode.3mf":       true,
		"brtc://emmc/a(1).gcode.3mf":    true,
		"brtc://emmc/sub/a.gcode.3mf":   false,
		"brtc://emmc/../a.gcode.3mf":    false,
		"brtc://emmc/":                  false,
		"brtc://udisk/a.gcode.3mf":      false,
		"ftp://a.gcode.3mf":             false,
		"file:///mnt/sdcard/a.3mf":      false,
		"brtc://emmc/a b.gcode.3mf":     false,
		"brtc://emmc/a.gcode.3mf?x=../": false,
	} {
		p := goodParams()
		p.URL = url
		if name, emmc := strings.CutPrefix(url, PrintURLPrefixEMMC); emmc {
			p.File, p.MD5 = name, testMD5
		}
		if got := validProjectFile(p) == nil; got != ok {
			t.Errorf("%q: valid=%v, want %v", url, got, ok)
		}
	}
}
