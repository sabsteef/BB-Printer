// Package hms turns the printer's error codes into readable messages using Bambu's
// public HMS text package, which is downloaded at runtime and cached in the data dir.
package hms

import (
	"fmt"
	"strings"
)

type Kind string

const (
	KindHMS        Kind = "hms"
	KindPrintError Kind = "print_error"
)

// Severity comes from the upper 16 bits of an HMS code.
type Severity string

const (
	SeverityFatal   Severity = "fatal"
	SeveritySerious Severity = "serious"
	SeverityCommon  Severity = "common"
	SeverityInfo    Severity = "info"
	SeverityUnknown Severity = "unknown"
)

// Message is one active problem reported by the printer.
type Message struct {
	Kind     Kind     `json:"kind"`
	Code     string   `json:"code"`     // ecode as used in the text package, e.g. 0500030000020070
	WikiCode string   `json:"wikiCode"` // dashed form used by Bambu's wiki, e.g. 0500_0300_0002_0070
	Severity Severity `json:"severity"`
	Text     string   `json:"text,omitempty"`
}

// HMSCode formats an HMS entry's attr and code as the 16-hex-digit ecode.
func HMSCode(attr, code int64) string {
	return fmt.Sprintf("%08X%08X", uint32(attr), uint32(code))
}

// ErrorCode formats print_error as the 8-hex-digit ecode.
func ErrorCode(printError int64) string {
	return fmt.Sprintf("%08X", uint32(printError))
}

// WikiCode splits an ecode into 4-digit groups joined by underscores.
func WikiCode(ecode string) string {
	groups := make([]string, 0, len(ecode)/4)
	for i := 0; i+4 <= len(ecode); i += 4 {
		groups = append(groups, ecode[i:i+4])
	}
	return strings.Join(groups, "_")
}

func severityOf(code int64) Severity {
	switch (uint32(code) >> 16) & 0xFFFF {
	case 1:
		return SeverityFatal
	case 2:
		return SeveritySerious
	case 3:
		return SeverityCommon
	case 4:
		return SeverityInfo
	default:
		return SeverityUnknown
	}
}

// Lookup resolves texts for a printer model; it returns "" when unknown.
type Lookup func(kind Kind, ecode string) string

// FromReport extracts the active messages from the merged printer report.
func FromReport(state map[string]any, lookup Lookup) []Message {
	print, _ := state["print"].(map[string]any)
	var out []Message
	if list, ok := print["hms"].([]any); ok {
		for _, item := range list {
			entry, _ := item.(map[string]any)
			attr, okA := number(entry["attr"])
			code, okC := number(entry["code"])
			if !okA || !okC {
				continue
			}
			ecode := HMSCode(attr, code)
			out = append(out, Message{Kind: KindHMS, Code: ecode, WikiCode: WikiCode(ecode),
				Severity: severityOf(code), Text: lookup(KindHMS, ecode)})
		}
	}
	if pe, ok := number(print["print_error"]); ok && pe != 0 {
		ecode := ErrorCode(pe)
		out = append(out, Message{Kind: KindPrintError, Code: ecode, WikiCode: WikiCode(ecode),
			Severity: SeveritySerious, Text: lookup(KindPrintError, ecode)})
	}
	return out
}

func number(v any) (int64, bool) {
	f, ok := v.(float64)
	return int64(f), ok
}
