package terminal

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"strings"
	"unicode"
)

const (
	oscSwarOnes = 0x0101010101010101
	oscSwarHigh = 0x8080808080808080
	oscSwarBEL  = 0x0707070707070707
	oscSwarESC  = 0x1b1b1b1b1b1b1b1b
)

// scanOSCTerminator returns the index >= i of the first BEL (0x07) or ESC (0x1b) in p, or len(p).
func scanOSCTerminator(p []byte, i int) int {
	n := len(p)
	for i+8 <= n {
		w := binary.LittleEndian.Uint64(p[i : i+8])
		x1 := w ^ oscSwarBEL
		x2 := w ^ oscSwarESC
		mask := (((x1 - oscSwarOnes) &^ x1) | ((x2 - oscSwarOnes) &^ x2)) & oscSwarHigh
		if mask != 0 {
			return i + (bits.TrailingZeros64(mask) >> 3)
		}
		i += 8
	}
	for i < n && p[i] != 0x07 && p[i] != 0x1b {
		i++
	}
	return i
}

// maxOSCPayload bounds the OSC payload the scanner collects; longer ones (clipboard writes, images) are skipped.
const maxOSCPayload = 4096

// oscScanner picks the OSC sequences Kaji's shell integration emits out of PTY output that arrives in arbitrary chunks: titles (OSC 0 and 2) and VS Code command markers (OSC 633 A, B, C, D).
type oscScanner struct {
	state    int
	buf      []byte
	bufArr   [128]byte
	overflow bool

	lastTitleRaw       []byte
	lastTitleSanitized string
	hasLastTitle       bool

	onTitle   func(title string)
	onCommand func(marker byte, exitCode *int)
}

// oscCommonExitCodes avoids heap-allocating *int for common shell exit codes 0..255.
var oscCommonExitCodes = func() [256]int {
	var a [256]int
	for i := range a {
		a[i] = i
	}
	return a
}()

const (
	oscGround = iota
	oscEscape
	oscString
	oscStringEscape
)

func (s *oscScanner) write(p []byte) {
	i := 0
	for i < len(p) {
		switch s.state {
		case oscGround:
			// Scan for ']' using SIMD bytes.IndexByte instead of bytes.Index("\x1b]"):
			// in ANSI-heavy terminal output ESC appears on almost every CSI sequence (\x1b[),
			// whereas ']' is far rarer, avoiding false stops on every color code.
			found := false
			scan := i + 1
			for scan < len(p) {
				off := bytes.IndexByte(p[scan:], ']')
				if off < 0 {
					break
				}
				pos := scan + off
				if p[pos-1] == 0x1b {
					next := pos + 1
					// Fast-skip common ignored OSC sequences (such as OSC 8 hyperlinks) inline
					// without transitioning through the outer state switch twice per hyperlink.
					if next < len(p) {
						c0 := p[next]
						if c0 != '0' && c0 != '2' && c0 != '6' {
							t := scanOSCTerminator(p, next+1)
							if t < len(p) {
								if p[t] == 0x07 {
									scan = t + 2
									i = t + 1
									continue
								}
								// p[t] == 0x1b
								if t+1 < len(p) {
									if p[t+1] == '\\' {
										scan = t + 3
										i = t + 2
										continue
									}
									if p[t+1] == ']' {
										// Back-to-back ESC ] starts a new OSC immediately.
										pos = t + 1
										next = pos + 1
									} else {
										scan = t + 3
										i = t + 2
										continue
									}
								} else {
									s.state = oscStringEscape
									s.overflow = true
									return
								}
							} else {
								s.state = oscString
								s.overflow = true
								return
							}
						} else {
							// Inline fast path for complete handled OSC sequences (0, 2, 633) within the current chunk:
							// avoids copying into s.buf and transitioning through the outer state switch.
							t := scanOSCTerminator(p, next+1)
							if t < len(p) {
								if p[t] == 0x07 {
									if t-next <= maxOSCPayload {
										s.dispatchSlice(p[next:t])
									}
									scan = t + 2
									i = t + 1
									continue
								}
								// p[t] == 0x1b
								if t+1 < len(p) && p[t+1] == '\\' {
									if t-next <= maxOSCPayload {
										s.dispatchSlice(p[next:t])
									}
									scan = t + 3
									i = t + 2
									continue
								}
							}
						}
					}
					s.state = oscString
					if s.buf == nil {
						s.buf = s.bufArr[:0]
					} else {
						s.buf = s.buf[:0]
					}
					s.overflow = false
					i = next
					found = true
					break
				}
				scan = pos + 1
			}
			if !found {
				if p[len(p)-1] == 0x1b {
					s.state = oscEscape
				}
				return
			}
		case oscEscape:
			b := p[i]
			i++
			switch b {
			case ']':
				s.state = oscString
				if s.buf == nil {
					s.buf = s.bufArr[:0]
				} else {
					s.buf = s.buf[:0]
				}
				s.overflow = false
			case 0x1b:
			default:
				s.state = oscGround
			}
		case oscString:
			// Fast-skip OSC codes we never handle (e.g. OSC 8 hyperlinks, OSC 52 clipboard) without buffering.
			if len(s.buf) == 0 && !s.overflow {
				c0 := p[i]
				if c0 != '0' && c0 != '2' && c0 != '6' {
					s.overflow = true
				}
			}
			start := i
			i = scanOSCTerminator(p, i)
			if i > start && !s.overflow {
				seg := p[start:i]
				rem := maxOSCPayload - len(s.buf)
				if len(seg) <= rem {
					s.buf = append(s.buf, seg...)
				} else {
					s.buf = append(s.buf, seg[:rem]...)
					s.overflow = true
				}
			}
			if i < len(p) {
				if p[i] == 0x07 {
					if !s.overflow {
						s.dispatch()
					}
					s.state = oscGround
				} else {
					s.state = oscStringEscape
				}
				i++
			}
		case oscStringEscape:
			b := p[i]
			i++
			switch b {
			case '\\':
				if !s.overflow {
					s.dispatch()
				}
				s.state = oscGround
			case ']':
				s.state = oscString
				s.buf = s.buf[:0]
				s.overflow = false
			default:
				s.state = oscGround
			}
		}
	}
}

