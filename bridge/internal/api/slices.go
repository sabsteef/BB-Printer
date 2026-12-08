package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"time"

	"bbprinter/internal/slicejob"
	"bbprinter/internal/sliceproto"
)

const (
	maxSliceBody     = 8 << 10
	maxSliceInput    = 100 << 20
	sliceRequests    = 6
	sliceWindow      = time.Minute
	reasonTokenMiss  = "token_missing"
	codeSlicerBusy   = "slicer_busy"
	codeDiskFull     = "disk_full"
	codeUnprocessing = "unprocessable"
)

// SliceService backs the slicer endpoints. POST and DELETE need a registered device through the global guard,
// like every other state-changing route.
type SliceService interface {
	Feature
	Presets() slicejob.View
	AddInput(ctx context.Context, name string, body io.Reader) (slicejob.Input, *slicejob.Error)
	StartKeyed(key string, body []byte, req slicejob.StartRequest) (slicejob.Snapshot, bool, *slicejob.Error)
	Status(id string) (slicejob.Snapshot, bool)
	Cancel(id string) (slicejob.Snapshot, bool)
}

type sliceHandlers struct {
	svc  SliceService
	rate *clientLimiter
}

func (s *server) registerSlices(mux *router) {
	if !enabled(s.opts.Slicer) {
		return
	}
	h := &sliceHandlers{svc: s.opts.Slicer, rate: newClientLimiter(sliceRequests, sliceWindow, time.Now)}
	mux.Handle("GET /api/v1/slicer/presets", s.auth(http.HandlerFunc(h.presets)))
	mux.Handle("POST /api/v1/slices/inputs", s.auth(h.limited(h.input)))
	mux.Handle("POST /api/v1/slices", s.auth(h.limited(h.start)))
	mux.Handle("GET /api/v1/slices/{id}", s.auth(http.HandlerFunc(h.status)))
	mux.Handle("DELETE /api/v1/slices/{id}", s.auth(http.HandlerFunc(h.cancel)))
}

func (h *sliceHandlers) limited(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.rate.allow(clientKey(r)) {
			w.Header().Set("Retry-After", strconv.Itoa(int(sliceWindow/time.Second)))
			writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
			return
		}
		next(w, r)
	})
}

func (h *sliceHandlers) presets(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.svc.Presets())
}

// input receives a model file: raw body, name in the query. The service validates it and keeps a geometry-only copy.
func (h *sliceHandlers) input(w http.ResponseWriter, r *http.Request) {
	switch ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct {
	case "", "application/octet-stream", "model/3mf", "model/stl", "application/sla":
	default:
		writeError(w, http.StatusUnsupportedMediaType, codeUnsupportedMedia, "send the file as application/octet-stream")
		return
	}
	switch {
	case r.ContentLength < 0:
		writeError(w, http.StatusLengthRequired, codeInvalidRequest, "Content-Length is required")
		return
	case r.ContentLength > maxSliceInput:
		writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, "file too large")
		return
	}
	rc := http.NewResponseController(w)
	in, e := h.svc.AddInput(r.Context(), r.URL.Query().Get("name"), &idleReader{r: http.MaxBytesReader(w, r.Body, maxSliceInput), rc: rc})
	if e != nil {
		writeSliceError(w, e)
		return
	}
	writeJSON(w, http.StatusCreated, in)
}

func (h *sliceHandlers) start(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSliceBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	key := r.Header.Get(idempotencyKey)
	if !slicejob.ValidKey(key) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "Idempotency-Key must be 16-64 letters, digits or dashes")
		return
	}
	var req slicejob.StartRequest
	if err := sliceproto.DecodeStrict(body, maxSliceBody, &req); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	snap, _, e := h.svc.StartKeyed(key, body, req)
	if e != nil {
		writeSliceError(w, e)
		return
	}
	w.Header().Set("Location", "/api/v1/slices/"+snap.SliceID)
	writeJSON(w, http.StatusAccepted, map[string]string{"slice_id": snap.SliceID})
}

func (h *sliceHandlers) status(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if sn, ok := h.svc.Status(id); sliceproto.ValidID(id) && ok {
		writeJSON(w, http.StatusOK, sn)
		return
	}
	writeError(w, http.StatusNotFound, codeNotFound, "unknown slice")
}

func (h *sliceHandlers) cancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if sn, ok := h.svc.Cancel(id); sliceproto.ValidID(id) && ok {
		writeJSON(w, http.StatusOK, sn)
		return
	}
	writeError(w, http.StatusNotFound, codeNotFound, "unknown slice")
}

// writeSliceError maps a slicejob error to its HTTP status; the slicejob code is the API code.
func writeSliceError(w http.ResponseWriter, e *slicejob.Error) {
	// slog quotes values, so a message that echoes part of an upload cannot forge log lines.
	slog.Info("slice refused", "code", e.Code, "message", e.Msg)
	status := http.StatusInternalServerError
	switch e.Code {
	case slicejob.CodeInvalid:
		status = http.StatusBadRequest
	case slicejob.CodeNotFound:
		status = http.StatusNotFound
	case slicejob.CodeBusy, "conflict":
		status = http.StatusConflict
	case "rate_limited":
		w.Header().Set("Retry-After", strconv.Itoa(int(sliceWindow/time.Second)))
		status = http.StatusTooManyRequests
	case slicejob.CodeUnavailable:
		status = http.StatusServiceUnavailable
	case slicejob.CodeDiskFull:
		status = http.StatusInsufficientStorage
	case slicejob.CodeTooLarge:
		status = http.StatusRequestEntityTooLarge
	case slicejob.CodeUnknownPreset, slicejob.CodeTooManyColours, slicejob.CodeColourLayout, slicejob.CodeInputInvalid:
		status = http.StatusUnprocessableEntity
	case slicejob.CodeTokenMissing:
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, reasonTokenMiss, e.Msg)
		return
	case slicejob.CodeInternal:
	default:
		e = &slicejob.Error{Code: slicejob.CodeInternal, Msg: "internal error"}
	}
	writeError(w, status, e.Code, e.Msg)
}
