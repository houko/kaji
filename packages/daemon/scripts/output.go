//go:build !js

package scripts

import (
	"fmt"
	"strings"
	"unicode/utf8"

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
	kept := rs.output.String()
	first := rs.written - int64(len(kept))
	from := min(max(req.Offset, 0), rs.written)
	if from < first {
		// What is left of a line cut at the front could be the end of a secret.
		_, rest, whole := strings.Cut(kept, "\n")
		if !whole {
			rest = kept
		}
		from = rs.written - int64(len(rest))
	}
	text := kept[from-first:]
	red := m.secretsOf(rs)
	if rs.status.Running {
		text = wholeRunes(text[:red.SafeCut(text)])
	}
	st := rs.status
	st.OutputTail = ""
	return protocol.ScriptOutputResponse{
		Status:  st,
		Output:  red.Redact(text),
		Skipped: from - min(max(req.Offset, 0), rs.written),
		Next:    from + int64(len(text)),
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
