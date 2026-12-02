package auth

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

const storeLockFile = ".auth.lock"

// lockStore takes an exclusive advisory lock on the data directory's lock file and returns the
// release function. The server and the CLI take it around every reload, modify, save cycle of
// users.json and devices.json, so a revocation or a new device can never be overwritten by a
// writer that read the file earlier. flock locks belong to the open file, so this also
// serialises goroutines that each open the lock file.
func lockStore(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, storeLockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open store lock: %w", err)
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("lock store: %w", err)
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
