package terminal

import (
	"regexp"
	"strings"
)

// ansiPattern matches CSI, OSC, DCS/SOS/PM/APC strings and two-byte escapes, as strip-ansi does.
var ansiPattern = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[P^_X][^\x1b]*\x1b\\|\x1b[@-Z\\-_]|\x9b[0-?]*[ -/]*[@-~]`)

// stripANSI removes terminal escape sequences and the carriage returns and backspaces raw output carries.
func stripANSI(s string) string {
	s = ansiPattern.ReplaceAllString(s, "")
	if !strings.ContainsAny(s, "\r\b") {
		return s
	}
	out := make([]rune, 0, len(s))
	for _, r := range s {
		switch r {
		case '\r':
		case '\b':
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, r)
		}
	}
	return string(out)
}

// captureLineIndex resolves a capture bound as Paseo's resolveCaptureLineIndex: nil is the first or last line, negative counts from the end, and out-of-range values clamp.
func captureLineIndex(n *int, total int, isStart bool) int {
	if total == 0 {
		if isStart {
			return 0
		}
		return -1
	}
	if n == nil {
		if isStart {
			return 0
		}
		return total - 1
	}
	idx := *n
	if idx < 0 {
		idx = total + idx
	}
	return min(max(idx, 0), total-1)
}

// selectCaptureLines returns lines[start..end] (inclusive) with Paseo's capture bounds.
func selectCaptureLines(lines []string, start, end *int) []string {
	total := len(lines)
	from := captureLineIndex(start, total, true)
	to := captureLineIndex(end, total, false)
	if total == 0 || from > to {
		return []string{}
	}
	return append([]string(nil), lines[from:to+1]...)
}
