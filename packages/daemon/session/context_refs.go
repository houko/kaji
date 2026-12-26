//go:build !js

package session

import (
	"github.com/yldm-ai/kaji/packages/protocol"
)

// resolveContextAttachments checks the quoted responses and files, side chat answers, review comments and session references a prompt for sessionID carries: a reference names a session of this daemon other than the recipient, archived or not, or a session on a connected host (<serverId>/<sessionId>), with its current title, and a quote, answer or comment stays within protocol.ResponseQuoteMaxChars. References that do not resolve are dropped, so the prompt never points the session at a session it cannot read.
func (m *Manager) resolveContextAttachments(sessionID string, atts []protocol.SessionAttachment) []protocol.SessionAttachment {
	if len(atts) == 0 {
		return atts
	}
	out := make([]protocol.SessionAttachment, 0, len(atts))
	for _, a := range atts {
		switch a.Type {
		case protocol.AttachmentSessionRef:
			ref, ok := m.resolveSessionRef(sessionID, a)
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
		case protocol.AttachmentFileQuote, protocol.AttachmentTerminalQuote:
			text, _ := protocol.ClipFileQuote(a.Data)
			if text == "" {
				continue
			}
			a.Data = text
		}
		out = append(out, a)
	}
	return out
}
