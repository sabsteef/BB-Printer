package files

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"bbprinter/internal/ftps"
)

func TestListFiltersSortsAndClassifies(t *testing.T) {
	r := newRig(t)
	r.fs.put("/old.3mf", []byte("a"), 3*time.Hour)
	r.fs.put("/new.gcode.3mf", []byte("bb"), time.Hour)
	r.fs.put("/.hidden.3mf", []byte("x"), 0)
	r.fs.put("/bad\x00name.3mf", []byte("x"), 0)
	r.fs.put("/clip.mp4", []byte("v"), 2*time.Hour)
	r.fs.dirs["/cache"] = true

	got, err := r.svc.List(context.Background(), StorageUSB, DirRoot)
	if err != nil {
		t.Fatal(err)
	}
	if want := "new.gcode.3mf,clip.mp4,old.3mf"; listNames(got) != want {
		t.Fatalf("files = %s, want %s (newest first, no folders or unusable names)", listNames(got), want)
	}
	byName := map[string]Entry{}
	for _, e := range got.Files {
		byName[e.Name] = e
	}
	if byName["new.gcode.3mf"].Kind != "3mf" || byName["clip.mp4"].Kind != "mp4" || byName["new.gcode.3mf"].Size != 2 {
		t.Fatalf("entries = %+v", byName)
	}
	if byName["new.gcode.3mf"].Printable != nil {
		t.Fatal("printable must be unknown before metadata is cached")
	}
	if got.Storage != StorageUSB || got.Dir != DirRoot || got.FreeBytes != nil {
		t.Fatalf("listing header = %+v", got)
	}
}