func (s *oscScanner) dispatch() {
	if s.overflow || len(s.buf) == 0 {
		return
	}
	s.dispatchSlice(s.buf)
}

func (s *oscScanner) dispatchSlice(buf []byte) {
	if len(buf) == 0 {
		return
	}
	c0 := buf[0]
	if (c0 == '0' || c0 == '2') && (len(buf) == 1 || buf[1] == ';') {
		if s.onTitle == nil {
			return
		}
		var data []byte
		if len(buf) > 1 {
			data = buf[2:]
		}
		if s.hasLastTitle && bytes.Equal(data, s.lastTitleRaw) {
			s.onTitle(s.lastTitleSanitized)
			return
		}
		sanitized := sanitizeTitle(string(data))
		s.lastTitleRaw = append(s.lastTitleRaw[:0], data...)
		s.lastTitleSanitized = sanitized
		s.hasLastTitle = true
		s.onTitle(sanitized)
		return
	}
	if c0 == '6' && len(buf) >= 5 && buf[1] == '3' && buf[2] == '3' && buf[3] == ';' && s.onCommand != nil {
		data := buf[4:]
		switch data[0] {
		case 'A', 'B', 'C':
			if len(data) == 1 {
				s.onCommand(data[0], nil)
			}
		case 'D':
			// Only the exact command-finished shape the integration emits: a foreground program can print arbitrary control bytes.
			if len(data) == 1 {
				s.onCommand('D', nil)
			} else if data[1] == ';' {
				rest := data[2:]
				if bytes.IndexByte(rest, ';') < 0 {
					if exitCode, ok := parseASCIIInt(rest); ok {
						if exitCode >= 0 && exitCode < len(oscCommonExitCodes) {
							s.onCommand('D', &oscCommonExitCodes[exitCode])
						} else {
							v := exitCode
							s.onCommand('D', &v)
						}
					}
				}
			}
		}
	}
}

func parseASCIIInt(b []byte) (int, bool) {
	if len(b) == 0 {
		return 0, false
	}
	neg := false
	i := 0
	if b[0] == '-' {
		neg = true
		i = 1
	} else if b[0] == '+' {
		i = 1
	}
	if i >= len(b) {
		return 0, false
	}
	n := 0
	for ; i < len(b); i++ {
		c := b[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	if neg {
		n = -n
	}
	return n, true
}

// sanitizeTitle keeps a title's first line without control characters, bounded in length.
func sanitizeTitle(title string) string {
	title, _, _ = strings.Cut(title, "\n")
	hasCtrl := false
	for i := 0; i < len(title); i++ {
		c := title[i]
		if c < 0x20 || c == 0x7f || c >= 0x80 {
			hasCtrl = true
			break
		}
	}
	if hasCtrl {
		title = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, title)
	}
	title = strings.TrimSpace(title)
	if len(title) > 120 {
		count := 0
		for idx := range title {
			if count == 120 {
				return title[:idx] + "…"
			}
			count++
		}
	}
	return title
}
