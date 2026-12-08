package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"bbprinter/internal/ftps"
)

// fakeClock is a manually advanced clock for the service's rate and expiry logic.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *fakeClock { return &fakeClock{t: epoch} }

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// clocked puts the service on a fake clock with a fast watchdog tick.
func clocked(r *rig) *fakeClock {
	c := newClock()
	r.svc.t.now = c.now
	r.svc.t.tick = 2 * time.Millisecond
	return c
}

func dl(r *rig, name string) error {
	return r.svc.Download(context.Background(), StorageUSB, DirRoot, name, func(Entry) io.Writer { return io.Discard })
}

// --- 1. transfers are bounded -------------------------------------------------------------

func TestDownloadReleasesTheSessionBeforeServingTheClient(t *testing.T) {
	r := newRig(t)
	r.fs.put("/a.gcode.3mf", bytes.Repeat([]byte("z"), 5000), 0)
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- r.svc.Download(context.Background(), StorageUSB, DirRoot, "a.gcode.3mf", func(Entry) io.Writer {
			close(started)
			<-release // a client that stopped reading
			return io.Discard
		})
	}()
	<-started
	if err := r.svc.pool.Do(context.Background(), func(ftps.Client) error { return nil }); err != nil {
		t.Fatalf("session still held while the client is slow: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := tmpFiles(t, r); len(got) != 0 {
		t.Fatalf("staged files left behind: %v", got)
	}
}

func TestDownloadAbortsWhenPrinterFallsUnderTheRateFloor(t *testing.T) {
	r := newRig(t)
	clk := clocked(r)
	r.fs.put("/a.3mf", []byte("data"), 0)
	r.fs.retrBlock = true
	errc := make(chan error, 1)
	go func() { errc <- dl(r, "a.3mf") }()
	eventually(t, "transfer start", func() bool { n, _ := r.fs.counts(); return n > 0 })
	clk.advance(2 * rateWindow) // no byte arrived in a whole window
	select {
	case err := <-errc:
		if !errors.Is(err, ErrTooSlow) {
			t.Fatalf("err = %v, want ErrTooSlow", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stalled transfer kept the session")
	}
	if err := r.svc.pool.Do(context.Background(), func(ftps.Client) error { return nil }); err != nil {
		t.Fatalf("session not free after abort: %v", err)
	}
}

func TestDownloadHasAnAbsoluteDeadline(t *testing.T) {
	r := newRig(t)
	r.svc.t.downloadTimeout = 50 * time.Millisecond
	r.fs.put("/a.3mf", []byte("data"), 0)
	r.fs.retrBlock = true
	if err := dl(r, "a.3mf"); !errors.Is(err, ErrTooSlow) {
		t.Fatalf("err = %v, want ErrTooSlow", err)
	}
}

func TestDownloadStopsWhenTheRequestContextEnds(t *testing.T) {
	r := newRig(t)
	r.fs.put("/a.3mf", []byte("data"), 0)
	r.fs.retrBlock = true
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		errc <- r.svc.Download(ctx, StorageUSB, DirRoot, "a.3mf", func(Entry) io.Writer { return io.Discard })
	}()
	eventually(t, "transfer start", func() bool { n, _ := r.fs.counts(); return n > 0 })
	cancel()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("download finished despite the cancelled request")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("download ignored the cancelled request")
	}
}

func TestDownloadLimits(t *testing.T) {
	r := newRig(t)
	r.fs.put("/a.3mf", bytes.Repeat([]byte("z"), 1000), 0)
	r.free = 1500 // needs 2x the size
	if err := dl(r, "a.3mf"); !errors.Is(err, ErrBusy) {
		t.Fatalf("low disk = %v, want ErrBusy", err)
	}
	r.free = 1 << 40
	if err := dl(r, "a.3mf"); err != nil {
		t.Fatal(err)
	}
	// at most maxDownloads staged at once
	started, release := make(chan struct{}, maxDownloads), make(chan struct{})
	var wg sync.WaitGroup
	for range maxDownloads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = r.svc.Download(context.Background(), StorageUSB, DirRoot, "a.3mf", func(Entry) io.Writer {
				started <- struct{}{}
				<-release
				return io.Discard
			})
		}()
	}
	for range maxDownloads {
		<-started
	}
	if err := dl(r, "a.3mf"); !errors.Is(err, ErrBusy) {
		t.Fatalf("one download too many = %v, want ErrBusy", err)
	}
	close(release)
	wg.Wait()
}

