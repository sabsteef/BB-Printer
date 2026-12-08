package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"bbprinter/internal/files"
)

const (
	uploadReadIdle     = 30 * time.Second // a body read that stalls this long fails; the service enforces the overall rate
	downloadWriteIdle  = 30 * time.Second // a client that stops reading releases its staged download
	downloadMaxTime    = 30 * time.Minute // absolute cap on serving one download, however steadily it trickles
	maxPlateNumber     = 9999
	heavyRequests      = 30 // meta and thumbnail requests per client per heavyWindow
	heavyWindow        = 10 * time.Second
	maxTrackedClients  = 256
	codeRequestTimeout = "request_timeout"
)

// FileService backs the printer storage endpoints under /api/v1/files.
type FileService interface {
	Feature
	MaxUploadBytes() int64
	List(ctx context.Context, st files.Storage, dir files.Dir) (files.Listing, error)
	Download(ctx context.Context, st files.Storage, dir files.Dir, name string, open func(files.Entry) io.Writer) error
	Delete(ctx context.Context, st files.Storage, dir files.Dir, name string) error
	Meta(ctx context.Context, st files.Storage, dir files.Dir, name string) (files.FileMeta, error)
	Thumbnail(ctx context.Context, st files.Storage, dir files.Dir, name string, plate int) ([]byte, error)
	Upload(ctx context.Context, req files.UploadRequest) (files.UploadResult, error)
	UploadStatus(id string) (files.Job, bool)
}

func (s *server) registerFiles(mux *router) {
	if !enabled(s.opts.Files) {
		return
	}
	h := &fileHandlers{svc: s.opts.Files, log: s.log, heavy: newClientLimiter(heavyRequests, heavyWindow, time.Now)}
	const item = "/api/v1/files/{storage}/{dir}/{name}"
	mux.Handle("GET /api/v1/files", s.auth(http.HandlerFunc(h.list)))
	mux.Handle("GET /api/v1/files/uploads/{id}", s.auth(http.HandlerFunc(h.uploadStatus)))
	mux.Handle("GET "+item, s.auth(http.HandlerFunc(h.download)))
	mux.Handle("DELETE "+item, s.auth(http.HandlerFunc(h.delete)))
	mux.Handle("GET "+item+"/meta", s.auth(h.limited(h.meta)))
	mux.Handle("GET "+item+"/plates/{n}/thumbnail.png", s.auth(h.limited(h.thumbnail)))
	mux.Handle("PUT /api/v1/files/{storage}/{name}", s.auth(http.HandlerFunc(h.upload)))
}

type fileHandlers struct {
	svc   FileService
	log   *slog.Logger
	heavy *clientLimiter // meta and thumbnail: an uncached one makes the printer send a whole 3MF
}

// limited rate-limits a handler per client.
func (h *fileHandlers) limited(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.heavy.allow(clientKey(r)) {
			w.Header().Set("Retry-After", strconv.Itoa(int(heavyWindow/time.Second)))
			writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
			return
		}
		next(w, r)
	})
}

// clientKey names the caller for rate limiting by its network address. Headers are not used: on a
// read-only route nothing verifies them, so a client could pick its own bucket. Behind a local
// tunnel every caller shares one address, which makes this a shared limit, the safe direction.
func clientKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return host
}

// clientLimiter keeps one fixed-window limiter per client, bounded in size.
type clientLimiter struct {
	mu       sync.Mutex
	max      int
	window   time.Duration
	now      func() time.Time
	byClient map[string]*limiter
	overflow *limiter // shared by clients beyond maxTrackedClients
}

func newClientLimiter(max int, window time.Duration, now func() time.Time) *clientLimiter {
	c := &clientLimiter{max: max, window: window, now: now, byClient: map[string]*limiter{}}
	c.overflow = c.newOne()
	return c
}

func (c *clientLimiter) newOne() *limiter {
	l := newLimiter(c.max, c.window)
	l.now = c.now
	return l
}

func (c *clientLimiter) allow(key string) bool {
	c.mu.Lock()
	l, ok := c.byClient[key]
	if !ok {
		if len(c.byClient) >= maxTrackedClients {
			c.pruneLocked()
		}
		if len(c.byClient) >= maxTrackedClients {
			l = c.overflow
		} else {
			l = c.newOne()
			c.byClient[key] = l
		}
	}
	c.mu.Unlock()
	return l.allow()
}

