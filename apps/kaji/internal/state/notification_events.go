package state

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NotificationEventKind is an event that can notify this device, with the preference that turns it on.
type NotificationEventKind struct {
	ID            string
	Title, Detail func(cx *core.Scope) string
	Get           func(protocol.NotificationEventPreferences) bool
	Set           func(*protocol.NotificationEventPreferences, bool)
}

// NotificationEventKinds are the events in the order the settings list them.
var NotificationEventKinds = []NotificationEventKind{
	{
		ID: "session-permission", Title: locales.NotifyTitleSessionPermission, Detail: locales.NotifySessionPermissionDetail,
		Get: func(e protocol.NotificationEventPreferences) bool { return e.SessionPermission },
		Set: func(e *protocol.NotificationEventPreferences, v bool) { e.SessionPermission = v },
	},
	{
		ID: "session-error", Title: locales.NotifySessionErrorLabel, Detail: locales.NotifySessionErrorDetail,
		Get: func(e protocol.NotificationEventPreferences) bool { return e.SessionError },
		Set: func(e *protocol.NotificationEventPreferences, v bool) { e.SessionError = v },
	},
	{
		ID: "session-finished", Title: locales.NotifyTitleSessionFinished, Detail: locales.NotifySessionFinishedDetail,
		Get: func(e protocol.NotificationEventPreferences) bool { return e.SessionFinished },
		Set: func(e *protocol.NotificationEventPreferences, v bool) { e.SessionFinished = v },
	},
	{
		ID: "terminal-needs-input", Title: locales.NotifyTitleTerminalNeedsInput, Detail: locales.NotifyTerminalNeedsInputDetail,
		Get: func(e protocol.NotificationEventPreferences) bool { return e.TerminalNeedsInput },
		Set: func(e *protocol.NotificationEventPreferences, v bool) { e.TerminalNeedsInput = v },
	},
	{
		ID: "terminal-finished", Title: locales.NotifyTitleTerminalFinished, Detail: locales.NotifyTerminalFinishedDetail,
		Get: func(e protocol.NotificationEventPreferences) bool { return e.TerminalFinished },
		Set: func(e *protocol.NotificationEventPreferences, v bool) { e.TerminalFinished = v },
	},
}

// UpdateNotifications applies change to this install's notification preferences.
func (s *AppState) UpdateNotifications(change func(*protocol.NotificationPreferences)) {
	p := core.Untracked(s.Scope, s.NotificationPreferences)
	change(&p)
	s.SetNotificationPreferences(p)
}
