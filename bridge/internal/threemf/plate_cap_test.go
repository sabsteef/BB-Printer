package threemf

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func manyPlateSettings(n int) string {
	var b strings.Builder
	b.WriteString(`<config><object id="1"><metadata key="extruder" value="1"/></object>`)
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, `<plate><metadata key="plater_id" value="%d"/></plate>`, i)
	}
	b.WriteString(`</config>`)
	return b.String()
}

func TestGeometryRefusesTooManyPlates(t *testing.T) {
	data := buildGeo(t, genModel(1, 1, ""), manyPlateSettings(maxPlates+1), nil)
	if _, _, err := extract(t, data, GeometryLimits{}); !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
	ok := buildGeo(t, genModel(1, 1, ""), manyPlateSettings(maxPlates), nil)
	if _, _, err := extract(t, ok, GeometryLimits{}); err != nil {
		t.Fatalf("at cap: %v", err)
	}
}

func TestParseRefusesTooManyPlates(t *testing.T) {
	var es []entry
	for i := 1; i <= maxPlates+1; i++ {
		es = append(es, entry{name: fmt.Sprintf("Metadata/plate_%d.json", i), data: []byte(`{}`)})
	}
	if _, err := parseBytes(t, buildZip(t, es), Limits{}); !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
	es = es[:maxPlates]
	if _, err := parseBytes(t, buildZip(t, es), Limits{}); err != nil {
		t.Fatalf("at cap: %v", err)
	}
}
