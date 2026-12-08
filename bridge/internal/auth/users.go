package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"bbprinter/internal/config"
)

const usersFile = "users.json"

var usernamePattern = regexp.MustCompile(`^[a-z0-9._-]{3,32}$`)

// ErrUserExists and ErrNoSuchUser are returned by the account management calls.
var (
	ErrUserExists = errors.New("user already exists")
	ErrNoSuchUser = errors.New("no such user")
)

// User is a local account. The hash never leaves this package except via the file.
type User struct {
	Name    string    `json:"name"`
	Hash    string    `json:"hash"`
	Created time.Time `json:"created"`
	Changed time.Time `json:"changed"`
}

type usersDoc struct {
	Version int    `json:"version"`
	Users   []User `json:"users"`
}

// Users is the account store backed by users.json. The CLI is a second process writing the same
// file, so every read first checks whether the file changed on disk.
type Users struct {
	dir           string
	minIterations int
	iterations    int
	now           func() time.Time

	mu    sync.Mutex
	stamp fileStamp
	users map[string]User
}

// OpenUsers loads users.json from dir. A missing file is an empty store; a corrupt one is an error.
func OpenUsers(dir string) (*Users, error) {
	return openUsers(dir, DefaultIterations, time.Now)
}

func openUsers(dir string, iterations int, now func() time.Time) (*Users, error) {
	u := &Users{dir: dir, iterations: iterations, minIterations: iterations, now: now}
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := u.reload(true); err != nil {
		return nil, err
	}
	return u, nil
}

// reload re-reads the file when it changed (or when force is set). Callers hold u.mu.
func (u *Users) reload(force bool) error {
	path := filepath.Join(u.dir, usersFile)
	stamp, err := stampOf(path)
	if err != nil {
		return fmt.Errorf("stat %s: %w", usersFile, err)
	}
	if !force && stamp == u.stamp {
		return nil
	}
	users := map[string]User{}
	if stamp.exists {
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", usersFile, err)
		}
		var doc usersDoc
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&doc); err != nil {
			return fmt.Errorf("parse %s: %w", usersFile, err)
		}
		if doc.Version != 1 {
			return fmt.Errorf("%s: unsupported version %d", usersFile, doc.Version)
		}
		for _, usr := range doc.Users {
			if !usernamePattern.MatchString(usr.Name) {
				return fmt.Errorf("%s: invalid user name", usersFile)
			}
			if _, err := parseHash(usr.Hash, 1); err != nil {
				return fmt.Errorf("%s: user %q: %w", usersFile, usr.Name, err)
			}
			users[usr.Name] = usr
		}
	}
	u.users, u.stamp = users, stamp
	return nil
}

func (u *Users) save() error {
	doc := usersDoc{Version: 1, Users: make([]User, 0, len(u.users))}
	for _, usr := range u.users {
		doc.Users = append(doc.Users, usr)
	}
	sort.Slice(doc.Users, func(i, j int) bool { return doc.Users[i].Name < doc.Users[j].Name })
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := config.WriteSecretFile(u.dir, usersFile, append(data, '\n')); err != nil {
		return err
	}
	stamp, err := stampOf(filepath.Join(u.dir, usersFile))
	if err != nil {
		return err
	}
	u.stamp = stamp
	return nil
}

// normalizeName lower-cases and trims a login name.
func normalizeName(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// Lookup returns the user for a login name. A reload failure keeps the last good data.
func (u *Users) Lookup(name string) (User, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	_ = u.reload(false)
	usr, ok := u.users[normalizeName(name)]
	return usr, ok
}

// Count returns the number of accounts.
func (u *Users) Count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	_ = u.reload(false)
	return len(u.users)
}

// Names lists account names in order.
func (u *Users) Names() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	_ = u.reload(false)
	names := make([]string, 0, len(u.users))
	for n := range u.users {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Add creates an account with a random password and returns that password; it is not stored in clear.
func (u *Users) Add(name string) (string, error) { return u.add(name, "") }

// AddWithPassword creates an account with a caller-chosen password (at least MinPasswordLength).
func (u *Users) AddWithPassword(name, password string) error {
	_, err := u.add(name, password)
	return err
}

func (u *Users) add(name, password string) (string, error) {
	if err := checkChosen(password); err != nil {
		return "", err
	}
	name = normalizeName(name)
	if !usernamePattern.MatchString(name) {
		return "", errors.New("user name must be 3-32 characters of a-z, 0-9, '.', '_' or '-'")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	unlock, err := lockStore(u.dir)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := u.reload(true); err != nil {
		return "", err
	}
	if _, ok := u.users[name]; ok {
		return "", ErrUserExists
	}
	return u.setLocked(name, time.Time{}, password)
}

// ResetPassword replaces the password of an existing account with a new random one. The changed
// hash also clears any login lock the running server holds for the account.
func (u *Users) ResetPassword(name string) (string, error) { return u.reset(name, "") }

// SetPassword replaces the password of an existing account with a caller-chosen one.
func (u *Users) SetPassword(name, password string) error {
	_, err := u.reset(name, password)
	return err
}

func (u *Users) reset(name, password string) (string, error) {
	if err := checkChosen(password); err != nil {
		return "", err
	}
	name = normalizeName(name)
	u.mu.Lock()
	defer u.mu.Unlock()
	unlock, err := lockStore(u.dir)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := u.reload(true); err != nil {
		return "", err
	}
	usr, ok := u.users[name]
	if !ok {
		return "", ErrNoSuchUser
	}
	return u.setLocked(name, usr.Created, password)
}

// MinPasswordLength is the minimum length of a caller-chosen password.
const MinPasswordLength = 12

// checkChosen validates a caller-chosen password; empty means "generate one".
func checkChosen(password string) error {
	if password == "" {
		return nil
	}
	if len(password) < MinPasswordLength {
		return fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	}
	if len(password) > maxPasswordLength {
		return fmt.Errorf("password must be at most %d characters", maxPasswordLength)
	}
	return nil
}

func (u *Users) setLocked(name string, created time.Time, password string) (string, error) {
	if password == "" {
		var err error
		if password, err = generatePassword(); err != nil {
			return "", err
		}
	}
	hash, err := hashPassword(password, u.iterations)
	if err != nil {
		return "", err
	}
	now := u.now().UTC()
	if created.IsZero() {
		created = now
	}
	next := make(map[string]User, len(u.users)+1)
	for k, v := range u.users {
		next[k] = v
	}
	next[name] = User{Name: name, Hash: hash, Created: created, Changed: now}
	prev := u.users
	u.users = next
	if err := u.save(); err != nil {
		u.users = prev
		return "", err
	}
	return password, nil
}

// verify checks a password against a stored user hash.
func (u *Users) verify(usr User, password string) bool {
	return verifyPassword(password, usr.Hash, u.minIterations)
}
