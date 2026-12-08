package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"bbprinter/internal/files"
	"bbprinter/internal/history"
)

// HistoryService backs GET /api/v1/history. Thumbnail answers from the files cache only when the printer is idle.
type HistoryService interface {
	Feature
	List() []history.Entry
	Get(id string) (history.Entry, bool)
	Thumbnail(ctx context.Context, e history.Entry) ([]byte, error)
}

type historyView struct {
	Entries []history.Entry `json:"entries"`
}

func (s *server) registerHistory(mux *router) {
	if !enabled(s.opts.History) {
		return
	}
	heavy := newClientLimiter(heavyRequests, heavyWindow, time.Now)
	mux.Handle("GET /api/v1/history", s.auth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, historyView{Entries: s.opts.History.List()})
	})))
	mux.Handle("GET /api/v1/history/{id}/thumbnail.png", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !heavy.allow(clientKey(r)) {
			w.Header().Set("Retry-After", strconv.Itoa(int(heavyWindow/time.Second)))
			writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
			return
		}
		e, ok := s.opts.History.Get(r.PathValue("id"))
		if !ok {
			writeError(w, http.StatusNotFound, codeNotFound, "unknown history entry")
			return
		}
		png, err := s.opts.History.Thumbnail(r.Context(), e)
		switch {
		case errors.Is(err, files.ErrFetching):
			w.Header().Set("Retry-After", "2")
			writeJSON(w, http.StatusAccepted, map[string]string{"state": "fetching"})
		case err != nil:
			writeError(w, http.StatusNotFound, codeNotFound, "no thumbnail available")
		default:
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Content-Length", strconv.Itoa(len(png)))
			_, _ = w.Write(png)
		}
	})))
}
