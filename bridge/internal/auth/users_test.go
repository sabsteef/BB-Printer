package auth

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newUsers(t *testing.T) (*Users, string) {
	t.Helper()
	dir := t.TempDir()
	u, err := openUsers(dir, testIter, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return u, dir
}

func TestUsersAddVerifyAndFilePermissions(t *testing.T) {
	u, dir := newUsers(t)
	pw, err := u.Add("Owner")
	if err != nil {
		t.Fatal(err)
	}
	usr, ok := u.Lookup("owner")
	if !ok || !u.verify(usr, pw) || u.verify(usr, pw+"x") {
		t.Fatal("password did not verify")
	}
	if _, ok := u.Lookup("  OWNER "); !ok {
		t.Fatal("lookup must normalize")
	}
	fi, err := os.Stat(filepath.Join(dir, usersFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("users.json mode %v err %v", fi.Mode(), err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, usersFile))
	if strings.Contains(string(raw), pw) {
		t.Fatal("clear password stored")
	}
	if _, err := u.Add("owner"); !errors.Is(err, ErrUserExists) {
		t.Fatalf("duplicate add: %v", err)
	}
}

func TestUsersRejectInvalidNames(t *testing.T) {
	u, _ := newUsers(t)
	for _, name := range []string{"", "ab", "has space", "UPPER/slash", "way-too-long-name-way-too-long-name-x", "emojié"} {
		if _, err := u.Add(name); err == nil {
			t.Errorf("name %q accepted", name)
		}
	}
}

func TestUsersResetPassword(t *testing.T) {
	u, _ := newUsers(t)
	old, _ := u.Add("owner")
	fresh, err := u.ResetPassword("owner")
	if err != nil || fresh == old {
		t.Fatalf("reset: %v", err)
	}
	usr, _ := u.Lookup("owner")
	if u.verify(usr, old) || !u.verify(usr, fresh) {
		t.Fatal("old password must stop working")
	}
	if _, err := u.ResetPassword("ghost"); !errors.Is(err, ErrNoSuchUser) {
		t.Fatalf("reset unknown: %v", err)
	}
}

func TestUsersReloadWhenAnotherProcessWrites(t *testing.T) {
	a, dir := newUsers(t)
	b, err := openUsers(dir, testIter, time.Now) // the CLI
	if err != nil {
		t.Fatal(err)
	}
	pw, err := b.Add("late")
	if err != nil {
		t.Fatal(err)
	}
	usr, ok := a.Lookup("late")
	if !ok || !a.verify(usr, pw) || a.Count() != 1 {
		t.Fatal("running store did not pick up the new account")
	}
}

func TestUsersCorruptFilesFailLoudly(t *testing.T) {
	for name, content := range map[string]string{
		"not json":      "{",
		"unknown field": `{"version":1,"users":[],"extra":1}`,
		"bad version":   `{"version":2,"users":[]}`,
		"bad hash":      `{"version":1,"users":[{"name":"owner","hash":"plain"}]}`,
		"bad name":      `{"version":1,"users":[{"name":"../x","hash":"$pbkdf2-sha256$i=1000$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, usersFile), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := openUsers(dir, testIter, time.Now); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}
