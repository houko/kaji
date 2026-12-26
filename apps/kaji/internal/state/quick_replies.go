package state

import "github.com/yldm-ai/kaji/apps/kaji/locales"

// QuickReplies returns short, safe follow-ups in m's language that can be inserted into the composer without interrupting the current agent turn. The list mirrors the high-frequency hold-to-send phrases Alma exposes on mobile while keeping the desktop interaction keyboard and mouse friendly.
func QuickReplies(m locales.Messages) []string {
	return []string{
		m.QuickReplyContinue(),
		m.QuickReplyGoAhead(),
		m.QuickReplyCommit(),
		m.QuickReplySimpler(),
		m.QuickReplyStop(),
		m.QuickReplyThanks(),
	}
}
