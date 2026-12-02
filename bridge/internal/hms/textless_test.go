package hms

import (
	"archive/zip"
	"bytes"
	"testing"
)

const internalPkg = `{"data":{"device_hms":{"ver":1,
 "en":[{"ecode":"0500030000020010","intro":""},{"ecode":"0500030000020070","intro":"text"},{"ecode":"0500030000020099","intro":""},
  {"ecode":"0500030000010071","intro":""},{"ecode":"0300400000020004","intro":""},{"ecode":"0700200000020001","intro":""},{"ecode":"0C00010000030001","intro":" "},{"ecode":"0500030000000001","intro":""}],
 "nl":[{"ecode":"0500030000020010","intro":""},{"ecode":"0500030000020099","intro":"alleen nl"}]},
 "device_error":{"ver":1,"en":[]}}}`

func internalCatalog(t *testing.T) *Catalog {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("094/hms.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(internalPkg)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := Open(buf.Bytes(), "1")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCatalogTextless(t *testing.T) {
	c := internalCatalog(t)
	for code, want := range map[string]bool{
		"0500030000020010": true, "0c00010000030001": true,
		"0500030000020070": false, // has a text
		"0500030000020099": false, // has a text in one language
		"0500030000010071": false, // fatal
		"0500030000000001": false, // unknown severity
		"0300400000020004": false, // heating and motion
		"0700200000020001": false, // AMS
		"0500030000025555": false, // not in the package
		"":                 false,
	} {
		if got := c.Textless("094", code); got != want {
			t.Errorf("%q: %v, want %v", code, got, want)
		}
	}
	if c.Textless("000", "0500030000020010") {
		t.Error("an unknown model knows nothing")
	}
	if NewStore(t.TempDir(), nil).Textless("094", "0500030000020010") {
		t.Error("without a package nothing is internal")
	}
}

func TestFromReportShowsInternalMessages(t *testing.T) {
	state := map[string]any{"print": map[string]any{"print_error": float64(0x05000300), "hms": []any{
		map[string]any{"attr": float64(0x05000300), "code": float64(0x00020010)},
		map[string]any{"attr": float64(0x05000300), "code": float64(0x00020070)},
	}}}
	none := func(Kind, string) string { return "" }
	if got := FromReport(state, none); len(got) != 3 {
		t.Fatalf("without a check everything shows: %+v", got)
	}
	SetTextless(func(code string) bool { return code == "0500030000020010" || code == "05000300" })
	t.Cleanup(func() { SetTextless(nil) })
	got := FromReport(state, none)
	if len(got) != 3 {
		t.Errorf("a code without text can be a real fault and must show: %+v", got)
	}
	if !Textless("0500030000020010") || Textless("0500030000020070") {
		t.Error("Textless must follow the check")
	}
}

func TestTextlessCodesHidesNothingWhenASectionIsBroken(t *testing.T) {
	sec := section{"ver": []byte(`1`), "nl": []byte(`[{"ecode":"0500030000020010","intro":""}]`)}
	if got := textlessCodes(sec); !got["0500030000020010"] {
		t.Fatalf("ver must be skipped: %v", got)
	}
	sec["en"] = []byte(`{"broken":true}`)
	if got := textlessCodes(sec); len(got) != 0 {
		t.Errorf("a broken section may hold the text: %v", got)
	}
}
