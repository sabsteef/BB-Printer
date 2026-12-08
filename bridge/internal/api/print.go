package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"bbprinter/internal/files"
	"bbprinter/internal/printer"
	"bbprinter/internal/printjob"
)

const (
	maxPrintBody     = 8 << 10
	idempotencyKey   = "Idempotency-Key"
	printInterval    = 10 * time.Second
	previewRequests  = 30
	previewWindow    = 10 * time.Second
	pendingWindow    = 2 * time.Minute
	reasonKeyInUse   = "idempotency_key_conflict"
	reasonKeysFull   = "too_many_keys"
	retryAfterFetchS = "2"
)

// PrintService backs print start: POST /api/v1/prints and GET /api/v1/prints/preview. Meta reads the stored 3MF,
// SendInternal reaches the non-public project_file spec, Serial names the configured printer.
type PrintService interface {
	Feature
	Meta(ctx context.Context, st files.Storage, dir files.Dir, name string) (files.FileMeta, error)
	SendInternal(printer.Request) error
	Serial() (string, bool)
	// StartEnabled reports the operator switch BRIDGE_PRINT_START. Off keeps POST /api/v1/prints unregistered.
	StartEnabled() bool
}

type printHandlers struct {
	s       *server
	svc     PrintService
	keys    *printjob.Keys
	limit   *limiter
	preview *clientLimiter
	files   *fileHandlers // only for its error mapping
	tokens  *printjob.Tokens
	pending startGuard
}

// startGuard blocks a second start after a successful send until the printer shows it left idle, or the window
// passes: the report that proves the first print runs can arrive after the limiter has reset.
type startGuard struct {
	mu    sync.Mutex
	until time.Time
}

func idleReport(state map[string]any) bool {
	pr, _ := state["print"].(map[string]any)
	switch s, _ := pr["gcode_state"].(string); s {
	case "", "IDLE", "FINISH", "FAILED":
		return true
	}
	return false
}

// claim reserves the next start; false means the previous one is still pending.
func (g *startGuard) claim(state map[string]any, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if now.Before(g.until) && idleReport(state) {
		return false
	}
	g.until = now.Add(pendingWindow)
	return true
}

func (g *startGuard) release() {
	g.mu.Lock()
	g.until = time.Time{}
	g.mu.Unlock()
}

// previewBody is a suggestion plus the single-use token a print start must carry.
type previewBody struct {
	printjob.Suggestion
	ConfirmToken string `json:"confirm_token"`
	ExpiresInS   int    `json:"expires_in_s"`
}

func (s *server) registerPrints(mux *router) {
	if !enabled(s.opts.Prints) {
		return
	}
	h := &printHandlers{
		s: s, svc: s.opts.Prints, keys: printjob.NewKeys(),
		limit:   newLimiter(1, printInterval),
		preview: newClientLimiter(previewRequests, previewWindow, time.Now),
		files:   &fileHandlers{log: s.log},
		tokens:  printjob.NewTokens(),
	}
	if h.svc.StartEnabled() {
		mux.Handle("POST /api/v1/prints", s.auth(http.HandlerFunc(h.start)))
	}
	mux.Handle("GET /api/v1/prints/preview", s.auth(s.deviceAuth(http.HandlerFunc(h.previewMapping))))
	h.registerObjects(mux)
}

func writeFailure(w http.ResponseWriter, err error) {
	f, ok := printjob.IsFailure(err)
	if !ok {
		writeError(w, http.StatusInternalServerError, codeInternal, "internal error")
		return
	}
	switch f.Kind {
	case printjob.KindNotFound:
		writeError(w, http.StatusNotFound, codeNotFound, f.Msg)
	case printjob.KindPrecondition:
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, f.Reason, f.Msg)
	case printjob.KindMapping:
		writeErrorReason(w, http.StatusUnprocessableEntity, f.Code, f.Reason, f.Msg)
	default:
		writeError(w, http.StatusBadRequest, codeInvalidRequest, f.Msg)
	}
}

// meta loads the 3MF metadata; it answers the request itself and returns false when it cannot.
func (h *printHandlers) meta(w http.ResponseWriter, r *http.Request, req printjob.Request) (files.FileMeta, bool) {
	st, dir, _ := req.Target()
	m, err := h.svc.Meta(r.Context(), st, dir, req.Name)
	switch {
	case err == nil:
		return m, true
	case errors.Is(err, files.ErrFetching):
		w.Header().Set("Retry-After", retryAfterFetchS)
		writeError(w, http.StatusServiceUnavailable, codeBusy, "the file is being read from the printer, retry shortly")
	default:
		h.files.fail(w, err)
	}
	return files.FileMeta{}, false
}

