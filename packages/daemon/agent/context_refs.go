//go:build !js

package agent

import (
	"github.com/yldm-ai/kaji/packages/protocol"
)

// resolveContextAttachments checks the quoted responses, side chat answers, review comments and agent references a prompt for agentID carries: a reference names an agent of this daemon other than the recipient, archived or not, or an agent on a connected host (<serverId>/<agentId>), with its current title, and a quote, answer or comment stays within protocol.ResponseQuoteMaxChars. References that do not resolve are dropped, so the prompt never points the agent at an agent it cannot read.
func (m *Manager) resolveContextAttachments(agentID string, atts []protocol.AgentAttachment) []protocol.AgentAttachment {
	if len(atts) == 0 {
		return atts
	}
	out := make([]protocol.AgentAttachment, 0, len(atts))
	for _, a := range atts {
		switch a.Type {
		case protocol.AttachmentAgentRef:
			ref, ok := m.resolveAgentRef(agentID, a)
			if !ok {
				continue
			}
			a = ref
		case protocol.AttachmentResponseQuote, protocol.AttachmentSideChatResult, protocol.AttachmentReviewComment:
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
