//go:build !js

package agent

import (
	"github.com/yldm/kaji/pkg/protocol"
)

// resolveContextAttachments checks the quoted responses, side chat answers and agent references a prompt for agentID carries: a reference names an agent of this daemon other than the recipient, with its current title, and a quote or answer stays within protocol.ResponseQuoteMaxChars. References that do not resolve are dropped, so the prompt never points the agent at an agent it cannot read.
func (m *Manager) resolveContextAttachments(agentID string, atts []protocol.AgentAttachment) []protocol.AgentAttachment {
	if len(atts) == 0 {
		return atts
	}
	out := make([]protocol.AgentAttachment, 0, len(atts))
	for _, a := range atts {
		switch a.Type {
		case protocol.AttachmentAgentRef:
			if a.Path == "" || a.Path == agentID {
				continue
			}
			ref, ok := m.Get(a.Path)
			if !ok {
				continue
			}
			a.Name = ref.Title
			a.Data = ""
		case protocol.AttachmentResponseQuote, protocol.AttachmentSideChatResult:
			text, _ := protocol.ClipResponseQuote(a.Data)
			if text == "" {
				continue
			}
			a.Data = text
		}
		out = append(out, a)
	}
	return out
}
