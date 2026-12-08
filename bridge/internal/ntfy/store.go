package ntfy

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"bbprinter/internal/config"
)

const fileName = "ntfy.json"

// store keeps the settings in memory and in dataDir/ntfy.json (0600).
type store struct {
	dir string
	mu  sync.RWMutex
	cur Settings
}

// openStore never fails: an unreadable or invalid file is set aside and the bridge starts unconfigured.
func openStore(dir string, log *slog.Logger, now func() time.Time) *store {
	s := &store{dir: dir}
	data, err := os.ReadFile(filepath.Join(dir, fileName))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return s
	case err != nil:
		log.Warn("ntfy settings unreadable; ntfy stays off", "err", err)
		return s
	}
	var cur Settings
	err = json.Unmarshal(data, &cur)
	if err == nil {
		err = cur.validate()
	}
	if err != nil {
		aside, qerr := config.QuarantineFile(dir, fileName, now())
		log.Warn("ntfy settings invalid; ntfy stays off until reconfigured", "set_aside_as", aside, "quarantine_err", qerr)
		return s
	}
	s.cur = cur
	return s
}

func (s *store) get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cur
}

func (s *store) put(next Settings) error {
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := config.WriteSecretFile(s.dir, fileName, data); err != nil {
		return err
	}
	s.cur = next
	return nil
}

func (s *store) clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(filepath.Join(s.dir, fileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s.cur = Settings{}
	return nil
}
