package ftps

import (
	"context"
	"errors"
	"io"
	"net/textproto"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jlaffaye/ftp"
)

// stubClient counts lifecycle calls.
type stubClient struct {
	closed  atomic.Bool
	pingErr error
	pings   atomic.Int32
	listErr error
}

func (c *stubClient) List(string) ([]*ftp.Entry, error)                      { return nil, c.listErr }
func (c *stubClient) Retr(context.Context, string, io.Writer) (int64, error) { return 0, nil }
func (c *stubClient) Stor(context.Context, string, io.Reader) error          { return nil }
func (c *stubClient) Rename(string, string) error                            { return nil }
func (c *stubClient) Delete(string) error                                    { return nil }
func (c *stubClient) Ping() error                                            { c.pings.Add(1); return c.pingErr }
func (c *stubClient) Close() error                                           { c.closed.Store(true); return nil }

type dialer struct {
	mu      sync.Mutex
	clients []*stubClient
	err     error
}

func (d *dialer) dial() (Client, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return nil, d.err
	}
	c := &stubClient{}
	d.clients = append(d.clients, c)
	return c, nil
}

func (d *dialer) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.clients)
}

func TestPoolReusesSessionAndSerializes(t *testing.T) {
	d := &dialer{}
	p := NewPool(d.dial, PoolOptions{BusyWait: 2 * time.Second})
	var running, peak atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := p.Do(context.Background(), func(Client) error {
				n := running.Add(1)
				if n > peak.Load() {
					peak.Store(n)
				}
				time.Sleep(5 * time.Millisecond)
				running.Add(-1)
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if peak.Load() != 1 {
		t.Fatalf("%d operations ran at once, want 1", peak.Load())
	}
	if d.count() != 1 {
		t.Fatalf("dialed %d sessions, want 1", d.count())
	}
}

func TestPoolBusyWhenSessionStaysTaken(t *testing.T) {
	p := NewPool((&dialer{}).dial, PoolOptions{BusyWait: 30 * time.Millisecond})
	hold, release := make(chan struct{}), make(chan struct{})
	go p.Do(context.Background(), func(Client) error { close(hold); <-release; return nil })
	<-hold
	err := p.Do(context.Background(), func(Client) error { return nil })
	close(release)
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
}

func TestPoolStopsWaitingWhenContextEnds(t *testing.T) {
	p := NewPool((&dialer{}).dial, PoolOptions{BusyWait: time.Minute})
	hold, release := make(chan struct{}), make(chan struct{})
	go p.Do(context.Background(), func(Client) error { close(hold); <-release; return nil })
	<-hold
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := p.Do(ctx, func(Client) error { return nil })
	close(release)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestPoolDiscardsSessionAfterTransportErrorButKeepsItAfterReply(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		wantDials int
	}{
		{"transport error redials", errors.New("connection reset"), 2},
		{"550 reply keeps session", &textproto.Error{Code: 550, Msg: "no"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &dialer{}
			p := NewPool(d.dial, PoolOptions{})
			if err := p.Do(context.Background(), func(Client) error { return tc.err }); !errors.Is(err, tc.err) {
				t.Fatal(err)
			}
			_ = p.Do(context.Background(), func(Client) error { return nil })
			if d.count() != tc.wantDials {
				t.Fatalf("dials = %d, want %d", d.count(), tc.wantDials)
			}
		})
	}
}

func TestPoolClosesIdleSession(t *testing.T) {
	d := &dialer{}
	p := NewPool(d.dial, PoolOptions{Idle: 30 * time.Millisecond})
	_ = p.Do(context.Background(), func(Client) error { return nil })
	deadline := time.Now().Add(2 * time.Second)
	for !d.clients[0].closed.Load() {
		if time.Now().After(deadline) {
			t.Fatal("idle session was not closed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = p.Do(context.Background(), func(Client) error { return nil })
	if d.count() != 2 {
		t.Fatalf("dials = %d, want a reconnect", d.count())
	}
}

func TestPoolRedialsWhenStaleSessionFailsPing(t *testing.T) {
	d := &dialer{}
	p := NewPool(d.dial, PoolOptions{PingAfter: time.Nanosecond})
	_ = p.Do(context.Background(), func(Client) error { return nil })
	d.clients[0].pingErr = errors.New("closed by printer")
	_ = p.Do(context.Background(), func(Client) error { return nil })
	if d.count() != 2 || !d.clients[0].closed.Load() {
		t.Fatalf("dials = %d, old closed = %v", d.count(), d.clients[0].closed.Load())
	}
}

func TestPoolReportsDialError(t *testing.T) {
	d := &dialer{err: ErrNotConfigured}
	p := NewPool(d.dial, PoolOptions{})
	if err := p.Do(context.Background(), func(Client) error { return nil }); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}
