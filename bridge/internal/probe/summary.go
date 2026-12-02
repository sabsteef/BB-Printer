// Package probe runs read-only connectivity checks against a printer.
package probe

import (
	"bufio"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

var interestingKeyParts = []string{"security", "liveview", "ipcam", "rtsp", "cap", "lan", "sdcard", "storage", "state", "version", "percent", "layer"}

// sensitiveWords are matched against whole "_"-separated words, so "gcode_state" is not redacted.
var sensitiveWords = map[string]bool{
	"pass": true, "passwd": true, "password": true, "code": true, "token": true,
	"key": true, "cert": true, "sign": true, "secret": true,
}

func isSensitive(name string) bool {
	for _, word := range strings.Split(name, "_") {
		if sensitiveWords[word] {
			return true
		}
	}
	return false
}

// Interesting returns "path = value" lines for keys relevant to the open protocol questions,
// with sensitive values redacted and long values truncated.
func Interesting(state map[string]any) []string {
	var out []string
	walk("", state, func(path string, v any) {
		lowerPath := strings.ToLower(path)
		name := lowerPath[strings.LastIndex(lowerPath, ".")+1:]
		if !containsAny(lowerPath, interestingKeyParts) {
			return
		}
		value := fmt.Sprint(v)
		if isSensitive(name) {
			value = "<redacted>"
		}
		if len(value) > 80 {
			value = value[:77] + "..."
		}
		out = append(out, safe(path)+" = "+safe(value))
	})
	sort.Strings(out)
	return out
}

// safe makes printer-provided text harmless on a terminal: text that is plain printable stays as is, anything
// holding control characters, escape sequences or invalid UTF-8 is printed as a Go-quoted string.
func safe(s string) string {
	q := strconv.Quote(s)
	if q[1:len(q)-1] == s {
		return s
	}
	return q
}

func walk(prefix string, v any, visit func(string, any)) {
	m, ok := v.(map[string]any)
	if !ok {
		visit(prefix, v)
		return
	}
	for k, child := range m {
		path := k
		if prefix != "" {
			path = prefix + "." + k
		}
		walk(path, child, visit)
	}
}

func containsAny(s string, parts []string) bool {
	for _, p := range parts {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

// ParseRTSPStatus extracts the status code from an RTSP status line like "RTSP/1.0 200 OK".
func ParseRTSPStatus(line string) (int, error) {
	var version string
	var code int
	if _, err := fmt.Sscanf(strings.TrimSpace(line), "%s %d", &version, &code); err != nil || !strings.HasPrefix(version, "RTSP/") {
		return 0, fmt.Errorf("not an RTSP status line: %q", truncate(line, 40))
	}
	return code, nil
}

func readStatusLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("read status: %w", err)
	}
	return line, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
