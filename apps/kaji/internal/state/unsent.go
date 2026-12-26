package state

import (
	"maps"

	"github.com/nsgo-dev/nsgo/core"
)

// Unsent is a message the daemon did not take, which waits for the field it was written in.
type Unsent struct {
	Text string
	// NewChat says that it was to start a new chat with its bot.
	NewChat bool
	// ReplyToID is the group message it answers.
	ReplyToID string
}

// UnsentToBot names the field that writes to a bot in AppState.unsent.
func UnsentToBot(botID string) string { return "bot:" + botID }

// UnsentToGroup names the field that writes to a bot group.
func UnsentToGroup(groupID string) string { return "group:" + groupID }

// UnsentToItem names the reply field of a bot's work item.
func UnsentToItem(itemID string) string { return "item:" + itemID }

// UnsentFromHome names Home's reply field while it shows the session.
func UnsentFromHome(sessionID string) string { return "home:" + sessionID }

// keepUnsent keeps u for the field to names, after what already waits there.
func (s *AppState) keepUnsent(to string, u Unsent) {
	next := maps.Clone(s.unsent.GetUntracked())
	if next == nil {
		next = map[string]Unsent{}
	}
	if old := next[to].Text; old != "" {
		u.Text = old + "\n\n" + u.Text
	}
	next[to] = u
	s.unsent.Set(next)
}

// ReturnUnsent puts a message that was not taken back into field, once that is empty and to names it. then, if set, gets the rest of the message.
func (s *AppState) ReturnUnsent(cx *core.Scope, to func() string, field *core.Signal[string], then func(Unsent)) {
	cx.Effect(func() {
		name := to()
		u, ok := s.unsent.Get()[name]
		if !ok || field.Get() != "" {
			return
		}
		cx.Untrack(func() {
			next := maps.Clone(s.unsent.GetUntracked())
			delete(next, name)
			s.unsent.Set(next)
			field.Set(u.Text)
			if then != nil {
				then(u)
			}
		})
	})
}
