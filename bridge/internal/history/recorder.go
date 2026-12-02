package history

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"lanbridge/internal/printer"
)

// StateSource is the printer state feed. *printer.Store implements it.
type StateSource interface {
	Subscribe() (<-chan printer.Snapshot, func())
}

var platePattern = regexp.MustCompile(`plate_(\d{1,3})\.gcode`)

type pending struct {
	file      string
	plate     int
	started   time.Time
	filaments []Filament
}

// Recorder turns printer snapshots into history entries. Like the ntfy detector it only arms on a full report, so a
// bridge restart in the middle of a print records nothing for that print.
type Recorder struct {
	store *Store
	log   *slog.Logger
	newID func() string
	armed bool
	prev  string
	cur   *pending
}

// NewRecorder builds a recorder that writes to store.
func NewRecorder(store *Store, log *slog.Logger) *Recorder {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Recorder{store: store, log: log, newID: randomID}
}

func randomID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails on supported platforms
	return hex.EncodeToString(b)
}

func isActive(g string) bool { return g == "PREPARE" || g == "RUNNING" || g == "PAUSE" }

// Handle processes one snapshot.
func (r *Recorder) Handle(snap printer.Snapshot) {
	if !snap.Connected || !snap.Baseline {
		r.armed = false
		return
	}
	pr, _ := snap.State["print"].(map[string]any)
	gcode, _ := pr["gcode_state"].(string)
	if !r.armed {
		r.armed, r.prev, r.cur = true, gcode, nil
		return
	}
	if gcode == "" {
		return
	}
	at := snap.UpdatedAt
	switch {
	case !isActive(r.prev) && isActive(gcode):
		r.cur = &pending{file: jobName(pr), plate: plateOf(pr), started: at}
	case isActive(r.prev) && !isActive(gcode):
		r.finish(gcode, at)
	}
	if r.cur != nil && isActive(gcode) {
		r.observe(snap.State, pr)
	}
	r.prev = gcode
}

func (r *Recorder) observe(state, pr map[string]any) {
	if r.cur.file == "" {
		r.cur.file = jobName(pr)
	}
	if r.cur.plate == 0 {
		r.cur.plate = plateOf(pr)
	}
	if t, ok := printer.TrayInUse(state); ok && t.Type != "" {
		f := Filament{Type: t.Type, Color: t.Color}
		for _, have := range r.cur.filaments {
			if have == f {
				return
			}
		}
		r.cur.filaments = append(r.cur.filaments, f)
	}
}

func (r *Recorder) finish(gcode string, at time.Time) {
	job := r.cur
	r.cur = nil
	if job == nil {
		return
	}
	result := ResultStopped
	switch gcode {
	case "FINISH":
		result = ResultSuccess
	case "FAILED":
		// LIVE: a manual stop on an H2D may also end in FAILED.
		result = ResultFailed
	}
	if job.filaments == nil {
		job.filaments = []Filament{}
	}
	e := Entry{
		ID: r.newID(), File: job.file, Plate: max(job.plate, 1), StartedAt: job.started, EndedAt: at,
		DurationSec: max(int64(at.Sub(job.started)/time.Second), 0), Result: result, Filaments: job.filaments,
	}
	if err := r.store.Add(e); err != nil {
		r.log.Error("history not saved", "err", err)
	}
}

func jobName(pr map[string]any) string {
	if n, _ := pr["subtask_name"].(string); n != "" {
		return CleanName(n)
	}
	n, _ := pr["gcode_file"].(string)
	return CleanName(n)
}

// MaxNameRunes caps a stored job name.
const MaxNameRunes = 128

// CleanName drops control characters and caps the name at MaxNameRunes runes. Job names come from the printer
// report and end up in lists and thumbnail file names.
func CleanName(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if unicode.IsControl(r) || r == utf8.RuneError {
			continue
		}
		if n == MaxNameRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// plateOf reads the plate number from gcode_file (".../plate_2.gcode"); 0 when unknown.
func plateOf(pr map[string]any) int {
	g, _ := pr["gcode_file"].(string)
	if m := platePattern.FindStringSubmatch(g); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// Run feeds snapshots into Handle until ctx ends.
func (r *Recorder) Run(ctx context.Context, src StateSource) {
	updates, cancel := src.Subscribe()
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case snap, ok := <-updates:
			if !ok {
				return
			}
			r.Handle(snap)
		}
	}
}
