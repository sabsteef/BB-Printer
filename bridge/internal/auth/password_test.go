package auth

import (
	"strings"
	"testing"
)

const testIter = 1000

func TestDefaultIterationsMeetOWASPFloor(t *testing.T) {
	if DefaultIterations < 600_000 {
		t.Fatalf("DefaultIterations = %d", DefaultIterations)
	}
}

func TestHashAndVerify(t *testing.T) {
	h, err := hashPassword("correct horse", testIter)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := hashPassword("correct horse", testIter)
	if h == other {
		t.Fatal("salt must differ per hash")
	}
	if !strings.HasPrefix(h, "$pbkdf2-sha256$i=1000$") {
		t.Fatalf("unexpected encoding %q", h)
	}
	cases := []struct {
		name     string
		password string
		hash     string
		min      int
		want     bool
	}{
		{"correct", "correct horse", h, testIter, true},
		{"wrong", "correct hors", h, testIter, false},
		{"empty", "", h, testIter, false},
		{"below iteration floor", "correct horse", h, testIter + 1, false},
		{"empty hash", "correct horse", "", testIter, false},
		{"unknown scheme", "correct horse", strings.Replace(h, "pbkdf2-sha256", "md5", 1), testIter, false},
		{"truncated", "correct horse", h[:len(h)-4], testIter, false},
		{"missing field", "correct horse", h[:strings.LastIndex(h, "$")], testIter, false},
		{"extra field", "correct horse", h + "$x", testIter, false},
		{"bad iterations", "correct horse", strings.Replace(h, "i=1000", "i=abc", 1), testIter, false},
		{"huge iterations", "correct horse", strings.Replace(h, "i=1000", "i=999999999", 1), testIter, false},
		{"bad salt", "correct horse", strings.Replace(h, "$", "$!", 3), testIter, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := verifyPassword(tc.password, tc.hash, tc.min); got != tc.want {
				t.Fatalf("verify = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGeneratedPasswordsAreStrongAndUnique(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		p, err := generatePassword()
		if err != nil {
			t.Fatal(err)
		}
		if len(p) != 20 || seen[p] {
			t.Fatalf("bad or repeated password %q", p)
		}
		seen[p] = true
	}
}
