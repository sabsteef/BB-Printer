package ntfy

import (
	"fmt"
	"strings"
	"time"

	"lanbridge/internal/hms"
)

// Kind names an event; the values are the keys of Events in the settings API.
type Kind string

const (
	KindPrintStarted   Kind = "print_started"
	KindPrintFinished  Kind = "print_finished"
	KindPrintFailed    Kind = "print_failed"
	KindPrintPaused    Kind = "print_paused"
	KindHMSError       Kind = "hms_error"
	KindHMSWarning     Kind = "hms_warning"
	KindFilamentRunout Kind = "filament_runout"
	KindNewDevice      Kind = "new_device"
	KindLockout        Kind = "lockout"
)

const (
	maxJobRunes  = 64
	maxTextRunes = 200

	prioImportant = 4
	prioCritical  = 5
)

// Event is something worth telling the user. It never carries secrets or addresses.
type Event struct {
	Kind Kind
	// Job is the print job name (print events) or the device name (new_device).
	Job string
	// Code and Text describe an HMS or print error.
	Code     string
	Text     string
	Severity hms.Severity
	// Stopped marks a print that ended without the printer reporting a failure.
	Stopped   bool
	LockedFor time.Duration
	// Subject separates otherwise equal events for deduplication, e.g. the login name of a lockout.
	Subject string
}

func (e Event) isPrintEvent() bool {
	switch e.Kind {
	case KindPrintStarted, KindPrintFinished, KindPrintFailed, KindPrintPaused:
		return true
	}
	return false
}

// dedupeKey identifies "the same event" for the cooldown.
func (e Event) dedupeKey() string {
	return strings.Join([]string{string(e.Kind), e.Code, e.Job, e.Subject}, "|")
}

// Languages of the message texts.
const (
	LangEN = "en"
	LangNL = "nl"
)

// NormalizeLang maps a stored or requested language to a supported one; anything unknown is English.
func NormalizeLang(l string) string {
	if strings.EqualFold(strings.TrimSpace(l), LangNL) {
		return LangNL
	}
	return LangEN
}

// texts are the message strings of one language.
type texts struct {
	started, finished, failed, stopped, paused string
	hmsError, hmsWarning, runout               string
	newDevice, deviceLabel, newDeviceBody      string
	lockout, lockoutBody, lockoutFor           string // lockoutFor takes the minutes
	code, test, testBody                       string
}

var messageTexts = map[string]texts{
	LangNL: {
		started: "Print gestart", finished: "Print klaar", failed: "Print mislukt", stopped: "Print gestopt", paused: "Print gepauzeerd",
		hmsError: "Printerfout", hmsWarning: "Printerwaarschuwing", runout: "Filament op",
		newDevice: "Nieuw apparaat gekoppeld", deviceLabel: "Apparaat: ", newDeviceBody: "Een nieuw apparaat heeft ingelogd.",
		lockout: "Inloggen vergrendeld", lockoutBody: "Te veel mislukte inlogpogingen.",
		lockoutFor: "Te veel mislukte inlogpogingen. Vergrendeld voor %d min.",
		code:       "Code ", test: "Testmelding", testBody: "BB-Printer kan meldingen sturen.",
	},
	LangEN: {
		started: "Print started", finished: "Print finished", failed: "Print failed", stopped: "Print stopped", paused: "Print paused",
		hmsError: "Printer error", hmsWarning: "Printer warning", runout: "Filament ran out",
		newDevice: "New device paired", deviceLabel: "Device: ", newDeviceBody: "A new device has signed in.",
		lockout: "Sign-in locked", lockoutBody: "Too many failed sign-in attempts.",
		lockoutFor: "Too many failed sign-in attempts. Locked for %d min.",
		code:       "Code ", test: "Test notification", testBody: "BB-Printer can send notifications.",
	},
}

// build turns an event into a message in lang ("nl" or "en"). def is the priority of ordinary events.
func (e Event) build(def int, lang string) Message {
	t := messageTexts[NormalizeLang(lang)]
	job := truncate(e.Job, maxJobRunes)
	m := Message{Priority: def, Click: "printbridge://printer", Body: job}
	switch e.Kind {
	case KindPrintStarted:
		m.Title, m.Tags = t.started, []string{"arrow_forward"}
	case KindPrintFinished:
		m.Title, m.Tags = t.finished, []string{"white_check_mark"}
	case KindPrintFailed:
		m.Title, m.Tags, m.Priority = t.failed, []string{"x"}, prioImportant
		if e.Stopped {
			m.Title = t.stopped
		}
	case KindPrintPaused:
		m.Title, m.Tags = t.paused, []string{"pause_button"}
	case KindHMSError:
		m.Title, m.Tags, m.Click, m.Priority = t.hmsError, []string{"rotating_light"}, "printbridge://alerts", prioImportant
		if e.Severity == hms.SeverityFatal {
			m.Priority = prioCritical
		}
		m.Body = codeText(e, t)
	case KindHMSWarning:
		m.Title, m.Tags, m.Click = t.hmsWarning, []string{"warning"}, "printbridge://alerts"
		m.Body = codeText(e, t)
	case KindFilamentRunout:
		m.Title, m.Tags, m.Priority = t.runout, []string{"warning"}, prioImportant
		m.Body = codeText(e, t)
	case KindNewDevice:
		m.Title, m.Tags, m.Click, m.Priority = t.newDevice, []string{"iphone", "lock"}, "printbridge://settings", prioImportant
		m.Body = t.deviceLabel + job
		if job == "" {
			m.Body = t.newDeviceBody
		}
	case KindLockout:
		m.Title, m.Tags, m.Click, m.Priority = t.lockout, []string{"lock"}, "printbridge://settings", prioCritical
		m.Body = t.lockoutBody
		if mins := int(e.LockedFor.Round(time.Minute) / time.Minute); mins > 0 {
			m.Body = fmt.Sprintf(t.lockoutFor, mins)
		}
	}
	return m
}

func codeText(e Event, t texts) string {
	text := truncate(e.Text, maxTextRunes)
	switch {
	case text == "" && e.Code != "":
		return t.code + e.Code
	case e.Code != "":
		return text + " (" + e.Code + ")"
	}
	return text
}

// testMessage is the message of the test route.
func testMessage(def int, lang string) Message {
	t := messageTexts[NormalizeLang(lang)]
	return Message{Title: t.test, Body: t.testBody, Priority: def,
		Tags: []string{"bell"}, Click: "printbridge://settings"}
}

// truncate cuts s to n runes after dropping control characters.
func truncate(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(clean(s), "\n", " "))
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
