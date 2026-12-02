package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"lanbridge/internal/hms"
	"lanbridge/internal/printer"
)

const (
	maxHMSActionBody = 512
	hmsStopActionID  = 5
	hmsDismiss       = "dismiss"
)

// HMSActionService backs POST /api/v1/hms/actions, the follow-up buttons of active printer problems.
// SendInternal reaches the non-public specs of internal/printer/commands_hms.go.
type HMSActionService interface {
	Feature
	SendInternal(printer.Request) error
}

// actionCtx is everything an action needs from the live report; the client never supplies it.
type actionCtx struct {
	kind       hms.Kind
	code       string // upper-case ecode of the message the action is for
	printError int    // numeric print_error, 0 for an hms entry
	errHex     string // 8 lowercase hex digits, "" for an hms entry
	jobID      string
	subtaskID  string
}

type hmsActionDef struct {
	// build is nil for ids the official app handles in its own UI (no printer command).
	build func(actionCtx) ([]printer.Request, error)
}

// req builds a request; actions that act on a message carry its kind and code so the printer package re-checks
// the decision against the snapshot it sends with.
func req(c actionCtx, action string, params map[string]any) printer.Request {
	p := map[string]any{}
	for k, v := range params {
		p[k] = v
	}
	if printer.HMSTargeted(action) {
		p["kind"], p["code"] = string(c.kind), c.code
	}
	raw, _ := json.Marshal(p) // map of plain values never fails
	if len(p) == 0 {
		raw = nil
	}
	return printer.Request{Action: action, Params: raw}
}

func single(action string, params map[string]any) func(actionCtx) ([]printer.Request, error) {
	return func(c actionCtx) ([]printer.Request, error) { return []printer.Request{req(c, action, params)}, nil }
}

func amsControl(op string, remindDisable *bool) func(actionCtx) ([]printer.Request, error) {
	p := map[string]any{"op": op}
	if remindDisable != nil {
		p["mc_remind_disable"] = *remindDisable
	}
	return single(printer.ActionAMSControl, p)
}

func buildIgnore(c actionCtx) ([]printer.Request, error) {
	if c.printError == 0 {
		return nil, printer.Precondition("needs_print_error")
	}
	if c.jobID == "" || c.jobID == "0" {
		return nil, printer.Precondition("no_active_job")
	}
	// err is the decimal print_error number in a string.
	return []printer.Request{req(c, printer.ActionHMSIgnore, map[string]any{"err": strconv.Itoa(c.printError), "job_id": c.jobID})}, nil
}

func buildIdleIgnore(c actionCtx) ([]printer.Request, error) {
	if c.printError == 0 {
		return nil, printer.Precondition("needs_print_error")
	}
	return []printer.Request{req(c, printer.ActionHMSIdleIgnore, map[string]any{"err": c.printError})}, nil
}

// buildDismiss returns the two steps in order: clean_print_error, then closing the dialog.
func buildDismiss(c actionCtx) ([]printer.Request, error) {
	if c.printError == 0 {
		return nil, printer.Precondition("needs_print_error")
	}
	clean := map[string]any{"print_error": c.printError}
	if c.subtaskID != "" {
		clean["subtask_id"] = c.subtaskID
	}
	return []printer.Request{
		req(c, printer.ActionHMSCleanPrintErr, clean),
		req(c, printer.ActionHMSCloseErrDialog, map[string]any{"err": c.errHex}),
	}, nil
}

var (
	resumeDef = hmsActionDef{build: single(printer.ActionHMSResume, nil)}
	buzzerDef = hmsActionDef{build: single(printer.ActionHMSBuzzerOff, nil)}
	remind    = true
)

// hmsActionDefs is the verified action id table, see the HMS section of
// notes/2026-11-30-cloud-makerworld-hms.md. Ids missing here are rejected. Which ids may act on which message is
// decided by printer.HMSAllowedIDs (and re-checked in each spec's Check); most command ids below are not allowed yet.
//
// WARNING: ids 21/23/24/25/27/36/37/39/41/54 stay disallowed. Their labels in the official app conflict with the commands behind
// them (a buzzer id also shows up on drying screens) and must be live-verified before they are enabled.
var hmsActionDefs = map[int]hmsActionDef{
	2: resumeDef, 3: resumeDef, 4: resumeDef, 12: resumeDef,
	5:  {build: single(printer.ActionStop, nil)},
	7:  {build: amsControl("done", nil)},
	34: {build: amsControl("resume", nil)},
	75: {build: amsControl("resume", &remind)},
	51: {build: amsControl("abort", nil)},
	36: buzzerDef, 37: buzzerDef, 39: buzzerDef, 41: buzzerDef,
	54: {build: single(printer.ActionHMSCloseAirFilt, nil)},
	21: {build: buildIgnore}, 25: {build: buildIgnore}, 27: {build: buildIgnore},
	23: {build: buildIdleIgnore},
	24: {build: single(printer.ActionHMSRefreshNozzle, nil)},
	// UI-only: navigation, help or local handling, never a printer command.
	1: {}, 6: {}, 8: {}, 9: {}, 10: {}, 11: {}, 22: {}, 26: {}, 28: {}, 29: {},
	53: {}, 56: {}, 57: {}, 66: {},
}

