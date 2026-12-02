package files

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func tmpFiles(t *testing.T, r *rig) []string {
	t.Helper()
	ents, err := os.ReadDir(filepath.Join(r.dataDir, "tmp", "files"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func TestUploadValidatesThenTransfersInBackground(t *testing.T) {
	r := newRig(t)
	data := build3MF(t, true)
	gate := make(chan struct{})
	r.fs.gate = gate

	res, err := r.upload("benchy.gcode.3mf", data, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Job.State != StateTransferring || res.Job.BytesTotal != int64(len(data)) || !strings.HasPrefix(res.Job.ID, "u_") {
		t.Fatalf("job = %+v", res.Job)
	}
	if res.Meta.Name != "benchy.gcode.3mf" || len(res.Meta.Plates) != 1 {
		t.Fatalf("meta = %+v", res.Meta)
	}
	if j, ok := r.svc.UploadStatus(res.Job.ID); !ok || j.State != StateTransferring {
		t.Fatalf("status while transferring = %+v, %v", j, ok)
	}
	close(gate)
	j := r.waitJob(t, res.Job.ID)
	if j.State != StateDone || j.Error != nil || j.BytesSent != j.BytesTotal {
		t.Fatalf("final job = %+v", j)
	}
	if !bytes.Equal(r.fs.get("/benchy.gcode.3mf"), data) {
		t.Fatal("printer storage does not hold the uploaded bytes")
	}
	eventually(t, "temp file removal", func() bool { return len(tmpFiles(t, r)) == 0 })
}

func TestUploadRejects(t *testing.T) {
	good := build3MF(t, true)
	cases := []struct {
		name string
		file string
		data []byte
		want error
	}{
		{"not a zip", "x.3mf", []byte("definitely not a zip file"), ErrUnsupported},
		{"unsliced project", "x.3mf", build3MF(t, false), ErrNotSliced},
		{"bad extension", "x.zip", good, ErrInvalid},
		{"traversal name", "../x.3mf", good, ErrInvalid},
		{"crlf name", "x.3mf\r\nDELE y", good, ErrInvalid},
		{"empty body", "x.3mf", nil, ErrInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			if _, err := r.upload(tc.file, tc.data, false); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if len(r.fs.stors) != 0 {
				t.Fatal("a rejected file reached the printer")
			}
			if left := tmpFiles(t, r); len(left) != 0 {
				t.Fatalf("temp files left: %v", left)
			}
			// The slot must be free again.
			if _, err := r.upload("ok.3mf", good, false); err != nil {
				t.Fatalf("slot not released after rejection: %v", err)
			}
		})
	}
}

func TestUploadSizeLimits(t *testing.T) {
	good := build3MF(t, true)
	t.Run("declared size above cap", func(t *testing.T) {
		r := newRig(t, func(o *Options) { o.MaxUploadBytes = int64(len(good)) - 1 })
		if _, err := r.upload("x.3mf", good, false); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("body exceeds http limit", func(t *testing.T) {
		r := newRig(t)
		w := httptest.NewRecorder()
		body := http.MaxBytesReader(w, httptest.NewRequest("PUT", "/", bytes.NewReader(good)).Body, 10)
		_, err := r.svc.Upload(context.Background(), UploadRequest{Storage: StorageUSB, Name: "x.3mf", Size: int64(len(good)), Body: body})
		if !errors.Is(err, ErrTooLarge) {
			t.Fatalf("err = %v", err)
		}
		if left := tmpFiles(t, r); len(left) != 0 {
			t.Fatalf("temp files left: %v", left)
		}
	})
	t.Run("body longer than declared", func(t *testing.T) {
		r := newRig(t)
		_, err := r.svc.Upload(context.Background(), UploadRequest{Storage: StorageUSB, Name: "x.3mf", Size: int64(len(good)) - 5, Body: bytes.NewReader(good)})
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("body shorter than declared", func(t *testing.T) {
		r := newRig(t)
		_, err := r.svc.Upload(context.Background(), UploadRequest{Storage: StorageUSB, Name: "x.3mf", Size: int64(len(good)) + 5, Body: bytes.NewReader(good)})
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("not enough free space", func(t *testing.T) {
		r := newRig(t)
		r.free = uint64(len(good)) // needs twice the file size
		if _, err := r.upload("x.3mf", good, false); !errors.Is(err, ErrBusy) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestUploadExistingFileNeedsOverwrite(t *testing.T) {
	r := newRig(t)
	r.fs.put("/a.3mf", []byte("old"), 0)
	good := build3MF(t, true)
	if _, err := r.upload("a.3mf", good, false); !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v, want ErrExists", err)
	}
	if string(r.fs.get("/a.3mf")) != "old" {
		t.Fatal("existing file was modified")
	}
	res, err := r.upload("a.3mf", good, true)
	if err != nil {
		t.Fatal(err)
	}
	if j := r.waitJob(t, res.Job.ID); j.State != StateDone {
		t.Fatalf("job = %+v", j)
	}
	if !bytes.Equal(r.fs.get("/a.3mf"), good) {
		t.Fatal("file not overwritten")
	}
}

func TestUploadSingleFlight(t *testing.T) {
	r := newRig(t)
	good := build3MF(t, true)
	gate := make(chan struct{})
	r.fs.gate = gate
	first, err := r.upload("one.3mf", good, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.upload("two.3mf", good, false); !errors.Is(err, ErrBusy) {
		t.Fatalf("second upload = %v, want ErrBusy", err)
	}
	close(gate)
	r.waitJob(t, first.Job.ID)
	eventually(t, "slot release", func() bool {
		_, err := r.upload("three.3mf", good, false)
		return err == nil
	})
}

func TestUploadFailureReportsAndRemovesPartialFile(t *testing.T) {
	r := newRig(t)
	r.fs.storErr = errors.New("connection reset by printer")
	res, err := r.upload("a.3mf", build3MF(t, true), false)
	if err != nil {
		t.Fatal(err)
	}
	j := r.waitJob(t, res.Job.ID)
	if j.State != StateFailed || j.Error == nil || *j.Error != ErrUnavailable.Error() {
		t.Fatalf("job = %+v", j)
	}
	if strings.Contains(*j.Error, "reset") {
		t.Fatal("transport details leaked into the job error")
	}
	if r.fs.has("/a.3mf") {
		t.Fatal("partial file left on the printer")
	}
	eventually(t, "temp file removal", func() bool { return len(tmpFiles(t, r)) == 0 })
}

func TestUploadNeedsStorage(t *testing.T) {
	r := newRig(t)
	r.present = false
	if _, err := r.upload("a.3mf", build3MF(t, true), false); !errors.Is(err, ErrNoStorage) {
		t.Fatalf("err = %v", err)
	}
}

func TestUploadProgressIsReported(t *testing.T) {
	r := newRig(t)
	good := build3MF(t, true)
	gate := make(chan struct{})
	r.fs.gate = gate
	res, _ := r.upload("a.3mf", good, false)
	if j, _ := r.svc.UploadStatus(res.Job.ID); j.BytesSent != 0 || j.BytesTotal != int64(len(good)) {
		t.Fatalf("job before transfer = %+v", j)
	}
	close(gate)
	if j := r.waitJob(t, res.Job.ID); j.BytesSent != int64(len(good)) {
		t.Fatalf("bytes sent = %d, want %d", j.BytesSent, len(good))
	}
}

func TestJobRegistryKeepsLastTenAndExpires(t *testing.T) {
	r := newRig(t)
	good := build3MF(t, true)
	var ids []string
	for i := range 12 {
		res, err := r.upload("f"+string(rune('a'+i))+".3mf", good, false)
		if err != nil {
			t.Fatal(err)
		}
		r.waitJob(t, res.Job.ID)
		eventually(t, "slot release", func() bool { return len(r.svc.slot) == 0 })
		ids = append(ids, res.Job.ID)
	}
	if _, ok := r.svc.UploadStatus(ids[0]); ok {
		t.Fatal("oldest finished job should have been dropped")
	}
	if _, ok := r.svc.UploadStatus(ids[11]); !ok {
		t.Fatal("newest job missing")
	}
	// Age every job past the TTL.
	r.svc.mu.Lock()
	for _, j := range r.svc.jobs {
		j.finished = time.Now().Add(-2 * jobTTL)
	}
	r.svc.mu.Unlock()
	if _, ok := r.svc.UploadStatus(ids[11]); ok {
		t.Fatal("expired job still served")
	}
	if _, ok := r.svc.UploadStatus("u_unknown"); ok {
		t.Fatal("unknown id found")
	}
}