func TestUploadTransferHasADeadlineAndCleansUpWithAFreshContext(t *testing.T) {
	r := newRig(t)
	r.svc.t.uploadTimeout = 80 * time.Millisecond
	r.fs.gate = make(chan struct{}) // the printer never accepts the data
	res, err := r.upload("a.3mf", build3MF(t, true), false)
	if err != nil {
		t.Fatal(err)
	}
	j := r.waitJob(t, res.Job.ID)
	if j.State != StateFailed || j.Error == nil || *j.Error != ErrTooSlow.Error() {
		t.Fatalf("job = %+v", j)
	}
	eventually(t, "cleanup of the temp file", func() bool {
		r.fs.mu.Lock()
		defer r.fs.mu.Unlock()
		return len(r.fs.deletes) == 1 && strings.HasPrefix(r.fs.deletes[0], "/.upload-")
	})
	eventually(t, "slot release", func() bool { _, err := r.upload("b.3mf", build3MF(t, true), false); return err == nil })
}

func TestUploadAbortsWhenPrinterLinkFallsUnderTheRateFloor(t *testing.T) {
	r := newRig(t)
	clk := clocked(r)
	r.fs.gate = make(chan struct{})
	r.fs.inStor = make(chan struct{}, 1)
	res, err := r.upload("a.3mf", build3MF(t, true), false)
	if err != nil {
		t.Fatal(err)
	}
	<-r.fs.inStor
	clk.advance(2 * rateWindow)
	if j := r.waitJob(t, res.Job.ID); j.State != StateFailed || *j.Error != ErrTooSlow.Error() {
		t.Fatalf("job = %+v", j)
	}
}

// --- 5. slow client bodies ----------------------------------------------------------------

// dripReader hands out a few bytes per Read and moves the clock on, like a slow-drip client.
type dripReader struct {
	clk  *fakeClock
	step time.Duration
	n    int
}

func (d *dripReader) Read(p []byte) (int, error) {
	d.clk.advance(d.step)
	if d.n <= 0 {
		return 0, io.EOF
	}
	d.n--
	p[0] = 'x'
	return 1, nil
}

func TestSlowUploadBodyReleasesTheSlot(t *testing.T) {
	r := newRig(t)
	clk := clocked(r)
	_, err := r.svc.Upload(context.Background(), UploadRequest{
		Storage: StorageUSB, Name: "a.3mf", Size: 100, Body: &dripReader{clk: clk, step: 10 * time.Second, n: 100},
	})
	if !errors.Is(err, ErrClientTooSlow) {
		t.Fatalf("err = %v, want ErrClientTooSlow", err)
	}
	if got := tmpFiles(t, r); len(got) != 0 {
		t.Fatalf("temp files left: %v", got)
	}
	if _, err := r.upload("b.3mf", build3MF(t, true), false); err != nil {
		t.Fatalf("slot not released: %v", err)
	}
}

func TestUploadBodyBeyondItsRateAwareDeadlineIsCut(t *testing.T) {
	r := newRig(t)
	clk := clocked(r)
	r.svc.t.window = time.Hour // only the total deadline can end this one
	r.svc.t.minReceiveRate = 1 << 20
	_, err := r.svc.Upload(context.Background(), UploadRequest{
		Storage: StorageUSB, Name: "a.3mf", Size: 100, Body: &dripReader{clk: clk, step: time.Minute, n: 100},
	})
	if !errors.Is(err, ErrClientTooSlow) {
		t.Fatalf("err = %v, want ErrClientTooSlow", err)
	}
}

func TestFastUploadBodyIsNotCut(t *testing.T) {
	r := newRig(t)
	clocked(r)
	if _, err := r.upload("a.3mf", build3MF(t, true), false); err != nil {
		t.Fatal(err)
	}
}

// --- 2. fetch limits ----------------------------------------------------------------------

func TestFetchCapIsAQuarterOfTheCacheAndNeverAbove128MiB(t *testing.T) {
	if r := newRig(t); r.svc.maxFile != DefaultMaxFetchBytes || DefaultMaxFetchBytes != 128<<20 {
		t.Fatalf("default cap = %d", r.svc.maxFile)
	}
	if r := newRig(t, func(o *Options) { o.CacheMaxBytes = 4000 }); r.svc.maxFile != 1000 {
		t.Fatalf("cap = %d, want 1000", r.svc.maxFile)
	}
	if r := newRig(t, func(o *Options) { o.CacheMaxBytes = 4 << 30 }); r.svc.maxFile != DefaultMaxFetchBytes {
		t.Fatalf("cap = %d, want 128 MiB", r.svc.maxFile)
	}
}

