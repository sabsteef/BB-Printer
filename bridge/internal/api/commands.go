package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"lanbridge/internal/printer"
)

// warnSender is a Sender that returns the warnings built from the snapshot its checks ran on.
type warnSender interface {
	SendWarn(printer.Request) ([]string, error)
}

const maxCommandBody = 1 << 10

// commandBody is the wire format of POST /api/v1/commands: {"action": ..., "params": {...}}.
// The flat level/node/on fields are the pre-params format, still accepted so an older app keeps working.
type commandBody struct {
	Action string          `json:"action"`
	Params json.RawMessage `json:"params,omitempty"`
	Level  *int            `json:"level,omitempty"`
	Node   *string         `json:"node,omitempty"`
	On     *bool           `json:"on,omitempty"`
}

func (b commandBody) request() (printer.Request, error) {
	legacy := map[string]any{}
	if b.Level != nil {
		legacy["level"] = *b.Level
	}
	if b.Node != nil {
		legacy["node"] = *b.Node
	}
	if b.On != nil {
		legacy["on"] = *b.On
	}
	params := bytes.TrimSpace(b.Params)
	if bytes.Equal(params, []byte("null")) {
		params = nil // "params": null means absent
	}
	if len(params) > 0 && params[0] != '{' {
		return printer.Request{}, errors.New("params must be an object")
	}
	if len(legacy) == 0 {
		return printer.Request{Action: b.Action, Params: params}, nil
	}
	if len(params) > 0 {
		return printer.Request{}, errors.New("use either params or the legacy fields")
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		return printer.Request{}, err
	}
	return printer.Request{Action: b.Action, Params: raw}, nil
}

// decodeStrict decodes exactly one JSON value with unknown fields rejected.
func decodeStrict(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		return err
	}
	// The struct decoder matches keys case-insensitively and lets the last duplicate win.
	if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 && trimmed[0] == '{' {
		if err := printer.RejectAmbiguousKeys(trimmed); err != nil {
			return err
		}
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON body")
	}
	return nil
}

func (s *server) command(w http.ResponseWriter, r *http.Request) {
	var body commandBody
	if err := decodeStrict(w, r, maxCommandBody, &body); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	req, err := body.request()
	if err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	spec, _ := printer.Lookup(req.Action)
	if !spec.Safety && !s.limits.commands.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many commands")
		return
	}
	var warnings []string
	if ws, ok := s.sender.(warnSender); ok {
		warnings, err = ws.SendWarn(req)
	} else {
		err = s.sender.Send(req)
	}
	// Audit trail for every control attempt: action and (bounded) params only; params carry no secrets.
	params := string(req.Params)
	if len(params) > maxAuditParams {
		params = params[:maxAuditParams] + "…"
	}
	if err == nil {
		s.log.Info("command sent", "action", req.Action, "params", params)
		resp := map[string]any{"status": "sent"}
		if len(warnings) > 0 {
			resp["warnings"] = warnings
		}
		writeJSON(w, http.StatusAccepted, resp)
		return
	}
	if writeSendError(w, err) {
		s.log.Error("command failed", "action", req.Action, "params", params, "err", err)
		return
	}
	s.log.Info("command refused", "action", req.Action, "params", params, "reason", err)
}

// maxAuditParams caps how much of a command's params goes into the audit log.
const maxAuditParams = 256
