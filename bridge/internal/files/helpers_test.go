package files

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"net/textproto"
	"path"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jlaffaye/ftp"

	"bbprinter/internal/ftps"
	"bbprinter/internal/threemf"
)

const sliceInfo = `<?xml version="1.0" encoding="UTF-8"?>
<config>
  <plate>
    <metadata key="index" value="1"/>
    <metadata key="printer_model_id" value="O1D"/>
    <metadata key="prediction" value="3120"/>
    <metadata key="weight" value="14.2"/>
    <object identify_id="101" name="Benchy" skipped="false"/>
    <filament id="1" type="PLA" color="#f2c230" used_m="4.7" used_g="14.2"/>
  </plate>
</config>`

// build3MF returns a tiny synthetic 3MF. Unsliced files carry no gcode.
func build3MF(t testing.TB, sliced bool) []byte {
	t.Helper()
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewNRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	entries := map[string][]byte{
		"[Content_Types].xml":        []byte("<Types/>"),
		"Metadata/slice_info.config": []byte(sliceInfo),
		"Metadata/plate_1.png":       img.Bytes(),
	}
	if sliced {
		entries["Metadata/plate_1.gcode"] = []byte("G28\n")
	}
	names := make([]string, 0, len(entries))
	for n := range entries {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range names {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(entries[n])
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fakeFS is an in-memory printer storage implementing ftps.Client. The same value serves every dial.
type fakeFS struct {
	mu      sync.Mutex
	files   map[string][]byte
	mod     map[string]time.Time
	dirs    map[string]bool
	rootErr error         // returned by List("/")
	storErr error         // returned (after reading the body) by Stor
	gate    chan struct{} // when set, Stor blocks until it is closed
	inStor  chan struct{} // receives a value when Stor has started
	retrs   int
	lists   int
	stors   []string
	deletes []string
	renames [][2]string

	retrBlock bool   // Retr waits for its context to end, like a printer that stalls mid-transfer
	renameErr error  // returned by Rename
	onStor    func() // called once Stor has begun, with no lock held
	onList    func() // called at the start of every List, with no lock held
}

func newFakeFS() *fakeFS {
	return &fakeFS{files: map[string][]byte{}, mod: map[string]time.Time{}, dirs: map[string]bool{"/": true}}
}

var epoch = time.Date(2026, 11, 30, 10, 12, 0, 0, time.UTC)

func (f *fakeFS) put(p string, data []byte, age time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[p] = data
	f.mod[p] = epoch.Add(-age)
}

func (f *fakeFS) has(p string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.files[p]
	return ok
}

func (f *fakeFS) get(p string) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.files[p]
}

func (f *fakeFS) counts() (retrs, lists int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.retrs, f.lists
}

func reply550() error { return &textproto.Error{Code: 550, Msg: "not found"} }

func (f *fakeFS) List(dir string) ([]*ftp.Entry, error) {
	f.mu.Lock()
	hook := f.onList
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lists++
	if dir == "/" && f.rootErr != nil {
		return nil, f.rootErr
	}
	if !f.dirs[dir] {
		return nil, reply550()
	}
	var out []*ftp.Entry
	for p, d := range f.files {
		if path.Dir(p) == dir {
			out = append(out, &ftp.Entry{Name: path.Base(p), Size: uint64(len(d)), Time: f.mod[p], Type: ftp.EntryTypeFile})
		}
	}
	for p := range f.dirs {
		if p != "/" && path.Dir(p) == dir {
			out = append(out, &ftp.Entry{Name: path.Base(p), Type: ftp.EntryTypeFolder, Time: epoch})
		}
	}
	return out, nil
}

func (f *fakeFS) Retr(ctx context.Context, p string, w io.Writer) (int64, error) {
	f.mu.Lock()
	f.retrs++
	data, ok := f.files[p]
	block := f.retrBlock
	f.mu.Unlock()
	if !ok {
		return 0, reply550()
	}
	if block {
		<-ctx.Done()
		return 0, context.Cause(ctx)
	}
	n, err := w.Write(data)
	return int64(n), err
}

func (f *fakeFS) Stor(ctx context.Context, p string, r io.Reader) error {
	f.mu.Lock()
	gate, in, hook := f.gate, f.inStor, f.onStor
	f.stors = append(f.stors, p)
	f.mu.Unlock()
	if in != nil {
		in <- struct{}{}
	}
	if hook != nil {
		hook()
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.storErr != nil {
		f.files[p] = data[:len(data)/2] // a partial file stays behind, like on a dropped connection
		return f.storErr
	}
	f.files[p] = data
	f.mod[p] = epoch
	return nil
}

func (f *fakeFS) Rename(from, to string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.renameErr != nil {
		return f.renameErr
	}
	data, ok := f.files[from]
	if !ok {
		return reply550()
	}
	f.renames = append(f.renames, [2]string{from, to})
	f.files[to], f.mod[to] = data, epoch
	delete(f.files, from)
	return nil
}

func (f *fakeFS) Delete(p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, p)
	if _, ok := f.files[p]; !ok {
		return reply550()
	}
	delete(f.files, p)
	return nil
}

func (f *fakeFS) Ping() error  { return nil }
func (f *fakeFS) Close() error { return nil }

var _ ftps.Client = (*fakeFS)(nil)

// rig bundles a service with its fake printer storage.
type rig struct {
	svc     *Service
	fs      *fakeFS
	dataDir string
	present bool
	known   bool
	free    uint64
}

type rigOpt func(*Options)

func newRig(t *testing.T, opts ...rigOpt) *rig {
	t.Helper()
	r := &rig{fs: newFakeFS(), dataDir: t.TempDir(), present: true, known: true, free: 1 << 40}
	pool := ftps.NewPool(func() (ftps.Client, error) { return r.fs, nil }, ftps.PoolOptions{BusyWait: 2 * time.Second}) // roomy: under CPU load a short wait turned overlap into a refetch
	o := Options{
		DataDir: r.dataDir, Pool: pool, Limits: threemf.DefaultLimits(),
		StoragePresent: func() (bool, bool) { return r.present, r.known },
		FreeBytes:      func(string) (uint64, error) { return r.free, nil },
	}
	for _, f := range opts {
		f(&o)
	}
	ctx, cancel := context.WithCancel(context.Background())
	svc, err := New(ctx, o)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	// Cancel, then wait for background fetches before t.TempDir is removed (they write into it).
	t.Cleanup(func() { cancel(); svc.Wait() })
	r.svc = svc
	return r
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// metaEventually polls Meta the way the app does until it stops answering "fetching".
func (r *rig) metaEventually(t *testing.T, name string) (FileMeta, error) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		m, err := r.svc.Meta(context.Background(), StorageUSB, DirRoot, name)
		if !errors.Is(err, ErrFetching) {
			return m, err
		}
		if time.Now().After(deadline) {
			t.Fatal("still fetching")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (r *rig) waitJob(t *testing.T, id string) Job {
	t.Helper()
	var j Job
	eventually(t, "job to finish", func() bool {
		var ok bool
		j, ok = r.svc.UploadStatus(id)
		return ok && (j.State == StateDone || j.State == StateFailed)
	})
	return j
}

func (r *rig) upload(name string, data []byte, overwrite bool) (UploadResult, error) {
	return r.svc.Upload(context.Background(), UploadRequest{
		Storage: StorageUSB, Name: name, Size: int64(len(data)), Overwrite: overwrite, Body: bytes.NewReader(data),
	})
}

func listNames(l Listing) string {
	var n []string
	for _, e := range l.Files {
		n = append(n, e.Name)
	}
	return strings.Join(n, ",")
}
