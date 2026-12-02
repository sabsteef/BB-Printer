package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"

	"lanbridge/internal/files"
	"lanbridge/internal/printer"
	"lanbridge/internal/threemf"
)

const maxSkipBody = 1 << 10

// maxSkipObjects bounds the cumulative skipped list; it matches the printer-side cap.
const maxSkipObjects = 512

// coversAll reports whether every known object id is in ids.
func coversAll(ids []int, known map[int]bool) bool {
	for id := range known {
		if !slices.Contains(ids, id) {
			return false
		}
	}
	return len(known) > 0
}

// jobObject is one object of the plate being printed.
type jobObject struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Skipped bool   `json:"skipped"`
}

type jobObjects struct {
	Job     string      `json:"job"`
	Plate   int         `json:"plate"`
	Objects []jobObject `json:"objects"`
}

// registerObjects serves "Skip objects": GET lists the objects of the running job (from its 3MF, marked with
// the printer's own skipped list), POST skips a subset. LIVE: never run against a real H2D; the ids are slice_info
// identify_id and that mapping to the printer's obj_list is unconfirmed.
func (h *printHandlers) registerObjects(mux *router) {
	mux.Handle("GET /api/v1/print/objects", h.s.auth(http.HandlerFunc(h.objects)))
	mux.Handle("POST /api/v1/print/objects/skip", h.s.auth(http.HandlerFunc(h.skipObjects)))
}

// jobFile finds the 3MF of the running job by the printer's subtask_name, on USB first, then eMMC. It answers the
// request itself and returns false when it cannot.
func (h *printHandlers) jobFile(w http.ResponseWriter, r *http.Request, state map[string]any) (jobObjects, bool) {
	if !printActiveReport(state) {
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, printer.ReasonNotPrinting, "the printer is not printing")
		return jobObjects{}, false
	}
	job, plate := printer.CurrentJob(state)
	if job == "" {
		writeError(w, http.StatusNotFound, codeNotFound, "the printer does not report the current job")
		return jobObjects{}, false
	}
	skipped := printer.SkippedObjects(state)
	var hits []jobHit
	for _, st := range []files.Storage{files.StorageUSB, files.StorageEMMC} {
	names:
		for _, name := range jobFileNames(state, job) {
			if files.ValidateName(name) != nil {
				continue
			}
			m, err := h.svc.Meta(r.Context(), st, files.DirRoot, name)
			switch {
			case err == nil:
				hits = append(hits, jobHit{st, m.Plates})
				break names
			case errors.Is(err, files.ErrFetching):
				w.Header().Set("Retry-After", retryAfterFetchS)
				writeError(w, http.StatusServiceUnavailable, codeBusy, "the file is being read from the printer, retry shortly")
				return jobObjects{}, false
			case errors.Is(err, files.ErrNotFound), errors.Is(err, files.ErrNoStorage), errors.Is(err, files.ErrInvalid):
				continue
			default:
				h.files.fail(w, err)
				return jobObjects{}, false
			}
		}
	}
	switch len(hits) {
	case 0:
		writeError(w, http.StatusNotFound, codeNotFound, "the file of the running job was not found on the printer")
		return jobObjects{}, false
	case 1:
		return objectsOf(hits[0].plates, job, plate, skipped, w)
	}
	// The report does not say which storage the job runs from, so a name on both could be the wrong file.
	writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, printer.ReasonJobFileAmbiguous, "the job file exists on both USB and eMMC")
	return jobObjects{}, false
}

type jobHit struct {
	storage files.Storage
	plates  []threemf.Plate
}

// jobFileNames lists the file names to try: the file name in gcode_file when it is a 3MF, then subtask_name.
func jobFileNames(state map[string]any, job string) []string {
	var out []string
	pr, _ := state["print"].(map[string]any)
	if g, _ := pr["gcode_file"].(string); strings.HasSuffix(strings.ToLower(g), ".3mf") {
		out = append(out, path.Base(g))
	}
	return append(out, job+".gcode.3mf", job+".3mf")
}

func objectsOf(plates []threemf.Plate, job string, plate int, skipped []int, w http.ResponseWriter) (jobObjects, bool) {
	for _, p := range plates {
		if p.Index != plate {
			continue
		}
		out := jobObjects{Job: job, Plate: plate, Objects: make([]jobObject, 0, len(p.Objects))}
		for _, o := range p.Objects {
			out.Objects = append(out.Objects, jobObject{ID: o.ID, Name: o.Name, Skipped: slices.Contains(skipped, o.ID)})
		}
		return out, true
	}
	writeError(w, http.StatusNotFound, codeNotFound, "the plate of the running job was not found in its file")
	return jobObjects{}, false
}

func printActiveReport(state map[string]any) bool {
	pr, _ := state["print"].(map[string]any)
	s, _ := pr["gcode_state"].(string)
	return s == "RUNNING" || s == "PAUSE"
}

func (h *printHandlers) objects(w http.ResponseWriter, r *http.Request) {
	if res, ok := h.jobFile(w, r, h.s.state.Snapshot().State); ok {
		writeJSON(w, http.StatusOK, res)
	}
}

type skipBody struct {
	IDs []int `json:"ids"`
}

func (h *printHandlers) skipObjects(w http.ResponseWriter, r *http.Request) {
	var body skipBody
	if err := decodeStrict(w, r, maxSkipBody, &body); err != nil || len(body.IDs) == 0 {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "ids is required")
		return
	}
	state := h.s.state.Snapshot().State
	res, ok := h.jobFile(w, r, state)
	if !ok {
		return
	}
	known := map[int]bool{}
	for _, o := range res.Objects {
		known[o.ID] = true
	}
	for _, id := range body.IDs {
		if !known[id] {
			writeError(w, http.StatusBadRequest, codeInvalidRequest, "ids must be objects of the running job")
			return
		}
	}
	// Send the printer's already skipped objects too: whether obj_list is cumulative is unconfirmed (LIVE), and
	// repeating a skipped id is harmless where dropping one might not be.
	all := slices.Clone(printer.SkippedObjects(state))
	for _, id := range body.IDs {
		if !slices.Contains(all, id) {
			all = append(all, id)
		}
	}
	// Skipping every object is a back door to stopping the print; stop has its own safety path.
	if len(all) > maxSkipObjects {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "too many skipped objects")
		return
	}
	if coversAll(all, known) {
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, printer.ReasonWouldSkipAll, "skipping every object would stop the print")
		return
	}
	params, _ := json.Marshal(map[string]any{"ids": all}) // plain values never fail
	if !h.s.limits.commands.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many commands")
		return
	}
	if err := h.svc.SendInternal(printer.Request{Action: printer.ActionSkipObjects, Params: params}); err != nil {
		if writeSendError(w, err) {
			h.s.log.Error("skip objects failed", "err", err)
		}
		return
	}
	h.s.log.Info("objects skipped", "ids", body.IDs)
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "sent"})
}
