package slicejob

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// blockingBody holds an upload open until released.
type blockingBody struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingBody) Read([]byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	<-b.release
	return 0, context.Canceled
}

// Two uploads in flight must not both be admitted when together they exceed the disk cap.
func TestAddInputReservesDiskPerUpload(t *testing.T) {
	r := newRig(t, func(o *Options) { o.DiskCap = 4 * maxInputBytes })
	body := &blockingBody{started: make(chan struct{}), release: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = r.svc.AddInput(context.Background(), "a.stl", body)
	}()
	<-body.started
	_, e := r.svc.AddInput(context.Background(), "b.stl", strings.NewReader("solid"))
	if e == nil || e.Code != CodeDiskFull {
		t.Fatalf("second upload: %v, want disk_full", e)
	}
	close(body.release)
	<-done
	// the reservation is gone once the first upload ended
	if _, e := r.svc.AddInput(context.Background(), "c.stl", strings.NewReader("solid")); e != nil && e.Code == CodeDiskFull {
		t.Fatalf("reservation leaked: %v", e)
	}
}

// slowBody delivers one byte per read and advances the fake clock one second each time.
type slowBody struct{ now *time.Time }

func (b slowBody) Read(p []byte) (int, error) {
	*b.now = b.now.Add(time.Second)
	p[0] = 'x'
	return 1, nil
}

func TestAddInputCutsOffSlowClient(t *testing.T) {
	now := time.Now()
	r := newRig(t, func(o *Options) { o.Now = func() time.Time { return now } })
	_, e := r.svc.AddInput(context.Background(), "a.stl", slowBody{now: &now})
	if e == nil || e.Code != CodeInvalid || !strings.Contains(e.Msg, "slow") {
		t.Fatalf("slow upload: %+v", e)
	}
}
