package state

import "github.com/yldm-ai/kaji/packages/protocol"

// restoreCanceledPrompt puts a user's message a plugin's session.turn.before dropped back into that session's composer, as a failed send would, when its timeline row arrives live.
func (s *AppState) restoreCanceledPrompt(sessionID string, row protocol.TimelineRow) {
	it := row.Item
	if it.Type != protocol.TimelinePromptCanceled || it.Cancel == nil || !it.Cancel.ReturnToComposer {
		return
	}
	if it.Text == "" && len(it.Attachments) == 0 {
		return
	}
	s.Chat.RestoreDraft(s.Chat.SessionDraftKey(sessionID), it.Text, it.Attachments)
}