// pruneLocked forgets clients whose window has passed.
func (c *clientLimiter) pruneLocked() {
	now := c.now()
	for k, l := range c.byClient {
		l.mu.Lock()
		idle := now.Sub(l.windowStart) >= c.window
		l.mu.Unlock()
		if idle {
			delete(c.byClient, k)
		}
	}
}

// target parses the storage and directory a request names. Empty values select usb and root.
func target(storage, dir string) (files.Storage, files.Dir, error) {
	if storage == "" {
		storage = string(files.StorageUSB)
	}
	if dir == "" {
		dir = string(files.DirRoot)
	}
	st, err := files.ParseStorage(storage)
	if err != nil {
		return "", "", err
	}
	d, err := files.ParseDir(dir)
	return st, d, err
}

func (h *fileHandlers) list(w http.ResponseWriter, r *http.Request) {
	st, dir, err := target(r.URL.Query().Get("storage"), r.URL.Query().Get("dir"))
	if err != nil {
		h.fail(w, err)
		return
	}
	out, err := h.svc.List(r.Context(), st, dir)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *fileHandlers) download(w http.ResponseWriter, r *http.Request) {
	st, dir, err := target(r.PathValue("storage"), r.PathValue("dir"))
	if err != nil {
		h.fail(w, err)
		return
	}
	name := r.PathValue("name")
	rc := http.NewResponseController(w)
	started := false
	err = h.svc.Download(r.Context(), st, dir, name, func(e files.Entry) io.Writer {
		hdr := w.Header()
		hdr.Set("Content-Type", files.ContentType(name))
		hdr.Set("Content-Length", strconv.FormatUint(e.Size, 10))
		if cd := mime.FormatMediaType("attachment", map[string]string{"filename": name}); cd != "" {
			hdr.Set("Content-Disposition", cd)
		}
		started = true
		return &idleWriter{w: w, rc: rc, until: time.Now().Add(downloadMaxTime)}
	})
	switch {
	case err == nil:
	case started:
		// Headers are out; the short body makes the server drop the connection, which the client sees as a failed download.
		h.log.Warn("file download aborted", "err", err)
	default:
		h.fail(w, err)
	}
}

// idleWriter arms a fresh write deadline before every write: downloadWriteIdle from now, but never
// past until, so a client that trickles bytes cannot hold the response open for ever.
type idleWriter struct {
	w     http.ResponseWriter
	rc    *http.ResponseController
	until time.Time
}

func (i *idleWriter) Write(p []byte) (int, error) {
	d := time.Now().Add(downloadWriteIdle)
	if d.After(i.until) {
		d = i.until
	}
	_ = i.rc.SetWriteDeadline(d) // unsupported on some writers; then no deadline
	return i.w.Write(p)
}

// idleReader arms a fresh read deadline before every read, so a body that stalls fails the read
// instead of blocking it; the service cuts off bodies that merely crawl.
type idleReader struct {
	r  io.Reader
	rc *http.ResponseController
}

func (i *idleReader) Read(p []byte) (int, error) {
	_ = i.rc.SetReadDeadline(time.Now().Add(uploadReadIdle))
	return i.r.Read(p)
}

func (h *fileHandlers) delete(w http.ResponseWriter, r *http.Request) {
	st, dir, err := target(r.PathValue("storage"), r.PathValue("dir"))
	if err == nil {
		err = h.svc.Delete(r.Context(), st, dir, r.PathValue("name"))
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *fileHandlers) meta(w http.ResponseWriter, r *http.Request) {
	st, dir, err := target(r.PathValue("storage"), r.PathValue("dir"))
	if err != nil {
		h.fail(w, err)
		return
	}
	m, err := h.svc.Meta(r.Context(), st, dir, r.PathValue("name"))
	if h.fetching(w, err) {
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (h *fileHandlers) thumbnail(w http.ResponseWriter, r *http.Request) {
	st, dir, err := target(r.PathValue("storage"), r.PathValue("dir"))
	plate, perr := strconv.Atoi(r.PathValue("n"))
	if err == nil && (perr != nil || plate < 1 || plate > maxPlateNumber) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "plate number must be a positive integer")
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	png, err := h.svc.Thumbnail(r.Context(), st, dir, r.PathValue("name"), plate)
	if h.fetching(w, err) {
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(len(png)))
	_, _ = w.Write(png)
}

// fetching answers 202 while the 3MF is still being copied from the printer.
func (h *fileHandlers) fetching(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, files.ErrFetching) {
		return false
	}
	w.Header().Set("Retry-After", "2")
	writeJSON(w, http.StatusAccepted, map[string]string{"state": "fetching"})
	return true
}

func (h *fileHandlers) uploadStatus(w http.ResponseWriter, r *http.Request) {
	j, ok := h.svc.UploadStatus(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, codeNotFound, "unknown upload")
		return
	}
	writeJSON(w, http.StatusOK, j)
}

