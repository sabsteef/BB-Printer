package ntfy

import (
	"context"
	"log/slog"
	"strings"

	"lanbridge/internal/hms"
	"lanbridge/internal/printer"
)

const queueSize = 32

// StateSource is the printer state feed. *printer.Store implements it.
type StateSource interface {
	Subscribe() (<-chan printer.Snapshot, func())
}

// TextFunc resolves the readable text of a printer error code; "" when unknown.
type TextFunc func(kind hms.Kind, ecode, lang string) string

// Detector turns printer snapshots into events. The first full report after (re)connecting only sets
// the baseline, so a restart or reconnect in the middle of a print sends nothing.
type Detector struct {
	// Log receives a warning when events are dropped; nil discards.
	Log  *slog.Logger
	text TextFunc
	// Lang returns the language of the message texts; nil means English.
	Lang  func() string
	armed bool
	prev  string
	seen  map[string]bool
}

// NewDetector builds a detector; text may be nil.
func NewDetector(text TextFunc) *Detector {
	if text == nil {
		text = func(hms.Kind, string, string) string { return "" }
	}
	return &Detector{Log: slog.New(slog.DiscardHandler), text: text, seen: map[string]bool{}}
}

func isActive(gcode string) bool { return gcode == "PREPARE" || gcode == "RUNNING" || gcode == "PAUSE" }

// Handle returns the events caused by snap.
func (d *Detector) Handle(snap printer.Snapshot) []Event {
	if !snap.Connected || !snap.Baseline {
		d.armed = false
		return nil
	}
	pr, _ := snap.State["print"].(map[string]any)
	gcode, _ := pr["gcode_state"].(string)
	msgs := hms.Visible(snap.State, func(k hms.Kind, ecode string) string { return d.resolve(k, ecode) })
	current := make(map[string]bool, len(msgs))
	for _, m := range msgs {
		current[m.Code] = true
	}
	if !d.armed {
		d.armed, d.prev, d.seen = true, gcode, current
		return nil
	}
	job := jobName(pr)
	var out []Event
	if gcode != "" && gcode != d.prev {
		out = append(out, transition(d.prev, gcode, job)...)
		d.prev = gcode
	}
	for _, m := range msgs {
		if !d.seen[m.Code] {
			if ev, ok := hmsEvent(m, isRunout(d.text(m.Kind, m.Code, "en"))); ok {
				out = append(out, ev)
			}
		}
	}
	d.seen = current
	return out
}

func (d *Detector) resolve(k hms.Kind, ecode string) string {
	if d.Lang != nil {
		if l := NormalizeLang(d.Lang()); l != LangEN {
			if t := d.text(k, ecode, l); t != "" {
				return t
			}
		}
	}
	return d.text(k, ecode, LangEN)
}

func transition(prev, cur, job string) []Event {
	switch {
	case !isActive(prev) && isActive(cur):
		return []Event{{Kind: KindPrintStarted, Job: job}}
	case isActive(prev) && cur == "FINISH":
		return []Event{{Kind: KindPrintFinished, Job: job}}
	case isActive(prev) && cur == "FAILED":
		return []Event{{Kind: KindPrintFailed, Job: job}}
	case isActive(prev) && cur == "IDLE":
		return []Event{{Kind: KindPrintFailed, Job: job, Stopped: true}}
	case cur == "PAUSE" && (prev == "RUNNING" || prev == "PREPARE"):
		return []Event{{Kind: KindPrintPaused, Job: job}}
	}
	return nil
}

// hmsEvent classifies a new printer message: fatal and serious are errors, common is a warning.
func hmsEvent(m hms.Message, runout bool) (Event, bool) {
	ev := Event{Code: m.WikiCode, Text: m.Text, Severity: m.Severity}
	switch m.Severity {
	case hms.SeverityFatal, hms.SeveritySerious:
		ev.Kind = KindHMSError
	case hms.SeverityCommon:
		ev.Kind = KindHMSWarning
	default:
		return Event{}, false
	}
	if runout {
		ev.Kind = KindFilamentRunout
	}
	return ev, true
}

// isRunout recognises the English wording of the HMS text package for an empty spool. Without the HMS text package no
// message matches, and a runout then arrives as an ordinary printer error.
func isRunout(text string) bool {
	t := strings.ToLower(text)
	return strings.Contains(t, "run out") || strings.Contains(t, "runout") || strings.Contains(t, "ran out") ||
		strings.Contains(t, "filament is empty") || strings.Contains(t, "filament op") || strings.Contains(t, "filament is op")
}

func jobName(pr map[string]any) string {
	if n, _ := pr["subtask_name"].(string); n != "" {
		return n
	}
	n, _ := pr["gcode_file"].(string)
	return n
}

// Run feeds snapshots into Handle and sends the events from a separate goroutine, so a slow ntfy
// server cannot make the detector miss printer reports. It returns when ctx ends.
func (d *Detector) Run(ctx context.Context, src StateSource, svc interface{ Emit(context.Context, Event) }) {
	updates, cancel := src.Subscribe()
	defer cancel()
	queue := make(chan Event, queueSize)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-queue:
				svc.Emit(ctx, ev)
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case snap, ok := <-updates:
			if !ok {
				return
			}
			for _, ev := range d.Handle(snap) {
				d.enqueue(queue, ev)
			}
		}
	}
}

// enqueue drops the event, with a warning that names no content, when the sender cannot keep up.
func (d *Detector) enqueue(queue chan<- Event, ev Event) {
	select {
	case queue <- ev:
	default:
		d.Log.Warn("ntfy event queue full; event dropped", "event", string(ev.Kind))
	}
}
