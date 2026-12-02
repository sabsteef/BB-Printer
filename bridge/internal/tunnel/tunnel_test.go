package tunnel

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"io"
	"slices"
	"testing"
	"time"
)

func dialOK(t *testing.T, f *fakePrinter) *Conn {
	t.Helper()
	c, err := Dial(ctx5(t), pinned(t, f))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestLoginAndStorages(t *testing.T) {
	f := startFake(t, newCert(t))
	c := dialOK(t, f)
	got, err := c.Storages(ctx5(t))
	if err != nil || !slices.Equal(got, []string{"emmc", "udisk"}) {
		t.Fatalf("storages %v %v", got, err)
	}
}

func TestLoginRejected(t *testing.T) {
	f := startFake(t, newCert(t))
	f.badAuth = true
	if _, err := Dial(ctx5(t), pinned(t, f)); !errors.Is(err, ErrAuth) {
		t.Fatalf("want ErrAuth, got %v", err)
	}
}

func TestDialNeedsPinAndValidCode(t *testing.T) {
	cfg := Config{Addr: "127.0.0.1:1", AccessCode: testCode}
	if _, err := Dial(context.Background(), cfg); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no pin: %v", err)
	}
	f := startFake(t, newCert(t))
	cfg = pinned(t, f)
	for _, code := range []string{"", "123456789", "12\x00"} {
		cfg.AccessCode = code
		if _, err := Dial(context.Background(), cfg); !errors.Is(err, ErrInvalid) {
			t.Fatalf("code %q: %v", code, err)
		}
	}
}

func TestPinMismatchSendsNoCredentials(t *testing.T) {
	first := startFake(t, newCert(t))
	cfg := pinned(t, first)
	c, err := Dial(ctx5(t), cfg) // pins the first certificate
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	other := startFake(t, newCert(t))
	cfg.Addr = other.addr()
	if _, err := Dial(ctx5(t), cfg); err == nil {
		t.Fatal("dial to a different certificate succeeded")
	}
	other.mu.Lock()
	defer other.mu.Unlock()
	if other.gotCode != "" {
		t.Fatal("access code was sent to an unpinned peer")
	}
}

func TestUploadChunksAndMD5(t *testing.T) {
	f := startFake(t, newCert(t))
	c := dialOK(t, f)
	data := bytes.Repeat([]byte("0123456789"), 250) // 2500 bytes, 1 KB chunks -> 3 chunks
	var progress []int64
	sum, err := c.Upload(ctx5(t), UploadSpec{Name: "a.gcode.3mf", Size: int64(len(data)), Body: bytes.NewReader(data),
		Progress: func(n int64) { progress = append(progress, n) }})
	if err != nil {
		t.Fatal(err)
	}
	want := md5.Sum(data)
	if sum != hex.EncodeToString(want[:]) {
		t.Fatalf("md5 %s", sum)
	}
	if !bytes.Equal(f.stored["a.gcode.3mf"], data) {
		t.Fatal("stored data differs")
	}
	if len(f.chunks) != 3 || !slices.Equal(progress, []int64{1024, 2048, 2500}) {
		t.Fatalf("chunks %d progress %v", len(f.chunks), progress)
	}
	for i, ch := range f.chunks {
		_, hasMD5 := ch["file_md5"]
		if hasMD5 != (i == 2) || int(ch["frag_id"].(float64)) != i {
			t.Fatalf("chunk %d: %v", i, ch)
		}
	}
}

