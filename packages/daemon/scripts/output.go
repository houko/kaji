//go:build !js

package scripts

import (
	"fmt"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Output returns what a script's current or last run wrote from req.Offset on, as far as it is still kept.
func (m *Manager) Output(req protocol.ScriptOutputRequest) (protocol.ScriptOutputResponse, error) {
	scope := m.workspaceScope(req.WorkspaceID, req.Cwd)
	m.mu.RLock()
	rs := m.running[scope+":"+req.ScriptID]
	m.mu.RUnlock()
	if rs == nil {
		return protocol.ScriptOutputResponse{}, fmt.Errorf("script %q has not been started in this workspace", req.ScriptID)
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	asked := min(max(req.Offset, 0), rs.written)
	if asked == rs.written {
		st := rs.status
		st.OutputTail = ""
		return protocol.ScriptOutputResponse{
			Status: st,
			Next:   rs.written,
		}, nil
	}
	// View rs.output without allocating a 32 KiB string while rs.mu is held; only the returned slice is copied.
	kept := unsafe.String(unsafe.SliceData(rs.output), len(rs.output))
	first := rs.written - int64(len(kept))
	red := m.secretsOf(rs)
	start := int(max(asked-first, 0))
	if first > 0 {
		// What is kept may begin with the end of a secret.
		start = max(start, red.CutTail(kept))
	}
	if asked < first {
		// Begin with a whole line.
		if _, rest, whole := strings.Cut(kept[start:], "\n"); whole {
			start = len(kept) - len(rest)
		}
	}
	end := len(kept)
	if rs.status.Running {
		end = red.SafeCut(kept)
	}
	// Redact finds only whole values, and any client may ask from the middle of one.
	start = red.ValueStart(kept, min(start, end))
	view := kept[start:end]
	if rs.status.Running {
		view = wholeRunes(view)
	}
	from := first + int64(start)
	st := rs.status
	st.OutputTail = ""
	var out string
	if len(view) > 0 {
		if red == nil {
			out = string(rs.output[start : start+len(view)])
		} else {
			redacted := red.Redact(view)
			// Redact returns its input unchanged when no secrets matched; clone so it never aliases rs.output.
			if len(redacted) == len(view) && unsafe.StringData(redacted) == unsafe.StringData(view) {
				out = string(rs.output[start : start+len(view)])
			} else {
				out = redacted
			}
		}
	}
	return protocol.ScriptOutputResponse{
		Status:  st,
		Output:  out,
		Skipped: max(from-asked, 0),
		Next:    from + int64(len(view)),
	}, nil
}

// wholeRunes is s without a character at its end of which only the first bytes have arrived.
func wholeRunes(s string) string {
	for i := len(s) - 1; i >= max(0, len(s)-utf8.UTFMax); i-- {
		if utf8.RuneStart(s[i]) {
			if !utf8.FullRuneInString(s[i:]) {
				return s[:i]
			}
			break
		}
	}
	return s
}