func TestOnlyOneFetchRunsAtATime(t *testing.T) {
	r := newRig(t)
	clk := clocked(r)
	r.fs.put("/a.3mf", build3MF(t, true), 0)
	r.fs.put("/b.3mf", build3MF(t, true), 0)
	r.fs.retrBlock = true
	if _, err := r.svc.Meta(context.Background(), StorageUSB, DirRoot, "a.3mf"); !errors.Is(err, ErrFetching) {
		t.Fatalf("a = %v", err)
	}
	if _, err := r.svc.Meta(context.Background(), StorageUSB, DirRoot, "b.3mf"); !errors.Is(err, ErrBusy) {
		t.Fatalf("b during a's fetch = %v, want ErrBusy", err)
	}
	clk.advance(2 * rateWindow) // a stalls and is aborted
	r.fs.mu.Lock()
	r.fs.retrBlock = false
	r.fs.mu.Unlock()
	eventually(t, "fetch of a to end", func() bool {
		r.svc.mu.Lock()
		defer r.svc.mu.Unlock()
		return !r.svc.fetchRunning
	})
	if _, err := r.metaEventually(t, "b.3mf"); err != nil {
		t.Fatalf("b after a ended: %v", err)
	}
}

func TestRecentlyEvictedKeyIsNotFetchedAgain(t *testing.T) {
	data := build3MF(t, true)
	r := newRig(t, func(o *Options) { o.CacheMaxBytes = int64(4*len(data)) + 400 })
	clk := clocked(r)
	for i := range 6 {
		name := fmt.Sprintf("f%d.3mf", i)
		r.fs.put("/"+name, data, 0)
		clk.advance(listTTL) // the cached listing does not know the new file
		if _, err := r.metaEventually(t, name); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	before, _ := r.fs.counts()
	_, err := r.svc.Meta(context.Background(), StorageUSB, DirRoot, "f0.3mf")
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("evicted file = %v, want ErrBusy", err)
	}
	if after, _ := r.fs.counts(); after != before {
		t.Fatal("evicted file was downloaded again")
	}
	clk.advance(evictedHold + time.Second)
	if _, err := r.svc.Meta(context.Background(), StorageUSB, DirRoot, "f0.3mf"); !errors.Is(err, ErrFetching) {
		t.Fatalf("after the hold = %v, want a new fetch", err)
	}
	if _, err := r.metaEventually(t, "f0.3mf"); err != nil {
		t.Fatal(err)
	}
}

// --- 7. disk reservations -----------------------------------------------------------------

