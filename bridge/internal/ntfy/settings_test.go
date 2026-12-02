package ntfy

import (
	"errors"
	"strings"
	"testing"
)

func init() { allowLoopbackForTests = true }

func TestNormalizeServerStrict(t *testing.T) {
	allowLoopbackForTests = false
	t.Cleanup(func() { allowLoopbackForTests = true })
	for _, in := range []string{"http://127.0.0.1:9", "http://localhost:9", "http://go2rtc:1984", "http://slicer", "https://bridge",
		"https://svc.internal", "https://[::1]", "http://169.254.1.1", "https://cloudflared:80"} {
		if _, err := NormalizeServer(in); err == nil {
			t.Errorf("NormalizeServer(%q) accepted", in)
		}
	}
	for _, in := range []string{"https://ntfy.example.com", "http://192.168.1.5:8080", "http://nas.local", "http://172.16.0.9"} {
		if _, err := NormalizeServer(in); err != nil {
			t.Errorf("NormalizeServer(%q): %v", in, err)
		}
	}
}

func TestNormalizeServer(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"https://ntfy.example.com", "https://ntfy.example.com", true},
		{"https://ntfy.example.com/", "https://ntfy.example.com", true},
		{"https://ntfy.example.com:8443/sub/", "https://ntfy.example.com:8443/sub", true},
		{"http://10.1.2.3:8080", "http://10.1.2.3:8080", true},
		{"http://192.168.1.5", "http://192.168.1.5", true},
		{"http://172.16.0.9", "http://172.16.0.9", true},
		{"http://127.0.0.1:9", "http://127.0.0.1:9", true},
		{"http://[fd00::5]:80", "http://[fd00::5]:80", true},
		{"http://nas.local:8080", "http://nas.local:8080", true},
		{"http://8.8.8.8", "", false},
		{"http://172.32.0.1", "", false},
		{"http://[2001:db8::1]", "", false},
		{"ftp://10.0.0.1", "", false},
		{"https://user:pw@ntfy.example.com", "", false},
		{"https://ntfy.example.com?x=1", "", false},
		{"https://ntfy.example.com#f", "", false},
		{"ntfy.example.com", "", false},
		{"", "", false},
		{"https://" + strings.Repeat("a", 300), "", false},
	}
	for _, c := range cases {
		got, err := NormalizeServer(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("NormalizeServer(%q) = %q, %v; want %q ok=%v", c.in, got, err, c.want, c.ok)
		}
		var ve *ValidationError
		if err != nil && !errors.As(err, &ve) {
			t.Errorf("NormalizeServer(%q): error is not a ValidationError", c.in)
		}
	}
}

func str(s string) *string { return &s }

func TestInputApply(t *testing.T) {
	base := Input{Server: "https://ntfy.example.com", Topic: "printbridge_ab-1", DefaultPriority: 3}
	prev := Settings{Server: base.Server, Token: "tk_old"}

	kept, err := base.apply(prev)
	if err != nil || kept.Token != "tk_old" {
		t.Fatalf("absent token must keep the stored one: %+v %v", kept, err)
	}
	in := base
	in.Token = str("")
	if cleared, err := in.apply(prev); err != nil || cleared.Token != "" {
		t.Fatalf("empty token must clear: %+v %v", cleared, err)
	}
	in.Token = str("tk_new")
	if set, err := in.apply(prev); err != nil || set.Token != "tk_new" {
		t.Fatalf("token must be replaced: %+v %v", set, err)
	}

	bad := []Input{
		{Server: base.Server, Topic: "", DefaultPriority: 3},
		{Server: base.Server, Topic: "has space", DefaultPriority: 3},
		{Server: base.Server, Topic: "a/b", DefaultPriority: 3},
		{Server: base.Server, Topic: strings.Repeat("a", 65), DefaultPriority: 3},
		{Server: base.Server, Topic: base.Topic, DefaultPriority: 0},
		{Server: base.Server, Topic: base.Topic, DefaultPriority: 6},
		{Server: base.Server, Topic: base.Topic, DefaultPriority: 3, Token: str("a b")},
		{Server: base.Server, Topic: base.Topic, DefaultPriority: 3, Token: str("a\r\nX: y")},
		{Server: base.Server, Topic: base.Topic, DefaultPriority: 3, Token: str(strings.Repeat("a", 600))},
		{Server: "http://8.8.8.8", Topic: base.Topic, DefaultPriority: 3},
	}
	for i, b := range bad {
		if _, err := b.apply(Settings{}); err == nil {
			t.Errorf("case %d accepted: %+v", i, b)
		}
	}
}

func TestEventsEnabledCoversEveryKind(t *testing.T) {
	all := Events{true, true, true, true, true, true, true, true, true}
	for _, k := range []Kind{KindPrintStarted, KindPrintFinished, KindPrintFailed, KindPrintPaused, KindHMSError,
		KindHMSWarning, KindFilamentRunout, KindNewDevice, KindLockout} {
		if !all.Enabled(k) || (Events{}).Enabled(k) {
			t.Errorf("kind %s is not wired to its switch", k)
		}
	}
	if all.Enabled("other") {
		t.Error("unknown kind must be off")
	}
}

func TestApplyRequiresTokenWhenServerChangesWithoutOne(t *testing.T) {
	prev := Settings{Server: "https://ntfy.example.com", Token: "tk_old"}
	in := Input{Server: "https://other.example.com", Topic: "pb", DefaultPriority: 3}
	_, err := in.apply(prev)
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != CodeTokenRequired || ve.Msg != "token opnieuw invullen bij ander serveradres" {
		t.Fatalf("err = %v", err)
	}
	in.Token = str("tk_new")
	if _, err := in.apply(prev); err != nil {
		t.Fatalf("new token with new server: %v", err)
	}
	in.Token = str("")
	if _, err := in.apply(prev); err != nil {
		t.Fatalf("explicit clear with new server: %v", err)
	}
	same := Input{Server: "https://ntfy.example.com/", Topic: "other", DefaultPriority: 3}
	if _, err := same.apply(prev); err != nil {
		t.Fatalf("same server (normalized) keeps token: %v", err)
	}
	if _, err := (Input{Server: "https://other.example.com", Topic: "pb", DefaultPriority: 3}).apply(Settings{Server: "https://ntfy.example.com"}); err != nil {
		t.Fatalf("no stored token, nothing to leak: %v", err)
	}
}

func TestTokenIsTrimmed(t *testing.T) {
	tok := " tk_abc123\n"
	got, err := Input{Server: "https://ntfy.example.com", Topic: "t1", Token: &tok, DefaultPriority: 3}.apply(Settings{})
	if err != nil || got.Token != "tk_abc123" {
		t.Fatalf("got %q, %v", got.Token, err)
	}
}

func TestTokenInvisibleEdgesTrimmed(t *testing.T) {
	tok := string(rune(0x200b)) + "tk_abc123" + string(rune(0xfeff))
	got, err := Input{Server: "https://ntfy.example.com", Topic: "t1", Token: &tok, DefaultPriority: 3}.apply(Settings{})
	if err != nil || got.Token != "tk_abc123" {
		t.Fatalf("got %q, %v", got.Token, err)
	}
}
