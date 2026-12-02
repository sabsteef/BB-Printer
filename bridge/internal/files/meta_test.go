package files

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMetaFetchesInBackgroundThenServesFromCache(t *testing.T) {
	r := newRig(t)
	r.fs.put("/benchy.gcode.3mf", build3MF(t, true), 0)

	if _, err := r.svc.Meta(context.Background(), StorageUSB, DirRoot, "benchy.gcode.3mf"); !errors.Is(err, ErrFetching) {
		t.Fatalf("first call = %v, want ErrFetching", err)
	}
	m, err := r.metaEventually(t, "benchy.gcode.3mf")
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "benchy.gcode.3mf" || m.PrinterModel != "O1D" || len(m.Plates) != 1 || !m.Plates[0].Sliced || m.Plates[0].Index != 1 {
		t.Fatalf("meta = %+v", m)
	}
	if o := m.Plates[0].Objects; len(o) != 1 || o[0].ID != 101 {
		t.Fatalf("objects = %+v", o)
	}
	retrsBefore, _ := r.fs.counts()
	for range 3 {
		if _, err := r.svc.Meta(context.Background(), StorageUSB, DirRoot, "benchy.gcode.3mf"); err != nil {
			t.Fatal(err)
		}
	}
	if retrs, _ := r.fs.counts(); retrs != retrsBefore {
		t.Fatalf("cached metadata triggered %d extra downloads", retrs-retrsBefore)
	}

	l, _ := r.svc.List(context.Background(), StorageUSB, DirRoot)
	if p := l.Files[0].Printable; p == nil || !*p {
		t.Fatalf("printable after meta = %v, want true", p)
	}
}

func TestMetaConcurrentRequestsShareOneDownload(t *testing.T) {
	r := newRig(t)
	r.fs.put("/a.3mf", build3MF(t, true), 0)
	for range 5 {
		_, _ = r.svc.Meta(context.Background(), StorageUSB, DirRoot, "a.3mf")
	}
	if _, err := r.metaEventually(t, "a.3mf"); err != nil {
		t.Fatal(err)
	}
	if retrs, _ := r.fs.counts(); retrs != 1 {
		t.Fatalf("downloads = %d, want 1", retrs)
	}
}

func TestMetaOfUnslicedFileIsNotPrintable(t *testing.T) {
	r := newRig(t)
	r.fs.put("/u.3mf", build3MF(t, false), 0)
	m, err := r.metaEventually(t, "u.3mf")
	if err != nil || m.Printable() {
		t.Fatalf("meta = %+v, err = %v", m, err)
	}
	l, _ := r.svc.List(context.Background(), StorageUSB, DirRoot)
	if p := l.Files[0].Printable; p == nil || *p {
		t.Fatalf("printable = %v, want false", p)
	}
}

