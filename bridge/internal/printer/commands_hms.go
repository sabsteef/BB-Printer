package printer

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"bbprinter/internal/hms"
)

// Non-public HMS follow-up actions. Only POST /api/v1/hms/actions reaches them, via SendInternal.
// Every one carries the message it acts on (params kind + code); its Check re-derives the allowed action ids
// from the same report snapshot Client.Send used for Pre, so the decision is never taken from stale endpoint state.
// AMS control for HMS goes through the single ams_control spec (commands_ams.go), not a copy here.
const (
	ActionHMSResume         = "hms_resume"
	ActionHMSBuzzerOff      = "hms_buzzer_off"
	ActionHMSCloseAirFilt   = "hms_close_air_filt"
	ActionHMSRefreshNozzle  = "hms_refresh_nozzle"
	ActionHMSIgnore         = "hms_ignore"
	ActionHMSIdleIgnore     = "hms_idle_ignore"
	ActionHMSCleanPrintErr  = "hms_clean_print_error"
	ActionHMSCloseErrDialog = "hms_close_error_dialog"
)

// Action ids (see notes/2026-11-30-cloud-makerworld-hms.md) used by the allow policy.
const (
	hmsIDStop      = 5
	hmsIDAMSDone   = 7
	hmsIDAMSResume = 34
	hmsIDAMSAbort  = 51
	hmsIDAMSRemind = 75 // resume with mc_remind_disable
)

var (
	hmsResumeIDs     = []int{2, 3, 4, 12}
	hmsAMSFollowUpID = []int{hmsIDAMSDone, hmsIDAMSResume, hmsIDStop}

	hexErrPattern  = regexp.MustCompile(`^[0-9a-f]{8}$`)
	hmsHexCode8    = regexp.MustCompile(`^[0-9A-Fa-f]{8}$`)
	hmsHexCode16   = regexp.MustCompile(`^[0-9A-Fa-f]{16}$`)
	decimalErrRe   = regexp.MustCompile(`^[0-9]{1,12}$`)
	jobOrSubtaskRe = regexp.MustCompile(`^[0-9A-Za-z_-]{1,32}$`)
)

// hmsTarget names the active message an action is for.
type hmsTarget struct {
	Kind string `json:"kind"`
	Code string `json:"code"`
}

func (t hmsTarget) validate() error {
	switch {
	case t.Kind == string(hms.KindPrintError) && hmsHexCode8.MatchString(t.Code):
	case t.Kind == string(hms.KindHMS) && hmsHexCode16.MatchString(t.Code):
	default:
		return invalid("kind must be hms or print_error with a matching hex code")
	}
	return nil
}

func (t hmsTarget) normCode() string { return strings.ToUpper(t.Code) }

type hmsIgnoreParams struct {
	hmsTarget
	Err   string `json:"err"`
	JobID string `json:"job_id"`
}

type hmsIdleIgnoreParams struct {
	hmsTarget
	Err int `json:"err"`
}

type hmsCleanParams struct {
	hmsTarget
	SubtaskID  string `json:"subtask_id,omitempty"`
	PrintError int    `json:"print_error"`
}

type hmsCloseParams struct {
	hmsTarget
	Err string `json:"err"`
}

var hmsSpecs = map[string]Spec{
	ActionHMSResume: {Pre: preAMSStateKnown, Check: checkHMSIDs(hmsResumeIDs...), Build: buildTargeted("print", "resume", nil)},
	// WARNING: ids 21/23/24/25/27/36/37/39/41/54 are deliberately never allowed (see hmsAllowedIDs). Their
	// labels in the official app conflict with the commands behind them (buzzer vs drying, "ignore" variants) and the real per-code
	// action package is encrypted. Verify live which command each id triggers before adding it to the policy.
	ActionHMSBuzzerOff:      {Pre: preAMSStateKnown, Check: checkHMSIDs(36, 37, 39, 41), Build: buildTargeted("print", "buzzer_ctrl", map[string]any{"mode": 0})},
	ActionHMSCloseAirFilt:   {Pre: preAMSStateKnown, Check: checkHMSIDs(54), Build: buildTargeted("print", "close_air_filt", nil)},
	ActionHMSRefreshNozzle:  {Pre: preAMSStateKnown, Check: checkHMSIDs(24), Build: buildTargeted("print", "refresh_nozzle", nil)},
	ActionHMSIgnore:         {Pre: preAMSStateKnown, Check: checkHMSIDs(21, 25, 27), Build: buildHMSIgnore},
	ActionHMSIdleIgnore:     {Pre: preAMSStateKnown, Check: checkHMSIDs(23), Build: buildHMSIdleIgnore},
	ActionHMSCleanPrintErr:  {Pre: preAMSStateKnown, Check: checkHMSClean, Build: buildHMSClean},
	ActionHMSCloseErrDialog: {Pre: preAMSStateKnown, Check: checkHMSClose, Build: buildHMSClose},
}

