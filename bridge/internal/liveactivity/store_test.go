package liveactivity

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var tok = func(c string) string { return strings.Repeat(c, 64) }

func TestStorePersistsWithOwnerOnlyPermissions(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetStart("dev1", strings.ToUpper(tok("a"))); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUpdate("dev2", "act-1", tok("b")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, tokensFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", info, err)
	}
	again, err := OpenStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.StartTargets(); len(got) != 1 || got[0].DeviceID != "dev1" || got[0].Token != tok("a") {
		t.Fatalf("start targets %+v (token must be lower-cased)", got)
	}
	if got := again.UpdateTargets(); len(got) != 1 || got[0].ActivityID != "act-1" || got[0].DeviceID != "dev2" {
		t.Fatalf("update targets %+v", got)
	}
}

func TestStartTokenReplacesAndSkipsDevicesWithUpdateToken(t *testing.T) {
	s, _ := OpenStore(t.TempDir(), nil)
	_ = s.SetStart("dev1", tok("a"))
	_ = s.SetStart("dev1", tok("c"))
	if got := s.StartTargets(); len(got) != 1 || got[0].Token != tok("c") {
		t.Fatalf("start token not replaced: %+v", got)
	}
	_ = s.SetUpdate("dev1", "act", tok("d"))
	if got := s.StartTargets(); len(got) != 0 {
		t.Fatalf("device with an update token still a start target: %+v", got)
	}
}

func TestUpdateTokenLimitPerDevice(t *testing.T) {
	s, _ := OpenStore(t.TempDir(), nil)
	for _, id := range []string{"a1", "a2", "a3", "a4"} {
		if err := s.SetUpdate("dev1", id, tok("a")); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetUpdate("dev1", "a5", tok("a")); !errors.Is(err, ErrTooManyTokens) {
		t.Fatalf("5th token: %v", err)
	}
	if err := s.SetUpdate("dev1", "a1", tok("e")); err != nil {
		t.Fatalf("replacing an existing activity must work at the limit: %v", err)
	}
	if err := s.SetUpdate("dev2", "a5", tok("a")); err != nil {
		t.Fatalf("limit is per device: %v", err)
	}
}

func TestDeleteAndRemove(t *testing.T) {
	s, _ := OpenStore(t.TempDir(), nil)
	_ = s.SetStart("dev1", tok("a"))
	_ = s.SetUpdate("dev1", "act", tok("b"))
	_ = s.SetUpdate("dev2", "act", tok("c"))
	if err := s.DeleteUpdate("dev1", "act"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUpdate("nobody", "act"); err != nil {
		t.Fatal(err)
	}
	if got := s.UpdateTargets(); len(got) != 1 || got[0].DeviceID != "dev2" {
		t.Fatalf("after DeleteUpdate: %+v", got)
	}
	if err := s.RemoveToken(tok("a")); err != nil {
		t.Fatal(err)
	}
	if ids := s.DeviceIDs(); len(ids) != 1 || ids[0] != "dev2" {
		t.Fatalf("empty device must be pruned: %v", ids)
	}
	if err := s.RemoveToken(tok("c")); err != nil {
		t.Fatal(err)
	}
	_ = s.SetStart("dev3", tok("d"))
	if err := s.DeleteDevice("dev3"); err != nil {
		t.Fatal(err)
	}
	if ids := s.DeviceIDs(); len(ids) != 0 {
		t.Fatalf("store should be empty: %v", ids)
	}
}

func TestCorruptTokenFileIsSetAsideAndStoreStartsEmpty(t *testing.T) {
	dir := t.TempDir()
	const secret = "SECRETTOKENCONTENT"
	_ = os.WriteFile(filepath.Join(dir, tokensFile), []byte("{oops "+secret), 0o600)
	var logs strings.Builder
	s, err := OpenStore(dir, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("corrupt file must not stop the bridge: %v", err)
	}
	if len(s.DeviceIDs()) != 0 {
		t.Fatal("store must start empty")
	}
	if strings.Contains(logs.String(), secret) || !strings.Contains(logs.String(), "corrupt") {
		t.Fatalf("log %q", logs.String())
	}
	matches, _ := filepath.Glob(filepath.Join(dir, tokensFile+".corrupt-*"))
	if len(matches) != 1 {
		t.Fatalf("corrupt file not kept aside: %v", matches)
	}
	kept, _ := os.ReadFile(matches[0])
	if !strings.Contains(string(kept), secret) {
		t.Fatal("kept file must hold the original content")
	}
	if err := s.SetStart("dev1", tok("a")); err != nil {
		t.Fatalf("store unusable after recovery: %v", err)
	}
}

func TestFailedWriteLeavesStoreUnchanged(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, _ := OpenStore(dir, nil)
	_ = s.SetStart("dev1", tok("a"))
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Skip("cannot make dir read-only")
	}
	defer os.Chmod(dir, 0o700)
	if err := s.SetStart("dev1", tok("b")); err == nil {
		t.Skip("write succeeded (running as root?)")
	}
	if got := s.StartTargets(); got[0].Token != tok("a") {
		t.Fatalf("memory changed although the write failed: %+v", got)
	}
}