func TestMetaErrors(t *testing.T) {
	cases := []struct {
		name  string
		file  string
		data  []byte
		dir   Dir
		query string
		want  error
	}{
		{"missing file", "gone.3mf", nil, DirRoot, "gone.3mf", ErrNotFound},
		{"not a zip", "x.3mf", []byte("this is not a zip"), DirRoot, "x.3mf", ErrUnsupported},
		{"not a 3mf by name", "x.gcode", []byte("G28"), DirRoot, "x.gcode", ErrUnsupported},
		{"traversal", "", nil, DirRoot, "../x.3mf", ErrInvalid},
		{"unknown dir", "", nil, "nope", "x.3mf", ErrInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			if tc.file != "" && tc.data != nil {
				r.fs.put("/"+tc.file, tc.data, 0)
			}
			deadline := time.Now().Add(3 * time.Second)
			for {
				_, err := r.svc.Meta(context.Background(), StorageUSB, tc.dir, tc.query)
				if errors.Is(err, tc.want) {
					return
				}
				if !errors.Is(err, ErrFetching) || time.Now().After(deadline) {
					t.Fatalf("err = %v, want %v", err, tc.want)
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}

func TestMetaRefusesFilesAboveCachePerFileCap(t *testing.T) {
	r := newRig(t, func(o *Options) { o.CacheMaxBytes = 1000 })
	r.fs.put("/big.3mf", bytes.Repeat([]byte("a"), 600), 0)
	if _, err := r.svc.Meta(context.Background(), StorageUSB, DirRoot, "big.3mf"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if retrs, _ := r.fs.counts(); retrs != 0 {
		t.Fatal("an oversized file must not be downloaded")
	}
}

func TestThumbnail(t *testing.T) {
	r := newRig(t)
	r.fs.put("/a.3mf", build3MF(t, true), 0)
	deadline := time.Now().Add(3 * time.Second)
	var data []byte
	for {
		var err error
		data, err = r.svc.Thumbnail(context.Background(), StorageUSB, DirRoot, "a.3mf", 1)
		if !errors.Is(err, ErrFetching) {
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still fetching")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("not a png: %v", err)
	}
	for _, tc := range []struct {
		plate int
		want  error
	}{{2, ErrNotFound}, {0, ErrInvalid}, {-3, ErrInvalid}} {
		if _, err := r.svc.Thumbnail(context.Background(), StorageUSB, DirRoot, "a.3mf", tc.plate); !errors.Is(err, tc.want) {
			t.Errorf("plate %d: err = %v, want %v", tc.plate, err, tc.want)
		}
	}
}

func TestCacheEvictsLeastRecentlyUsed(t *testing.T) {
	dir := t.TempDir()
	c, err := newCache(dir, 250)
	if err != nil {
		t.Fatal(err)
	}
	put := func(key string, size int, age time.Duration) {
		tmp, err := c.newTemp()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = tmp.Write(bytes.Repeat([]byte("x"), size))
		_ = tmp.Close()
		if err := c.put(key, tmp.Name()); err != nil {
			t.Fatal(err)
		}
		when := time.Now().Add(-age)
		_ = os.Chtimes(c.file(key), when, when)
	}
	put("old", 100, 3*time.Hour)
	put("mid", 100, 2*time.Hour)
	// "old" is read again, so "mid" is now the least recently used.
	f, _, err := c.open("old")
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	put("new", 100, 0)

	exists := func(key string) bool { _, err := os.Stat(c.file(key)); return err == nil }
	if exists("mid") || !exists("old") || !exists("new") {
		t.Fatalf("old=%v mid=%v new=%v; want mid evicted only", exists("old"), exists("mid"), exists("new"))
	}
}

func TestCacheNeverEvictsTheEntryJustStored(t *testing.T) {
	c, _ := newCache(t.TempDir(), 10)
	tmp, _ := c.newTemp()
	_, _ = tmp.Write(bytes.Repeat([]byte("x"), 100))
	_ = tmp.Close()
	if err := c.put("big", tmp.Name()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.file("big")); err != nil {
		t.Fatalf("fresh entry evicted: %v", err)
	}
}

func TestCacheKeyChangesWithSizeAndMtime(t *testing.T) {
	base := cacheKey(StorageUSB, DirRoot, "a.3mf", 10, epoch, 0)
	for name, k := range map[string]string{
		"size":  cacheKey(StorageUSB, DirRoot, "a.3mf", 11, epoch, 0),
		"mtime": cacheKey(StorageUSB, DirRoot, "a.3mf", 10, epoch.Add(time.Minute), 0),
		"name":  cacheKey(StorageUSB, DirRoot, "b.3mf", 10, epoch, 0),
		"dir":   cacheKey(StorageUSB, DirCache, "a.3mf", 10, epoch, 0),
		"gen":   cacheKey(StorageUSB, DirRoot, "a.3mf", 10, epoch, 1),
	} {
		if k == base {
			t.Errorf("key unchanged when %s differs", name)
		}
	}
	if len(base) != 64 {
		t.Fatalf("key %q is not a sha256 hex digest", base)
	}
}

func TestStartupRemovesLeftoverTempFiles(t *testing.T) {
	data := t.TempDir()
	cacheDir := filepath.Join(data, "cache", "3mf")
	upDir := filepath.Join(data, "tmp", "files")
	for _, d := range []string{cacheDir, upDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	keep := filepath.Join(cacheDir, "abc.3mf")
	junk := []string{filepath.Join(cacheDir, ".tmp-123"), filepath.Join(upDir, "up-1.3mf"), filepath.Join(upDir, "up-2.3mf")}
	for _, p := range append(junk, keep) {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := newRig(t, func(o *Options) { o.DataDir = data })
	_ = r
	for _, p := range junk {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s survived startup", p)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("finished cache entry removed: %v", err)
	}
}
