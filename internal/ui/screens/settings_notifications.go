package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// settingsNotifications is Paseo's Settings > Notifications: a master switch, sound, and which agent and terminal events notify this device.
func settingsNotifications(cx *core.Scope, app *state.AppState) core.Node {
	prefs := app.NotificationPreferences
	update := func(change func(*protocol.NotificationPreferences)) {
		p := prefs()
		change(&p)
		app.SetNotificationPreferences(p)
	}
	disabled := func() bool { return !prefs().Enabled }

	// The system permission, read when the section opens and asked for when the user turns something on or presses Allow.
	permission := core.NewSignal(cx, core.NotificationsUnavailable)
	cx.NotificationPermission(permission.Set)
	requestPermission := func() {
		if permission.GetUntracked() == core.NotificationsNotAsked {
			cx.RequestNotificationPermission(permission.Set)
		}
	}

	eventRow := func(id string, title, detail func() string, get func(protocol.NotificationEventPreferences) bool, set func(*protocol.NotificationEventPreferences, bool)) core.Node {
		return ui.FormRow{
			TitleFunc:  title,
			DetailFunc: detail,
			Control: ui.Switch{
				TestID:    "settings-notify-" + id,
				LabelFunc: title,
				Disabled:  disabled,
				Checked:   func() bool { return get(prefs().Events) },
				OnChange: func(v bool) {
					update(func(p *protocol.NotificationPreferences) { set(&p.Events, v) })
					if v {
						requestPermission()
					}
				},
			},
		}
	}

	return core.Group{
		ui.FormSection{
			TestID:    "settings-notifications",
			TitleFunc: func() string { return locales.SettingsNotifications(cx) },
			Children: []core.Node{
				ui.FormRow{
					TitleFunc: func() string { return locales.NotifyEnabled(cx) },
					DetailFunc: func() string {
						if prefs().Enabled {
							return locales.NotifyEnabledDetail(cx)
						}
						return locales.NotifyPausedDetail(cx)
					},
					Control: ui.Switch{
						TestID:    "settings-notify-enabled",
						LabelFunc: func() string { return locales.NotifyEnabled(cx) },
						Checked:   func() bool { return prefs().Enabled },
						OnChange: func(v bool) {
							update(func(p *protocol.NotificationPreferences) { p.Enabled = v })
							if v {
								requestPermission()
							}
						},
					},
				},
				ui.FormRow{
					TitleFunc: func() string { return locales.NotifyPermission(cx) },
					Value: func() string {
						switch permission.Get() {
						case core.NotificationsGranted:
							return locales.NotifyPermissionGranted(cx)
						case core.NotificationsDenied:
							return locales.NotifyPermissionDenied(cx)
						case core.NotificationsNotAsked:
							return ""
						}
						return locales.NotifyPermissionUnavailable(cx)
					},
					Control: core.Show{
						When: func() bool { return permission.Get() == core.NotificationsNotAsked },
						Then: func(cx *core.Scope) core.Node {
							return ui.Button{
								TestID:   "settings-notify-allow",
								TextFunc: func() string { return locales.NotifyPermissionAllow(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  func() { cx.RequestNotificationPermission(permission.Set) },
							}
						},
					},
				},
				ui.FormRow{
					TitleFunc:  func() string { return locales.NotifyPlaySound(cx) },
					DetailFunc: func() string { return locales.NotifyPlaySoundDetail(cx) },
					Control: ui.Switch{
						TestID:    "settings-notify-sound",
						LabelFunc: func() string { return locales.NotifyPlaySound(cx) },
						Disabled:  disabled,
						Checked:   app.NotificationSound.Get,
						OnChange:  func(v bool) { _ = app.NotificationSound.Set(v) },
					},
				},
			},
		},
		ui.FormSection{
			TitleFunc: func() string { return locales.NotifyEvents(cx) },
			Children: []core.Node{
				eventRow("agent-permission",
					func() string { return locales.NotifyTitleAgentPermission(cx) },
					func() string { return locales.NotifyAgentPermissionDetail(cx) },
					func(e protocol.NotificationEventPreferences) bool { return e.AgentPermission },
					func(e *protocol.NotificationEventPreferences, v bool) { e.AgentPermission = v }),
				eventRow("agent-error",
					func() string { return locales.NotifyAgentErrorLabel(cx) },
					func() string { return locales.NotifyAgentErrorDetail(cx) },
					func(e protocol.NotificationEventPreferences) bool { return e.AgentError },
					func(e *protocol.NotificationEventPreferences, v bool) { e.AgentError = v }),
				eventRow("agent-finished",
					func() string { return locales.NotifyTitleAgentFinished(cx) },
					func() string { return locales.NotifyAgentFinishedDetail(cx) },
					func(e protocol.NotificationEventPreferences) bool { return e.AgentFinished },
					func(e *protocol.NotificationEventPreferences, v bool) { e.AgentFinished = v }),
				eventRow("terminal-needs-input",
					func() string { return locales.NotifyTitleTerminalNeedsInput(cx) },
					func() string { return locales.NotifyTerminalNeedsInputDetail(cx) },
					func(e protocol.NotificationEventPreferences) bool { return e.TerminalNeedsInput },
					func(e *protocol.NotificationEventPreferences, v bool) { e.TerminalNeedsInput = v }),
				eventRow("terminal-finished",
					func() string { return locales.NotifyTitleTerminalFinished(cx) },
					func() string { return locales.NotifyTerminalFinishedDetail(cx) },
					func(e protocol.NotificationEventPreferences) bool { return e.TerminalFinished },
					func(e *protocol.NotificationEventPreferences, v bool) { e.TerminalFinished = v }),
			},
		},
	}
}
