package files

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateName(t *testing.T) {
	good := []string{
		"benchy.gcode.3mf", "Plaat (2).3mf", "vaas_ø.3mf", "日本語.3mf", "a+b[1]-c.3mf", "x", "model.gcode",
		"café.3mf", // decomposed accent: a combining mark is a letter-class character, not a separator
		strings.Repeat("a", 124) + ".3mf",
	}
	bad := map[string]string{
		"empty":            "",
		"dotdot":           "..",
		"dot":              ".",
		"traversal":        "../x.3mf",
		"slash":            "a/b.3mf",
		"backslash":        `a\b.3mf`,
		"hidden":           ".hidden.3mf",
		"leading space":    " x.3mf",
		"trailing space":   "x.3mf ",
		"trailing dot":     "x.3mf.",
		"crlf injection":   "x.3mf\r\nDELE y",
		"lf":               "x\n.3mf",
		"nul":              "x\x00.3mf",
		"tab":              "x\t.3mf",
		"del char":         "x\x7f.3mf",
		"too long":         strings.Repeat("a", 125) + ".3mf",
		"colon":            "a:b.3mf",
		"star":             "a*.3mf",
		"question":         "a?.3mf",
		"quote":            `a".3mf`,
		"angle":            "a<b>.3mf",
		"pipe":             "a|b.3mf",
		"semicolon":        "a;b.3mf",
		"percent":          "a%2Fb.3mf",
		"CON":              "CON",
		"con lower w/ ext": "con.3mf",
		"NUL ext":          "NUL.txt",
		"COM1":             "com1.3mf",
		"LPT9":             "LPT9.3mf",
		"invalid utf8":     "a\xffb.3mf",
		"fullwidth slash":  "a／b.3mf",
		"division slash":   "a∕b.3mf",
		"fraction slash":   "a⁄b.3mf",
		"rtl override":     "a‮b.3mf",
		"zero width":       "a​b.3mf",
		"line separator":   "a b.3mf",
		"nbsp":             "a b.3mf",
		"emoji":            "a\U0001F600.3mf",
		"bom":              "\uFEFFa.3mf",
		"private use":      "a.3mf",
	}
	for _, n := range good {
		if err := ValidateName(n); err != nil {
			t.Errorf("ValidateName(%q) = %v, want ok", n, err)
		}
	}
	for label, n := range bad {
		err := ValidateName(n)
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: ValidateName(%q) = %v, want ErrInvalid", label, n, err)
		}
	}
}

func TestValidateUploadName(t *testing.T) {
	cases := []struct {
		name string
		ok   bool
	}{
		{"benchy.gcode.3mf", true}, {"Plaat (2).3mf", true}, {"UPPER.3MF", true},
		{"benchy.gcode", false}, {"benchy.zip", false}, {"benchy", false}, {".3mf", false},
		{"3mf", false}, {"a.3mf.exe", false}, {"../x.3mf", false}, {"x.3mf\r\n", false},
	}
	for _, tc := range cases {
		err := ValidateUploadName(tc.name)
		if (err == nil) != tc.ok {
			t.Errorf("ValidateUploadName(%q) = %v, want ok=%v", tc.name, err, tc.ok)
		}
	}
}

func TestRemotePathStaysInsideItsDirectory(t *testing.T) {
	cases := []struct {
		dir  Dir
		name string
		want string
		bad  bool
	}{
		{DirRoot, "a.3mf", "/a.3mf", false},
		{DirCache, "a.3mf", "/cache/a.3mf", false},
		{DirTimelapse, "v.mp4", "/timelapse/v.mp4", false},
		{DirModel, "m.3mf", "/model/m.3mf", false},
		{"nope", "a.3mf", "", true},
		{"", "a.3mf", "", true},
		{"../etc", "a.3mf", "", true},
		{DirRoot, "../a.3mf", "", true},
		{DirCache, "../../etc/passwd", "", true},
		{DirRoot, "a/b", "", true},
		{DirRoot, "", "", true},
	}
	for _, tc := range cases {
		got, err := RemotePath(tc.dir, tc.name)
		if tc.bad {
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("RemotePath(%q,%q) = %q, %v; want ErrInvalid", tc.dir, tc.name, got, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("RemotePath(%q,%q) = %q, %v; want %q", tc.dir, tc.name, got, err, tc.want)
		}
	}
}

func TestDirTable(t *testing.T) {
	for _, d := range []string{"root", "cache", "timelapse", "model"} {
		if _, err := ParseDir(d); err != nil {
			t.Errorf("ParseDir(%q): %v", d, err)
		}
	}
	for _, d := range []string{"", "ROOT", "/", "..", "root/", "internal", "sdcard"} {
		if _, err := ParseDir(d); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseDir(%q) = %v, want ErrInvalid", d, err)
		}
	}
	if _, err := ParseStorage("usb"); err != nil {
		t.Error(err)
	}
	for _, s := range []string{"", "internal", "USB", "usb/"} {
		if _, err := ParseStorage(s); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseStorage(%q) = %v, want ErrInvalid", s, err)
		}
	}
}

func TestKindAndContentType(t *testing.T) {
	cases := []struct{ name, kind, ctype string }{
		{"a.gcode.3mf", "3mf", "model/3mf"}, {"a.3MF", "3mf", "model/3mf"}, {"a.gcode", "gcode", "application/octet-stream"},
		{"v.avi", "avi", "application/octet-stream"}, {"v.mp4", "mp4", "video/mp4"}, {"x.bin", "other", "application/octet-stream"},
	}
	for _, tc := range cases {
		if k := Kind(tc.name); k != tc.kind {
			t.Errorf("Kind(%q) = %q", tc.name, k)
		}
		if c := ContentType(tc.name); c != tc.ctype {
			t.Errorf("ContentType(%q) = %q", tc.name, c)
		}
	}
}
