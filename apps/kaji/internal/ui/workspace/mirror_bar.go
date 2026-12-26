package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MirrorStatusText says where the mirror goes (or comes from) and its state, or why it paused.
func MirrorStatusText(cx *core.Scope, app *state.AppState, m protocol.MirrorSnapshot) string {
	if m.State == protocol.MirrorPaused {
		reason := ""
		switch m.PauseReason {
		case protocol.MirrorPauseLocalChanges:
			reason = locales.WorkspaceMirrorPauseLocalChanges(cx)
		case protocol.MirrorPauseSourceOffline:
			reason = locales.WorkspaceMirrorPauseSourceOffline(cx, m.SourceHostName)
		case protocol.MirrorPauseTooLarge:
			reason = locales.WorkspaceMirrorPauseTooLarge(cx)
		case protocol.MirrorPauseFailed:
			reason = locales.WorkspaceMirrorPauseFailed(cx)
			if m.Error != "" {
				// The daemon's error says what failed (a missing base commit, a patch that did not apply), which the user needs to act on.
				reason += ": " + m.Error
			}
		}
		if reason == "" {
			return locales.WorkspaceMirrorPaused(cx)
		}
		return locales.WorkspaceMirrorPaused(cx) + " · " + reason
	}
	where := locales.WorkspaceMirrorTo(cx, state.DisplayDir(m.TargetDir))
	if app.Mirror.IsTarget(m) {
		where = locales.WorkspaceMirrorFrom(cx, m.SourceHostName)
	}
	switch m.State {
	case protocol.MirrorSyncing:
		return where + " · " + locales.WorkspaceMirrorStateSyncing(cx)
	case protocol.MirrorApplied:
		return where + " · " + locales.WorkspaceMirrorStateApplied(cx)
	}
	return where + " · " + locales.WorkspaceMirrorStateLive(cx)
}
