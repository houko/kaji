package state

// chatShortcuts go through a conversation's own prompts.
var chatShortcuts = []ShortcutAction{
	{ID: "chat.prompt.previous", Default: "mod+alt+up", Group: ShortcutGroupSession, InText: true, Live: chatShown, Run: stepPrompt(-1)},
	{ID: "chat.prompt.next", Default: "mod+alt+down", Group: ShortcutGroupSession, InText: true, Live: chatShown, Run: stepPrompt(1)},
}

// PromptStep asks the conversation in Pane, ChatPaneMain or ChatPaneSplit, to go By prompts forward, or back when By is negative. The zero step asks for nothing.
type PromptStep struct {
	Pane string
	By   int
}

func stepPrompt(by int) func(*AppState) bool {
	return func(s *AppState) bool {
		var pane string
		s.Scope.Untrack(func() { pane = s.shownChat() })
		if pane == "" {
			return false
		}
		s.Shell.StepPrompt.Set(PromptStep{Pane: pane, By: by})
		return true
	}
}

func chatShown(s *AppState) bool { return s.shownChat() != "" }

// shownChat is the conversation on screen that the keyboard is for, the split's when its composer last held the keyboard or nothing else shows one, and "" when none is on screen (tracked).
func (s *AppState) shownChat() string {
	if s.CompactLayout.Get() || s.ActiveNav.Get() != NavWorkspace {
		return ""
	}
	main := s.ActivePane.Get() == PaneChat && s.SelectedSessionID.Get() != ""
	if s.SessionSplitVisible() && (!main || s.FocusedChatPane.Get() == ChatPaneSplit) {
		return ChatPaneSplit
	}
	if main {
		return ChatPaneMain
	}
	return ""
}