func TestDiskReservationsCountConcurrentTransfers(t *testing.T) {
	r := newRig(t)
	r.free = 1000
	rel, err := r.svc.reserveDisk(600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.reserveDisk(600); !errors.Is(err, ErrBusy) {
		t.Fatalf("second reservation = %v, want ErrBusy", err)
	}
	rel()
	rel() // idempotent
	if rel2, err := r.svc.reserveDisk(600); err != nil {
		t.Fatalf("after release: %v", err)
	} else {
		rel2()
	}
}

func TestCacheReservationsRespectTheCap(t *testing.T) {
	c, err := newCache(t.TempDir(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	a, err := c.reserve(600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.reserve(600); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over the cap = %v", err)
	}
	a()
	if b, err := c.reserve(600); err != nil {
		t.Fatalf("after release: %v", err)
	} else {
		b()
	}
}

func TestUploadChecksFreeSpaceAgainstOtherTransfers(t *testing.T) {
	r := newRig(t)
	data := build3MF(t, true)
	r.free = uint64(len(data)) * freeSpaceRatio
	r.fs.gate = make(chan struct{})
	first, err := r.upload("a.3mf", data, false)
	if err != nil {
		t.Fatal(err)
	}
	// a staged download needs room too while the upload still holds its reservation
	r.fs.put("/b.3mf", []byte("b"), 0)
	if err := dl(r, "b.3mf"); !errors.Is(err, ErrBusy) {
		t.Fatalf("download beside an upload = %v, want ErrBusy", err)
	}
	close(r.fs.gate)
	r.waitJob(t, first.Job.ID)
}

// --- 6. generations -----------------------------------------------------------------------

func TestReplacedFileWithSameSizeAndTimeIsFetchedAgain(t *testing.T) {
	r := newRig(t)
	data := build3MF(t, true)
	r.fs.put("/a.gcode.3mf", data, 0)
	if _, err := r.metaEventually(t, "a.gcode.3mf"); err != nil {
		t.Fatal(err)
	}
	res, err := r.upload("a.gcode.3mf", data, true) // same bytes, same minute: only the generation differs
	if err != nil {
		t.Fatal(err)
	}
	r.waitJob(t, res.Job.ID)
	if _, err := r.svc.Meta(context.Background(), StorageUSB, DirRoot, "a.gcode.3mf"); !errors.Is(err, ErrFetching) {
		t.Fatalf("after replacement = %v, want a fresh fetch", err)
	}
	if _, err := r.metaEventually(t, "a.gcode.3mf"); err != nil {
		t.Fatal(err)
	}
	if retrs, _ := r.fs.counts(); retrs != 2 {
		t.Fatalf("downloads = %d, want 2 (original and replacement)", retrs)
	}
}

func TestDeleteMovesTheGeneration(t *testing.T) {
	r := newRig(t)
	g := r.svc.generation(StorageUSB, DirRoot, "a.3mf")
	r.fs.put("/a.3mf", []byte("x"), 0)
	if err := r.svc.Delete(context.Background(), StorageUSB, DirRoot, "a.3mf"); err != nil {
		t.Fatal(err)
	}
	if r.svc.generation(StorageUSB, DirRoot, "a.3mf") == g {
		t.Fatal("generation unchanged by delete")
	}
}

func TestGenerationsDoNotRepeatAcrossRestarts(t *testing.T) {
	a, b := newRig(t), newRig(t)
	a.svc.changed(StorageUSB, DirRoot, "x.3mf")
	time.Sleep(time.Millisecond)
	b.svc.changed(StorageUSB, DirRoot, "x.3mf")
	if a.svc.generation(StorageUSB, DirRoot, "x.3mf") == b.svc.generation(StorageUSB, DirRoot, "x.3mf") {
		t.Fatal("two service lifetimes produced the same generation")
	}
}

// --- 8. listing cache and delete allow-list -----------------------------------------------

func TestListingsAreCachedForTwoSeconds(t *testing.T) {
	r := newRig(t)
	clk := clocked(r)
	r.fs.put("/a.3mf", []byte("a"), 0)
	list := func() Listing {
		l, err := r.svc.List(context.Background(), StorageUSB, DirRoot)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	list()
	list()
	if _, lists := r.fs.counts(); lists != 1 {
		t.Fatalf("lists = %d, want 1 within the TTL", lists)
	}
	clk.advance(listTTL)
	list()
	if _, lists := r.fs.counts(); lists != 2 {
		t.Fatalf("lists = %d, want a refresh after the TTL", lists)
	}
	if err := r.svc.Delete(context.Background(), StorageUSB, DirRoot, "a.3mf"); err != nil {
		t.Fatal(err)
	}
	if got := list(); len(got.Files) != 0 {
		t.Fatalf("listing after delete still shows %s", listNames(got))
	}
}

func TestDeleteAllowList(t *testing.T) {
	r := newRig(t)
	r.fs.dirs["/timelapse"] = true
	for _, p := range []string{"/a.3mf", "/b.gcode", "/c.gcode.3mf", "/notes.txt", "/clip.mp4", "/timelapse/v.mp4", "/timelapse/w.avi", "/timelapse/x.txt"} {
		r.fs.put(p, []byte("x"), 0)
	}
	cases := []struct {
		dir  Dir
		name string
		ok   bool
	}{
		{DirRoot, "a.3mf", true}, {DirRoot, "b.gcode", true}, {DirRoot, "c.gcode.3mf", true},
		{DirRoot, "notes.txt", false}, {DirRoot, "clip.mp4", false},
		{DirTimelapse, "v.mp4", true}, {DirTimelapse, "w.avi", true}, {DirTimelapse, "x.txt", false},
	}
	for _, tc := range cases {
		err := r.svc.Delete(context.Background(), StorageUSB, tc.dir, tc.name)
		if tc.ok && err != nil || !tc.ok && !errors.Is(err, ErrInvalid) {
			t.Errorf("delete %s/%s = %v, want ok=%v", tc.dir, tc.name, err, tc.ok)
		}
	}
	if !r.fs.has("/notes.txt") || !r.fs.has("/clip.mp4") || !r.fs.has("/timelapse/x.txt") {
		t.Fatal("a refused kind was deleted")
	}
}
