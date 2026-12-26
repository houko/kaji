//go:build !js

package terminal

import (
	"io"
	"strings"
	"sync"
	"time"

	nsterm "github.com/nsgo-dev/nsgo/base/terminal"
)

// emulatorScrollbackBytes bounds the scrollback the headless emulator keeps above the screen, as Paseo bounds its headless xterm's.
const emulatorScrollbackBytes = 2 * 1024 * 1024

// screenEmulator is a headless terminal emulator (NSGo's libghostty-vt terminal) fed a PTY's output, so that a client attaching later gets the screen and scrollback as they are, from a Mirror frame, rather than a replay of raw output whose start a bounded buffer cut off (Paseo's headless-terminal.ts and terminal-restore.ts).
type screenEmulator struct {
	term *nsterm.Terminal
	conn *emulatorConn
}

// newScreenEmulator returns an emulator of the given size, or nil where libghostty-vt cannot load, which leaves callers on raw scrollback replay. answer receives what it answers programs, such as cursor reports; nil drops it.
func newScreenEmulator(cols, rows int, answer func([]byte)) *screenEmulator {
	if nsterm.Load() != nil {
		return nil
	}
	conn := &emulatorConn{done: make(chan struct{}), answer: answer}
	term, err := nsterm.New(nsterm.Options{Conn: conn, Scrollback: emulatorScrollbackBytes})
	if err != nil {
		return nil
	}
	term.Resize(max(cols, 1), max(rows, 1))
	return &screenEmulator{term: term, conn: conn}
}

// Feed processes PTY output.
func (e *screenEmulator) Feed(p []byte) { e.term.Feed(p) }

// Resize follows the PTY's size.
func (e *screenEmulator) Resize(cols, rows int) {
	if cols > 0 && rows > 0 {
		e.term.Resize(cols, rows)
	}
}

// Snapshot returns the VT sequences that bring a fresh terminal to the screen and scrollback the emulator shows, cursor and input modes included. A program's synchronized update (mode 2026) holds the frame back for up to a second, as views wait for it.
func (e *screenEmulator) Snapshot() []byte {
	m, err := e.term.NewMirror()
	if err != nil {
		return nil
	}
	defer m.Close()
	deadline := time.Now().Add(1200 * time.Millisecond)
	for {
		frame, due := m.Frame()
		if !due || time.Now().After(deadline) {
			return frame
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// Lines returns the scrollback and screen as lines: plain text with soft-wrapped lines joined, or with ansi the rows as VT sequences. A full-screen program's alternate screen has no history, so ansi lines fall back to the plain text there.
func (e *screenEmulator) Lines(ansi bool) []string {
	if ansi {
		if h := e.term.History(); len(h) > 0 {
			return splitTerminalLines(string(h))
		}
	}
	return splitTerminalLines(e.term.Text())
}

// Close frees the emulator.
func (e *screenEmulator) Close() { _ = e.term.Close() }

// splitTerminalLines splits captured text into lines without the trailing empty ones a screen's unused rows leave.
func splitTerminalLines(text string) []string {
	n := strings.Count(text, "\n") + 1
	lines := make([]string, n)
	start := 0
	idx := 0
	for {
		nl := strings.IndexByte(text[start:], '\n')
		var end int
		if nl < 0 {
			end = len(text)
		} else {
			end = start + nl
		}
		trimEnd := end
		for trimEnd > start && (text[trimEnd-1] == ' ' || text[trimEnd-1] == '\r') {
			trimEnd--
		}
		lines[idx] = text[start:trimEnd]
		idx++
		if nl < 0 {
			break
		}
		start = end + 1
	}
	lines = lines[:idx]
	for len(lines) > 0 {
		last := lines[len(lines)-1]
		if last != "" && strings.TrimSpace(stripANSI(last)) != "" {
			break
		}
		lines = lines[:len(lines)-1]
	}
	return lines
}

// emulatorConn is the emulator's Conn: the PTY's output comes through Feed, and what the emulator answers programs (device attributes, cursor reports) goes to answer.
type emulatorConn struct {
	once   sync.Once
	done   chan struct{}
	answer func([]byte)
}

func (c *emulatorConn) Read([]byte) (int, error) {
	<-c.done
	return 0, io.EOF
}

func (c *emulatorConn) Write(p []byte) (int, error) {
	if c.answer != nil {
		c.answer(p)
	}
	return len(p), nil
}

func (c *emulatorConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return nil
}
