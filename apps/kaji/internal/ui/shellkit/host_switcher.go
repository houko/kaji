package shellkit

import (
	"cmp"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// HostStatus names the connection to the active host (tracked).
func HostStatus(cx *core.Scope, app *state.AppState) string {
	switch app.ConnStatus.Get() {
	case "connected":
		return locales.HostConnected(cx)
	case "connecting":
		return locales.HostConnecting(cx)
	case "error":
		return locales.HostError(cx)
	}
	return locales.HostDisconnected(cx)
}

// ConnProblem says why the active host does not answer, or "" while it is connected or being dialed (tracked).
func ConnProblem(cx *core.Scope, app *state.AppState) string {
	switch {
	case app.ConnStatus.Get() != "error":
		return ""
	case app.ActiveHostNeedsPairing():
		return cmp.Or(app.ConnHelp.Get(), locales.PhonePairNeeded(cx, app.ActiveHostName()))
	}
	return cmp.Or(app.ConnHelp.Get(), app.ConnError.Get(), locales.HostError(cx))
}

// ConnRemedy is the label of what may bring the active host back, and runs it: pairing it again when nothing else helps, else dialing it once more (tracked).
func ConnRemedy(cx *core.Scope, app *state.AppState) (label string, run func()) {
	if app.ActiveHostNeedsPairing() {
		return locales.PhonePairAgain(cx), app.OpenAddHost
	}
	return locales.TimelineSyncRetry(cx), app.Reconnect
}

// HostDot is the connection to the active host as a colored dot.
func HostDot(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{
		Style: core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			color := theme.DotDanger(cx.Dark())
			switch app.ConnStatus.Get() {
			case "connected":
				color = theme.DotSuccess(cx.Dark())
			case "connecting":
				color = theme.DotWarning(cx.Dark())
			}
			return core.Style{Background: color}
		},
	}
}

// HostSwitcher is a button showing face whose menu switches hosts, pairs a device, adds a host and opens the hosts' settings.
func HostSwitcher(cx *core.Scope, app *state.AppState, testID string, trigger ui.Button, face motion.MenuFace) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	closeThen := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	active := func(id string) func() bool {
		return func() bool { return app.ActiveHostID.Get() == id }
	}
	// ConnectHost makes the host active itself, once it has dropped what belongs to the one it leaves.
	connect := func(id string, run func()) func() {
		return closeThen(func() {
			if app.ActiveHostID.GetUntracked() != id || app.ConnStatus.GetUntracked() != "connected" {
				run()
			}
		})
	}
	// waits marks a host with something that waits on the user, in the color of the most urgent.
	waits := func(id string) core.Node {
		return core.Show{
			When: func() bool { _, ok := app.Home.HostWaits(id); return ok },
			Then: func(cx *core.Scope) core.Node {
				kind := func() state.AttentionKind { k, _ := app.Home.HostWaits(id); return k }
				return core.Icon{
					TestID:    "host-waits-" + id,
					SVG:       lucide.CircleDot(),
					LabelFunc: func() string { return theme.AttentionLabel(cx, kind()) },
					Style:     core.Style{Width: core.Pt(12), Height: core.Pt(12), FlexShrink: core.NoShrink},
					StyleFunc: func() core.Style {
						return core.Style{Color: theme.AttentionColor(kind(), cx.Dark(), colors.Faint())}
					},
				}
			},
		}
	}
	return motion.Menu{
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		TestID:       testID,
		LabelFunc:    func() string { return app.ActiveHostName() + " · " + HostStatus(cx, app) },
		Trigger:      trigger,
		// The menu owns the trigger's press, so the face is a plain view.
		Face: face,
		Children: []core.Node{
			core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID },
				func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
					h := item()
					return motion.MenuItem{
						TestID:   "host-menu-" + h.ID,
						TextFunc: func() string { return item().Name },
						Trailing: waits(h.ID),
						Checked:  active(h.ID),
						OnSelect: connect(h.ID, func() { go app.ConnectHost(h) }),
					}
				}),
			core.Each(app.HubHosts.Get, func(h protocol.ConnectedHost) string { return h.ID },
				func(cx *core.Scope, item func() protocol.ConnectedHost, _ func() int) core.Node {
					h := item()
					return motion.MenuItem{
						Text:     h.Name + " (" + h.Status + ")",
						Trailing: waits(h.ID),
						Checked:  active(h.ID),
						OnSelect: connect(h.ID, func() { app.ConnectToHubHost(h) }),
					}
				}),
			core.Show{
				When: func() bool { return ConnProblem(cx, app) != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						ui.MenuSeparator{},
						core.Text{
							TestID:      "host-menu-problem",
							ContentFunc: func() string { return ConnProblem(cx, app) },
							MaxLines:    4,
							Style:       core.Style{FontSize: 12, MaxWidth: core.Pt(280), Padding: core.Symmetric(4, 10)},
							StyleFunc:   theme.Colored(colors.Danger),
						},
						motion.MenuItem{
							TestID:   "host-menu-retry",
							TextFunc: func() string { label, _ := ConnRemedy(cx, app); return label },
							Icon:     lucide.RefreshCw,
							OnSelect: closeThen(func() {
								var run func()
								cx.Untrack(func() { _, run = ConnRemedy(cx, app) })
								run()
							}),
						},
					}
				},
			},
			ui.MenuSeparator{},
			motion.MenuItem{
				TestID:   "host-menu-pair",
				TextFunc: func() string { return locales.HostPair(cx) },
				Icon:     lucide.QrCode,
				OnSelect: closeThen(func() { app.PairDialogOpen.Set(true) }),
			},
			motion.MenuItem{
				TestID:   "host-menu-add-host",
				TextFunc: func() string { return locales.HostAdd(cx) },
				Icon:     lucide.Server,
				OnSelect: closeThen(app.OpenAddHost),
			},
			motion.MenuItem{
				TextFunc: func() string { return locales.SettingsHosts(cx) + "…" },
				OnSelect: closeThen(func() {
					app.SettingsSection.Set("hosts")
					app.ActiveNav.Set(state.NavSettings)
				}),
			},
		},
	}
}
