package state

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// turnHaptic is what a phone lets its owner feel as a turn ends in the conversation on screen, and 0 for nothing: a turn elsewhere has a notice, one the user stopped answered the press, and an app in the background keeps quiet.
func (s *AppState) turnHaptic(ev protocol.SessionStreamEvent) core.Haptic {
	if idiom := core.Untracked(s.Scope, s.Scope.Env().Idiom); idiom != core.IdiomPhone && idiom != core.IdiomTablet {
		return 0
	}
	if ev.SessionID != s.SelectedSessionID.GetUntracked() || core.Untracked(s.Scope, s.Shell.PhoneTop).Page != PhoneThread || core.Untracked(s.Scope, s.Scope.Env().Lifecycle) != core.LifecycleActive {
		return 0
	}
	switch ev.Type {
	case protocol.StreamTurnCompleted:
		return core.HapticSuccess
	case protocol.StreamTurnFailed:
		return core.HapticError
	}
	return 0
}
