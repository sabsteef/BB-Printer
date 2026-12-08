package slicejob

import (
	"testing"
	"time"

	"bbprinter/internal/files"
)

// A slice is done only once its file is on the printer: the app opens the file right after.
func TestSliceWaitsForTheUploadToFinish(t *testing.T) {
	r := newRig(t, nil)
	r.up.gate = make(chan struct{})
	sn, err := r.svc.Start(startReq())
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		cur, _ := r.svc.Status(sn.SliceID)
		if cur.State == StateUploading {
			break
		}
		if cur.State == StateDone || cur.State == StateFailed || time.Now().After(deadline) {
			t.Fatalf("left uploading too early or never reached it: %+v", cur)
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if cur, _ := r.svc.Status(sn.SliceID); cur.State != StateUploading {
		t.Fatalf("done while the upload is still running: %+v", cur)
	}
	close(r.up.gate)
	if got := r.finish(sn.SliceID); got.State != StateDone || got.Result == nil {
		t.Fatalf("%+v", got)
	}
}

func TestSliceFailsWhenTheUploadFails(t *testing.T) {
	msg := "the internal storage did not accept the file"
	for name, mut := range map[string]func(*fakeUp){
		"failed": func(f *fakeUp) { f.final = &files.Job{State: files.StateFailed, Error: &msg} },
		"gone":   func(f *fakeUp) { f.missing = true },
	} {
		r := newRig(t, nil)
		mut(r.up)
		sn := r.run(startReq())
		if sn.State != StateFailed || sn.Error == nil || sn.Error.Code != CodeUploadFailed {
			t.Errorf("%s: %+v %+v", name, sn, sn.Error)
		}
	}
}
