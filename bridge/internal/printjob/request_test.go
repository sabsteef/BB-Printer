package printjob

import (
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	ok := `{"name":"a.3mf","plate":1,"bed_clear_confirmed":true,"mapping":[{"filament_id":1,"ams_id":0,"slot_id":2}],"options":{"bed_leveling":"on"}}`
	r, err := Parse([]byte(ok))
	if err != nil || r.Name != "a.3mf" || !r.BedClearConfirm {
		t.Fatalf("%+v %v", r, err)
	}
	bad := map[string]string{
		"unknown field":       `{"name":"a.3mf","plate":1,"url":"x"}`,
		"trailing":            `{"name":"a.3mf","plate":1}{}`,
		"not json":            `nope`,
		"bad storage":         `{"storage":"sd","name":"a.3mf","plate":1}`,
		"bad dir":             `{"dir":"etc","name":"a.3mf","plate":1}`,
		"traversal":           `{"name":"../a.3mf","plate":1}`,
		"not 3mf":             `{"name":"a.gcode","plate":1}`,
		"plate 0":             `{"name":"a.3mf","plate":0}`,
		"plate 65":            `{"name":"a.3mf","plate":65}`,
		"bad tray":            `{"name":"a.3mf","plate":1,"mapping":[{"filament_id":1,"ams_id":4,"slot_id":0}]}`,
		"bad slot":            `{"name":"a.3mf","plate":1,"mapping":[{"filament_id":1,"ams_id":0,"slot_id":4}]}`,
		"bad ext slot":        `{"name":"a.3mf","plate":1,"mapping":[{"filament_id":1,"ams_id":255,"slot_id":1}]}`,
		"bad filament":        `{"name":"a.3mf","plate":1,"mapping":[{"filament_id":0,"ams_id":0,"slot_id":0}]}`,
		"duplicate key":       `{"name":"a.3mf","name":"b.3mf","plate":1}`,
		"duplicate nested":    `{"name":"a.3mf","plate":1,"mapping":[{"filament_id":1,"filament_id":2,"ams_id":0,"slot_id":0}]}`,
		"wrong case":          `{"Name":"a.3mf","plate":1}`,
		"wrong case nested":   `{"name":"a.3mf","plate":1,"options":{"Timelapse":true}}`,
		"wrong case entry":    `{"name":"a.3mf","plate":1,"mapping":[{"Filament_ID":1,"ams_id":0,"slot_id":0}]}`,
		"name needs escaping": `{"name":"my model.3mf","plate":1}`,
		"name percent":        `{"name":"a%20b.3mf","plate":1}`,
		"name dotdot":         `{"name":"a..b.3mf","plate":1}`,
		"bad option":          `{"name":"a.3mf","plate":1,"options":{"bed_leveling":"maybe"}}`,
		"too many":            `{"name":"a.3mf","plate":1,"mapping":[` + strings.Repeat(`{"filament_id":1,"ams_id":0,"slot_id":0},`, 32) + `{"filament_id":1,"ams_id":0,"slot_id":0}]}`,
	}
	for name, body := range bad {
		t.Run(name, func(t *testing.T) {
			if f := mustFail(t, func() error { _, e := Parse([]byte(body)); return e }()); f.Kind != KindInvalid {
				t.Fatalf("kind %d", f.Kind)
			}
		})
	}
}