type uploadAccepted struct {
	UploadID string `json:"upload_id"`
	Name     string `json:"name"`
	State    string `json:"state"`
	// Storage is where the file went (usb or emmc); a print start must name it.
	Storage files.Storage  `json:"storage"`
	Meta    files.FileMeta `json:"meta"`
}

func (h *fileHandlers) upload(w http.ResponseWriter, r *http.Request) {
	st, err := files.ParseStorage(r.PathValue("storage"))
	if err != nil {
		h.fail(w, err)
		return
	}
	name := r.PathValue("name")
	if err := files.ValidateUploadName(name); err != nil {
		h.fail(w, err)
		return
	}
	switch ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct {
	case "", "application/octet-stream", "model/3mf":
	default:
		writeError(w, http.StatusUnsupportedMediaType, codeUnsupportedMedia, "send the file as application/octet-stream")
		return
	}
	limit := h.svc.MaxUploadBytes()
	switch {
	case r.ContentLength < 0:
		writeError(w, http.StatusLengthRequired, codeInvalidRequest, "Content-Length is required")
		return
	case r.ContentLength > limit:
		writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, "file too large")
		return
	}
	// The body is read long after the server-wide ReadTimeout would have cut it off, so a deadline is armed per read.
	rc := http.NewResponseController(w)
	res, err := h.svc.Upload(r.Context(), files.UploadRequest{
		Storage:   st,
		Name:      name,
		Size:      r.ContentLength,
		Overwrite: r.URL.Query().Get("overwrite") == "true" && r.Header.Get("If-None-Match") != "*",
		Body:      &idleReader{r: http.MaxBytesReader(w, r.Body, limit), rc: rc},
	})
	if err != nil {
		h.fail(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/files/uploads/"+res.Job.ID)
	writeJSON(w, http.StatusAccepted, uploadAccepted{UploadID: res.Job.ID, Name: res.Job.Name, State: res.Job.State, Storage: res.Storage, Meta: res.Meta})
}

// fail maps a files error to its status and stable code. Unknown errors stay generic.
func (h *fileHandlers) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, files.ErrInvalid):
		writeError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
	case errors.Is(err, files.ErrNotFound):
		writeError(w, http.StatusNotFound, codeNotFound, "file not found")
	case errors.Is(err, files.ErrExists):
		writeError(w, http.StatusConflict, codeConflict, "a file with this name already exists")
	case errors.Is(err, files.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, "file too large")
	case errors.Is(err, files.ErrUnsupported):
		writeError(w, http.StatusUnsupportedMediaType, codeUnsupportedMedia, "not a 3MF archive")
	case errors.Is(err, files.ErrNotSliced):
		writeError(w, http.StatusUnprocessableEntity, codeInvalidRequest, "the 3MF has no sliced plate; slice it first")
	case errors.Is(err, files.ErrBadArchive):
		writeError(w, http.StatusUnprocessableEntity, codeInvalidRequest, "the 3MF archive was rejected")
	case errors.Is(err, files.ErrBusy):
		writeError(w, http.StatusServiceUnavailable, codeBusy, "printer storage is busy, try again shortly")
	case errors.Is(err, files.ErrInUse):
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, "file_in_use", "the printer is printing this file")
	case errors.Is(err, files.ErrClientTooSlow):
		writeError(w, http.StatusRequestTimeout, codeRequestTimeout, "the upload was too slow")
	case errors.Is(err, files.ErrTooSlow):
		writeError(w, http.StatusGatewayTimeout, codePrinterUnavailable, "the transfer with the printer was too slow")
	case errors.Is(err, files.ErrNoStorage):
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, "no_storage", "no storage inserted in the printer")
	case errors.Is(err, files.ErrNotConfigured):
		writeError(w, http.StatusConflict, codeNotConfigured, "printer is not configured")
	case errors.Is(err, files.ErrUnavailable):
		writeError(w, http.StatusBadGateway, codePrinterUnavailable, "printer storage is not reachable")
	default:
		h.log.Error("file request failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "internal error")
	}
}
