package files

import (
	"bytes"
	"context"
	"errors"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

// printing is a settable print state for the service.
type printing struct {
	mu sync.Mutex
	ps PrintState
}

func (p *printing) get() PrintState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ps
}

func (p *printing) set(ps PrintState) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ps = ps
}

func printRig(t *testing.T) (*rig, *printing) {
	p := &printing{}
	return newRig(t, func(o *Options) { o.Printing = p.get }), p
}

// --- 3. the file being printed ------------------------------------------------------------

func TestStemMatching(t *testing.T) {
	cases := []struct {
		file, reported string
		want           bool
	}{
		{"benchy.gcode.3mf", "benchy", true},
		{"benchy.gcode.3mf", "Benchy.gcode.3mf", true},
		{"benchy.gcode.3mf", "/sdcard/benchy.gcode.3mf", true},
		{"benchy.3mf", "benchy.gcode", true},
		{"benchy.gcode.3mf", "benchy2", false},
		{"benchy.gcode.3mf", "", false},
		{"benchy.gcode.3mf", "dir\\benchy.3mf", true},
	}
	for _, tc := range cases {
		r := newRig(t, func(o *Options) {
			o.Printing = func() PrintState { return PrintState{Active: true, Files: []string{tc.reported}} }
		})
		if got := r.svc.inUse(tc.file); got != tc.want {
			t.Errorf("inUse(%q) with %q = %v, want %v", tc.file, tc.reported, got, tc.want)
		}
	}
}

func TestDeleteRefusesTheFilePrinting(t *testing.T) {
	r, p := printRig(t)
	r.fs.put("/benchy.gcode.3mf", []byte("a"), 0)
	r.fs.put("/other.3mf", []byte("b"), 0)
	p.set(PrintState{Active: true, Files: []string{"/data/Metadata/plate_1.gcode", "benchy"}})
	if err := r.svc.Delete(context.Background(), StorageUSB, DirRoot, "benchy.gcode.3mf"); !errors.Is(err, ErrInUse) {
		t.Fatalf("err = %v, want ErrInUse", err)
	}
	if !r.fs.has("/benchy.gcode.3mf") || len(r.fs.deletes) != 0 {
		t.Fatal("the printing file was touched")
	}
	if err := r.svc.Delete(context.Background(), StorageUSB, DirRoot, "other.3mf"); err != nil {
		t.Fatalf("another file: %v", err)
	}
	p.set(PrintState{Active: false, Files: []string{"benchy"}}) // finished
	if err := r.svc.Delete(context.Background(), StorageUSB, DirRoot, "benchy.gcode.3mf"); err != nil {
		t.Fatalf("after the print: %v", err)
	}
}

func TestDeleteRechecksAfterWaitingForTheSession(t *testing.T) {
	r, p := printRig(t)
	r.fs.put("/benchy.gcode.3mf", []byte("a"), 0)
	r.fs.onList = func() { p.set(PrintState{Active: true, Files: []string{"benchy"}}) } // the print starts meanwhile
	if err := r.svc.Delete(context.Background(), StorageUSB, DirRoot, "benchy.gcode.3mf"); !errors.Is(err, ErrInUse) {
		t.Fatalf("err = %v, want ErrInUse", err)
	}
	if !r.fs.has("/benchy.gcode.3mf") {
		t.Fatal("file deleted")
	}
}

func TestOverwriteRefusesTheFilePrinting(t *testing.T) {
	r, p := printRig(t)
	data := build3MF(t, true)
	r.fs.put("/benchy.gcode.3mf", []byte("old"), 0)
	p.set(PrintState{Active: true, Files: []string{"benchy"}})
	if _, err := r.upload("benchy.gcode.3mf", data, true); !errors.Is(err, ErrInUse) {
		t.Fatalf("err = %v, want ErrInUse", err)
	}
	if got := tmpFiles(t, r); len(got) != 0 {
		t.Fatalf("temp files left: %v", got)
	}
	// a new file with another name is fine, and so is the same name once the print ended
	if _, err := r.upload("fresh.3mf", data, true); err != nil {
		t.Fatalf("other name: %v", err)
	}
}

