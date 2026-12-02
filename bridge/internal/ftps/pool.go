package ftps

import (
	"context"
	"errors"
	"net/textproto"
	"sync"
	"time"

	"github.com/jlaffaye/ftp"
	"io"
)

// Client is the set of FTPS operations the bridge needs. *Conn implements it.
type Client interface {
	List(dir string) ([]*ftp.Entry, error)
	// Retr and Stor stop with ctx's cause once ctx ends, closing the data connection.
	Retr(ctx context.Context, path string, w io.Writer) (int64, error)
	Stor(ctx context.Context, path string, r io.Reader) error
	Rename(from, to string) error
	Delete(path string) error
	Ping() error
	Close() error
}

var (
	// ErrBusy means another operation held the single session for longer than the wait limit.
	ErrBusy = errors.New("ftps: session busy")
	// ErrNotConfigured is for a dial function to report that no printer is set up.
	ErrNotConfigured = errors.New("ftps: printer not configured")
)

// PoolOptions tune a Pool. Zero values select the defaults.
type PoolOptions struct {
	Idle      time.Duration // close the session after this long unused (default 60 s)
	BusyWait  time.Duration // wait this long for the session before ErrBusy (default 30 s)
	PingAfter time.Duration // verify a reused session that idled longer than this (default 10 s)
}

// Pool owns at most one FTPS session and serializes every operation on it: the printer
// copes badly with parallel sessions. The session is dialed on demand, closed when idle
// and replaced after any transport error.
type Pool struct {
	dial func() (Client, error)
	opt  PoolOptions
	sem  chan struct{}

	mu   sync.Mutex
	cli  Client // set only while the session is idle
	last time.Time
	tm   *time.Timer
}

func NewPool(dial func() (Client, error), opt PoolOptions) *Pool {
	if opt.Idle <= 0 {
		opt.Idle = 60 * time.Second
	}
	if opt.BusyWait <= 0 {
		opt.BusyWait = 30 * time.Second
	}
	if opt.PingAfter <= 0 {
		opt.PingAfter = 10 * time.Second
	}
	return &Pool{dial: dial, opt: opt, sem: make(chan struct{}, 1)}
}

// Do runs fn with exclusive use of the session. It returns ErrBusy when the session stays
// taken for BusyWait, and ctx's error when ctx ends first.
func (p *Pool) Do(ctx context.Context, fn func(Client) error) error {
	wait := time.NewTimer(p.opt.BusyWait)
	defer wait.Stop()
	select {
	case p.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-wait.C:
		return ErrBusy
	}
	defer func() { <-p.sem }()

	cli, err := p.take()
	if err != nil {
		return err
	}
	err = fn(cli)
	if err != nil && !isReply(err) {
		_ = cli.Close()
		return err
	}
	p.put(cli)
	return err
}

// Close drops the idle session. A running operation finishes first.
func (p *Pool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dropLocked()
}

func (p *Pool) take() (Client, error) {
	p.mu.Lock()
	cli, last := p.cli, p.last
	p.cli = nil
	if p.tm != nil {
		p.tm.Stop()
	}
	p.mu.Unlock()

	if cli != nil && time.Since(last) > p.opt.PingAfter && cli.Ping() != nil {
		_ = cli.Close()
		cli = nil
	}
	if cli != nil {
		return cli, nil
	}
	return p.dial()
}

func (p *Pool) put(cli Client) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cli, p.last = cli, time.Now()
	p.tm = time.AfterFunc(p.opt.Idle, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.cli != nil && time.Since(p.last) >= p.opt.Idle {
			p.dropLocked()
		}
	})
}

func (p *Pool) dropLocked() {
	if p.cli != nil {
		_ = p.cli.Close()
		p.cli = nil
	}
}

// isReply reports a protocol-level refusal (550 and the like): the session is still sound.
func isReply(err error) bool {
	var te *textproto.Error
	return errors.As(err, &te)
}

// IsReply reports whether err is an FTP reply with the given code, such as 550 for a missing file.
func IsReply(err error, code int) bool {
	var te *textproto.Error
	return errors.As(err, &te) && te.Code == code
}

var _ Client = (*Conn)(nil)
