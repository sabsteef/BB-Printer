package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	printerFile = "printer.json"
	tokenFile   = "token"
)

// LoadPrinter returns the stored printer settings and whether any are stored.
func LoadPrinter(dataDir string) (Printer, bool, error) {
	data, err := os.ReadFile(filepath.Join(dataDir, printerFile))
	if errors.Is(err, os.ErrNotExist) {
		return Printer{}, false, nil
	}
	if err != nil {
		return Printer{}, false, fmt.Errorf("read printer settings: %w", err)
	}
	var p Printer
	if err := json.Unmarshal(data, &p); err != nil {
		return Printer{}, false, fmt.Errorf("parse printer settings: %w", err)
	}
	if err := p.Validate(); err != nil {
		return Printer{}, false, fmt.Errorf("stored printer settings invalid: %w", err)
	}
	return p, true, nil
}

func SavePrinter(dataDir string, p Printer) error {
	if err := p.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("encode printer settings: %w", err)
	}
	return WriteSecretFile(dataDir, printerFile, data)
}

// Token returns the API token: envToken if set, otherwise the stored token, generating
// and storing a new random one on first use. created reports whether it was just generated.
func Token(dataDir, envToken string) (token string, created bool, err error) {
	if envToken != "" {
		return envToken, false, nil
	}
	data, err := os.ReadFile(filepath.Join(dataDir, tokenFile))
	if err == nil {
		if t := strings.TrimSpace(string(data)); len(t) >= minTokenLength {
			return t, false, nil
		}
		return "", false, errors.New("stored token is too short; delete it to generate a new one")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", false, fmt.Errorf("read token: %w", err)
	}
	t, err := newToken(dataDir)
	return t, err == nil, err
}

// RotateToken replaces the stored API token; the running process keeps the old one until it restarts.
func RotateToken(dataDir string) error {
	_, err := newToken(dataDir)
	return err
}

func newToken(dataDir string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	t := hex.EncodeToString(buf)
	if err := WriteSecretFile(dataDir, tokenFile, []byte(t+"\n")); err != nil {
		return "", err
	}
	return t, nil
}

// WriteSecretFile atomically replaces name in dir with a 0600 file.
func WriteSecretFile(dir, name string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", name, err)
	}
	// Flush the data before the rename so a crash never leaves an empty or partial file in place.
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", name, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

// syncDir makes a rename durable. Filesystems that cannot sync a directory (EINVAL) are tolerated.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) {
		return err
	}
	return nil
}

// QuarantineFile renames dir/name to name.corrupt-<unix time> so an unreadable file is kept for
// inspection and never overwritten silently. It returns the new name.
func QuarantineFile(dir, name string, now time.Time) (string, error) {
	aside := fmt.Sprintf("%s.corrupt-%d", name, now.Unix())
	if err := os.Rename(filepath.Join(dir, name), filepath.Join(dir, aside)); err != nil {
		return "", fmt.Errorf("set aside %s: %w", name, err)
	}
	return aside, nil
}