func TestOverwriteRechecksRightBeforeTheSwap(t *testing.T) {
	r, p := printRig(t)
	data := build3MF(t, true)
	r.fs.put("/benchy.gcode.3mf", []byte("old"), 0)
	r.fs.onStor = func() { p.set(PrintState{Active: true, Files: []string{"benchy"}}) } // print starts mid-upload
	res, err := r.upload("benchy.gcode.3mf", data, true)
	if err != nil {
		t.Fatal(err)
	}
	if j := r.waitJob(t, res.Job.ID); j.State != StateFailed || *j.Error != ErrInUse.Error() {
		t.Fatalf("job = %+v", j)
	}
	if string(r.fs.get("/benchy.gcode.3mf")) != "old" {
		t.Fatal("the file being printed was replaced")
	}
}

// --- 4. no-overwrite race, temp name and rename -------------------------------------------

func TestUploadGoesThroughATempNameThenRenames(t *testing.T) {
	r := newRig(t)
	data := build3MF(t, true)
	res, err := r.upload("a.gcode.3mf", data, false)
	if err != nil {
		t.Fatal(err)
	}
	if j := r.waitJob(t, res.Job.ID); j.State != StateDone {
		t.Fatalf("job = %+v", j)
	}
	r.fs.mu.Lock()
	defer r.fs.mu.Unlock()
	if len(r.fs.stors) != 1 || !strings.HasPrefix(r.fs.stors[0], "/.upload-") || strings.HasSuffix(r.fs.stors[0], ".3mf") {
		t.Fatalf("stored at %v, want a hidden temp name", r.fs.stors)
	}
	if len(r.fs.renames) != 1 || r.fs.renames[0][1] != "/a.gcode.3mf" || !bytes.Equal(r.fs.files["/a.gcode.3mf"], data) {
		t.Fatalf("renames = %v", r.fs.renames)
	}
	if len(r.fs.deletes) != 0 {
		t.Fatalf("deletes = %v", r.fs.deletes)
	}
}

func TestNoOverwriteLosesTheRaceWithoutClobbering(t *testing.T) {
	r := newRig(t)
	data := build3MF(t, true)
	// someone else creates the file after the early check, while the data is on its way
	r.fs.onStor = func() { r.fs.put("/a.3mf", []byte("theirs"), 0) }
	res, err := r.upload("a.3mf", data, false)
	if err != nil {
		t.Fatal(err)
	}
	if j := r.waitJob(t, res.Job.ID); j.State != StateFailed || *j.Error != ErrExists.Error() {
		t.Fatalf("job = %+v", j)
	}
	if string(r.fs.get("/a.3mf")) != "theirs" {
		t.Fatal("the other file was overwritten")
	}
	eventually(t, "temp cleanup", func() bool {
		r.fs.mu.Lock()
		defer r.fs.mu.Unlock()
		return len(r.fs.deletes) == 1 && strings.HasPrefix(r.fs.deletes[0], "/.upload-")
	})
}

func TestOverwriteKeepsTheOldFileUntilTheNewOneIsComplete(t *testing.T) {
	r := newRig(t)
	r.fs.put("/a.3mf", []byte("old"), 0)
	r.fs.storErr = errors.New("connection reset")
	res, err := r.upload("a.3mf", build3MF(t, true), true)
	if err != nil {
		t.Fatal(err)
	}
	if j := r.waitJob(t, res.Job.ID); j.State != StateFailed {
		t.Fatalf("job = %+v", j)
	}
	if string(r.fs.get("/a.3mf")) != "old" {
		t.Fatal("a failed overwrite damaged the existing file")
	}
	eventually(t, "cleanup", func() bool {
		r.fs.mu.Lock()
		defer r.fs.mu.Unlock()
		return len(r.fs.deletes) == 1 && strings.HasPrefix(r.fs.deletes[0], "/.upload-")
	})
}

