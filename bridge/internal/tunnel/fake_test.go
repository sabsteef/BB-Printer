package tunnel

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"bbprinter/internal/tlspin"
)

const testCode = "12345678"

// fakePrinter speaks the tunnel protocol over TLS 1.3 in-process.
type fakePrinter struct {
	ln   net.Listener
	cert tls.Certificate

	chunkKB   int
	storages  []string
	existing  map[string]bool
	badAuth   bool
	badSeq    bool // answer with a wrong sequence
	oversize  bool // answer the storage query with a frame beyond MaxFrame
	errFrame  bool // answer the storage query with an error frame
	failFinal int  // result code for the final chunk when non-zero
	skipMD5   bool // never verify md5

	mu        sync.Mutex
	rawIn     int // bytes received before the login frame (must stay 0 on pin failure)
	stored    map[string][]byte
	chunks    []map[string]any
	gotCode   string
	connCount int
}

func newCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "fake"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func startFake(t *testing.T, cert tls.Certificate) *fakePrinter {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakePrinter{ln: ln, cert: cert, chunkKB: 1, storages: []string{"emmc", "udisk"},
		existing: map[string]bool{}, stored: map[string][]byte{}}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakePrinter) addr() string { return f.ln.Addr().String() }

func writeSrv(c net.Conn, typ byte, payload []byte) {
	var h [16]byte
	binary.LittleEndian.PutUint32(h[0:], uint32(len(payload)))
	binary.LittleEndian.PutUint32(h[4:], 0x0000013f|uint32(typ)<<16)
	_, _ = c.Write(append(h[:], payload...))
}

func (f *fakePrinter) reply(c net.Conn, cmd, seq, result int, body any) {
	b, _ := json.Marshal(map[string]any{"cmdtype": cmd, "mtype": mtypeCtrl, "sequence": seq, "result": result, "reply": body})
	writeSrv(c, frameJSON, b)
}

func (f *fakePrinter) serve(c net.Conn) {
	defer c.Close()
	f.mu.Lock()
	f.connCount++
	f.mu.Unlock()
	var up struct {
		name  string
		total int
		data  []byte
	}
	for {
		var h [16]byte
		if _, err := io.ReadFull(c, h[:]); err != nil {
			return
		}
		p := make([]byte, binary.LittleEndian.Uint32(h[0:]))
		if _, err := io.ReadFull(c, p); err != nil {
			return
		}
		switch binary.LittleEndian.Uint32(h[4:]) {
		case kindAuth:
			f.mu.Lock()
			f.gotCode = string(bytes.TrimRight(p[8:16], "\x00"))
			f.mu.Unlock()
			res := uint32(0)
			if f.badAuth || len(p) != 16 || string(bytes.TrimRight(p[:8], "\x00")) != "bblp" || f.gotCode != testCode {
				res = 1
			}
			var r [4]byte
			binary.LittleEndian.PutUint32(r[:], res)
			writeSrv(c, frameAuth, r[:])
		case kindJSON:
			f.json(c, p, &up.name, &up.total, &up.data)
		}
	}
}

func (f *fakePrinter) json(c net.Conn, p []byte, name *string, total *int, data *[]byte) {
	head, bin, _ := bytes.Cut(p, []byte("\n\n"))
	var m struct {
		MType, CmdType, Sequence int
		Req                      map[string]any
	}
	_ = json.Unmarshal(head, &m)
	seq := m.Sequence
	if f.badSeq {
		seq += 7
	}
	switch {
	case m.MType == mtypeOpen:
		b, _ := json.Marshal(map[string]any{"mtype": mtypeOpen, "sequence": seq, "result": 0, "reply": map[string]any{}})
		writeSrv(c, frameJSON, b)
	case m.CmdType == cmdMediaAbility:
		switch {
		case f.errFrame:
			writeSrv(c, frameError, []byte{9, 0, 0, 0})
		case f.oversize:
			var h [16]byte
			binary.LittleEndian.PutUint32(h[0:], MaxFrame+1)
			binary.LittleEndian.PutUint32(h[4:], 0x0002013f)
			_, _ = c.Write(h[:])
		default:
			f.reply(c, m.CmdType, seq, 0, map[string]any{"upload_storage": f.storages})
		}
	case m.CmdType == cmdUpload:
		f.upload(c, m.CmdType, seq, m.Req, bin, name, total, data)
	}
}

func (f *fakePrinter) upload(c net.Conn, cmd, seq int, req map[string]any, bin []byte, name *string, total *int, data *[]byte) {
	if _, isInit := req["path"]; isInit {
		*name, _ = req["path"].(string)
		*total = int(req["total"].(float64))
		*data = nil
		f.mu.Lock()
		taken := f.existing[*name]
		f.mu.Unlock()
		if taken {
			f.reply(c, cmd, seq, resultFileExist, map[string]any{"offset": 0})
			return
		}
		f.reply(c, cmd, seq, resultContinue, map[string]any{"chunk_size": f.chunkKB, "offset": 0})
		return
	}
	f.mu.Lock()
	f.chunks = append(f.chunks, req)
	f.mu.Unlock()
	if int(req["offset"].(float64)) != len(*data) || int(req["size"].(float64)) != len(bin) {
		f.reply(c, cmd, seq, 22, nil)
		return
	}
	*data = append(*data, bin...)
	if len(*data) < *total {
		return // like the H2D (LIVE): no reply to an intermediate fragment
	}
	sum := md5.Sum(*data)
	if got, _ := req["file_md5"].(string); !f.skipMD5 && got != hex.EncodeToString(sum[:]) {
		f.reply(c, cmd, seq, resultMD5Mismatch, nil)
		return
	}
	if f.failFinal != 0 {
		f.reply(c, cmd, seq, f.failFinal, nil)
		return
	}
	f.mu.Lock()
	f.stored[*name] = append([]byte(nil), *data...)
	f.existing[*name] = true
	f.mu.Unlock()
	f.reply(c, cmd, seq, 0, map[string]any{})
}

// pinned returns a Config that pins the fake's certificate under a fresh store.
func pinned(t *testing.T, f *fakePrinter) Config {
	t.Helper()
	store, err := tlspin.NewStore(t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return Config{Addr: f.addr(), TLS: store.Config("fake_8883"), AccessCode: testCode, IOTimeout: 3 * time.Second}
}

func ctx5(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}
