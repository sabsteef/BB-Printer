package files

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"bbprinter/internal/ftps"
)

// Transfer limits. One FTPS session serves everything, so no single transfer may hold it for long:
// each has an absolute deadline and a throughput floor measured over fixed windows.
const (
	fetchTimeout    = 10 * time.Minute // 3MF fetch into the cache
	downloadTimeout = 10 * time.Minute // printer to bridge leg of a client download
	uploadTimeout   = 15 * time.Minute // bridge to printer leg of an upload
	minPrinterRate  = 64 << 10         // bytes/s, averaged over rateWindow, on the printer link
	minReceiveRate  = 128 << 10        // bytes/s a client must sustain while uploading its body
	rateWindow      = 30 * time.Second
	rateTick        = time.Second
	evictedHold     = 10 * time.Minute // a cache entry evicted this recently is not fetched again
	listTTL         = 2 * time.Second
	cleanupTimeout  = 15 * time.Second
	maxDownloads    = 3 // downloads staged on disk at once
)

// tuning holds the limits and the clock so tests can shrink and drive them.
type tuning struct {
	now             func() time.Time
	tick            time.Duration
	window          time.Duration
	minRate         int64
	minReceiveRate  int64
	fetchTimeout    time.Duration
	downloadTimeout time.Duration
	uploadTimeout   time.Duration
	evictedHold     time.Duration
	listTTL         time.Duration
}

func defaultTuning() tuning {
	return tuning{
		now: time.Now, tick: rateTick, window: rateWindow, minRate: minPrinterRate, minReceiveRate: minReceiveRate,
		fetchTimeout: fetchTimeout, downloadTimeout: downloadTimeout, uploadTimeout: uploadTimeout,
		evictedHold: evictedHold, listTTL: listTTL,
	}
}

// meter counts bytes and judges the average rate over fixed windows.
type meter struct {
	mu     sync.Mutex
	window time.Duration
	min    int64
	start  time.Time
	bytes  int64
}

func newMeter(now time.Time, window time.Duration, minRate int64) *meter {
	return &meter{window: window, min: minRate, start: now}
}

func (m *meter) add(n int) {
	m.mu.Lock()
	m.bytes += int64(n)
	m.mu.Unlock()
}

// slow reports whether a completed window averaged below the floor. A window that passes starts the next.
func (m *meter) slow(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	el := now.Sub(m.start)
	if el < m.window {
		return false
	}
	slow := float64(m.bytes) < float64(m.min)*el.Seconds()
	m.start, m.bytes = now, 0
	return slow
}

type meterWriter struct {
	w io.Writer
	m *meter
}

func (w *meterWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.m.add(n)
	return n, err
}

type meterReader struct {
	r io.Reader
	m *meter
}

func (r *meterReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.m.add(n)
	return n, err
}

// watch cancels with ErrTooSlow when m falls under its floor. The returned func stops the watcher.
func (s *Service) watch(m *meter, cancel context.CancelCauseFunc) (stop func()) {
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(s.t.tick)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if m.slow(s.t.now()) {
					cancel(ErrTooSlow)
					return
				}
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }
}

// guarded runs fn with the pooled session under an absolute deadline (total, covering the wait for
// the session too) and a throughput floor. fn must pass ctx to Retr and Stor, which close the
// data connection when ctx ends, and feed m with the bytes moved.
func (s *Service) guarded(parent context.Context, total time.Duration, fn func(ctx context.Context, c ftps.Client, m *meter) error) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	ctx, stopTimer := context.WithTimeoutCause(ctx, total, ErrTooSlow)
	defer stopTimer()
	err := s.pool.Do(ctx, func(c ftps.Client) error {
		m := newMeter(s.t.now(), s.t.window, s.t.minRate)
		stop := s.watch(m, cancel)
		defer stop()
		return fn(ctx, c, m)
	})
	if err != nil && errors.Is(context.Cause(ctx), ErrTooSlow) {
		return ErrTooSlow
	}
	return err
}
