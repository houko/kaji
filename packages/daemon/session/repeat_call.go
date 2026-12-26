//go:build !js

package session

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"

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
	// singleID/singleIn hold a lone in-flight call without allocating the inputs map.
	singleID string
	singleIn *protocol.ToolCallDetail
	// inputs holds the input of running calls when more than one overlaps: some agents send it only when a call starts.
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
	if len(g.inputs) == 0 && (g.singleIn == nil || g.singleID == callID) {
		g.singleID = callID
		g.singleIn = d
		return
	}
	if g.inputs == nil {
		g.inputs = make(map[string]*protocol.ToolCallDetail, 4)
	}
	if g.singleIn != nil {
		g.inputs[g.singleID] = g.singleIn
		g.singleID, g.singleIn = "", nil
	}
	g.inputs[callID] = d
}

// finished counts a finished call and reports whether the turn has now made it max times in a row.
func (g *repeatGuard) finished(callID, tool string, status protocol.ToolCallStatus, d *protocol.ToolCallDetail, now time.Time) bool {
	if g.max <= 0 {
		return false
	}
	g.ended = now
	var in *protocol.ToolCallDetail
	if g.singleIn != nil && g.singleID == callID {
		in = g.singleIn
		g.singleID, g.singleIn = "", nil
	} else if len(g.inputs) > 0 {
		in = g.inputs[callID]
		delete(g.inputs, callID)
	}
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

var repeatHashPool = sync.Pool{
	New: func() any { return sha256.New() },
}

func hashStr(h hash.Hash, hdr *[16]byte, s string) {
	hdr[0] = 'S'
	binary.LittleEndian.PutUint64(hdr[1:9], uint64(len(s)))
	_, _ = h.Write(hdr[:9])
	if len(s) > 0 {
		_, _ = h.Write(unsafe.Slice(unsafe.StringData(s), len(s)))
	}
}

func hashAny(h hash.Hash, hdr *[16]byte, v any) {
	switch x := v.(type) {
	case nil:
		hdr[0] = '0'
		_, _ = h.Write(hdr[:1])
	case bool:
		hdr[0] = 'B'
		if x {
			hdr[1] = 1
		} else {
			hdr[1] = 0
		}
		_, _ = h.Write(hdr[:2])
	case string:
		hashStr(h, hdr, x)
	case int:
		hdr[0] = 'N'
		binary.LittleEndian.PutUint64(hdr[1:9], math.Float64bits(float64(x)))
		_, _ = h.Write(hdr[:9])
	case int64:
		hdr[0] = 'N'
		binary.LittleEndian.PutUint64(hdr[1:9], math.Float64bits(float64(x)))
		_, _ = h.Write(hdr[:9])
	case uint64:
		hdr[0] = 'N'
		binary.LittleEndian.PutUint64(hdr[1:9], math.Float64bits(float64(x)))
		_, _ = h.Write(hdr[:9])
	case float64:
		hdr[0] = 'N'
		binary.LittleEndian.PutUint64(hdr[1:9], math.Float64bits(x))
		_, _ = h.Write(hdr[:9])
	case json.Number:
		hdr[0] = 'J'
		binary.LittleEndian.PutUint64(hdr[1:9], uint64(len(x)))
		_, _ = h.Write(hdr[:9])
		if len(x) > 0 {
			s := string(x)
			_, _ = h.Write(unsafe.Slice(unsafe.StringData(s), len(s)))
		}
	case []any:
		hdr[0] = 'A'
		binary.LittleEndian.PutUint64(hdr[1:9], uint64(len(x)))
		_, _ = h.Write(hdr[:9])
		for _, elem := range x {
			hashAny(h, hdr, elem)
		}
	case map[string]any:
		n := len(x)
		hdr[0] = 'M'
		binary.LittleEndian.PutUint64(hdr[1:9], uint64(n))
		_, _ = h.Write(hdr[:9])
		switch n {
		case 0:
		case 1:
			for k, val := range x {
				hashStr(h, hdr, k)
				hashAny(h, hdr, val)
			}
		case 2:
			var k0, k1 string
			var v0, v1 any
			first := true
			for k, val := range x {
				if first {
					k0, v0, first = k, val, false
				} else {
					k1, v1 = k, val
				}
			}
			if k0 > k1 {
				k0, k1 = k1, k0
				v0, v1 = v1, v0
			}
			hashStr(h, hdr, k0)
			hashAny(h, hdr, v0)
			hashStr(h, hdr, k1)
			hashAny(h, hdr, v1)
		default:
			var keyBuf [16]string
			var keys []string
			if n <= len(keyBuf) {
				keys = keyBuf[:0]
			} else {
				keys = make([]string, 0, n)
			}
			for k := range x {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				hashStr(h, hdr, k)
				hashAny(h, hdr, x[k])
			}
		}
	default:
		hdr[0] = 'X'
		b, _ := json.Marshal(v)
		binary.LittleEndian.PutUint64(hdr[1:9], uint64(len(b)))
		_, _ = h.Write(hdr[:9])
		_, _ = h.Write(b)
	}
}

func callKey(tool string, status protocol.ToolCallStatus, in, out *protocol.ToolCallDetail) [sha256.Size]byte {
	h := repeatHashPool.Get().(hash.Hash)
	h.Reset()
	var hdr [16]byte
	hashStr(h, &hdr, tool)
	hashStr(h, &hdr, string(status))
	hashStr(h, &hdr, in.Command)
	hashStr(h, &hdr, in.Cwd)
	if len(in.RawInput) == 0 {
		hdr[0] = '0'
		_, _ = h.Write(hdr[:1])
	} else {
		hashAny(h, &hdr, in.RawInput)
	}
	if out.ExitCode == nil {
		hdr[0] = 0
		_, _ = h.Write(hdr[:1])
	} else {
		hdr[0] = 1
		binary.LittleEndian.PutUint64(hdr[1:9], uint64(int64(*out.ExitCode)))
		_, _ = h.Write(hdr[:9])
	}
	hashStr(h, &hdr, out.Output)
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	repeatHashPool.Put(h)
	return sum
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
	return hasRepeatableWord(tool)
}

// hasRepeatableWord scans camelCase and punctuation-delimited words of tool without allocating,
// returning false if tool contains any whitespace.
func hasRepeatableWord(tool string) bool {
	var buf [32]byte
	n := 0
	overflow := false
	prevLower := false
	matched := false
	for i := 0; i < len(tool); {
		b := tool[i]
		if b < utf8.RuneSelf {
			if b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f' {
				return false
			}
			isUpper := b >= 'A' && b <= 'Z'
			isLower := b >= 'a' && b <= 'z'
			isDigit := b >= '0' && b <= '9'
			switch {
			case !isUpper && !isLower && !isDigit:
				if !matched && n > 0 && !overflow && repeatableWords[string(buf[:n])] {
					matched = true
				}
				n, overflow = 0, false
				prevLower = false
			case isUpper && prevLower:
				if !matched && n > 0 && !overflow && repeatableWords[string(buf[:n])] {
					matched = true
				}
				buf[0] = b + ('a' - 'A')
				n, overflow = 1, false
				prevLower = false
			default:
				if !matched && !overflow {
					if n < len(buf) {
						if isUpper {
							buf[n] = b + ('a' - 'A')
						} else {
							buf[n] = b
						}
						n++
					} else {
						overflow = true
					}
				}
				prevLower = isLower
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(tool[i:])
		if unicode.IsSpace(r) {
			return false
		}
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			if !matched && n > 0 && !overflow && repeatableWords[string(buf[:n])] {
				matched = true
			}
			n, overflow = 0, false
			prevLower = false
		case unicode.IsUpper(r) && prevLower:
			if !matched && n > 0 && !overflow && repeatableWords[string(buf[:n])] {
				matched = true
			}
			n, overflow = 0, true
			prevLower = false
		default:
			overflow = true
			prevLower = unicode.IsLower(r)
		}
		i += sz
	}
	if !matched && n > 0 && !overflow && repeatableWords[string(buf[:n])] {
		return true
	}
	return matched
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
