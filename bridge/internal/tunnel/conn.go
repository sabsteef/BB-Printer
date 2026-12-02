// Package tunnel is a client for the printer's file tunnel on TCP port 6000, the only way to reach the
// H2D's internal storage (eMMC). The protocol is described in notes/2026-11-30-port6000-file-tunnel.md:
// 16-byte little-endian frame headers, a login frame, then JSON requests. Login, the storage query and
// upload were confirmed live; printing from an uploaded file was not.
package tunnel

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	// Port is the printer's file tunnel port.
	Port = "6000"

	// MaxFrame bounds the payload of any frame in either direction. The largest legitimate frame is one
	// upload chunk plus a small JSON envelope.
	MaxFrame = 2 << 20
	// maxChunk bounds the chunk size the printer may dictate.
	maxChunk = 1 << 20

	headerLen = 16
	userName  = "bblp"
	codeLen   = 8

	kindAuth = 0x0101013f // client header word 1: login
	kindJSON = 0x0102013f // client header word 1: JSON request
	kindMask = 0x0000ffff // low half of word 1 is a constant tag in both directions
	kindTag  = 0x013f

	frameAuth  = 1 // header byte 6 of a server frame
	frameJSON  = 2
	frameError = 3

	mtypeOpen = 0x3003 // stream open
	mtypeCtrl = 0x3001 // file system control channel

	defaultDialTimeout = 10 * time.Second
	defaultIOTimeout   = 30 * time.Second
	// maxNotifies is how many unsolicited frames (list-change notifies) one wait skips before giving up.
	maxNotifies = 32
)

// Config describes one tunnel connection.
type Config struct {
	// Addr is host:port of the tunnel.
	Addr string
	// TLS must pin the printer certificate (internal/tlspin). It is required: there is no default, so the
	// tunnel can never run unverified. TLS 1.3 is enforced on a copy.
	TLS        *tls.Config
	AccessCode string
	// DialTimeout and IOTimeout default to 10s and 30s. IOTimeout is an idle limit for each read and write.
	DialTimeout time.Duration
	IOTimeout   time.Duration
}

// Conn is a logged-in tunnel session. It is not safe for concurrent use.
type Conn struct {
	c      net.Conn
	io     time.Duration
	frames uint32 // frames sent: the header sequence
	reqs   int    // next request sequence
	once   sync.Once
}

// Dial connects, lets the TLS handshake verify the certificate pin, and only then sends the access code.
// ctx bounds the dial and the login.
func Dial(ctx context.Context, cfg Config) (*Conn, error) {
	if cfg.TLS == nil {
		return nil, fmt.Errorf("%w: no TLS pin configured", ErrInvalid)
	}
	if n := len(cfg.AccessCode); n == 0 || n > codeLen || bytes.IndexByte([]byte(cfg.AccessCode), 0) >= 0 {
		return nil, fmt.Errorf("%w: access code must be 1-%d bytes", ErrInvalid, codeLen)
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = defaultDialTimeout
	}
	if cfg.IOTimeout <= 0 {
		cfg.IOTimeout = defaultIOTimeout
	}
	tc := cfg.TLS.Clone()
	tc.MinVersion = tls.VersionTLS13
	if tc.ServerName == "" {
		if host, _, err := net.SplitHostPort(cfg.Addr); err == nil {
			tc.ServerName = host
		}
	}
	dctx, cancel := context.WithTimeout(ctx, cfg.DialTimeout)
	defer cancel()
	raw, err := (&net.Dialer{}).DialContext(dctx, "tcp", cfg.Addr)
	if err != nil {
		return nil, fmt.Errorf("tunnel: connect: %w", err)
	}
	t := tls.Client(raw, tc)
	if err := t.HandshakeContext(dctx); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("tunnel: tls: %w", err)
	}
	c := &Conn{c: t, io: cfg.IOTimeout}
	stop := c.bind(ctx)
	defer stop()
	if err := c.login(cfg.AccessCode); err != nil {
		_ = c.Close()
		return nil, fix(ctx, err)
	}
	return c, nil
}

// Close ends the session.
func (c *Conn) Close() error {
	var err error
	c.once.Do(func() { err = c.c.Close() })
	return err
}

// bind closes the connection when ctx ends, which unblocks any pending read or write. The returned func
// detaches it.
func (c *Conn) bind(ctx context.Context) (stop func() bool) {
	return context.AfterFunc(ctx, func() { _ = c.Close() })
}

