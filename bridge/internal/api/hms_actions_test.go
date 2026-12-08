package api

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"testing"
	"time"

	"bbprinter/internal/hms"
	"bbprinter/internal/printer"
)

type fakeHMSActions struct {
	on   bool
	sent []printer.Request
	err  error
}

func (f *fakeHMSActions) Enabled() bool { return f.on }
func (f *fakeHMSActions) SendInternal(r printer.Request) error {
	f.sent = append(f.sent, r)
	return f.err
}

const hmsActionsPath = "/api/v1/hms/actions"

// print_error 0x07008011 = 117473297; AMS HMS 0x07002000 0x00010001.
func hmsActionServer(t *testing.T, print map[string]any, svc *fakeHMSActions) http.Handler {
	t.Helper()
	h, _ := hmsActionServerStore(t, print, svc)
	return h
}

func hmsActionServerStore(t *testing.T, print map[string]any, svc HMSActionService) (http.Handler, *printer.Store) {
	t.Helper()
	store := printer.NewStore()
	store.ApplyReport(map[string]any{"print": print}, time.Unix(1, 0))
	return New(testToken, newFakeAuth(), &fakeSender{}, store, &fakeSettings{}, Options{HMSActions: svc}, slog.New(slog.NewTextHandler(io.Discard, nil))), store
}

// checkingHMS applies the real spec Pre and Check against the store, like printer.Client.Send does, so tests see the
// authoritative decision. beforeSend runs first and may change the printer state (a report arriving mid-request).
type checkingHMS struct {
	fakeHMSActions
	store      *printer.Store
	beforeSend func()
	failAt     int // 1-based index of the send that fails, 0 = none
}

func (c *checkingHMS) SendInternal(r printer.Request) error {
	if c.beforeSend != nil {
		c.beforeSend()
	}
	if c.failAt > 0 && len(c.sent)+1 == c.failAt {
		return printer.ErrNotConfigured
	}
	spec, ok := printer.Lookup(r.Action)
	if !ok {
		return printer.ErrInvalidAction
	}
	state := c.store.Snapshot().State
	if spec.Pre != nil {
		if err := spec.Pre(state); err != nil {
			return err
		}
	}
	if spec.Check != nil {
		if err := spec.Check(state, r.Params); err != nil {
			return err
		}
	}
	c.sent = append(c.sent, r)
	return nil
}

func failedWithError() map[string]any {
	p := pausedWithError()
	p["gcode_state"] = "FAILED"
	return p
}

func pausedWithError() map[string]any {
	return map[string]any{
		"gcode_state": "PAUSE", "print_error": float64(0x07008011), "job_id": "42", "subtask_id": "9",
		"hms": []any{map[string]any{"attr": float64(0x07002000), "code": float64(0x00010001)}},
	}
}

func post(h http.Handler, body string) (int, errorBody) {
	rec := do(h, http.MethodPost, hmsActionsPath, testToken, body)
	var e errorBody
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	return rec.Code, e
}

func TestHMSActionsRouteOffWithoutBackend(t *testing.T) {
	h := hmsActionServer(t, pausedWithError(), &fakeHMSActions{on: false})
	if rec := do(h, http.MethodPost, hmsActionsPath, testToken, `{}`); rec.Code != http.StatusNotFound {
		t.Fatalf("disabled feature: %d", rec.Code)
	}
}

