package reviewdata

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func SubagentStatusLabel(cx *core.Scope, status protocol.ProviderSubagentStatus) string {
	switch status {
	case protocol.ProviderSubagentRunning:
		return locales.SubagentStatusRunning(cx)
	case protocol.ProviderSubagentCompleted:
		return locales.SubagentStatusCompleted(cx)
	case protocol.ProviderSubagentFailed:
		return locales.SubagentStatusFailed(cx)
	default:
		return locales.SubagentStatusCanceled(cx)
	}
}

// SubagentLabel names a provider subagent by its task, falling back to its type; secondary is its type, unless that is the label, and the model it runs.
func SubagentLabel(s protocol.ProviderSubagent) (label, secondary string) {
	label = strings.TrimSpace(s.Description)
	kind := strings.TrimSpace(s.Title)
	model := strings.TrimSpace(s.Subtitle)
	if label == "" {
		return kind, model
	}
	if kind == "" || model == "" {
		return label, kind + model
	}
	return label, kind + " · " + model
}

// SubagentAt is the provider subagent ref names (tracked), false when its parent does not list it.
func SubagentAt(app *state.AppState, ref state.SubagentRef) (protocol.ProviderSubagent, bool) {
	if ref.SubagentID == "" {
		return protocol.ProviderSubagent{}, false
	}
	for _, a := range app.Sessions.Get() {
		if a.ID != ref.ParentSessionID {
			continue
		}
		for _, s := range a.ProviderSubagents {
			if s.ID == ref.SubagentID {
				return s, true
			}
		}
	}
	return protocol.ProviderSubagent{}, false
}

// ProviderSubagentFor returns the provider subagent a sub_agent tool card launched, when the parent tracks it.
func ProviderSubagentFor(app *state.AppState, row protocol.TimelineRow) string {
	d := row.Item.Detail
	if d == nil || d.Type != protocol.ToolDetailSubAgent || d.SubAgentID == "" {
		return ""
	}
	for _, a := range app.Sessions.Get() {
		if a.ID != row.SessionID {
			continue
		}
		for _, s := range a.ProviderSubagents {
			if s.ID == d.SubAgentID {
				return s.ID
			}
		}
	}
	return ""
}