// fix prefers the context's cause over the I/O error its cancellation produced.
func fix(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

func (c *Conn) writeFrame(kind uint32, payload []byte) error {
	if len(payload) > MaxFrame {
		return ErrFrameTooLarge
	}
	buf := make([]byte, headerLen+len(payload))
	binary.LittleEndian.PutUint32(buf[0:], uint32(len(payload)))
	binary.LittleEndian.PutUint32(buf[4:], kind)
	binary.LittleEndian.PutUint32(buf[8:], c.frames)
	c.frames++
	copy(buf[headerLen:], payload)
	_ = c.c.SetWriteDeadline(time.Now().Add(c.io))
	_, err := c.c.Write(buf)
	return err
}

// readFrame returns the frame type (header byte 6) and payload. The length is checked before anything is
// allocated; an error frame becomes a *FrameError.
func (c *Conn) readFrame(timeout time.Duration) (byte, []byte, error) {
	var h [headerLen]byte
	_ = c.c.SetReadDeadline(time.Now().Add(timeout))
	if _, err := io.ReadFull(c.c, h[:]); err != nil {
		return 0, nil, err
	}
	n := binary.LittleEndian.Uint32(h[0:])
	if n > MaxFrame {
		return 0, nil, ErrFrameTooLarge
	}
	if binary.LittleEndian.Uint32(h[4:])&kindMask != kindTag {
		return 0, nil, fmt.Errorf("%w: bad frame tag", ErrProtocol)
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(c.c, p); err != nil {
		return 0, nil, err
	}
	if h[6] == frameError {
		var code uint32
		if len(p) >= 4 {
			code = binary.LittleEndian.Uint32(p)
		}
		return 0, nil, &FrameError{Code: code}
	}
	return h[6], p, nil
}

// login sends the 16-byte user/code payload, then opens the file-system control channel.
func (c *Conn) login(code string) error {
	p := make([]byte, 16)
	copy(p[:8], userName)
	copy(p[8:], code)
	if err := c.writeFrame(kindAuth, p); err != nil {
		return err
	}
	typ, r, err := c.readFrame(c.io)
	if err != nil {
		return err
	}
	if typ != frameAuth || len(r) < 4 {
		return fmt.Errorf("%w: bad login reply", ErrProtocol)
	}
	if binary.LittleEndian.Uint32(r) != 0 {
		return ErrAuth
	}
	open, _ := json.Marshal(map[string]any{
		"sequence": 0, "mtype": mtypeOpen,
		"req": map[string]any{"t_av": 0, "mtype": mtypeCtrl, "peer_t": 2, "pid": "printbridge", "ver": "1.0"},
	})
	if err := c.writeFrame(kindJSON, open); err != nil {
		return err
	}
	rep, err := c.recv(0, c.io)
	if err != nil {
		return err
	}
	if rep.MType != mtypeOpen || rep.result() != resultSuccess {
		return fmt.Errorf("%w: stream open refused", ErrProtocol)
	}
	return nil
}

type reply struct {
	CmdType  int             `json:"cmdtype"`
	MType    int             `json:"mtype"`
	Sequence *int            `json:"sequence"`
	Result   *int            `json:"result"`
	Reply    json.RawMessage `json:"reply"`
}

// result is the result code, or -1 when absent.
func (r reply) result() int {
	if r.Result == nil {
		return -1
	}
	return *r.Result
}

// nextSeq returns the sequence number of the next request.
func (c *Conn) nextSeq() int {
	s := c.reqs
	c.reqs++
	return s
}

// send writes one JSON request frame for sequence seq: {"mtype","cmdtype","sequence","req"}, then optionally
// "\n\n" and binary data.
func (c *Conn) send(cmd, seq int, req any, bin []byte) error {
	msg, err := json.Marshal(struct {
		MType    int `json:"mtype"`
		CmdType  int `json:"cmdtype"`
		Sequence int `json:"sequence"`
		Req      any `json:"req"`
	}{mtypeCtrl, cmd, seq, req})
	if err != nil {
		return err
	}
	if bin != nil {
		msg = append(append(msg, '\n', '\n'), bin...)
	}
	return c.writeFrame(kindJSON, msg)
}

// recv waits for the answer to sequence seq. Frames without a result are notifications and are skipped (up
// to a limit); an answer with another sequence is a protocol error.
func (c *Conn) recv(seq int, timeout time.Duration) (reply, error) {
	for range maxNotifies + 1 {
		typ, p, err := c.readFrame(timeout)
		if err != nil {
			return reply{}, err
		}
		if typ != frameJSON {
			return reply{}, fmt.Errorf("%w: unexpected frame type %d", ErrProtocol, typ)
		}
		if i := bytes.Index(p, []byte("\n\n")); i >= 0 {
			p = p[:i]
		}
		var r reply
		if err := json.Unmarshal(p, &r); err != nil {
			return reply{}, fmt.Errorf("%w: bad json", ErrProtocol)
		}
		if r.Result == nil {
			continue
		}
		if r.Sequence == nil || *r.Sequence != seq {
			return reply{}, fmt.Errorf("%w: sequence mismatch", ErrProtocol)
		}
		return r, nil
	}
	return reply{}, fmt.Errorf("%w: too many notifications", ErrProtocol)
}

// want returns a *ResultError unless the result is one of the accepted codes.
func want(r reply, codes ...int) error {
	got := r.result()
	for _, c := range codes {
		if got == c {
			return nil
		}
	}
	return &ResultError{Code: got}
}
