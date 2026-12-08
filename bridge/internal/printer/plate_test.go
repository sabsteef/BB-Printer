package printer

import (
	"bytes"
	"strings"
	"testing"
)

func TestPlateChangesAreLoggedOnce(t *testing.T) {
	var out bytes.Buffer
	c, _, _ := newTestClient(&out)
	reports := []string{
		`{"print":{"device":{"plate":{"base":9,"cali2d_id":"","cur_id":"P0301","mat":1,"tar_id":""}}}}`,
		`{"print":{"device":{"plate":{"base":9,"cali2d_id":"","cur_id":"P0301","mat":1,"tar_id":""}}}}`,
		`{"print":{"nozzle_temper":20}}`,
		`{"print":{"device":{"plate":{"base":9,"cur_id":"P0201","mat":2,"tar_id":""}}}}`,
	}
	for _, r := range reports {
		if err := c.HandleReport([]byte(r)); err != nil {
			t.Fatal(err)
		}
	}
	log := out.String()
	if n := strings.Count(log, `msg="printer plate"`); n != 2 {
		t.Fatalf("want 2 plate log lines, got %d:\n%s", n, log)
	}
	for _, want := range []string{"cur_id=P0301 tar_id=\"\" base=9 mat=1", "cur_id=P0201", "mat=2"} {
		if !strings.Contains(log, want) {
			t.Fatalf("log misses %q:\n%s", want, log)
		}
	}
}

func TestPlateFieldIsBounded(t *testing.T) {
	if got := plateField(strings.Repeat("x", 100)); len(got) != 32 {
		t.Fatalf("len %d", len(got))
	}
	if got := plateField(map[string]any{"a": 1}); got != "" {
		t.Fatalf("non-scalar kept: %q", got)
	}
}
