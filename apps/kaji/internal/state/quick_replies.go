package state

import (
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BuiltinQuickReplies are the quick replies in m's language of a host that has none of its own: short, safe follow-ups for the message box.
func BuiltinQuickReplies(m locales.Messages) []string {
	return []string{
		m.QuickReplyContinue(),
		m.QuickReplyGoAhead(),
		m.QuickReplyCommit(),
		m.QuickReplySimpler(),
		m.QuickReplyStop(),
		m.QuickReplyThanks(),
	}
}

// QuickReplies are the replies the message box offers: the user's own, which the active host keeps for all their devices, or else the built-in ones in m's language (tracked).
func (s *AppState) QuickReplies(m locales.Messages) []string {
	if own := protocol.CleanQuickReplies(s.DaemonConfig.Get().QuickReplies); len(own) > 0 {
		return own
	}
	return BuiltinQuickReplies(m)
}

// CanEditQuickReplies reports whether the active host keeps quick replies (tracked).
func (s *AppState) CanEditQuickReplies() bool { return s.ServerInfo.Get().Features.QuickReplies }

// SetQuickReplies saves list as the user's own quick replies; an empty one, or the built-in ones in m's language, brings the built-in ones back. after, when not nil, runs once they are saved.
func (s *AppState) SetQuickReplies(m locales.Messages, list []string, after func()) {
	list = protocol.CleanQuickReplies(list)
	if slices.Equal(list, BuiltinQuickReplies(m)) {
		list = nil
	}
	s.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.QuickReplies = list }, func(protocol.DaemonConfig) {
		if after != nil {
			after()
		}
	})
}

// QuickReplyLines are the replies of a text with one on each line.
func QuickReplyLines(text string) []string {
	return protocol.CleanQuickReplies(strings.Split(text, "\n"))
}