func TestListEmptyReturnsEmptyArrayNotNull(t *testing.T) {
	r := newRig(t)
	got, err := r.svc.List(context.Background(), StorageUSB, DirRoot)
	if err != nil || got.Files == nil || len(got.Files) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestListStorageAndDirErrors(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*rig)
		dir   Dir
		want  error // nil means success with an empty list
	}{
		{"stick not inserted", func(r *rig) { r.present = false }, DirRoot, ErrNoStorage},
		{"root refused", func(r *rig) { r.fs.rootErr = reply550() }, DirRoot, ErrNoStorage},
		{"missing subdirectory is empty", func(*rig) {}, DirTimelapse, nil},
		{"state unknown is tried anyway", func(r *rig) { r.present, r.known = false, false }, DirRoot, nil},
		{"transport failure", func(r *rig) { r.fs.rootErr = errors.New("reset") }, DirRoot, ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			tc.setup(r)
			got, err := r.svc.List(context.Background(), StorageUSB, tc.dir)
			if !errors.Is(err, tc.want) || (tc.want == nil && len(got.Files) != 0) {
				t.Fatalf("got %+v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestServiceMapsPoolErrors(t *testing.T) {
	cases := []struct {
		name string
		dial error
		want error
	}{
		{"not configured", ftps.ErrNotConfigured, ErrNotConfigured},
		{"dial failure", errors.New("dial tcp: refused"), ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pool := ftps.NewPool(func() (ftps.Client, error) { return nil, tc.dial }, ftps.PoolOptions{})
			svc, err := New(context.Background(), Options{DataDir: t.TempDir(), Pool: pool})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.List(context.Background(), StorageUSB, DirRoot); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestServiceBusyWhenSessionTaken(t *testing.T) {
	r := newRig(t)
	hold, release := make(chan struct{}), make(chan struct{})
	pool := ftps.NewPool(func() (ftps.Client, error) { return r.fs, nil }, ftps.PoolOptions{BusyWait: 30 * time.Millisecond})
	svc, _ := New(context.Background(), Options{DataDir: t.TempDir(), Pool: pool})
	go pool.Do(context.Background(), func(ftps.Client) error { close(hold); <-release; return nil })
	<-hold
	defer close(release)
	if _, err := svc.List(context.Background(), StorageUSB, DirRoot); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
}

func TestDownloadStreamsFile(t *testing.T) {
	r := newRig(t)
	body := bytes.Repeat([]byte("z"), 100_000)
	r.fs.put("/big.gcode.3mf", body, 0)
	var out bytes.Buffer
	var seen Entry
	err := r.svc.Download(context.Background(), StorageUSB, DirRoot, "big.gcode.3mf", func(e Entry) io.Writer { seen = e; return &out })
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), body) || seen.Size != uint64(len(body)) || seen.Name != "big.gcode.3mf" {
		t.Fatalf("entry %+v, %d bytes", seen, out.Len())
	}
}

func TestDownloadAndDeleteErrors(t *testing.T) {
	r := newRig(t)
	r.fs.put("/a.3mf", []byte("a"), 0)
	r.fs.put("/model/m.3mf", []byte("m"), 0)
	r.fs.dirs["/model"] = true
	r.fs.dirs["/folder"] = true
	never := func(Entry) io.Writer { t.Fatal("writer requested for a failed lookup"); return io.Discard }

	cases := []struct {
		name string
		run  func() error
		want error
	}{
		{"download missing", func() error {
			return r.svc.Download(context.Background(), StorageUSB, DirRoot, "zzz.3mf", never)
		}, ErrNotFound},
		{"download a folder", func() error {
			return r.svc.Download(context.Background(), StorageUSB, DirRoot, "folder", never)
		}, ErrInvalid},
		{"download traversal", func() error {
			return r.svc.Download(context.Background(), StorageUSB, DirRoot, "../a.3mf", never)
		}, ErrInvalid},
		{"download unknown dir", func() error {
			return r.svc.Download(context.Background(), StorageUSB, "x", "a.3mf", never)
		}, ErrInvalid},
		{"delete missing", func() error { return r.svc.Delete(context.Background(), StorageUSB, DirRoot, "zzz.3mf") }, ErrNotFound},
		{"delete a folder", func() error { return r.svc.Delete(context.Background(), StorageUSB, DirRoot, "folder") }, ErrInvalid},
		{"delete in model dir", func() error { return r.svc.Delete(context.Background(), StorageUSB, DirModel, "m.3mf") }, ErrInvalid},
		{"delete traversal", func() error { return r.svc.Delete(context.Background(), StorageUSB, DirCache, "../a.3mf") }, ErrInvalid},
		{"delete crlf", func() error { return r.svc.Delete(context.Background(), StorageUSB, DirRoot, "a.3mf\r\nDELE b") }, ErrInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
	if !r.fs.has("/a.3mf") || !r.fs.has("/model/m.3mf") || len(r.fs.deletes) != 0 {
		t.Fatalf("a refused delete touched the storage: %v", r.fs.deletes)
	}
}

func TestDeleteRemovesFile(t *testing.T) {
	r := newRig(t)
	r.fs.put("/a.3mf", []byte("a"), 0)
	r.fs.dirs["/timelapse"] = true
	r.fs.put("/timelapse/v.mp4", []byte("v"), 0)
	for _, tc := range []struct {
		dir  Dir
		name string
		path string
	}{{DirRoot, "a.3mf", "/a.3mf"}, {DirTimelapse, "v.mp4", "/timelapse/v.mp4"}} {
		if err := r.svc.Delete(context.Background(), StorageUSB, tc.dir, tc.name); err != nil {
			t.Fatal(err)
		}
		if r.fs.has(tc.path) {
			t.Fatalf("%s still exists", tc.path)
		}
	}
}

func TestDownloadFailsWhenNoStorage(t *testing.T) {
	r := newRig(t)
	r.present = false
	err := r.svc.Download(context.Background(), StorageUSB, DirRoot, "a.3mf", func(Entry) io.Writer { return io.Discard })
	if !errors.Is(err, ErrNoStorage) {
		t.Fatalf("err = %v", err)
	}
	if err := r.svc.Delete(context.Background(), StorageUSB, DirRoot, "a.3mf"); !errors.Is(err, ErrNoStorage) {
		t.Fatalf("delete err = %v", err)
	}
}
