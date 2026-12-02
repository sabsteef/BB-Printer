package printer

import "testing"

func TestMaterialFamily(t *testing.T) {
	cases := map[string]string{
		"PLA":         "PLA",
		" pla basic ": "PLA",
		"PLA Matte":   "PLA",
		"PLA-CF":      "PLA-CF",
		"petg hf":     "PETG",
		"TPU 95A":     "TPU",
		"":            "",
		"   ":         "",
		"Support\tW":  "SUPPORT",
		"ABS Plus":    "ABS",
	}
	for in, want := range cases {
		if got := MaterialFamily(in); got != want {
			t.Errorf("MaterialFamily(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTPUOnlyOnRightExternalSpool(t *testing.T) {
	cases := []struct {
		material string
		amsID    int
		want     bool
	}{
		{"TPU", ExternalSpoolRight, true},
		{"TPU 95A", ExternalSpoolLeft, false},
		{"tpu", 0, false},
		{"TPU-AMS", 128, false},
		{"PLA", 0, true},
		{"PETG", ExternalSpoolLeft, true},
	}
	for _, tc := range cases {
		if got := MaterialAllowedOn(tc.material, tc.amsID); got != tc.want {
			t.Errorf("MaterialAllowedOn(%q, %d) = %v, want %v", tc.material, tc.amsID, got, tc.want)
		}
	}
}
