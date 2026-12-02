package printer

import (
	"reflect"
	"sort"
	"testing"
)

const (
	amsHMSCode  = "0700200000010001" // AMS module, fatal
	pErrCode    = "0502C03D"         // print_error 84066365, not an AMS module
	pErrAMSCode = "07008011"
)

func hmsPaused(mut func(pr map[string]any)) map[string]any {
	return h2dState("PAUSE", func(pr map[string]any) {
		pr["print_error"] = float64(0x0502C03D)
		pr["job_id"] = "42"
		pr["subtask_id"] = "9"
		pr["hms"] = []any{
			map[string]any{"attr": float64(0x07002000), "code": float64(0x00010001)},
			map[string]any{"attr": float64(0x05000300), "code": float64(0x00020070)},
		}
		if mut != nil {
			mut(pr)
		}
	})
}

// hmsPausedAMSErr is hmsPaused with an AMS-module print_error (07008011) instead of 0502C03D.
func hmsPausedAMSErr() map[string]any {
	return hmsPaused(func(pr map[string]any) { pr["print_error"] = float64(0x07008011) })
}

func ids(t *testing.T, st map[string]any, kind, code string) []int {
	t.Helper()
	got, _ := HMSAllowedIDs(st, kind, code)
	sort.Ints(got)
	return got
}

func TestHMSAllowedIDsPolicy(t *testing.T) {
	st := hmsPaused(nil)
	// the non-AMS print_error (module 05) may only be stopped; an AMS-module one may be resumed
	if got := ids(t, st, "print_error", pErrCode); !reflect.DeepEqual(got, []int{5}) {
		t.Errorf("non-AMS print_error: %v", got)
	}
	if got := ids(t, hmsPausedAMSErr(), "print_error", pErrAMSCode); !reflect.DeepEqual(got, []int{2, 3, 4, 5, 12}) {
		t.Errorf("AMS print_error: %v", got)
	}
	if got := ids(t, st, "hms", amsHMSCode); !reflect.DeepEqual(got, []int{5, 7, 34}) {
		t.Errorf("AMS fatal hms: %v", got)
	}
	if got := ids(t, st, "hms", "0500030000020070"); got != nil {
		t.Errorf("non-AMS hms must offer no AMS ids: %v", got)
	}
	if _, active := HMSAllowedIDs(st, "hms", "0700200000010002"); active {
		t.Error("unknown message is not active")
	}
	if got := ids(t, hmsPaused(func(pr map[string]any) { pr["gcode_state"] = "RUNNING" }), "print_error", pErrCode); got != nil {
		t.Errorf("only while paused: %v", got)
	}
	common := hmsPaused(func(pr map[string]any) {
		pr["hms"] = []any{map[string]any{"attr": float64(0x07002000), "code": float64(0x00030001)}}
	})
	if got := ids(t, common, "hms", "0700200000030001"); got != nil {
		t.Errorf("AMS module but common severity must not unlock: %v", got)
	}
	for _, id := range []int{21, 23, 24, 25, 27, 36, 37, 39, 41, 54, 51, 75} {
		for _, kind := range []string{"print_error", "hms"} {
			for _, c := range []string{pErrCode, amsHMSCode} {
				for _, g := range ids(t, st, kind, c) {
					if g == id {
						t.Errorf("id %d must stay disallowed", id)
					}
				}
			}
		}
	}
}

func hmsReq(action string, extra map[string]any) func(t *testing.T, kind, code string) Request {
	return func(t *testing.T, kind, code string) Request {
		p := map[string]any{"kind": kind, "code": code}
		for k, v := range extra {
			p[k] = v
		}
		return Request{Action: action, Params: rawParams(t, p)}
	}
}

func TestHMSResumeCheck(t *testing.T) {
	mk := hmsReq(ActionHMSResume, nil)
	if err := checkReq(hmsPausedAMSErr(), mk(t, "print_error", pErrAMSCode)); err != nil {
		t.Errorf("resume for active AMS print_error: %v", err)
	}
	// non-AMS module (thermal, heater, ...): stop only
	mustReason(t, checkReq(hmsPaused(nil), mk(t, "print_error", pErrCode)), ReasonActionNotAllowed)
	mustReason(t, checkReq(hmsPaused(nil), mk(t, "print_error", "0502C03E")), ReasonMessageInactive)
	mustReason(t, checkReq(hmsPaused(nil), mk(t, "hms", "0500030000020070")), ReasonActionNotAllowed)
	mustReason(t, checkReq(hmsPaused(func(pr map[string]any) { pr["gcode_state"] = "RUNNING" }), mk(t, "print_error", pErrCode)), ReasonActionNotAllowed)
	// message cleared between the endpoint decision and the send
	mustReason(t, checkReq(hmsPaused(func(pr map[string]any) { pr["print_error"] = float64(0) }), mk(t, "print_error", pErrCode)), ReasonMessageInactive)
}

