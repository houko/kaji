package terminal

import (
	"bytes"
	"encoding/binary"
	"strings"
	"sync"
	"unicode"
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

// scanCleanASCIIBytes advances i past bytes that are < 0x80 and not ESC, CR, or BS using 8-byte SWAR checks.
func scanCleanASCIIBytes(b []byte, i int) int {
	n := len(b)
	for i+32 <= n {
		_ = b[i+31]
		w0 := binary.LittleEndian.Uint64(b[i : i+8])
		x10 := w0 ^ swarESC
		x20 := w0 ^ swarCR
		x30 := w0 ^ swarBS
		m0 := (w0 & swarHigh) |
			((x10 - swarOnes) &^ x10 & swarHigh) |
			((x20 - swarOnes) &^ x20 & swarHigh) |
			((x30 - swarOnes) &^ x30 & swarHigh)

		w1 := binary.LittleEndian.Uint64(b[i+8 : i+16])
		x11 := w1 ^ swarESC
		x21 := w1 ^ swarCR
		x31 := w1 ^ swarBS
		m1 := (w1 & swarHigh) |
			((x11 - swarOnes) &^ x11 & swarHigh) |
			((x21 - swarOnes) &^ x21 & swarHigh) |
			((x31 - swarOnes) &^ x31 & swarHigh)

		w2 := binary.LittleEndian.Uint64(b[i+16 : i+24])
		x12 := w2 ^ swarESC
		x22 := w2 ^ swarCR
		x32 := w2 ^ swarBS
		m2 := (w2 & swarHigh) |
			((x12 - swarOnes) &^ x12 & swarHigh) |
			((x22 - swarOnes) &^ x22 & swarHigh) |
			((x32 - swarOnes) &^ x32 & swarHigh)

		w3 := binary.LittleEndian.Uint64(b[i+24 : i+32])
		x13 := w3 ^ swarESC
		x23 := w3 ^ swarCR
		x33 := w3 ^ swarBS
		m3 := (w3 & swarHigh) |
			((x13 - swarOnes) &^ x13 & swarHigh) |
			((x23 - swarOnes) &^ x23 & swarHigh) |
			((x33 - swarOnes) &^ x33 & swarHigh)

		if (m0 | m1 | m2 | m3) != 0 {
			break
		}
		i += 32
	}
	for i+8 <= n {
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
	for i < n {
		c := b[i]
		if c >= 0x80 || c == 0x1b || c == '\r' || c == '\b' {
			break
		}
		i++
	}
	return i
}

const (
	swarBEL = 0x0707070707070707
	swarCAN = 0x1818181818181818
	swarSUB = 0x1a1a1a1a1a1a1a1a
)

// scanOSCBodyBytes advances j past bytes that cannot end or abort an OSC sequence (not BEL, ESC, CAN, SUB, or >=0x80).
func scanOSCBodyBytes(s []byte, j int) int {
	n := len(s)
	for j+8 <= n {
		w := binary.LittleEndian.Uint64(s[j : j+8])
		x1 := w ^ swarBEL
		x2 := w ^ swarESC
		x3 := w ^ swarCAN
		x4 := w ^ swarSUB
		mask := (w & swarHigh) |
			((x1 - swarOnes) &^ x1 & swarHigh) |
			((x2 - swarOnes) &^ x2 & swarHigh) |
			((x3 - swarOnes) &^ x3 & swarHigh) |
			((x4 - swarOnes) &^ x4 & swarHigh)
		if mask != 0 {
			break
		}
		j += 8
	}
	return j
}

// scanCleanASCII advances i past bytes that are < 0x80 and not ESC, CR, or BS using 8-byte SWAR checks.
func scanCleanASCII(s string, i int) int {
	return scanCleanASCIIBytes(unsafe.Slice(unsafe.StringData(s), len(s)), i)
}

// stripANSI removes terminal escape sequences (7-bit and 8-bit C1 forms, via a VT parser state machine) and the carriage returns and backspaces raw output carries.
func stripANSI(s string) string {
	b := unsafe.Slice(unsafe.StringData(s), len(s))
	i := scanCleanPrefix(b)
	if i == len(b) {
		return s
	}

	out := make([]byte, 0, len(s))
	out = append(out, b[:i]...)
	out = stripANSIFrom(b, i, out)
	if len(out) == 0 {
		return ""
	}
	if cap(out) > len(out)*2 && cap(out) > 4096 {
		return string(out)
	}
	return unsafe.String(unsafe.SliceData(out), len(out))
}

func scanCleanPrefix(b []byte) int {
	i := 0
	for i < len(b) {
		i = scanCleanASCIIBytes(b, i)
		if i >= len(b) {
			return i
		}
		c := b[i]
		if c >= 0xc2 && c <= 0xf4 {
			rw := utf8LeadLen(c)
			if i+rw <= len(b) && validUTF8ContBytes(b[i+1:i+rw]) {
				i += rw
				continue
			}
		}
		break
	}
	return i
}

// stripANSIBytes appends the ANSI-stripped version of src into dst[:0], returning either src (when clean) or dst.
func stripANSIBytes(src, dst []byte) []byte {
	i := scanCleanPrefix(src)
	if i == len(src) {
		return src
	}
	out := append(dst[:0], src[:i]...)
	return stripANSIFrom(src, i, out)
}

func stripANSIFrom(s []byte, i int, out []byte) []byte {
	var (
		ri     int
		rw     int
		pstate = parser.GroundState
	)

	for i < len(s) {
		if pstate == parser.GroundState {
			// Bulk-copy contiguous plain ASCII runs directly using 8-byte SWAR scan.
			start := i
			i = scanCleanASCIIBytes(s, i)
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
							j = scanOSCBodyBytes(s, j)
							if j >= len(s) {
								break
							}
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

	return out
}

func validUTF8ContBytes(cont []byte) bool {
	for i := 0; i < len(cont); i++ {
		if cont[i]&0xc0 != 0x80 {
			return false
		}
	}
	return true
}

var captureScratchPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, maxScrollbackBytes)
		return &b
	},
}

func getCaptureScratch(need int) (*[]byte, []byte) {
	bp := captureScratchPool.Get().(*[]byte)
	buf := *bp
	if cap(buf) < need {
		buf = make([]byte, need)
	} else {
		buf = buf[:need]
	}
	return bp, buf
}

func putCaptureScratch(bp *[]byte, buf []byte) {
	if cap(buf) <= maxScrollbackBytes {
		*bp = buf[:0]
		captureScratchPool.Put(bp)
	} else if cap(*bp) <= maxScrollbackBytes {
		*bp = (*bp)[:0]
		captureScratchPool.Put(bp)
	}
}

func trimRightSpaceCR(b []byte) []byte {
	end := len(b)
	for end > 0 && (b[end-1] == ' ' || b[end-1] == '\r') {
		end--
	}
	return b[:end]
}

func isBlankUTF8(b []byte) bool {
	for i := 0; i < len(b); {
		c := b[i]
		if c < utf8.RuneSelf {
			if c != ' ' && c != '\t' && c != '\n' && c != '\v' && c != '\f' && c != '\r' {
				return false
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRune(b[i:])
		if !unicode.IsSpace(r) {
			return false
		}
		i += sz
	}
	return true
}

var captureNL = []byte{'\n'}

// captureRawLines strips ANSI (unless keepANSI), drops trailing blank lines, and extracts only
// the [start..end] line slice into a single output string without splitting all lines into []string.
func captureRawLines(raw []byte, keepANSI bool, start, end *int) (output string, selected []string, totalLines int) {
	var data []byte
	var stripBP *[]byte
	var stripBuf []byte
	if !keepANSI {
		stripBP, stripBuf = getCaptureScratch(len(raw))
		defer func() { putCaptureScratch(stripBP, stripBuf) }()
		data = stripANSIBytes(raw, stripBuf)
	} else {
		data = raw
	}

	// Trim trailing blank lines (matching splitTerminalLines semantics).
	endPos := len(data)
	for {
		nl := bytes.LastIndexByte(data[:endPos], '\n')
		line := trimRightSpaceCR(data[nl+1 : endPos])
		blank := len(line) == 0
		if !blank {
			if keepANSI {
				blank = strings.TrimSpace(stripANSI(unsafe.String(unsafe.SliceData(line), len(line)))) == ""
			} else {
				blank = isBlankUTF8(line)
			}
		}
		if !blank {
			break
		}
		if nl < 0 {
			return "", []string{}, 0
		}
		endPos = nl
	}
	data = data[:endPos]

	totalLines = bytes.Count(data, captureNL) + 1
	from := captureLineIndex(start, totalLines, true)
	to := captureLineIndex(end, totalLines, false)
	if from > to {
		return "", []string{}, totalLines
	}

	// Locate byte range covering lines [from..to] by scanning from the nearer end.
	var rangeStart, rangeEnd int
	if from <= totalLines-1-to {
		pos := 0
		for lineIdx := 0; lineIdx < from; lineIdx++ {
			nl := bytes.IndexByte(data[pos:], '\n')
			pos += nl + 1
		}
		rangeStart = pos
		endScan := pos
		for lineIdx := from; lineIdx < to; lineIdx++ {
			nl := bytes.IndexByte(data[endScan:], '\n')
			endScan += nl + 1
		}
		if nl := bytes.IndexByte(data[endScan:], '\n'); nl >= 0 {
			rangeEnd = endScan + nl
		} else {
			rangeEnd = len(data)
		}
	} else {
		pos := len(data)
		for lineIdx := totalLines - 1; lineIdx > to; lineIdx-- {
			nl := bytes.LastIndexByte(data[:pos], '\n')
			pos = nl
		}
		rangeEnd = pos
		startScan := pos
		for lineIdx := to; lineIdx > from; lineIdx-- {
			nl := bytes.LastIndexByte(data[:startScan], '\n')
			startScan = nl
		}
		if nl := bytes.LastIndexByte(data[:startScan], '\n'); nl >= 0 {
			rangeStart = nl + 1
		} else {
			rangeStart = 0
		}
	}

	sub := data[rangeStart:rangeEnd]
	count := to - from + 1

	// Build a single combined output buffer and slice selected lines directly into it.
	outBuf := make([]byte, 0, len(sub))
	selected = make([]string, count)
	var spanStack [64][2]int
	spans := spanStack[:0]
	if count > len(spanStack) {
		spans = make([][2]int, 0, count)
	}

	rest := sub
	for k := range count {
		var line []byte
		if nl := bytes.IndexByte(rest, '\n'); nl >= 0 {
			line, rest = rest[:nl], rest[nl+1:]
		} else {
			line, rest = rest, nil
		}
		line = trimRightSpaceCR(line)
		if k > 0 {
			outBuf = append(outBuf, '\n')
		}
		sOff := len(outBuf)
		outBuf = append(outBuf, line...)
		spans = append(spans, [2]int{sOff, len(outBuf)})
	}

	if len(outBuf) > 0 {
		output = unsafe.String(unsafe.SliceData(outBuf), len(outBuf))
		for k, sp := range spans {
			selected[k] = output[sp[0]:sp[1]]
		}
	}
	return output, selected, totalLines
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
