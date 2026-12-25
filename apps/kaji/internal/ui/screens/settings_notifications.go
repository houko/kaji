package screens

import (
	"fmt"
	"math"
	"path/filepath"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsNotificationSoundFile is the sound picker's entry that opens a file picker for a custom sound.
const settingsNotificationSoundFile = "file"

// settingsNotifications is Paseo's Settings > Notifications: a master switch, the system permission, sound (Orca's built-in or custom sound, with a volume where the app plays it itself, and a test notification), and which session and terminal events notify this device.
func settingsNotifications(cx *core.Scope, app *state.AppState) core.Node {
	prefs := app.NotificationPreferences
	update := func(change func(*protocol.NotificationPreferences)) {
		p := prefs()
		change(&p)
		app.SetNotificationPreferences(p)
	}
	disabled := func() bool { return !prefs().Enabled }
	soundOff := func() bool { return disabled() || !app.NotificationSound.Get() }

	const (
		testPending = iota
		testSent
		testNotShown
	)
	testResult := core.NewSignal(cx, testPending)

	// The system permission, read when the section opens and asked for when the user turns something on or presses Allow.
	permission := core.NewSignal(cx, core.NotificationsUnavailable)
	cx.NotificationPermission(permission.Set)
	requestPermission := func() {
		if permission.GetUntracked() == core.NotificationsNotAsked {
			cx.RequestNotificationPermission(permission.Set)
		}
	}

	eventRow := func(id string, title, detail func() string, get func(protocol.NotificationEventPreferences) bool, set func(*protocol.NotificationEventPreferences, bool)) core.Node {
		return settingItem(cx, app, "notifications.event-"+id, motion.FormRow{
			TitleFunc:  title,
			DetailFunc: detail,
			Control: motion.Switch{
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
		})
	}

	return core.Group{
		motion.FormSection{
			TestID:    "settings-notifications",
			TitleFunc: sectionTitle(cx, locales.SettingsNotifications),
			Children: []core.Node{
				settingItem(cx, app, "notifications.enabled", motion.FormRow{
					TitleFunc: func() string { return locales.NotifyEnabled(cx) },
					DetailFunc: func() string {
						if prefs().Enabled {
							return locales.NotifyEnabledDetail(cx)
						}
						return locales.NotifyPausedDetail(cx)
					},
					Control: motion.Switch{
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
				}),
				settingItem(cx, app, "notifications.permission", motion.FormRow{
					TitleFunc: func() string { return locales.NotifyPermission(cx) },
					DetailFunc: func() string {
						if permission.Get() == core.NotificationsDenied {
							return locales.NotifyPermissionDeniedHint(cx)
						}
						return ""
					},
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
							return motion.Action{
								TestID:   "settings-notify-allow",
								TextFunc: func() string { return locales.NotifyPermissionAllow(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  func() { cx.RequestNotificationPermission(permission.Set) },
							}
						},
					},
				}),
				settingItem(cx, app, "notifications.play-sound", motion.FormRow{
					TitleFunc:  func() string { return locales.NotifyPlaySound(cx) },
					DetailFunc: func() string { return locales.NotifyPlaySoundDetail(cx) },
					Control: motion.Switch{
						TestID:    "settings-notify-sound",
						LabelFunc: func() string { return locales.NotifyPlaySound(cx) },
						Disabled:  disabled,
						Checked:   app.NotificationSound.Get,
						OnChange:  func(v bool) { _ = app.NotificationSound.Set(v) },
					},
				}),
				settingItem(cx, app, "notifications.sound", motion.FormRow{
					TitleFunc: func() string { return locales.NotifySound(cx) },
					Control: core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							motion.Select[string]{
								TestID:      "settings-notify-sound-picker",
								LabelFunc:   func() string { return locales.NotifySound(cx) },
								Disabled:    soundOff,
								OptionsFunc: func() []ui.Option[string] { return notificationSoundOptions(cx, prefs().Sound) },
								Value:       func() string { return prefs().Sound },
								OnChange: func(v string) {
									if v != settingsNotificationSoundFile {
										update(func(p *protocol.NotificationPreferences) { p.Sound = v })
										return
									}
									cx.PickFiles(core.PickFilesOptions{Title: locales.NotifySound(cx), Types: []string{"audio/*", ".mp3", ".wav", ".m4a", ".aac"}}, func(files []core.File, err error) {
										if err == nil && len(files) == 1 && files[0].Path != "" {
											update(func(p *protocol.NotificationPreferences) { p.Sound = files[0].Path })
										}
									})
								},
							},
							core.Show{
								When: func() bool { return prefs().Sound != protocol.NotificationSoundSystem },
								Then: func(cx *core.Scope) core.Node {
									return motion.IconButton{
										TestID:    "settings-notify-sound-preview",
										Icon:      lucide.Play,
										Size:      26,
										LabelFunc: func() string { return locales.NotifySoundPreview(cx) },
										Disabled:  soundOff,
										OnPress: func() {
											// A sound the notification plays has no volume of the app's: preview it at full volume.
											p := prefs()
											if !app.AppPlaysNotificationSound(p.Sound) {
												p.Volume = 1
											}
											app.PlayNotificationSound(p, func(err error) {
												if err != nil {
													app.NotifyError(locales.NotifySoundFailed(cx))
												}
											})
										},
									}
								},
							},
						},
					},
				}),
				core.Show{
					When: func() bool { return app.AppPlaysNotificationSound(prefs().Sound) },
					Then: func(cx *core.Scope) core.Node {
						return settingItem(cx, app, "notifications.volume", motion.FormRow{
							TitleFunc: func() string { return locales.NotifyVolume(cx) },
							Value:     func() string { return fmt.Sprintf("%d%%", int(math.Round(prefs().Volume*100))) },
							Control: ui.Slider{
								TestID:    "settings-notify-volume",
								LabelFunc: func() string { return locales.NotifyVolume(cx) },
								Min:       0,
								Max:       100,
								Step:      5,
								Disabled:  soundOff,
								Value:     func() float64 { return math.Round(prefs().Volume * 100) },
								OnChange:  func(v float64) { update(func(p *protocol.NotificationPreferences) { p.Volume = v / 100 }) },
								Style:     core.Style{Width: core.Pt(160)},
							},
						})
					},
				},
				core.Show{
					When: func() bool { return app.HasSetting("notifications.live-activity") },
					Then: func(cx *core.Scope) core.Node {
						return settingItem(cx, app, "notifications.live-activity", motion.FormRow{
							TitleFunc:  func() string { return locales.LiveActivity(cx) },
							DetailFunc: func() string { return locales.LiveActivityDetail(cx) },
							Control: motion.Switch{
								TestID:    "settings-live-activity",
								LabelFunc: func() string { return locales.LiveActivity(cx) },
								Disabled:  disabled,
								Checked:   app.Live.Enabled.Get,
								OnChange: func(v bool) {
									_ = app.Live.Enabled.Set(v)
									if v {
										requestPermission()
									}
								},
							},
						})
					},
				},
				core.Show{
					When: func() bool { return app.HasSetting("notifications.live-activity") },
					Then: func(cx *core.Scope) core.Node {
						return settingItem(cx, app, "notifications.live-approvals", motion.FormRow{
							TitleFunc: func() string { return locales.LiveApprovals(cx) },
							DetailFunc: func() string {
								if cx.Env().OS() == core.OSAndroid {
									return locales.LiveApprovalsDetailUnlocked(cx)
								}
								return locales.LiveApprovalsDetail(cx)
							},
							Control: motion.Switch{
								TestID:    "settings-live-approvals",
								LabelFunc: func() string { return locales.LiveApprovals(cx) },
								Disabled:  func() bool { return disabled() || !app.Live.Enabled.Get() },
								Checked:   app.Live.Approvals.Get,
								OnChange:  func(v bool) { _ = app.Live.Approvals.Set(v) },
							},
						})
					},
				},
				settingItem(cx, app, "notifications.test", motion.FormRow{
					TitleFunc: func() string { return locales.NotifyTest(cx) },
					Value: func() string {
						switch testResult.Get() {
						case testSent:
							return locales.NotifyTestSent(cx)
						case testNotShown:
							return locales.NotifyTestNotShown(cx)
						}
						return ""
					},
					Control: motion.Action{
						TestID:   "settings-notify-test",
						TextFunc: func() string { return locales.NotifyTestSend(cx) },
						Icon:     lucide.BellRing,
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						Disabled: disabled,
						OnPress: func() {
							testResult.Set(testPending)
							app.SendTestNotification(func(shown bool) {
								if shown {
									testResult.Set(testSent)
								} else {
									testResult.Set(testNotShown)
								}
								cx.NotificationPermission(permission.Set)
							})
						},
					},
				}),
			},
		},
		motion.FormSection{
			TitleFunc: func() string { return locales.NotifyEvents(cx) },
			Children: []core.Node{
				eventRow("session-permission",
					func() string { return locales.NotifyTitleSessionPermission(cx) },
					func() string { return locales.NotifySessionPermissionDetail(cx) },
					func(e protocol.NotificationEventPreferences) bool { return e.SessionPermission },
					func(e *protocol.NotificationEventPreferences, v bool) { e.SessionPermission = v }),
				eventRow("session-error",
					func() string { return locales.NotifySessionErrorLabel(cx) },
					func() string { return locales.NotifySessionErrorDetail(cx) },
					func(e protocol.NotificationEventPreferences) bool { return e.SessionError },
					func(e *protocol.NotificationEventPreferences, v bool) { e.SessionError = v }),
				eventRow("session-finished",
					func() string { return locales.NotifyTitleSessionFinished(cx) },
					func() string { return locales.NotifySessionFinishedDetail(cx) },
					func(e protocol.NotificationEventPreferences) bool { return e.SessionFinished },
					func(e *protocol.NotificationEventPreferences, v bool) { e.SessionFinished = v }),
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
				settingItem(cx, app, "notifications.muted-urgent", motion.FormRow{
					TitleFunc:  func() string { return locales.NotifyMutedUrgent(cx) },
					DetailFunc: func() string { return locales.NotifyMutedUrgentDetail(cx) },
					Control: motion.Switch{
						TestID:    "settings-notify-muted-urgent",
						LabelFunc: func() string { return locales.NotifyMutedUrgent(cx) },
						Disabled:  disabled,
						Checked:   func() bool { return prefs().MutedAllowUrgent },
						OnChange:  func(v bool) { update(func(p *protocol.NotificationPreferences) { p.MutedAllowUrgent = v }) },
					},
				}),
			},
		},
	}
}

// notificationSoundOptions lists the system sound, the built-in sounds and the custom file in use, if any, then the entry that picks a file.
func notificationSoundOptions(cx *core.Scope, current string) []ui.Option[string] {
	opts := []ui.Option[string]{
		{Value: protocol.NotificationSoundSystem, LabelFunc: func() string { return locales.NotifySoundSystem(cx) }},
		{Value: protocol.NotificationSoundChime, LabelFunc: func() string { return locales.NotifySoundChime(cx) }},
		{Value: protocol.NotificationSoundBell, LabelFunc: func() string { return locales.NotifySoundBell(cx) }},
		{Value: protocol.NotificationSoundPop, LabelFunc: func() string { return locales.NotifySoundPop(cx) }},
	}
	if current != protocol.NotificationSoundSystem && !protocol.NotificationSoundIsBuiltin(current) {
		opts = append(opts, ui.Option[string]{Value: current, Label: filepath.Base(current)})
	}
	return append(opts, ui.Option[string]{Value: settingsNotificationSoundFile, LabelFunc: func() string { return locales.NotifySoundFile(cx) }})
}
