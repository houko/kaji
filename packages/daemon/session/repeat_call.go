//go:build !js

package session

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// repeatToolTextLimit bounds the tool's name in the stop's text: some agents use a call's whole title as its name.
const repeatToolTextLimit = 80

// repeatPause is the pause between two calls after which the count starts again: a stuck model calls again at once, one that waits for something lets time pass.
const repeatPause = 30 * time.Second

// repeatGuard finds a turn whose model is stuck: it makes one tool call over and over and gets the same result each time. The stall watchdog does not see this, since every call counts as progress (Alma's repeatGuard).
// Only calls whose input and result Kaji knows in full count, so a provider that reports less is never stopped by mistake. Any other call in between starts the count again.
type repeatGuard struct {
	// max is how many identical calls in a row stop the turn; 0 is never.
	max int
	// inputs holds the input of running calls: some agents send it only when a call starts.
	inputs map[string]*protocol.ToolCallDetail
	last   [sha256.Size]byte
	run    int
	// ended is when the last call finished.
	ended time.Time
}

// started notes a new call. The pause ends here rather than when the call finishes, so a slow call that is repeated at once still counts.
func (g *repeatGuard) started(callID string, d *protocol.ToolCallDetail, now time.Time) {
	if now.Sub(g.ended) > repeatPause {
		g.run = 0
	}
	g.input(callID, d)
}

// input keeps the input of a running call.
func (g *repeatGuard) input(callID string, d *protocol.ToolCallDetail) {
	if g.max <= 0 || d == nil || d.Command == "" && len(d.RawInput) == 0 {
		return
	}
	if g.inputs == nil {
		g.inputs = make(map[string]*protocol.ToolCallDetail)
	}
	g.inputs[callID] = d
}

// finished counts a finished call and reports whether the turn has now made it max times in a row.
func (g *repeatGuard) finished(callID, tool string, status protocol.ToolCallStatus, d *protocol.ToolCallDetail, now time.Time) bool {
	if g.max <= 0 {
		return false
	}
	g.ended = now
	in := g.inputs[callID]
	delete(g.inputs, callID)
	if in == nil || d == nil || d.Output == "" && d.ExitCode == nil {
		g.run = 0
		return false
	}
	key := callKey(tool, status, in, d)
	if g.run > 0 && key == g.last {
		g.run++
	} else {
		g.last, g.run = key, 1
	}
	return g.run >= g.max && !waitsOrActs(tool, in)
}

func isFinished(status protocol.ToolCallStatus) bool {
	return status == protocol.ToolCallCompleted || status == protocol.ToolCallFailed
}

func callKey(tool string, status protocol.ToolCallStatus, in, out *protocol.ToolCallDetail) [sha256.Size]byte {
	b, _ := json.Marshal([]any{tool, status, in.Command, in.Cwd, in.RawInput, out.ExitCode, out.Output})
	return sha256.Sum256(b)
}

// repeatableWords mark tools whose calls may well repeat: they wait for something, look whether it changed, or act on a page, a screen or a terminal, whose picture is not part of the result Kaji sees.
var repeatableWords = set("wait sleep poll monitor watch status activity output logs stdin gather lock locks queue pending sessions terminal browser computer screenshot snapshot scroll click press key keys swipe tap")

// waitsOrActs reports a call that may repeat with the same result without the model being stuck.
func waitsOrActs(tool string, in *protocol.ToolCallDetail) bool {
	if callActivity(tool, in) == protocol.ActivityWaiting || strings.HasSuffix(tool, "read_session") {
		return true
	}
	if in.Command != "" && asksOutside(in.Command, 0) {
		return true
	}
	// A name with spaces is a title that quotes the call's input.
	if strings.ContainsFunc(tool, unicode.IsSpace) {
		return false
	}
	for _, w := range nameWords(tool) {
		if repeatableWords[w] {
			return true
		}
	}
	return false
}

// nameWords splits a tool name such as mcp__kaji__get_session_status or BashOutput into lower-case words.
func nameWords(name string) []string {
	var b strings.Builder
	prev := ' '
	for _, r := range name {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			b.WriteByte(' ')
		case unicode.IsUpper(r) && unicode.IsLower(prev):
			b.WriteByte(' ')
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteRune(unicode.ToLower(r))
		}
		prev = r
	}
	return strings.Fields(b.String())
}

// turnRepeatedError ends a turn that repeated one tool call. It does not wrap context.Canceled, so the turn settles as failed rather than canceled.
type turnRepeatedError struct {
	repeat protocol.TurnRepeat
}

func (e *turnRepeatedError) Error() string {
	return fmt.Sprintf("Stuck repeating the same call — turn stopped (%s ran %d times in a row with the same input and result)", e.repeat.Tool, e.repeat.Calls)
}

// stopRepeatingTurn stops a running turn that repeats one tool call, unless a limit is already stopping it.
func (m *Manager) stopRepeatingTurn(la *liveSession, sessionID, turnID string, repeat protocol.TurnRepeat) {
	m.limits.mu.Lock()
	r := m.limits.runs[sessionID]
	if r == nil || r.turnID != turnID || r.stopping {
		m.limits.mu.Unlock()
		return
	}
	r.stopping = true
	m.limits.mu.Unlock()
	m.stopTurnWithCause(la, r, orDefault(m.limits.grace, turnStallAbortGrace), &turnRepeatedError{repeat: repeat})
}