func (h *printHandlers) previewMapping(w http.ResponseWriter, r *http.Request) {
	if !h.preview.allow(clientKey(r)) {
		w.Header().Set("Retry-After", strconv.Itoa(int(previewWindow/time.Second)))
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
		return
	}
	q := r.URL.Query()
	plate, err := strconv.Atoi(q.Get("plate"))
	if err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "plate must be a number")
		return
	}
	req, err := printjob.NewRequest(q.Get("storage"), q.Get("dir"), q.Get("name"), plate)
	if err != nil {
		writeFailure(w, err)
		return
	}
	m, ok := h.meta(w, r, req)
	if !ok {
		return
	}
	sug, err := printjob.Preview(printjob.PreviewInput{Plate: plate, Snap: h.s.state.Snapshot(), Now: time.Now(), Meta: m.Meta})
	if err != nil {
		writeFailure(w, err)
		return
	}
	dev, err := h.s.authn.Authenticate(r.Header.Get(deviceTokenHeader))
	if err != nil {
		h.s.writeDeviceError(w, r.Header.Get(deviceTokenHeader), err)
		return
	}
	tok := h.tokens.IssueFor(printjob.Binding(req), dev.ID)
	if tok == "" {
		w.Header().Set("Retry-After", retryAfterFetchS)
		writeError(w, http.StatusServiceUnavailable, codeBusy, "too many open confirmations, retry shortly")
		return
	}
	writeJSON(w, http.StatusOK, previewBody{Suggestion: sug, ConfirmToken: tok, ExpiresInS: int(printjob.TokenTTL / time.Second)})
}

func (h *printHandlers) start(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPrintBody))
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
	if !printjob.ValidKey(key) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "Idempotency-Key must be 16-64 letters, digits or dashes")
		return
	}
	req, err := printjob.Parse(body)
	if err != nil {
		writeFailure(w, err)
		return
	}
	// A retry of a print that already started must get its answer back, whatever the printer shows now.
	cached, hit, err := h.keys.Begin(key, body)
	switch {
	case errors.Is(err, printjob.ErrKeyConflict):
		writeErrorReason(w, http.StatusConflict, codeConflict, reasonKeyInUse, "this Idempotency-Key was used for another or a pending request")
		return
	case err != nil:
		writeErrorReason(w, http.StatusTooManyRequests, codeRateLimited, reasonKeysFull, "too many recent print requests")
		return
	case hit:
		writeJSON(w, http.StatusAccepted, cached)
		return
	}
	res, ok := h.run(w, r, req)
	if !ok {
		h.keys.Abort(key)
		return
	}
	h.keys.Finish(key, res)
	writeJSON(w, http.StatusAccepted, res)
}

// run validates and sends one print; it answers the request itself and returns false on any failure.
func (h *printHandlers) run(w http.ResponseWriter, r *http.Request, req printjob.Request) (printjob.Result, bool) {
	if err := printjob.Gate(req, h.s.state.Snapshot(), time.Now()); err != nil {
		writeFailure(w, err)
		return printjob.Result{}, false
	}
	if !h.tokens.Valid(req.ConfirmToken, printjob.Binding(req)) {
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, "confirm_token_invalid", "ask for a fresh preview and confirm again")
		return printjob.Result{}, false
	}
	m, ok := h.meta(w, r, req)
	if !ok {
		return printjob.Result{}, false
	}
	serial, _ := h.svc.Serial()
	// A fresh snapshot after the (possibly slow) file read: the decision uses the newest state we have.
	plan, err := printjob.Validate(printjob.Input{Req: req, Snap: h.s.state.Snapshot(), Now: time.Now(), Serial: serial, Meta: m.Meta, MD5: m.MD5})
	if err != nil {
		writeFailure(w, err)
		return printjob.Result{}, false
	}
	out, err := printjob.Build(plan)
	if err != nil {
		h.s.log.Error("print build failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "internal error")
		return printjob.Result{}, false
	}
	if !h.limit.allow() {
		w.Header().Set("Retry-After", strconv.Itoa(int(printInterval/time.Second)))
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "wait before starting another print")
		return printjob.Result{}, false
	}
	if !h.pending.claim(h.s.state.Snapshot().State, time.Now()) {
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, "start_pending", "the previous print start is not confirmed by the printer yet")
		return printjob.Result{}, false
	}
	if !h.tokens.Consume(req.ConfirmToken, printjob.Binding(req)) {
		h.pending.release()
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, "confirm_token_invalid", "ask for a fresh preview and confirm again")
		return printjob.Result{}, false
	}
	if req.Options.AllowMaterialMismatch && hasWarning(plan.Warnings, "material_mismatch") {
		h.s.log.Warn("print start with material mismatch override", "file", req.Name, "plate", req.Plate, "mapping", plan.Assignments)
	}
	if err := h.svc.SendInternal(out); err != nil {
		h.pending.release()
		if writeSendError(w, err) {
			h.s.log.Error("print start failed", "file", req.Name, "plate", req.Plate, "err", err)
		}
		return printjob.Result{}, false
	}
	h.s.log.Info("print start sent", "file", req.Name, "plate", req.Plate, "mapping", plan.Assignments, "warnings", len(plan.Warnings))
	warns := plan.Warnings
	if warns == nil {
		warns = []printjob.Warning{}
	}
	return printjob.Result{Status: "sent", SubtaskName: plan.Params.SubtaskName, Plate: req.Plate, Warnings: warns}, true
}

func hasWarning(ws []printjob.Warning, code string) bool {
	for _, w := range ws {
		if w.Code == code {
			return true
		}
	}
	return false
}