func TestHMSActionsNeedControlLogin(t *testing.T) {
	h := hmsActionServer(t, pausedWithError(), &fakeHMSActions{on: true})
	rec := doAs(h, http.MethodPost, hmsActionsPath, testToken, "", `{"code":"07008011","kind":"print_error","action_id":2}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("no device token: %d, want 403", rec.Code)
	}
}

func TestHMSActionsValidation(t *testing.T) {
	cases := []struct {
		name       string
		print      map[string]any
		body       string
		status     int
		code       string
		reason     string
		wantNoSend bool
	}{
		{"bad json", pausedWithError(), `x`, 400, codeInvalidRequest, "", true},
		{"unknown field", pausedWithError(), `{"code":"07008011","kind":"print_error","action_id":2,"x":1}`, 400, codeInvalidRequest, "", true},
		{"bad kind", pausedWithError(), `{"code":"07008011","kind":"x","action_id":2}`, 400, codeInvalidRequest, "", true},
		{"both id and dismiss", pausedWithError(), `{"code":"07008011","kind":"print_error","action_id":2,"action":"dismiss"}`, 400, codeInvalidRequest, "", true},
		{"neither", pausedWithError(), `{"code":"07008011","kind":"print_error"}`, 400, codeInvalidRequest, "", true},
		{"unknown action", pausedWithError(), `{"code":"07008011","kind":"print_error","action":"explode"}`, 400, codeInvalidRequest, "", true},
		{"unknown id", pausedWithError(), `{"code":"07008011","kind":"print_error","action_id":999}`, 400, codeInvalidAction, "", true},
		{"ui only id", pausedWithError(), `{"code":"07008011","kind":"print_error","action_id":29}`, 400, codeInvalidAction, "", true},
		{"inactive code", pausedWithError(), `{"code":"0500030000020070","kind":"hms","action_id":7}`, 404, codeNotFound, "", true},
		{"inactive print_error", map[string]any{"gcode_state": "PAUSE"}, `{"code":"07008011","kind":"print_error","action":"dismiss"}`, 404, codeNotFound, "", true},
		{"id not allowed for print_error", pausedWithError(), `{"code":"07008011","kind":"print_error","action_id":7}`, 412, codePreconditionFailed, "action_not_allowed", true},
		{"id not allowed for non-ams hms", map[string]any{"gcode_state": "PAUSE", "hms": []any{map[string]any{"attr": float64(0x05000300), "code": float64(0x00020070)}}},
			`{"code":"0500030000020070","kind":"hms","action_id":7}`, 412, codePreconditionFailed, "action_not_allowed", true},
		{"resume while running", map[string]any{"gcode_state": "RUNNING", "print_error": float64(0x07008011)},
			`{"code":"07008011","kind":"print_error","action_id":2}`, 412, codePreconditionFailed, "action_not_allowed", true},
		{"dismiss on hms kind", pausedWithError(), `{"code":"0700200000010001","kind":"hms","action":"dismiss"}`, 412, codePreconditionFailed, "action_not_allowed", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc := &fakeHMSActions{on: true}
			code, e := post(hmsActionServer(t, c.print, svc), c.body)
			if code != c.status || e.Code != c.code || e.Reason != c.reason {
				t.Fatalf("got %d %+v, want %d %s %s", code, e, c.status, c.code, c.reason)
			}
			if c.wantNoSend && len(svc.sent) != 0 {
				t.Fatalf("nothing may be sent, got %v", svc.sent)
			}
		})
	}
}

func decodeParamsOf(t *testing.T, r printer.Request) map[string]any {
	t.Helper()
	var m map[string]any
	if len(r.Params) > 0 {
		if err := json.Unmarshal(r.Params, &m); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func TestHMSActionsSendExactRequests(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		action string
		params map[string]any
	}{
		{"resume", `{"code":"07008011","kind":"print_error","action_id":4}`, printer.ActionHMSResume, map[string]any{"kind": "print_error", "code": "07008011"}},
		{"stop", `{"code":"07008011","kind":"print_error","action_id":5}`, printer.ActionStop, nil},
		{"ams done", `{"code":"0700200000010001","kind":"hms","action_id":7}`, printer.ActionAMSControl, map[string]any{"op": "done", "kind": "hms", "code": "0700200000010001"}},
		{"ams resume", `{"code":"0700200000010001","kind":"hms","action_id":34}`, printer.ActionAMSControl, map[string]any{"op": "resume", "kind": "hms", "code": "0700200000010001"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc := &fakeHMSActions{on: true}
			if code, e := post(hmsActionServer(t, pausedWithError(), svc), c.body); code != http.StatusAccepted {
				t.Fatalf("status %d %+v", code, e)
			}
			if len(svc.sent) != 1 || svc.sent[0].Action != c.action || !reflect.DeepEqual(decodeParamsOf(t, svc.sent[0]), c.params) {
				t.Fatalf("sent %+v", svc.sent)
			}
		})
	}
}

func TestDismissSendsBothInOrder(t *testing.T) {
	svc := &fakeHMSActions{on: true}
	code, e := post(hmsActionServer(t, failedWithError(), svc), `{"code":"07008011","kind":"print_error","action":"dismiss"}`)
	if code != http.StatusAccepted {
		t.Fatalf("status %d %+v", code, e)
	}
	if len(svc.sent) != 2 || svc.sent[0].Action != printer.ActionHMSCleanPrintErr || svc.sent[1].Action != printer.ActionHMSCloseErrDialog {
		t.Fatalf("sent %+v", svc.sent)
	}
	if got := decodeParamsOf(t, svc.sent[0]); !reflect.DeepEqual(got, map[string]any{"print_error": float64(117473297), "subtask_id": "9", "kind": "print_error", "code": "07008011"}) {
		t.Fatalf("clean params %v", got)
	}
	if got := decodeParamsOf(t, svc.sent[1]); !reflect.DeepEqual(got, map[string]any{"err": "07008011", "kind": "print_error", "code": "07008011"}) {
		t.Fatalf("close params %v", got)
	}
	// and the real specs turn them into the observed wire payloads
	body, err := printer.Build(svc.sent[1], 3)
	if err != nil || body["system"] == nil {
		t.Fatalf("close payload %v %v", body, err)
	}
}

func TestIgnoreUsesStateNotClient(t *testing.T) {
	c := contextFor(mustMsg(t), pausedWithError2())
	reqs, err := buildIgnore(c)
	if err != nil || len(reqs) != 1 {
		t.Fatal(err)
	}
	if got := decodeParamsOf(t, reqs[0]); !reflect.DeepEqual(got, map[string]any{"err": "117473297", "job_id": "42", "kind": "print_error", "code": "07008011"}) {
		t.Fatalf("ignore params %v", got)
	}
	var pre *printer.PreconditionError
	if _, err := buildIgnore(actionCtx{printError: 1, jobID: "0"}); !asPre(err, &pre) || pre.Reason != "no_active_job" {
		t.Fatalf("job 0: %v", err)
	}
	if _, err := buildIgnore(actionCtx{jobID: "1"}); !asPre(err, &pre) || pre.Reason != "needs_print_error" {
		t.Fatalf("hms entry: %v", err)
	}
	reqs, _ = buildIdleIgnore(c)
	if got := decodeParamsOf(t, reqs[0]); !reflect.DeepEqual(got, map[string]any{"err": float64(117473297), "kind": "print_error", "code": "07008011"}) {
		t.Fatalf("idle params %v", got)
	}
}

func asPre(err error, target **printer.PreconditionError) bool {
	p, ok := err.(*printer.PreconditionError)
	*target = p
	return ok
}

func mustMsg(t *testing.T) hms.Message {
	t.Helper()
	msg, ok := findActive(pausedWithError2(), hms.KindPrintError, "07008011")
	if !ok {
		t.Fatal("message not found")
	}
	return msg
}

func pausedWithError2() map[string]any { return map[string]any{"print": pausedWithError()} }

func TestHMSActionsRateLimitExemptsStop(t *testing.T) {
	svc := &fakeHMSActions{on: true}
	h := hmsActionServer(t, pausedWithError(), svc)
	for range 10 {
		post(h, `{"code":"07008011","kind":"print_error","action_id":2}`)
	}
	if code, e := post(h, `{"code":"07008011","kind":"print_error","action_id":2}`); code != http.StatusTooManyRequests || e.Code != codeRateLimited {
		t.Fatalf("expected rate limit, got %d %+v", code, e)
	}
	if code, _ := post(h, `{"code":"07008011","kind":"print_error","action_id":5}`); code != http.StatusAccepted {
		t.Fatalf("stop must not be rate limited: %d", code)
	}
}

func TestHMSActionsMapSendErrors(t *testing.T) {
	svc := &fakeHMSActions{on: true, err: printer.ErrNotConfigured}
	if code, e := post(hmsActionServer(t, pausedWithError(), svc), `{"code":"07008011","kind":"print_error","action_id":2}`); code != http.StatusConflict || e.Code != codeNotConfigured {
		t.Fatalf("got %d %+v", code, e)
	}
}

// The verified id table: every id is either a command or explicitly UI-only.
func TestHMSActionTable(t *testing.T) {
	commands := []int{2, 3, 4, 5, 7, 12, 21, 23, 24, 25, 27, 34, 36, 37, 39, 41, 51, 54, 75}
	uiOnly := []int{1, 6, 8, 9, 10, 11, 22, 26, 28, 29, 53, 56, 57, 66}
	for _, id := range commands {
		if def, ok := hmsActionDefs[id]; !ok || def.build == nil {
			t.Errorf("id %d should be a command", id)
		}
	}
	for _, id := range uiOnly {
		if def, ok := hmsActionDefs[id]; !ok || def.build != nil {
			t.Errorf("id %d should be UI-only", id)
		}
	}
	if len(hmsActionDefs) != len(commands)+len(uiOnly) {
		t.Errorf("table has %d ids, expected %d", len(hmsActionDefs), len(commands)+len(uiOnly))
	}
	ctx := actionCtx{kind: hms.KindPrintError, code: "07008011", printError: 117473297, errHex: "07008011", jobID: "42"}
	tg := func(m map[string]any) map[string]any {
		out := map[string]any{"kind": "print_error", "code": "07008011"}
		for k, v := range m {
			out[k] = v
		}
		return out
	}
	want := map[int]struct {
		action string
		params map[string]any
	}{
		2: {printer.ActionHMSResume, tg(nil)}, 3: {printer.ActionHMSResume, tg(nil)}, 4: {printer.ActionHMSResume, tg(nil)}, 12: {printer.ActionHMSResume, tg(nil)},
		5:  {printer.ActionStop, nil},
		7:  {printer.ActionAMSControl, tg(map[string]any{"op": "done"})},
		34: {printer.ActionAMSControl, tg(map[string]any{"op": "resume"})},
		75: {printer.ActionAMSControl, tg(map[string]any{"op": "resume", "mc_remind_disable": true})},
		51: {printer.ActionAMSControl, tg(map[string]any{"op": "abort"})},
		36: {printer.ActionHMSBuzzerOff, tg(nil)}, 37: {printer.ActionHMSBuzzerOff, tg(nil)}, 39: {printer.ActionHMSBuzzerOff, tg(nil)}, 41: {printer.ActionHMSBuzzerOff, tg(nil)},
		54: {printer.ActionHMSCloseAirFilt, tg(nil)},
		21: {printer.ActionHMSIgnore, tg(map[string]any{"err": "117473297", "job_id": "42"})},
		25: {printer.ActionHMSIgnore, tg(map[string]any{"err": "117473297", "job_id": "42"})},
		27: {printer.ActionHMSIgnore, tg(map[string]any{"err": "117473297", "job_id": "42"})},
		23: {printer.ActionHMSIdleIgnore, tg(map[string]any{"err": float64(117473297)})},
		24: {printer.ActionHMSRefreshNozzle, tg(nil)},
	}
	for id, w := range want {
		reqs, err := hmsActionDefs[id].build(ctx)
		if err != nil || len(reqs) != 1 || reqs[0].Action != w.action || !reflect.DeepEqual(decodeParamsOf(t, reqs[0]), w.params) {
			t.Errorf("id %d: %+v %v", id, reqs, err)
		}
		if _, err := printer.Build(reqs[0], 1); err != nil {
			t.Errorf("id %d does not build: %v", id, err)
		}
	}
}

func TestDismissRefusedWhilePrintBlocked(t *testing.T) {
	for _, gs := range []string{"PAUSE", "RUNNING"} {
		p := pausedWithError()
		p["gcode_state"] = gs
		svc := &checkingHMS{fakeHMSActions: fakeHMSActions{on: true}}
		h, store := hmsActionServerStore(t, p, svc)
		svc.store = store
		code, e := post(h, `{"code":"07008011","kind":"print_error","action":"dismiss"}`)
		if code != http.StatusPreconditionFailed || e.Reason != printer.ReasonBusy || len(svc.sent) != 0 {
			t.Errorf("%s: %d %+v sent %v", gs, code, e, svc.sent)
		}
	}
}

func TestDismissAfterFailedPrintSendsBoth(t *testing.T) {
	svc := &checkingHMS{fakeHMSActions: fakeHMSActions{on: true}}
	h, store := hmsActionServerStore(t, failedWithError(), svc)
	svc.store = store
	if code, e := post(h, `{"code":"07008011","kind":"print_error","action":"dismiss"}`); code != http.StatusAccepted || len(svc.sent) != 2 {
		t.Fatalf("%d %+v sent %d", code, e, len(svc.sent))
	}
}

func TestDismissSecondStepSurvivesClearedReport(t *testing.T) {
	svc := &checkingHMS{fakeHMSActions: fakeHMSActions{on: true}}
	h, store := hmsActionServerStore(t, failedWithError(), svc)
	svc.store = store
	svc.beforeSend = func() { // the printer drops the error after the first step
		if len(svc.sent) == 1 {
			store.ApplyReport(map[string]any{"print": map[string]any{"print_error": float64(0)}}, time.Unix(3, 0))
		}
	}
	if code, e := post(h, `{"code":"07008011","kind":"print_error","action":"dismiss"}`); code != http.StatusAccepted || len(svc.sent) != 2 {
		t.Fatalf("%d %+v sent %d", code, e, len(svc.sent))
	}
}

func TestDismissPartialResultIsReported(t *testing.T) {
	svc := &checkingHMS{fakeHMSActions: fakeHMSActions{on: true}, failAt: 2}
	h, store := hmsActionServerStore(t, failedWithError(), svc)
	svc.store = store
	code, e := post(h, `{"code":"07008011","kind":"print_error","action":"dismiss"}`)
	if code != http.StatusBadGateway || e.Code != codePartialResult || e.Reason != "partial_"+printer.ActionHMSCloseErrDialog || len(svc.sent) != 1 {
		t.Fatalf("%d %+v sent %d", code, e, len(svc.sent))
	}
	// a failure of the very first step is an ordinary error, nothing was applied
	svc2 := &checkingHMS{fakeHMSActions: fakeHMSActions{on: true}, failAt: 1}
	h2, store2 := hmsActionServerStore(t, failedWithError(), svc2)
	svc2.store = store2
	if code, e := post(h2, `{"code":"07008011","kind":"print_error","action":"dismiss"}`); code != http.StatusConflict {
		t.Fatalf("first step failure: %d %+v", code, e)
	}
}

// A report that arrives between the endpoint decision and the send must win: the spec Check sees it.
func TestStaleStateAtSendIsCaughtByCheck(t *testing.T) {
	svc := &checkingHMS{fakeHMSActions: fakeHMSActions{on: true}}
	h, store := hmsActionServerStore(t, pausedWithError(), svc)
	svc.store = store
	svc.beforeSend = func() {
		store.ApplyReport(map[string]any{"print": map[string]any{"gcode_state": "RUNNING"}}, time.Unix(3, 0))
	}
	code, e := post(h, `{"code":"07008011","kind":"print_error","action_id":2}`)
	if code != http.StatusPreconditionFailed || e.Reason != printer.ReasonActionNotAllowed || len(svc.sent) != 0 {
		t.Fatalf("%d %+v sent %v", code, e, svc.sent)
	}
	// the printer cleared the message instead
	svc = &checkingHMS{fakeHMSActions: fakeHMSActions{on: true}}
	h, store = hmsActionServerStore(t, pausedWithError(), svc)
	svc.store = store
	svc.beforeSend = func() {
		store.ApplyReport(map[string]any{"print": map[string]any{"gcode_state": "PAUSE", "print_error": float64(0)}}, time.Unix(4, 0))
	}
	code, e = post(h, `{"code":"07008011","kind":"print_error","action_id":2}`)
	if code != http.StatusPreconditionFailed || e.Reason != printer.ReasonMessageInactive {
		t.Fatalf("%d %+v", code, e)
	}
}

func TestRealChecksAcceptEverySentRequestOfTheAllowedIDs(t *testing.T) {
	cases := []struct{ body string }{
		{`{"code":"07008011","kind":"print_error","action_id":2}`},
		{`{"code":"07008011","kind":"print_error","action_id":12}`},
		{`{"code":"0700200000010001","kind":"hms","action_id":7}`},
		{`{"code":"0700200000010001","kind":"hms","action_id":34}`},
	}
	for _, c := range cases {
		svc := &checkingHMS{fakeHMSActions: fakeHMSActions{on: true}}
		h, store := hmsActionServerStore(t, pausedWithError(), svc)
		svc.store = store
		if code, e := post(h, c.body); code != http.StatusAccepted {
			t.Errorf("%s: %d %+v", c.body, code, e)
		}
	}
}

func TestInvalidRequestsDoNotConsumeRateTokens(t *testing.T) {
	svc := &fakeHMSActions{on: true}
	h := hmsActionServer(t, pausedWithError(), svc)
	for range 30 {
		post(h, `{"code":"0500030000020070","kind":"hms","action_id":7}`) // inactive: 404
		post(h, `{"code":"07008011","kind":"print_error","action_id":7}`) // not allowed: 412
	}
	if code, e := post(h, `{"code":"07008011","kind":"print_error","action_id":2}`); code != http.StatusAccepted {
		t.Fatalf("valid request after invalid ones: %d %+v", code, e)
	}
}

// Only print_error modules on the resumable allow-list (AMS 07/12/18) offer resume; other modules offer stop only.
func TestHMSActionsNonAMSPrintErrorOffersStopOnly(t *testing.T) {
	p := pausedWithError()
	p["print_error"] = float64(0x0502C03D)
	svc := &fakeHMSActions{on: true}
	h := hmsActionServer(t, p, svc)
	for _, id := range []int{2, 3, 4, 12} {
		body := fmt.Sprintf(`{"code":"0502C03D","kind":"print_error","action_id":%d}`, id)
		if code, e := post(h, body); code != http.StatusPreconditionFailed || e.Reason != "action_not_allowed" {
			t.Errorf("resume id %d: %d %+v", id, code, e)
		}
	}
	if code, _ := post(h, `{"code":"0502C03D","kind":"print_error","action_id":5}`); code != http.StatusAccepted {
		t.Fatalf("stop must stay available: %d", code)
	}
	if len(svc.sent) != 1 || svc.sent[0].Action != printer.ActionStop {
		t.Fatalf("sent %+v", svc.sent)
	}
}