func contains(ids []int, id int) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

type hmsActionBody struct {
	Code     string `json:"code"`
	Kind     string `json:"kind"`
	ActionID *int   `json:"action_id"`
	Action   string `json:"action"`
}

func (s *server) registerHMSActions(mux *router) {
	if !enabled(s.opts.HMSActions) {
		return
	}
	mux.Handle("POST /api/v1/hms/actions", s.auth(http.HandlerFunc(s.hmsAction)))
}

func (s *server) hmsAction(w http.ResponseWriter, r *http.Request) {
	var body hmsActionBody
	if err := decodeStrict(w, r, maxHMSActionBody, &body); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	kind := hms.Kind(body.Kind)
	code := strings.ToUpper(body.Code)
	if (kind != hms.KindHMS && kind != hms.KindPrintError) || code == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "kind and code are required")
		return
	}
	dismiss := body.Action == hmsDismiss
	if (body.Action != "" && !dismiss) || dismiss == (body.ActionID != nil) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "give exactly one of action_id or action=dismiss")
		return
	}
	var build func(actionCtx) ([]printer.Request, error)
	id := 0
	if dismiss {
		build = buildDismiss
	} else {
		id = *body.ActionID
		def, ok := hmsActionDefs[id]
		if !ok || def.build == nil {
			writeError(w, http.StatusBadRequest, codeInvalidAction, "unknown or UI-only action")
			return
		}
		build = def.build
	}
	// Fast pre-check on a snapshot. Not authoritative: every message-bound request is re-checked by its spec's
	// Check against the snapshot it is sent with. Cheap validation comes first so bad requests cost no rate token.
	state := s.state.Snapshot().State
	msg, active := findActive(state, kind, code)
	if !active {
		writeError(w, http.StatusNotFound, codeNotFound, "message is not active")
		return
	}
	allowedIDs, _ := printer.HMSAllowedIDs(state, string(kind), code)
	allowed := contains(allowedIDs, id)
	if dismiss {
		allowed = msg.Kind == hms.KindPrintError
	}
	if !allowed {
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, "action_not_allowed", "action is not allowed for this message")
		return
	}
	reqs, err := build(contextFor(msg, state))
	if err != nil {
		if writeSendError(w, err) {
			s.log.Error("hms action failed", "kind", kind, "action_id", id, "err", err)
		}
		return
	}
	if id != hmsStopActionID && !s.limits.commands.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many commands")
		return
	}
	for i, q := range reqs {
		if err := s.opts.HMSActions.SendInternal(q); err != nil {
			if i > 0 {
				// The first step reached the printer, the rest did not: say so, the caller must not assume nothing happened.
				s.log.Error("hms action partly applied", "kind", kind, "step", i, "of", len(reqs), "action", q.Action, "err", err)
				writeErrorReason(w, http.StatusBadGateway, codePartialResult, "partial_"+q.Action,
					"the first step was sent but a later step failed; check the printer and retry")
				return
			}
			if writeSendError(w, err) {
				s.log.Error("hms action failed", "kind", kind, "action_id", id, "err", err)
			}
			return
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "sent"})
}

func findActive(state map[string]any, kind hms.Kind, code string) (hms.Message, bool) {
	for _, m := range hms.FromReport(state, func(hms.Kind, string) string { return "" }) {
		if m.Kind == kind && m.Code == code {
			return m, true
		}
	}
	return hms.Message{}, false
}

func contextFor(m hms.Message, state map[string]any) actionCtx {
	p := printMap(state)
	c := actionCtx{kind: m.Kind, code: m.Code}
	c.jobID, _ = p["job_id"].(string)
	c.subtaskID, _ = p["subtask_id"].(string)
	if m.Kind == hms.KindPrintError {
		if v, err := strconv.ParseUint(m.Code, 16, 32); err == nil {
			c.printError = int(v)
			c.errHex = strings.ToLower(m.Code)
		}
	}
	return c
}

func printMap(state map[string]any) map[string]any {
	p, _ := state["print"].(map[string]any)
	return p
}
