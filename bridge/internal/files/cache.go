package files

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const tmpPrefix = ".tmp-"

// cache keeps downloaded 3MF files (and their parsed metadata) so metadata and thumbnails need no
// FTPS transfer. Entries are keyed by remote identity, size and mtime, so a changed file gets a
// new key. The least recently used entries go first once the byte cap is exceeded.
type cache struct {
	dir string
	max int64
	// onEvict is told the key of every entry the cache drops. It must not call back into the cache.
	onEvict  func(key string)
	mu       sync.Mutex
	reserved int64 // bytes promised to downloads in flight
}

// newCache creates dir and removes temp files left by an earlier run.
func newCache(dir string, max int64) (*cache, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create cache dir: %w", err)
	}
	if err := removeTemps(dir); err != nil {
		return nil, err
	}
	return &cache{dir: dir, max: max}, nil
}

func removeTemps(dir string) error {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read %s: %w", dir, err)
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), tmpPrefix) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	return nil
}

// cacheKey derives the entry name. It is a hash, so client input never reaches a file name. gen is
// the file's generation, bumped whenever the bridge replaces or deletes it, so a same-size
// replacement within the printer's one-minute mtime resolution still gets a new key.
func cacheKey(st Storage, dir Dir, name string, size int64, mod time.Time, gen uint64) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%s\x00%d\x00%d\x00%d", st, dir, name, size, mod.Unix(), gen)))
	return hex.EncodeToString(h[:])
}

func (c *cache) file(key string) string { return filepath.Join(c.dir, key+".3mf") }
func (c *cache) meta(key string) string { return filepath.Join(c.dir, key+".json") }

// open returns the cached archive and marks it recently used.
func (c *cache) open(key string) (*os.File, int64, error) {
	f, err := os.Open(c.file(key))
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	now := time.Now()
	_ = os.Chtimes(c.file(key), now, now)
	return f, st.Size(), nil
}

// newTemp opens a temp file inside the cache dir (same filesystem, so put can rename).
func (c *cache) newTemp() (*os.File, error) {
	return os.CreateTemp(c.dir, tmpPrefix+"*")
}

// put moves a finished temp file into the cache under key and evicts old entries.
func (c *cache) put(key, tmp string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.Rename(tmp, c.file(key)); err != nil {
		return err
	}
	c.evictLocked(c.max, key)
	return nil
}

// reserve promises room for a download of n bytes, evicting old entries if needed. It fails with
// ErrTooLarge when n cannot fit next to the other reservations. Release when the download ends.
func (c *cache) reserve(n int64) (release func(), err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n < 0 || c.reserved+n > c.max {
		return nil, ErrTooLarge
	}
	if !c.evictLocked(c.max-c.reserved-n, "") {
		return nil, ErrTooLarge
	}
	c.reserved += n
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			c.reserved -= n
			c.mu.Unlock()
		})
	}, nil
}

func (c *cache) putMeta(key string, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	tmp, err := os.CreateTemp(c.dir, tmpPrefix+"*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return werr
	}
	if err := os.Rename(tmp.Name(), c.meta(key)); err != nil {
		return err
	}
	c.evictLocked(c.max, key)
	return nil
}

func (c *cache) readMeta(key string) ([]byte, error) { return os.ReadFile(c.meta(key)) }

type group struct {
	stem  string
	size  int64
	newer time.Time
}

// evictLocked removes whole entries (archive plus metadata), oldest first, until the stored bytes
// are within limit. The entry keep is never evicted. It reports whether the limit holds afterwards.
func (c *cache) evictLocked(limit int64, keep string) bool {
	ents, err := os.ReadDir(c.dir)
	if err != nil {
		return false
	}
	groups := map[string]*group{}
	var total int64
	for _, e := range ents {
		if e.IsDir() || strings.HasPrefix(e.Name(), tmpPrefix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		g := groups[stem]
		if g == nil {
			g = &group{stem: stem}
			groups[stem] = g
		}
		g.size += info.Size()
		total += info.Size()
		if info.ModTime().After(g.newer) {
			g.newer = info.ModTime()
		}
	}
	if total <= limit {
		return true
	}
	order := make([]*group, 0, len(groups))
	for _, g := range groups {
		order = append(order, g)
	}
	sort.Slice(order, func(i, j int) bool { return order[i].newer.Before(order[j].newer) })
	for _, g := range order {
		if total <= limit {
			return true
		}
		if g.stem == keep {
			continue
		}
		_ = os.Remove(filepath.Join(c.dir, g.stem+".3mf"))
		_ = os.Remove(filepath.Join(c.dir, g.stem+".json"))
		total -= g.size
		if c.onEvict != nil {
			c.onEvict(g.stem)
		}
	}
	return total <= limit
}