func TestAMSControlCheckTiesToMessage(t *testing.T) {
	mk := func(op string, extra map[string]any) func(t *testing.T, kind, code string) Request {
		p := map[string]any{"op": op}
		for k, v := range extra {
			p[k] = v
		}
		return hmsReq(ActionAMSControl, p)
	}
	st := hmsPaused(nil)
	for _, op := range []string{"done", "resume"} {
		if err := checkReq(st, mk(op, nil)(t, "hms", amsHMSCode)); err != nil {
			t.Errorf("%s for AMS fatal: %v", op, err)
		}
	}
	mustReason(t, checkReq(st, mk("abort", nil)(t, "hms", amsHMSCode)), ReasonActionNotAllowed)
	mustReason(t, checkReq(st, mk("resume", map[string]any{"mc_remind_disable": true})(t, "hms", amsHMSCode)), ReasonActionNotAllowed)
	mustReason(t, checkReq(st, mk("done", nil)(t, "hms", "0500030000020070")), ReasonActionNotAllowed)
	mustReason(t, checkReq(st, mk("done", nil)(t, "print_error", pErrCode)), ReasonActionNotAllowed)
	mustReason(t, checkReq(st, mk("done", nil)(t, "hms", "0700200000010002")), ReasonMessageInactive)
	running := hmsPaused(func(pr map[string]any) { pr["gcode_state"] = "RUNNING" })
	mustReason(t, checkReq(running, mk("done", nil)(t, "hms", amsHMSCode)), ReasonActionNotAllowed)
	// an AMS error must still be active (Pre)
	spec, _ := Lookup(ActionAMSControl)
	mustReason(t, spec.Pre(h2dState("PAUSE", nil)), ReasonNoAMSError)
}

func TestDismissOnlyWhenNotBlockingAPrint(t *testing.T) {
	clean := hmsReq(ActionHMSCleanPrintErr, map[string]any{"print_error": 84066365, "subtask_id": "9"})
	closeDlg := hmsReq(ActionHMSCloseErrDialog, map[string]any{"err": "0502c03d"})
	failed := hmsPaused(func(pr map[string]any) { pr["gcode_state"] = "FAILED" })
	if err := checkReq(failed, clean(t, "print_error", pErrCode)); err != nil {
		t.Errorf("clean after failed print: %v", err)
	}
	if err := checkReq(failed, closeDlg(t, "print_error", pErrCode)); err != nil {
		t.Errorf("close after failed print: %v", err)
	}
	for _, gs := range []string{"PAUSE", "RUNNING", "PREPARE"} {
		st := hmsPaused(func(pr map[string]any) { pr["gcode_state"] = gs })
		mustReason(t, checkReq(st, clean(t, "print_error", pErrCode)), ReasonBusy)
		mustReason(t, checkReq(st, closeDlg(t, "print_error", pErrCode)), ReasonBusy)
	}
	mustReason(t, checkReq(failed, clean(t, "hms", amsHMSCode)), ReasonActionNotAllowed)
	// print_error value must match the message code
	other := hmsReq(ActionHMSCleanPrintErr, map[string]any{"print_error": 5})
	if err := checkReq(failed, other(t, "print_error", pErrCode)); err == nil {
		t.Error("print_error number must match the code")
	}
	wrong := hmsReq(ActionHMSCloseErrDialog, map[string]any{"err": "0502c03e"})
	if err := checkReq(failed, wrong(t, "print_error", pErrCode)); err == nil {
		t.Error("err must match the code")
	}
	// after the clean the printer drops the error from its report; the close step must still pass
	cleared := hmsPaused(func(pr map[string]any) { pr["gcode_state"] = "FAILED"; pr["print_error"] = float64(0) })
	if err := checkReq(cleared, closeDlg(t, "print_error", pErrCode)); err != nil {
		t.Errorf("close step after the error cleared: %v", err)
	}
	mustReason(t, checkReq(cleared, clean(t, "print_error", pErrCode)), ReasonMessageInactive)
}

func TestUnverifiedHMSActionsAreRefusedForEveryMessage(t *testing.T) {
	st := hmsPaused(nil)
	reqs := []func(*testing.T, string, string) Request{
		hmsReq(ActionHMSBuzzerOff, nil), hmsReq(ActionHMSCloseAirFilt, nil), hmsReq(ActionHMSRefreshNozzle, nil),
		hmsReq(ActionHMSIgnore, map[string]any{"err": "84066365", "job_id": "42"}),
		hmsReq(ActionHMSIdleIgnore, map[string]any{"err": 84066365}),
	}
	for _, mk := range reqs {
		for _, m := range [][2]string{{"print_error", pErrCode}, {"hms", amsHMSCode}} {
			r := mk(t, m[0], m[1])
			if err := checkReq(st, r); err == nil {
				t.Errorf("%s must be refused until live-verified", r.Action)
			}
		}
	}
}

func TestHMSBuildBoundsAndTargets(t *testing.T) {
	bad := []Request{
		hmsReq(ActionHMSBuzzerOff, nil)(t, "x", pErrCode),
		hmsReq(ActionHMSBuzzerOff, nil)(t, "hms", "zz"),
		hmsReq(ActionHMSIgnore, map[string]any{"err": "84066365123456789012345", "job_id": "42"})(t, "print_error", pErrCode),
		hmsReq(ActionHMSIgnore, map[string]any{"err": "84066365", "job_id": "42"})(t, "print_error", ""),
		hmsReq(ActionAMSControl, map[string]any{"op": "pause"})(t, "hms", amsHMSCode),
		hmsReq(ActionAMSControl, map[string]any{"op": "reset"})(t, "hms", amsHMSCode),
	}
	for _, r := range bad {
		if _, err := Build(r, 1); err == nil {
			t.Errorf("%s %s should not build", r.Action, r.Params)
		}
	}
	if !HMSTargeted(ActionAMSControl) || !HMSTargeted(ActionHMSResume) || HMSTargeted(ActionStop) {
		t.Error("HMSTargeted classification")
	}
}