// HMSTargeted reports whether an action carries kind and code of the message it handles.
func HMSTargeted(action string) bool {
	_, ok := hmsSpecs[action]
	return ok || action == ActionAMSControl
}

// buildTargeted builds a fixed command that only accepts the message target as params.
func buildTargeted(group, command string, extra map[string]any) func(json.RawMessage, string) (map[string]any, error) {
	return func(raw json.RawMessage, seq string) (map[string]any, error) {
		p, err := decodeParams[hmsTarget](raw)
		if err != nil {
			return nil, err
		}
		if err := p.validate(); err != nil {
			return nil, err
		}
		return envelope(group, command, seq, extra), nil
	}
}

func buildHMSIgnore(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[hmsIgnoreParams](raw)
	if err != nil {
		return nil, err
	}
	if err := p.validate(); err != nil {
		return nil, err
	}
	// err is the decimal print_error number in a string.
	if !decimalErrRe.MatchString(p.Err) || !jobOrSubtaskRe.MatchString(p.JobID) || p.JobID == "0" {
		return nil, invalid("ignore needs a decimal err (max 12 digits) and a running job_id")
	}
	return envelope("print", "ignore", seq, map[string]any{"err": p.Err, "job_id": p.JobID}), nil
}

func buildHMSIdleIgnore(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[hmsIdleIgnoreParams](raw)
	if err != nil {
		return nil, err
	}
	if err := p.validate(); err != nil {
		return nil, err
	}
	if p.Err == 0 {
		return nil, invalid("idle ignore needs err")
	}
	return envelope("print", "idle_ignore", seq, map[string]any{"type": 0, "err": p.Err}), nil
}

func buildHMSClean(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[hmsCleanParams](raw)
	if err != nil {
		return nil, err
	}
	if err := p.validate(); err != nil {
		return nil, err
	}
	if p.PrintError == 0 || (p.SubtaskID != "" && !jobOrSubtaskRe.MatchString(p.SubtaskID)) {
		return nil, invalid("clean_print_error needs print_error and a plain subtask_id")
	}
	extra := map[string]any{"print_error": p.PrintError}
	if p.SubtaskID != "" {
		extra["subtask_id"] = p.SubtaskID
	}
	return envelope("print", "clean_print_error", seq, extra), nil
}

func buildHMSClose(raw json.RawMessage, seq string) (map[string]any, error) {
	p, err := decodeParams[hmsCloseParams](raw)
	if err != nil {
		return nil, err
	}
	if err := p.validate(); err != nil {
		return nil, err
	}
	if !hexErrPattern.MatchString(p.Err) {
		return nil, invalid("err must be 8 lowercase hex digits")
	}
	return envelope("system", "uiop", seq, map[string]any{
		"name": "print_error", "action": "close", "err": p.Err, "source": 2, "type": "dialog",
	}), nil
}

// --- Policy: which action ids may act on which active message ----------------------------

// HMSAllowedIDs returns the action ids allowed for the message named by kind and code, derived from one report,
// and whether that message is active at all. Rules (fallback until the per-code action package is readable):
//   - the printer must be paused;
//   - an active print_error of a resumable module: resume ids 2/3/4/12 and stop (5). Resumable modules are the AMS
//     families 07, 12 and 18 (amsErrorModules; module = first two hex digits of the code). LIVE-confirm this list
//     (protocol note, "LIVE-check before first real use"). Any other module (thermal, heater, motion, ...) offers
//     stop only;
//   - an active HMS entry of an AMS module (07/12/18) with serious or fatal severity: AMS done (7), AMS resume (34)
//     and stop (5).
//
// Everything else, including all ids listed in the warning in hmsSpecs, is never allowed.
func HMSAllowedIDs(state map[string]any, kind, code string) (ids []int, active bool) {
	var msg hms.Message
	for _, m := range activeMessages(state) {
		if string(m.Kind) == kind && m.Code == strings.ToUpper(code) {
			msg, active = m, true
			break
		}
	}
	if !active || gcodeState(state) != "PAUSE" {
		return nil, active
	}
	switch {
	case msg.Kind == hms.KindPrintError && isAMSModule(msg):
		return append(append([]int{}, hmsResumeIDs...), hmsIDStop), true
	case msg.Kind == hms.KindPrintError:
		return []int{hmsIDStop}, true // thermal, heater, motion and unknown modules: stop only
	case msg.Kind == hms.KindHMS && isAMSModule(msg) && isSerious(msg):
		return append([]int{}, hmsAMSFollowUpID...), true
	}
	return nil, true
}

