package terminal

import (
	"strconv"
	"strings"
	"unicode"
)

// maxOSCPayload bounds the OSC payload the scanner collects; longer ones (clipboard writes, images) are skipped.
const maxOSCPayload = 4096

// oscScanner picks the OSC sequences Kaji's shell integration emits out of PTY output that arrives in arbitrary chunks: titles (OSC 0 and 2) and VS Code command markers (OSC 633 A, B, C, D).
type oscScanner struct {
	state    int
	buf      []byte
	overflow bool

	onTitle   func(title string)
	onCommand func(marker byte, exitCode *int)
}

const (
	oscGround = iota
	oscEscape
	oscString
	oscStringEscape
)

func (s *oscScanner) write(p []byte) {
	for _, b := range p {
		switch s.state {
		case oscGround:
			if b == 0x1b {
				s.state = oscEscape
			}
		case oscEscape:
			switch b {
			case ']':
				s.state = oscString
				s.buf = s.buf[:0]
				s.overflow = false
			case 0x1b:
			default:
				s.state = oscGround
			}
		case oscString:
			switch b {
			case 0x07:
				s.dispatch()
				s.state = oscGround
			case 0x1b:
				s.state = oscStringEscape
			default:
				if len(s.buf) < maxOSCPayload {
					s.buf = append(s.buf, b)
				} else {
					s.overflow = true
				}
			}
		case oscStringEscape:
			switch b {
			case '\\':
				s.dispatch()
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
	if s.overflow {
		return
	}
	code, data, _ := strings.Cut(string(s.buf), ";")
	switch code {
	case "0", "2":
		if s.onTitle != nil {
			s.onTitle(sanitizeTitle(data))
		}
	case "633":
		if s.onCommand == nil || data == "" {
			return
		}
		switch data[0] {
		case 'A', 'B', 'C':
			if len(data) == 1 {
				s.onCommand(data[0], nil)
			}
		case 'D':
			// Only the exact command-finished shape the integration emits: a foreground program can print arbitrary control bytes.
			parts := strings.Split(data, ";")
			if parts[0] != "D" {
				return
			}
			switch len(parts) {
			case 1:
				s.onCommand('D', nil)
			case 2:
				if code, err := strconv.Atoi(parts[1]); err == nil {
					s.onCommand('D', &code)
				}
			}
		}
	}
}

// sanitizeTitle keeps a title's first line without control characters, bounded in length.
func sanitizeTitle(title string) string {
	title, _, _ = strings.Cut(title, "\n")
	title = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, title)
	title = strings.TrimSpace(title)
	if r := []rune(title); len(r) > 120 {
		title = string(r[:120]) + "…"
	}
	return title
}
