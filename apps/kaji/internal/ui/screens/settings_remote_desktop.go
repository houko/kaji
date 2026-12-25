package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteDesktopSettings is the host's switch for remote control and, while it is on, the OS grants it needs with a way to ask for them.
func remoteDesktopSettings(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	cx.Untrack(rd.RefreshStatus)
	cx.Cleanup(rd.StopWatchingGrants)
	grantRow := func(grant string, title func() string, perm func(*protocol.RemoteDesktopStatus) string) core.Node {
		colors := ui.ColorsOf(cx)
		value := func() string {
			s := rd.Status.Get()
			if s == nil {
				return ""
			}
			return perm(s)
		}
		return motion.FormRow{
			TitleFunc: title,
			// The request shows on the host, out of sight of someone who set out from another device.
			DetailFunc: func() string {
				if _, _, remote := app.ActiveHostLocation(); remote && value() == protocol.RemoteDesktopPermDenied {
					return locales.SettingsRemoteDesktopAsksOnHost(cx, app.ActiveHostName())
				}
				return ""
			},
			Control: core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					theme.Textf(func() string {
						switch value() {
						case protocol.RemoteDesktopPermGranted:
							return locales.SettingsRemoteDesktopGranted(cx)
						case protocol.RemoteDesktopPermNotNeeded:
							return locales.SettingsRemoteDesktopNotNeeded(cx)
						}
						return locales.SettingsRemoteDesktopDenied(cx)
					}, 12.5, ui.Regular, colors.Muted),
					core.Show{
						When: func() bool { return value() == protocol.RemoteDesktopPermDenied },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{TestID: "settings-remote-desktop-request-" + grant, TextFunc: func() string { return locales.SettingsRemoteDesktopRequest(cx) }, Size: ui.SizeSmall, Variant: ui.ButtonSecondary, OnPress: func() { rd.RequestGrant(grant) }}
						},
					},
				},
			},
		}
	}
	return core.View{
		Children: []core.Node{
			settingItem(cx, app, "general.remote-desktop", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsRemoteDesktop(cx) },
				DetailFunc: func() string { return locales.SettingsRemoteDesktopDetail(cx) },
				Control: motion.Switch{
					TestID:   "settings-remote-desktop-switch",
					Checked:  func() bool { return app.DaemonConfig.Get().RemoteDesktop },
					Disabled: func() bool { return !rd.Supported() },
					OnChange: rd.SetEnabled,
				},
			}),
			settingItem(cx, app, "general.session-computer-use", motion.FormRow{
				TitleFunc:  func() string { return locales.SettingsSessionComputerUse(cx) },
				DetailFunc: func() string { return locales.SettingsSessionComputerUseDetail(cx) },
				Control: motion.Switch{
					TestID:   "settings-session-computer-use-switch",
					Checked:  func() bool { return app.DaemonConfig.Get().SessionComputerUse },
					Disabled: func() bool { return !rd.Supported() },
					OnChange: rd.SetSessionsEnabled,
				},
			}),
			// The grants serve both switches: what another device sees and does, and what a session does.
			core.Show{
				When: func() bool {
					s := rd.Status.Get()
					cfg := app.DaemonConfig.Get()
					return (cfg.RemoteDesktop || cfg.SessionComputerUse) && s != nil && s.Supported
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Children: []core.Node{
							grantRow(protocol.RemoteDesktopGrantScreen, func() string { return locales.SettingsRemoteDesktopScreen(cx) }, func(s *protocol.RemoteDesktopStatus) string { return s.ScreenPermission }),
							grantRow(protocol.RemoteDesktopGrantInput, func() string { return locales.SettingsRemoteDesktopInput(cx) }, func(s *protocol.RemoteDesktopStatus) string { return s.InputPermission }),
						},
					}
				},
			},
		},
	}
}