func hasAny(have []int, want ...int) bool {
	for _, w := range want {
		for _, h := range have {
			if h == w {
				return true
			}
		}
	}
	return false
}

// targetOf reads kind and code leniently; Build validates the full params strictly afterwards.
func targetOf(raw json.RawMessage) (hmsTarget, error) {
	var t hmsTarget
	if err := json.Unmarshal(raw, &t); err != nil {
		return t, invalid("params: %v", err)
	}
	return t, t.validate()
}

// checkHMSIDs allows the action only when one of the action ids it serves is allowed for the named message.
func checkHMSIDs(serves ...int) func(map[string]any, json.RawMessage) error {
	return func(state map[string]any, raw json.RawMessage) error {
		t, err := targetOf(raw)
		if err != nil {
			return err
		}
		return requireAllowed(state, t, serves...)
	}
}

func requireAllowed(state map[string]any, t hmsTarget, serves ...int) error {
	allowed, active := HMSAllowedIDs(state, t.Kind, t.Code)
	switch {
	case !active:
		return Precondition(ReasonMessageInactive)
	case !hasAny(allowed, serves...):
		return Precondition(ReasonActionNotAllowed)
	}
	return nil
}

// checkAMSControl maps the op to its action id: done 7, resume 34 (75 with mc_remind_disable), abort 51. Only 7 and
// 34 are ever allowed today, so abort and the remind variant are refused by policy.
func checkAMSControl(state map[string]any, raw json.RawMessage) error {
	p, err := decodeParams[amsControlParams](raw)
	if err != nil {
		return err
	}
	if err := p.validate(); err != nil {
		return err
	}
	id := 0
	switch {
	case p.Op == "done":
		id = hmsIDAMSDone
	case p.Op == "resume" && p.MCRemindDisable == nil:
		id = hmsIDAMSResume
	case p.Op == "resume":
		id = hmsIDAMSRemind
	case p.Op == "abort":
		id = hmsIDAMSAbort
	default:
		return invalid("op must be resume, abort or done")
	}
	return requireAllowed(state, p.hmsTarget, id)
}

// checkHMSDismiss holds the shared dismiss rule: only a print_error, and only while the printer is idle, finished
// or failed. While a print runs or is paused the error may still block it, so it must be resumed or stopped instead.
func checkHMSDismiss(state map[string]any, t hmsTarget) error {
	if t.Kind != string(hms.KindPrintError) {
		return Precondition(ReasonActionNotAllowed)
	}
	return preAMSIdle(state)
}

func checkHMSClean(state map[string]any, raw json.RawMessage) error {
	p, err := decodeParams[hmsCleanParams](raw)
	if err != nil {
		return err
	}
	if err := p.validate(); err != nil {
		return err
	}
	if err := checkHMSDismiss(state, p.hmsTarget); err != nil {
		return err
	}
	if _, active := HMSAllowedIDs(state, p.Kind, p.Code); !active {
		return Precondition(ReasonMessageInactive)
	}
	if want, err := strconv.ParseUint(p.Code, 16, 32); err != nil || uint64(p.PrintError) != want {
		return invalid("print_error does not match the message code")
	}
	return nil
}

// checkHMSClose is the second dismiss step. The printer normally drops the error from its report after the first
// step, so the message is not required to still be active; err must equal the code and the printer must not be busy.
func checkHMSClose(state map[string]any, raw json.RawMessage) error {
	p, err := decodeParams[hmsCloseParams](raw)
	if err != nil {
		return err
	}
	if err := p.validate(); err != nil {
		return err
	}
	if err := checkHMSDismiss(state, p.hmsTarget); err != nil {
		return err
	}
	if p.Err != strings.ToLower(p.Code) {
		return invalid("err does not match the message code")
	}
	// The clean step normally removed the error from the report. A different print_error that is active now must not
	// be closed by this request.
	for _, m := range activeMessages(state) {
		if m.Kind == hms.KindPrintError && m.Code != p.normCode() {
			return Precondition(ReasonActionNotAllowed)
		}
	}
	return nil
}
