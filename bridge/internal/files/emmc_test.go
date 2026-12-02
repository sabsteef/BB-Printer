package files

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"lanbridge/internal/threemf"
	"lanbridge/internal/tunnel"
)

type fakeEMMC struct {
	mu       sync.Mutex
	storages []string
	err      error
	taken    map[string]bool
	stored   map[string][]byte
	calls    int
}

func newFakeEMMC() *fakeEMMC {
	return &fakeEMMC{storages: []string{"emmc", "udisk"}, taken: map[string]bool{}, stored: map[string][]byte{}}
}

func (f *fakeEMMC) Storages(context.Context) ([]string, error) { return f.storages, f.err }

func (f *fakeEMMC) Exists(_ context.Context, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.taken[name], f.err
}

func (f *fakeEMMC) Upload(_ context.Context, name string, body io.ReadSeeker, size int64, progress func(int64)) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return "", f.err
	}
	if f.taken[name] {
		return "", tunnel.ErrExists
	}
	// Like the real tunnel's contract: Upload gets the body at whatever offset the caller left it.
	_, _ = body.Seek(0, io.SeekStart)
	b, _ := io.ReadAll(body)
	progress(size)
	f.taken[name], f.stored[name] = true, b
	sum := md5.Sum(b) // the real tunnel returns lowercase hex
	return hex.EncodeToString(sum[:]), nil
}

func emmcRig(t *testing.T, f *fakeEMMC, capable bool) *rig {
	t.Helper()
	r := newRig(t, func(o *Options) { o.EMMC, o.EMMCCapable = f, func() bool { return capable } })
	r.present, r.known = false, true // sdcard=false
	return r
}

func TestUploadGoesToEMMCWithoutSD(t *testing.T) {
	f := newFakeEMMC()
	r := emmcRig(t, f, true)
	data := build3MF(t, true)
	res, err := r.upload("job-1.gcode.3mf", data, true) // overwrite is ignored on eMMC
	if err != nil {
		t.Fatal(err)
	}
	if res.Storage != StorageEMMC {
		t.Fatalf("storage %q", res.Storage)
	}
	if j := r.waitJob(t, res.Job.ID); j.State != StateDone || j.Storage != StorageEMMC {
		t.Fatalf("job %+v, want done on emmc (the upload status says where the file went)", j)
	}
	if !bytes.Equal(f.stored["job-1.gcode.3mf"], data) || len(r.fs.files) != 0 {
		t.Fatal("data not on eMMC only")
	}
	l, err := r.svc.List(context.Background(), StorageEMMC, DirRoot)
	if err != nil || len(l.Files) != 1 || l.Files[0].Name != "job-1.gcode.3mf" || l.Files[0].Printable == nil || !*l.Files[0].Printable {
		t.Fatalf("list %+v %v", l, err)
	}
	m, err := r.svc.Meta(context.Background(), StorageEMMC, DirRoot, "job-1.gcode.3mf")
	if err != nil || len(m.Plates) != 1 || len(m.MD5) != 32 {
		t.Fatalf("meta %+v md5 %q %v", m, m.MD5, err)
	}
	if _, err := r.svc.Meta(context.Background(), StorageEMMC, DirRoot, "other.3mf"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown meta: %v", err)
	}
	info, err := os.Stat(filepath.Join(r.dataDir, "emmc", "files.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("record file %v %v", info, err)
	}
}

func TestEMMCRecordSurvivesRestart(t *testing.T) {
	f := newFakeEMMC()
	r := emmcRig(t, f, true)
	res, err := r.upload("keep.gcode.3mf", build3MF(t, true), false)
	if err != nil {
		t.Fatal(err)
	}
	r.waitJob(t, res.Job.ID)
	st, err := newEMMCStore(filepath.Join(r.dataDir, "emmc"), r.svc.log)
	if err != nil || !st.has("keep.gcode.3mf") {
		t.Fatalf("reload: %v", err)
	}
}

func TestEMMCRefusesExistingName(t *testing.T) {
	f := newFakeEMMC()
	f.taken["dup.gcode.3mf"] = true // on the printer, not in the record
	r := emmcRig(t, f, true)
	// A name only the printer knows (leftover of a failed attempt) is uploaded under "-2"; never overwritten.
	first, err := r.upload("dup.gcode.3mf", build3MF(t, true), true)
	if err != nil || first.Job.Name != "dup-2.gcode.3mf" {
		t.Fatalf("printer-side duplicate: %v %+v", err, first.Job)
	}
	r.waitJob(t, first.Job.ID)
	if _, err := r.upload("dup.gcode.3mf", build3MF(t, true), true); !errors.Is(err, ErrExists) {
		t.Fatalf("both names taken: %v", err)
	}
	res, err := r.upload("new.gcode.3mf", build3MF(t, true), false)
	if err != nil {
		t.Fatal(err)
	}
	r.waitJob(t, res.Job.ID)
	if _, err := r.upload("new.gcode.3mf", build3MF(t, true), true); !errors.Is(err, ErrExists) {
		t.Fatalf("recorded duplicate: %v", err)
	}
	if f.calls != 2 {
		t.Fatalf("upload calls %d", f.calls)
	}
}

func TestEMMCNotUsedWhenSDPresentOrIncapable(t *testing.T) {
	for name, tc := range map[string]struct{ present, known, capable bool }{
		"sd present": {true, true, true}, "sd unknown": {false, false, true}, "no fun2 bit": {false, true, false},
	} {
		f := newFakeEMMC()
		r := emmcRig(t, f, tc.capable)
		r.present, r.known = tc.present, tc.known
		res, err := r.upload("x.gcode.3mf", build3MF(t, true), false)
		if tc.known && !tc.present {
			if !errors.Is(err, ErrNoStorage) {
				t.Fatalf("%s: %v", name, err)
			}
			continue
		}
		if err != nil || res.Storage != StorageUSB {
			t.Fatalf("%s: %v %q", name, err, res.Storage)
		}
		r.waitJob(t, res.Job.ID)
		if f.calls != 0 {
			t.Fatalf("%s: tunnel used", name)
		}
	}
}

func TestEMMCMissingFromTunnelFallsBackToNoStorage(t *testing.T) {
	f := newFakeEMMC()
	f.storages = []string{"udisk"}
	r := emmcRig(t, f, true)
	if _, err := r.upload("x.gcode.3mf", build3MF(t, true), false); !errors.Is(err, ErrNoStorage) {
		t.Fatalf("got %v", err)
	}
}

func TestEMMCTunnelErrorsMap(t *testing.T) {
	for _, tc := range []struct{ in, want error }{
		{tunnel.ErrNoSpace, ErrTooLarge}, {tunnel.ErrBusy, ErrBusy}, {tunnel.ErrAuth, ErrUnavailable},
	} {
		f := newFakeEMMC()
		r := emmcRig(t, f, true)
		res, err := r.upload("x.gcode.3mf", build3MF(t, true), false)
		if err != nil {
			t.Fatal(err)
		}
		r.waitJob(t, res.Job.ID)
		f.err = tc.in
		res, err = r.upload("y.gcode.3mf", build3MF(t, true), false)
		if !errors.Is(err, tc.want) {
			t.Fatalf("%v: got %v (%v)", tc.in, err, res)
		}
	}
}

func TestEMMCExplicitWithoutTunnel(t *testing.T) {
	r := newRig(t)
	_, err := r.svc.Upload(context.Background(), UploadRequest{Storage: StorageEMMC, Name: "x.gcode.3mf", Size: 5, Body: bytes.NewReader([]byte("12345"))})
	if !errors.Is(err, ErrNoStorage) {
		t.Fatalf("got %v", err)
	}
}

func TestEMMCRejectsNamesTheTunnelRefuses(t *testing.T) {
	f := newFakeEMMC()
	r := emmcRig(t, f, true)
	_, err := r.upload("my model (copy).gcode.3mf", build3MF(t, true), false) // fine for FTPS, not for the tunnel
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("got %v", err)
	}
	if f.calls != 0 {
		t.Fatal("tunnel used")
	}
}

func TestEMMCDirIsPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "emmc")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := newEMMCStore(dir, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
}

func TestEMMCRecordMetaIsBounded(t *testing.T) {
	dir := t.TempDir()
	st, err := newEMMCStore(dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	big := threemf.Meta{PrinterModel: strings.Repeat("m", 100_000), NozzleDiameters: make([]float64, 5000)}
	for i := range 200 {
		pl := threemf.Plate{Index: i + 1, Name: strings.Repeat("n", 256), Sliced: true, Gcode: strings.Repeat("g", 256)}
		for j := range 1000 {
			pl.Objects = append(pl.Objects, threemf.Object{ID: j + 1, Name: strings.Repeat("o", 256)})
		}
		for range 500 {
			pl.Filaments = append(pl.Filaments, threemf.Filament{Type: strings.Repeat("t", 256), Color: strings.Repeat("c", 256)})
		}
		big.Plates = append(big.Plates, pl)
		big.Warnings = append(big.Warnings, strings.Repeat("w", 256))
	}
	for i := range 20 {
		if err := st.add(emmcRecord{Name: fmt.Sprintf("f%d.3mf", i), Meta: big}); err != nil {
			t.Fatal(err)
		}
	}
	fi, err := os.Stat(filepath.Join(dir, "files.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() > maxEMMCFileBytes {
		t.Fatalf("record file is %d bytes", fi.Size())
	}
	r, ok := st.get("f19.3mf")
	if !ok || !r.Meta.Printable() {
		t.Fatalf("newest record must survive and stay printable: %v", ok)
	}
}

func TestEMMCOversizedRecordFileIsNotLoaded(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "files.json"), bytes.Repeat([]byte(" "), maxEMMCFileBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := newEMMCStore(dir, slog.New(slog.DiscardHandler))
	if err != nil || len(st.all()) != 0 {
		t.Fatalf("%v %d", err, len(st.all()))
	}
}

// The printer offers no read-back from eMMC, so the bridge keeps each plate preview from the upload.
func TestEMMCThumbnailKeptFromUpload(t *testing.T) {
	f := newFakeEMMC()
	r := emmcRig(t, f, true)
	data := build3MF(t, true)
	res, err := r.upload("thumb.gcode.3mf", data, false)
	if err != nil {
		t.Fatal(err)
	}
	if j := r.waitJob(t, res.Job.ID); j.State != StateDone {
		t.Fatalf("job %+v", j)
	}
	want, err := threemf.Thumbnail(bytes.NewReader(data), int64(len(data)), threemf.DefaultLimits(), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.svc.Thumbnail(context.Background(), StorageEMMC, DirRoot, "thumb.gcode.3mf", 1)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("thumbnail %d bytes, err %v", len(got), err)
	}
	if _, err := r.svc.Thumbnail(context.Background(), StorageEMMC, DirRoot, "thumb.gcode.3mf", 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("plate 2: %v", err)
	}
	if _, err := r.svc.Thumbnail(context.Background(), StorageEMMC, DirRoot, "unknown.3mf", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown file: %v", err)
	}
	thumbs, _ := os.ReadDir(filepath.Join(r.dataDir, "emmc", "thumbs"))
	for _, e := range thumbs {
		if info, _ := e.Info(); info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v", e.Name(), info.Mode().Perm())
		}
	}
	if len(thumbs) != 1 {
		t.Fatalf("thumbs %d, want 1", len(thumbs))
	}
}
