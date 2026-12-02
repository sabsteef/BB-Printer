package tunnel

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"time"
)

const (
	cmdMediaAbility = 7
	cmdUpload       = 5

	// StorageEMMC is the printer's internal storage.
	StorageEMMC = "emmc"

	// MaxUpload is the printer's own per-file limit (1 GB).
	MaxUpload = 1 << 30

	finalTimeout = 2 * time.Minute // the printer hashes and stores the whole file before the last reply
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._()-]{0,127}$`)

// ValidName reports whether name is acceptable to the tunnel (ErrInvalid otherwise).
func ValidName(name string) error { return validName(name) }

func validName(name string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("%w: file name", ErrInvalid)
	}
	return nil
}

// Storages lists the storage names the printer accepts uploads for (cmdtype 7, "upload_storage").
func (c *Conn) Storages(ctx context.Context) ([]string, error) {
	defer c.bind(ctx)()
	list, err := c.storages()
	return list, fix(ctx, err)
}

func (c *Conn) storages() ([]string, error) {
	seq := c.nextSeq()
	// "studio" is the value the live probe used; other peer names are untested.
	if err := c.send(cmdMediaAbility, seq, map[string]any{"peer": "studio", "api_version": 2}, nil); err != nil {
		return nil, err
	}
	r, err := c.recv(seq, c.io)
	if err != nil {
		return nil, err
	}
	if err := want(r, resultSuccess); err != nil {
		return nil, err
	}
	var body struct {
		UploadStorage []string `json:"upload_storage"`
	}
	if err := json.Unmarshal(r.Reply, &body); err != nil {
		return nil, fmt.Errorf("%w: bad storage reply", ErrProtocol)
	}
	return body.UploadStorage, nil
}

// initUpload runs the setup step of an upload: result 1 plus chunk size and offset, or 19 when the name is
// taken. No data is sent, and the printer creates nothing until the first chunk arrives.
func (c *Conn) initUpload(seq int, storage, name string, total int64) (reply, error) {
	req := map[string]any{"type": "model", "storage": storage, "path": name, "total": total}
	if err := c.send(cmdUpload, seq, req, nil); err != nil {
		return reply{}, err
	}
	r, err := c.recv(seq, c.io)
	if err != nil {
		return reply{}, err
	}
	return r, want(r, resultContinue)
}

// Exists reports whether name is taken, by running the upload setup step only (19 = exists, 1 = free).
func (c *Conn) Exists(ctx context.Context, storage, name string) (bool, error) {
	if err := validName(name); err != nil {
		return false, err
	}
	defer c.bind(ctx)()
	_, err := c.initUpload(c.nextSeq(), storage, name, 1)
	switch {
	case err == nil:
		return false, nil
	case isExists(err):
		return true, nil
	}
	return false, fix(ctx, err)
}

func isExists(err error) bool {
	re, ok := err.(*ResultError)
	return ok && re.Code == resultFileExist
}

// UploadSpec describes one upload. Body must hold exactly Size bytes; it is read twice (md5, then data).
type UploadSpec struct {
	Storage  string
	Name     string
	Size     int64
	Body     io.ReadSeeker
	Progress func(sent int64) // optional, called after each chunk
}

// Upload stores a file in a printer storage in chunks and returns its md5 (lowercase hex). It never
// overwrites: an existing name fails with ErrExists.
func (c *Conn) Upload(ctx context.Context, s UploadSpec) (string, error) {
	if err := validName(s.Name); err != nil {
		return "", err
	}
	if s.Storage == "" {
		s.Storage = StorageEMMC
	}
	if s.Size <= 0 || s.Size > MaxUpload || s.Body == nil {
		return "", fmt.Errorf("%w: size", ErrInvalid)
	}
	defer c.bind(ctx)()
	sum, err := c.upload(ctx, s)
	return sum, fix(ctx, err)
}

// sendChunk caps one upload fragment (the printer announces 255 KB).
const sendChunk = 128 << 10

func (c *Conn) upload(ctx context.Context, s UploadSpec) (string, error) {
	// The caller may hand over a body it already read (the files service validates its temp file first).
	if _, err := s.Body.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := md5.New()
	if n, err := io.Copy(h, io.LimitReader(s.Body, s.Size)); err != nil || n != s.Size {
		return "", fmt.Errorf("%w: body shorter than size", ErrInvalid)
	}
	if _, err := s.Body.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))

	seq := c.nextSeq()
	r, err := c.initUpload(seq, s.Storage, s.Name, s.Size)
	if err != nil {
		return "", err
	}
	var init struct {
		ChunkSize int64 `json:"chunk_size"` // KB
		Offset    int64 `json:"offset"`
	}
	if err := json.Unmarshal(r.Reply, &init); err != nil || init.ChunkSize <= 0 || init.ChunkSize > maxChunk/1024 || init.Offset != 0 {
		return "", fmt.Errorf("%w: bad upload setup", ErrProtocol)
	}
	// Fragments stay at or below sendChunk: well inside both the announced size and the frame cap.
	chunk := min(init.ChunkSize*1024, maxChunk, sendChunk)
	buf := make([]byte, chunk)
	var off int64
	for frag := 0; off < s.Size; frag++ {
		if err := ctx.Err(); err != nil {
			return "", context.Cause(ctx)
		}
		n := min(chunk, s.Size-off)
		if n <= 0 {
			return "", fmt.Errorf("%w: empty chunk", ErrProtocol)
		}
		if _, err := io.ReadFull(s.Body, buf[:n]); err != nil {
			return "", fmt.Errorf("%w: body ended early", ErrInvalid)
		}
		last := off+n == s.Size
		req := map[string]any{"frag_id": frag, "offset": off, "size": n}
		timeout := c.io
		if last {
			req["file_md5"] = sum
			timeout = finalTimeout
		}
		if err := c.send(cmdUpload, seq, req, buf[:n]); err != nil {
			return "", err
		}
		// The H2D answers only the last fragment (LIVE 2026-11-30): waiting for a reply after an
		// intermediate one stalls the transfer until the printer gives up with -9203. A refusal mid-way
		// shows up in the final reply.
		if last {
			r, err := c.recv(seq, timeout)
			if err != nil {
				return "", err
			}
			if err := want(r, resultSuccess); err != nil {
				return "", err
			}
		}
		off += n
		if s.Progress != nil {
			s.Progress(off)
		}
	}
	return sum, nil
}