func TestOverwriteReplacesTheFile(t *testing.T) {
	r := newRig(t)
	data := build3MF(t, true)
	r.fs.put("/a.3mf", []byte("old"), 0)
	res, err := r.upload("a.3mf", data, true)
	if err != nil {
		t.Fatal(err)
	}
	if j := r.waitJob(t, res.Job.ID); j.State != StateDone {
		t.Fatalf("job = %+v", j)
	}
	if !bytes.Equal(r.fs.get("/a.3mf"), data) {
		t.Fatal("not replaced")
	}
}

func TestUploadFallsBackToDirectStoreWithoutRename(t *testing.T) {
	r := newRig(t)
	data := build3MF(t, true)
	r.fs.renameErr = &textproto.Error{Code: 502, Msg: "not implemented"}
	res, err := r.upload("a.3mf", data, false)
	if err != nil {
		t.Fatal(err)
	}
	if j := r.waitJob(t, res.Job.ID); j.State != StateDone {
		t.Fatalf("job = %+v", j)
	}
	if !bytes.Equal(r.fs.get("/a.3mf"), data) {
		t.Fatal("fallback did not store the file")
	}
	for p := range r.fs.files {
		if strings.HasPrefix(p, "/.upload-") {
			t.Fatalf("temp file %s left on the printer", p)
		}
	}
	if !r.svc.renameBroken.Load() {
		t.Fatal("the missing rename was not remembered")
	}
	res, err = r.upload("b.3mf", data, false)
	if err != nil {
		t.Fatal(err)
	}
	r.waitJob(t, res.Job.ID)
	r.fs.mu.Lock()
	defer r.fs.mu.Unlock()
	if last := r.fs.stors[len(r.fs.stors)-1]; last != "/b.3mf" {
		t.Fatalf("later uploads stored at %s, want a direct store", last)
	}
}

func TestDirectStoreRechecksExistenceAndCleansOnlyItsOwnFile(t *testing.T) {
	r := newRig(t)
	r.svc.renameBroken.Store(true)
	data := build3MF(t, true)
	// the file appears after the early check, while the body is still being received
	res, err := r.svc.Upload(context.Background(), UploadRequest{
		Storage: StorageUSB, Name: "a.3mf", Size: int64(len(data)), Body: slowCreate{r: bytes.NewReader(data), create: func() { r.fs.put("/a.3mf", []byte("theirs"), 0) }},
	})
	if err != nil {
		t.Fatal(err)
	}
	if j := r.waitJob(t, res.Job.ID); j.State != StateFailed || *j.Error != ErrExists.Error() {
		t.Fatalf("job = %+v", j)
	}
	if string(r.fs.get("/a.3mf")) != "theirs" {
		t.Fatal("the other file was overwritten")
	}
	if len(r.fs.deletes) != 0 || len(r.fs.stors) != 0 {
		t.Fatalf("a file this job did not create was touched: stors=%v deletes=%v", r.fs.stors, r.fs.deletes)
	}
}

// slowCreate runs create once the body has been read, i.e. after the early existence check.
type slowCreate struct {
	r      *bytes.Reader
	create func()
}

func (s slowCreate) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil {
		s.create()
	}
	return n, err
}

func TestFailedDirectStoreRemovesItsPartialFile(t *testing.T) {
	r := newRig(t)
	r.svc.renameBroken.Store(true)
	r.fs.storErr = errors.New("reset")
	res, err := r.upload("a.3mf", build3MF(t, true), false)
	if err != nil {
		t.Fatal(err)
	}
	r.waitJob(t, res.Job.ID)
	eventually(t, "partial file removal", func() bool { return !r.fs.has("/a.3mf") })
}

func TestCleanupGivesUpQuicklyAndLogsNothingFatal(t *testing.T) {
	r := newRig(t)
	done := make(chan struct{})
	go func() { r.svc.cleanup("/.upload-x.part"); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("cleanup hung")
	}
}