func TestNewRequest(t *testing.T) {
	if _, err := NewRequest("", "", "a.3mf", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := NewRequest("", "", "a.3mf", 0); err == nil {
		t.Fatal("plate 0 must fail")
	}
}

func TestKeys(t *testing.T) {
	now := time.Unix(0, 0)
	k := NewKeys()
	k.now = func() time.Time { return now }
	body := []byte(`{"a":1}`)
	if _, hit, err := k.Begin("key", body); hit || err != nil {
		t.Fatal(hit, err)
	}
	if _, _, err := k.Begin("key", body); err != ErrKeyConflict {
		t.Fatalf("pending duplicate: %v", err)
	}
	k.Finish("key", Result{Status: "sent", Plate: 3})
	res, hit, err := k.Begin("key", body)
	if !hit || err != nil || res.Plate != 3 {
		t.Fatalf("replay %+v %v %v", res, hit, err)
	}
	if _, _, err := k.Begin("key", []byte(`{"a":2}`)); err != ErrKeyConflict {
		t.Fatalf("different body: %v", err)
	}
	now = now.Add(KeyTTL)
	if _, hit, err := k.Begin("key", []byte(`{"a":2}`)); hit || err != nil {
		t.Fatalf("expired key must be free: %v %v", hit, err)
	}
	k.Abort("key")
	if _, hit, err := k.Begin("key", body); hit || err != nil {
		t.Fatal("aborted key must be free")
	}
}

func TestKeysFullAndFinishedAbort(t *testing.T) {
	k := NewKeys()
	for i := range maxKeys {
		if _, _, err := k.Begin(strings.Repeat("k", 16)+string(rune('A'+i%26))+string(rune('a'+i/26)), nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := k.Begin("another-key-123456", nil); err != ErrKeysFull {
		t.Fatalf("want full, got %v", err)
	}
	k.Finish("another-key-123456", Result{}) // unknown key: no-op
	k.Abort("another-key-123456")
}

func TestValidKey(t *testing.T) {
	for k, want := range map[string]bool{
		"0123456789abcdef": true, "short": false, strings.Repeat("a", 65): false, "0123456789abcde!": false,
	} {
		if ValidKey(k) != want {
			t.Errorf("%q", k)
		}
	}
}

func TestTokens(t *testing.T) {
	now := time.Unix(0, 0)
	tk := NewTokens()
	tk.now = func() time.Time { return now }
	tok := tk.Issue("a#1")
	if tok == "" || !tk.Valid(tok, "a#1") || tk.Valid(tok, "b#1") || tk.Valid("nope", "a#1") {
		t.Fatal("valid/invalid")
	}
	if tk.Consume(tok, "b#1") {
		t.Fatal("wrong binding must not pass (and burns the token)")
	}
	tok = tk.Issue("a#1")
	if !tk.Consume(tok, "a#1") || tk.Consume(tok, "a#1") {
		t.Fatal("single use")
	}
	tok = tk.Issue("a#1")
	now = now.Add(TokenTTL)
	if tk.Valid(tok, "a#1") || tk.Consume(tok, "a#1") {
		t.Fatal("expired")
	}
	for range maxTokens {
		tk.Issue("x")
	}
	if tk.Issue("x") != "" {
		t.Fatal("cap")
	}
	if Binding(Request{Name: "a.3mf", Plate: 2}) != "usb/root/a.3mf#2" {
		t.Fatal(Binding(Request{Name: "a.3mf", Plate: 2}))
	}
}

// A request body captured earlier cannot start a print after the key and the confirmation token expired.
func TestReplayAfterTTL(t *testing.T) {
	now := time.Unix(0, 0)
	keys, tokens := NewKeys(), NewTokens()
	keys.now = func() time.Time { return now }
	tokens.now = func() time.Time { return now }
	body := []byte(`{"name":"a.3mf"}`)
	tok := tokens.Issue("b")
	if _, _, err := keys.Begin("0123456789abcdef", body); err != nil || !tokens.Consume(tok, "b") {
		t.Fatal("first start")
	}
	keys.Finish("0123456789abcdef", Result{Status: "sent"})
	now = now.Add(KeyTTL + time.Second)
	if _, hit, err := keys.Begin("0123456789abcdef", body); hit || err != nil {
		t.Fatal("key must be free after the TTL, not replayed")
	}
	if tokens.Valid(tok, "b") || tokens.Consume(tok, "b") {
		t.Fatal("the old token must be dead")
	}
}

func TestTokensPerOwnerQuota(t *testing.T) {
	tk := NewTokens()
	for range maxTokensPerOwner {
		if tk.IssueFor("x", "dev1") == "" {
			t.Fatal("under quota")
		}
	}
	if tk.IssueFor("x", "dev1") != "" {
		t.Fatal("one owner must not exceed its quota")
	}
	if tk.IssueFor("x", "dev2") == "" {
		t.Fatal("another owner is unaffected")
	}
}
