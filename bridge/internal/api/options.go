package api

import (
	"encoding/json"
	"net/http"

	"lanbridge/internal/printer"
)

const maxOptionsBody = 512

// OptionsService backs the printer options and calibration endpoints. SendInternal reaches the non-public specs of
// internal/printer/commands_options.go, which validate every field.
type OptionsService interface {
	Feature
	SendInternal(printer.Request) error
	// CalibrationEnabled reports the operator switch BRIDGE_CALIBRATION. Off keeps calibration out of reach.
	CalibrationEnabled() bool
}

type optionView struct {
	Key string `json:"key"`
	// Enabled is null while the report does not show the option.
	Enabled *bool `json:"enabled"`
}

type optionsView struct {
	Options      []optionView `json:"options"`
	Calibrations []string     `json:"calibrations"`
}

type optionBody struct {
	Option  string `json:"option"`
	Enabled *bool  `json:"enabled"`
}

type calibrationBody struct {
	Kind       string `json:"kind"`
	Confirm    bool   `json:"confirm"`
	PlateClear *bool  `json:"plate_clear"`
}

func (s *server) registerOptions(mux *router) {
	if !enabled(s.opts.Options) {
		return
	}
	mux.Handle("GET /api/v1/options", s.auth(http.HandlerFunc(s.getOptions)))
	mux.Handle("POST /api/v1/options", s.auth(http.HandlerFunc(s.setOption)))
	if s.opts.Options.CalibrationEnabled() {
		mux.Handle("POST /api/v1/calibration", s.auth(http.HandlerFunc(s.startCalibration)))
	}
}

func (s *server) getOptions(w http.ResponseWriter, _ *http.Request) {
	state := s.state.Snapshot().State
	values := printer.OptionValues(state)
	out := optionsView{Options: make([]optionView, 0, len(printer.Options)), Calibrations: []string{}}
	if s.opts.Options.CalibrationEnabled() {
		out.Calibrations = printer.CalibrationKinds
	}
	for _, o := range printer.Options {
		if !printer.OptionSupported(state, o.Key) {
			continue // the printer does not offer it, so the app does not show it
		}
		v := optionView{Key: o.Key}
		if on, ok := values[o.Key]; ok {
			v.Enabled = &on
		}
		out.Options = append(out.Options, v)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) setOption(w http.ResponseWriter, r *http.Request) {
	var b optionBody
	if err := decodeStrict(w, r, maxOptionsBody, &b); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	s.sendOptions(w, printer.ActionOption, b)
}

func (s *server) startCalibration(w http.ResponseWriter, r *http.Request) {
	var b calibrationBody
	if err := decodeStrict(w, r, maxOptionsBody, &b); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	s.sendOptions(w, printer.ActionCalibrate, b)
}

func (s *server) sendOptions(w http.ResponseWriter, action string, body any) {
	if !s.limits.commands.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many commands")
		return
	}
	raw, err := json.Marshal(body)
	if err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "internal error")
		return
	}
	if err := s.opts.Options.SendInternal(printer.Request{Action: action, Params: raw}); err != nil {
		if writeSendError(w, err) {
			s.log.Error("options request failed", "action", action, "err", err)
		}
		return
	}
	s.log.Info("command sent", "action", action, "params", string(raw))
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "sent"})
}