// The files service hands over its temp file after receiving and validating it, so the read offset sits at the
// end. Upload must start from the beginning (live 2026-12-02: every eMMC upload failed with "body shorter").
func TestUploadReadsFromTheStartWhateverTheOffset(t *testing.T) {
	f := startFake(t, newCert(t))
	c := dialOK(t, f)
	data := bytes.Repeat([]byte("abc"), 500)
	body := bytes.NewReader(data)
	if _, err := body.Seek(0, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	sum, err := c.Upload(ctx5(t), UploadSpec{Name: "b.gcode.3mf", Size: int64(len(data)), Body: body})
	want := md5.Sum(data)
	if err != nil || sum != hex.EncodeToString(want[:]) || !bytes.Equal(f.stored["b.gcode.3mf"], data) {
		t.Fatalf("upload from end offset: sum %s err %v", sum, err)
	}
}

func TestUploadRefusesExisting(t *testing.T) {
	f := startFake(t, newCert(t))
	f.existing["x.3mf"] = true
	c := dialOK(t, f)
	_, err := c.Upload(ctx5(t), UploadSpec{Name: "x.3mf", Size: 3, Body: bytes.NewReader([]byte("abc"))})
	if !errors.Is(err, ErrExists) {
		t.Fatalf("want ErrExists, got %v", err)
	}
	if len(f.chunks) != 0 {
		t.Fatal("data was sent for an existing name")
	}
}

func TestExists(t *testing.T) {
	f := startFake(t, newCert(t))
	f.existing["taken.3mf"] = true
	c := dialOK(t, f)
	if ok, err := c.Exists(ctx5(t), "emmc", "taken.3mf"); err != nil || !ok {
		t.Fatalf("taken: %v %v", ok, err)
	}
	if ok, err := c.Exists(ctx5(t), "emmc", "free.3mf"); err != nil || ok {
		t.Fatalf("free: %v %v", ok, err)
	}
}

func TestUploadMD5MismatchAndFinalErrors(t *testing.T) {
	for _, tc := range []struct {
		code int
		want error
	}{{resultSpaceNotEnough, ErrNoSpace}, {resultBusy, ErrBusy}, {resultStorageUnavailable, ErrStorageUnavailable}, {99, ErrRemote}} {
		f := startFake(t, newCert(t))
		f.failFinal = tc.code
		c := dialOK(t, f)
		_, err := c.Upload(ctx5(t), UploadSpec{Name: "x.3mf", Size: 3, Body: bytes.NewReader([]byte("abc"))})
		if !errors.Is(err, tc.want) {
			t.Fatalf("code %d: %v", tc.code, err)
		}
	}
}

func TestUploadValidation(t *testing.T) {
	f := startFake(t, newCert(t))
	c := dialOK(t, f)
	body := bytes.NewReader([]byte("abc"))
	for _, name := range []string{"", "../x.3mf", "a/b.3mf", ".hidden", "a b.3mf", "x\n.3mf"} {
		if _, err := c.Upload(ctx5(t), UploadSpec{Name: name, Size: 3, Body: body}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("name %q: %v", name, err)
		}
	}
	if _, err := c.Upload(ctx5(t), UploadSpec{Name: "x.3mf", Size: 0, Body: body}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zero size: %v", err)
	}
	if _, err := c.Upload(ctx5(t), UploadSpec{Name: "x.3mf", Size: 10, Body: body}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short body: %v", err)
	}
	if len(f.chunks) != 0 {
		t.Fatal("invalid upload reached the wire")
	}
}

func TestErrorFrame(t *testing.T) {
	f := startFake(t, newCert(t))
	f.errFrame = true
	c := dialOK(t, f)
	_, err := c.Storages(ctx5(t))
	var fe *FrameError
	if !errors.As(err, &fe) || fe.Code != 9 || !errors.Is(err, ErrProtocol) {
		t.Fatalf("got %v", err)
	}
}

func TestOversizedFrame(t *testing.T) {
	f := startFake(t, newCert(t))
	f.oversize = true
	c := dialOK(t, f)
	if _, err := c.Storages(ctx5(t)); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestBadSequence(t *testing.T) {
	f := startFake(t, newCert(t))
	c := dialOK(t, f)
	f.mu.Lock()
	f.badSeq = true
	f.mu.Unlock()
	if _, err := c.Storages(ctx5(t)); !errors.Is(err, ErrProtocol) {
		t.Fatalf("got %v", err)
	}
}

func TestContextCancelStopsUpload(t *testing.T) {
	f := startFake(t, newCert(t))
	c := dialOK(t, f)
	ctx, cancel := context.WithCancelCause(context.Background())
	cause := errors.New("stop")
	data := bytes.Repeat([]byte("x"), 8192)
	_, err := c.Upload(ctx, UploadSpec{Name: "c.3mf", Size: int64(len(data)), Body: bytes.NewReader(data),
		Progress: func(int64) { cancel(cause) }})
	if !errors.Is(err, cause) {
		t.Fatalf("got %v", err)
	}
}

func TestReadDeadline(t *testing.T) {
	f := startFake(t, newCert(t))
	cfg := pinned(t, f)
	cfg.IOTimeout = 100 * time.Millisecond
	c, err := Dial(ctx5(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.send(cmdMediaAbility, c.nextSeq(), nil, nil)
	if _, _, err := c.readFrame(50 * time.Millisecond); err != nil {
		t.Fatal(err) // reply arrives
	}
	start := time.Now()
	if _, _, err := c.readFrame(100 * time.Millisecond); err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("expected a timeout, got %v", err)
	}
}

// The H2D announces 255 KB chunks but refuses fragments that large; the client sends at most sendChunk.
func TestUploadCapsAnnouncedChunk(t *testing.T) {
	f := startFake(t, newCert(t))
	f.chunkKB = 255
	c := dialOK(t, f)
	data := bytes.Repeat([]byte{7}, 300<<10)
	if _, err := c.Upload(ctx5(t), UploadSpec{Name: "big.gcode.3mf", Size: int64(len(data)), Body: bytes.NewReader(data)}); err != nil {
		t.Fatal(err)
	}
	if len(f.chunks) != 3 {
		t.Fatalf("chunks %d, want 3 of at most %d bytes", len(f.chunks), sendChunk)
	}
	for _, ch := range f.chunks {
		if int(ch["size"].(float64)) > sendChunk {
			t.Fatalf("fragment %v larger than %d", ch["size"], sendChunk)
		}
	}
}
