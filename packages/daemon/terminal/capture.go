package terminal

import (
	"encoding/binary"
	"unicode/utf8"
	"unsafe"

	"github.com/charmbracelet/x/ansi/parser"
)

const (
	swarOnes = 0x0101010101010101
	swarHigh = 0x8080808080808080
	swarESC  = 0x1b1b1b1b1b1b1b1b
	swarCR   = 0x0d0d0d0d0d0d0d0d
	swarBS   = 0x0808080808080808
)

// scanCleanASCII advances i past bytes that are < 0x80 and not ESC, CR, or BS using 8-byte SWAR checks.
func scanCleanASCII(s string, i int) int {
	b := unsafe.Slice(unsafe.StringData(s), len(s))
	for i+8 <= len(b) {
		w := binary.LittleEndian.Uint64(b[i : i+8])
		x1 := w ^ swarESC
		x2 := w ^ swarCR
		x3 := w ^ swarBS
		mask := (w & swarHigh) |
			((x1 - swarOnes) &^ x1 & swarHigh) |
			((x2 - swarOnes) &^ x2 & swarHigh) |
			((x3 - swarOnes) &^ x3 & swarHigh)
		if mask != 0 {
			break
		}
		i += 8
	}
	for i < len(b) {
		c := b[i]
		if c >= 0x80 || c == 0x1b || c == '\r' || c == '\b' {
			break
		}
		i++
	}
	return i
}

// stripANSI removes terminal escape sequences (7-bit and 8-bit C1 forms, via a VT parser state machine) and the carriage returns and backspaces raw output carries.
func stripANSI(s string) string {
	// Fast scan: if s contains no ESC, CR, BS, or C1/non-UTF-8 high bytes, return s unchanged with zero allocations.
	i := 0
	for i < len(s) {
		i = scanCleanASCII(s, i)
		if i >= len(s) {
			return s
		}
		b := s[i]
		if b >= 0xc2 && b <= 0xf4 {
			rw := utf8LeadLen(b)
			if i+rw <= len(s) && validUTF8Cont(s[i+1:i+rw]) {
				i += rw
				continue
			}
		}
		break
	}
	if i == len(s) {
		return s
	}

	out := make([]byte, 0, len(s))
	out = append(out, s[:i]...)

	var (
		ri     int
		rw     int
		pstate = parser.GroundState
	)

	for i < len(s) {
		if pstate == parser.GroundState {
			// Bulk-copy contiguous plain ASCII runs directly using 8-byte SWAR scan.
			start := i
			i = scanCleanASCII(s, i)
			if i > start {
				out = append(out, s[start:i]...)
				if i >= len(s) {
					break
				}
			}

			b := s[i]
			switch b {
			case '\r':
				i++
				continue
			case '\b':
				if len(out) > 0 {
					_, sz := utf8.DecodeLastRune(out)
					out = out[:len(out)-sz]
				}
				i++
				continue
			case 0x1b:
				if i+1 < len(s) {
					next := s[i+1]
					if next == '[' {
						// Fast-skip standard CSI sequences: ESC [ <0x30-0x3f>* <0x20-0x2f>* <0x40-0x7e>
						j := i + 2
						for j < len(s) && s[j] >= 0x30 && s[j] <= 0x3f {
							j++
						}
						for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
							j++
						}
						if j < len(s) && s[j] >= 0x40 && s[j] <= 0x7e {
							i = j + 1
							continue
						}
					} else if next == ']' {
						// Fast-skip standard OSC sequences terminated by BEL (0x07) or ST (ESC \).
						j := i + 2
						fastOK := true
						for j < len(s) {
							c := s[j]
							if c == 0x07 {
								i = j + 1
								fastOK = true
								break
							}
							if c == 0x1b {
								if j+1 < len(s) && s[j+1] == '\\' {
									i = j + 2
									fastOK = true
									break
								}
								fastOK = false
								break
							}
							if c == 0x18 || c == 0x1a || (c >= 0x80 && c <= 0x9f) {
								fastOK = false
								break
							}
							j++
						}
						if fastOK && j < len(s) {
							continue
						}
					}
				}
			}
		}

		b := s[i]
		i++

		if pstate == parser.Utf8State {
			out = append(out, b)
			ri++
			if ri < rw {
				continue
			}
			pstate = parser.GroundState
			ri = 0
			rw = 0
			continue
		}

		state, action := parser.Table.Transition(pstate, b)
		switch action {
		case parser.CollectAction:
			if state == parser.Utf8State {
				rw = utf8LeadLen(b)
				out = append(out, b)
				ri++
			}
		case parser.PrintAction, parser.ExecuteAction:
			switch b {
			case '\r':
			case '\b':
				if len(out) > 0 {
					_, sz := utf8.DecodeLastRune(out)
					out = out[:len(out)-sz]
				}
			default:
				out = append(out, b)
			}
		}
		if pstate != parser.Utf8State {
			pstate = state
		}
	}

	return string(out)
}

func utf8LeadLen(b byte) int {
	if b <= 0x7f {
		return 1
	}
	if b >= 0xc0 && b <= 0xdf {
		return 2
	}
	if b >= 0xe0 && b <= 0xef {
		return 3
	}
	if b >= 0xf0 && b <= 0xf7 {
		return 4
	}
	return -1
}

func validUTF8Cont(cont string) bool {
	for i := 0; i < len(cont); i++ {
		if cont[i]&0xc0 != 0x80 {
			return false
		}
	}
	return true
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
