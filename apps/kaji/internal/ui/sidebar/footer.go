package sidebar

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// footerNarrow is the footer width under which its destinations show their icons alone.
const footerNarrow = 232

// sidebarFooter is the sidebar's foot: the destinations (Fleet, Automations, Settings and More with the rest), the usage bar, and the host switcher with a dot for the host's notices.
func sidebarFooter(cx *core.Scope, app *state.AppState, onDismiss func(), withStripe bool) core.Node {
	colors := ui.ColorsOf(cx)
	width := core.NewSignal(cx, core.Points(0))
	narrow := func() bool { w := width.Get(); return w > 0 && w < footerNarrow }
	dismiss := func() {
		if onDismiss != nil {
			onDismiss()
		}
	}
	selectNav := func(sec state.NavSection) func() {
		return func() {
			app.ActiveNav.Set(sec)
			dismiss()
		}
	}
	return core.View{
		TestID:   "sidebar-footer",
		OnLayout: func(b core.Bounds) { width.Set(b.Size.Width) },
		Style: core.Style{
			Borders:    core.Edges{Top: 1},
			Padding:    core.Edges{Top: 6, Right: 8, Bottom: 8, Left: 8},
			Gap:        4,
			FlexShrink: core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
		},
		Children: []core.Node{
			core.Show{When: func() bool { return !withStripe }, Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Gap: 1},
					StyleFunc: func() core.Style {
						if narrow() {
							return core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween}
						}
						return core.Style{Direction: core.Column}
					},
					Children: []core.Node{
						navItem(cx, app, narrow, "nav-fleet", lucide.LayoutGrid, func() string { return locales.NavFleet(cx) }, "nav.fleet",
							func() bool { return app.ActiveNav.Get() == state.NavFleet }, selectNav(state.NavFleet)),
						navItem(cx, app, narrow, "nav-automations", lucide.Timer, func() string { return locales.NavAutomations(cx) }, "",
							func() bool { return app.ActiveNav.Get() == state.NavAutomations }, selectNav(state.NavAutomations)),
						navItem(cx, app, narrow, "nav-settings", lucide.Settings, func() string { return locales.NavSettings(cx) }, "settings.open",
							func() bool { return app.ActiveNav.Get() == state.NavSettings }, selectNav(state.NavSettings)),
						moreMenu(cx, app, narrow, dismiss, false),
					},
				}
			}},
			usageview.SidebarSummary(cx, app, func() {
				app.UsageOpen.Set(true)
				dismiss()
			}),
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					hostSwitcher(cx, app),
					notices(cx, app),
				},
			},
		},
	}
}

// navItem is one of the footer's destinations: its icon and name on a line of its own, or its icon alone at a narrow width, where a tooltip names it with its key. shortcut is the action that opens it, "" for none.
func navItem(cx *core.Scope, app *state.AppState, narrow func() bool, testID string, icon func() *core.SVG, label func() string, shortcut string, selected func() bool, onPress func()) core.Node {
	colors := ui.ColorsOf(cx)
	tip := label
	if shortcut != "" {
		tip = shortcuts.Tooltip(cx, app, shortcut)
	}
	button := motion.Button{
		TestID:    testID,
		LabelFunc: label,
		OnPress:   func(core.PressEvent) { onPress() },
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(5, 8), CornerRadius: 7, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			if selected() {
				return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
			}
			return core.Style{Color: colors.Muted()}
		},
		Children: []core.Node{
			ui.Icon(icon, 15, ui.Inherited),
			core.Show{
				When: func() bool { return !narrow() },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 13, FlexShrink: core.Shrink(1)}}
				},
			},
		},
	}
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if narrow() {
			return ui.Tooltip{TestID: testID + "-tip", TextFunc: tip, Trigger: button}
		}
		return button
	})
}

// moreMenu is the footer's More: the destinations and host actions used less often.
func moreMenu(cx *core.Scope, app *state.AppState, narrow func() bool, dismiss func(), hasProjectsButton bool) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	item := func(testID string, icon func() *core.SVG, label func() string, run func()) core.Node {
		return motion.MenuItem{TestID: testID, TextFunc: label, Icon: icon, OnSelect: func() {
			open.Set(false)
			run()
		}}
	}
	label := func() string { return locales.NavMore(cx) }
	menu := motion.Menu{
		TestID:       "nav-more",
		LabelFunc:    label,
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		// The menu owns the trigger's press, so the face is a plain view.
		Face: motion.MenuFace{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(5, 8), CornerRadius: 7, MinWidth: core.Pt(0)},
			StyleFunc: func() core.Style {
				if !hasProjectsButton && app.ActiveNav.Get() == state.NavProjects {
					return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
				}
				return core.Style{Color: colors.Muted()}
			},
			Children: []core.Node{
				ui.Icon(lucide.Ellipsis, 15, ui.Inherited),
				core.Show{
					When: func() bool { return !narrow() },
					Then: func(cx *core.Scope) core.Node {
						return core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 13, FlexShrink: core.Shrink(1)}}
					},
				},
			},
		},
		Children: []core.Node{
			item("nav-projects", lucide.FolderGit2, func() string { return locales.NavProjects(cx) }, func() {
				app.ActiveNav.Set(state.NavProjects)
				dismiss()
			}),
			item("nav-import-session", lucide.ClockFading, func() string { return locales.ImportSessionTitle(cx) }, func() { app.ImportSessionOpen.Set(true) }),
			ui.MenuSeparator{},
			item("nav-more-pair", lucide.QrCode, func() string { return locales.HostPair(cx) }, func() { app.PairDialogOpen.Set(true) }),
			item("nav-more-add-host", lucide.Server, func() string { return locales.HostAdd(cx) }, func() { app.AddHostOpen.Set(true) }),
			item("nav-more-remote-desktop", lucide.Monitor, func() string { return locales.NavRemoteDesktop(cx) }, app.RemoteDesktop.Show),
		},
	}
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if narrow() {
			return shellkit.IconTip(cx, "nav-more-tip", label, open.Get, menu)
		}
		return menu
	})
}

// hostSwitcher is the active host with its connection dot; its menu switches hosts, pairs a device, adds a host and opens the hosts' settings.
func hostSwitcher(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	statusColor := func() core.Color {
		switch app.ConnStatus.Get() {
		case "connected":
			return theme.DotSuccess(cx.Dark())
		case "connecting":
			return theme.DotWarning(cx.Dark())
		default:
			return theme.DotDanger(cx.Dark())
		}
	}
	closeThen := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	return motion.Menu{
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		TestID:       "btn-host-status",
		LabelFunc:    app.ActiveHostName,
		Trigger:      ui.Button{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
		// The menu owns the trigger's press, so the face is a plain view.
		Face: motion.MenuFace{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexGrow: 1, MinWidth: core.Pt(0), Padding: core.Symmetric(5, 8), Overflow: core.Hidden},
			Children: []core.Node{
				core.View{
					Style:     core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, FlexShrink: core.NoShrink},
					StyleFunc: func() core.Style { return core.Style{Background: statusColor()} },
				},
				core.Text{
					ContentFunc: app.ActiveHostName,
					MaxLines:    1,
					Style:       core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
				},
				ui.Icon(lucide.ChevronsUpDown, 12, colors.Muted),
			},
		},
		Children: []core.Node{
			core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID },
				func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
					h := item()
					return motion.MenuItem{
						Text: h.Name,
						OnSelect: closeThen(func() {
							app.ActiveHostID.Set(h.ID)
							app.ConnectHost(h)
						}),
					}
				}),
			core.Each(app.HubHosts.Get, func(h protocol.ConnectedHost) string { return h.ID },
				func(cx *core.Scope, item func() protocol.ConnectedHost, _ func() int) core.Node {
					h := item()
					return motion.MenuItem{
						Text:     h.Name + " (" + h.Status + ")",
						OnSelect: closeThen(func() { app.ConnectToHubHost(h) }),
					}
				}),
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
				OnSelect: closeThen(func() { app.AddHostOpen.Set(true) }),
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

// keepAwakeShown, pressureShown and updateShown report whether each of the host's notices has something to say (tracked).
func keepAwakeShown(app *state.AppState) bool {
	return app.ConnStatus.Get() == "connected" && app.Lifecycle.KeepAwake.Get().Active
}

func pressureShown(app *state.AppState) bool { return app.Resources.Notice() != nil }

func updateShown(app *state.AppState) bool {
	return app.Lifecycle.Updates.Current.Get().Phase != "" && app.ActiveHostID.Get() == "local"
}

// notices is a dotted bell beside the host switcher while the host has something to say (its daemon holds the computer awake, it runs short of memory, disk or CPU, or the local daemon has an update pending), opening them as a list; nothing while it has none. Its color is the most pressing notice's.
func notices(cx *core.Scope, app *state.AppState) core.Node {
	tone := func() core.Color {
		if pressureShown(app) || updateShown(app) {
			return theme.StatusWarning(cx.Dark())
		}
		return theme.DotWarning(cx.Dark())
	}
	return core.Show{
		When: func() bool { return keepAwakeShown(app) || pressureShown(app) || updateShown(app) },
		Then: func(cx *core.Scope) core.Node {
			// The list's open state lives as long as the bell: a bell that hides (its notices cleared, or the host disconnected) and comes back starts closed instead of opening the list by itself, after an Escape that found nothing to close while it was gone.
			open := core.NewSignal(cx, false)
			label := func() string { return locales.SidebarNotices(cx) }
			// The bell is an icon alone at every width.
			return shellkit.IconTip(cx, "sidebar-notices-tip", label, open.Get, ui.Popover{
				TestID:       "sidebar-notices",
				LabelFunc:    label,
				Open:         open.Get,
				OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
				Placement:    core.PlaceTop,
				Trigger: ui.Button{
					Variant:   ui.ButtonGhost,
					Size:      ui.SizeSmall,
					Side:      26,
					Icon:      lucide.BellDot,
					IconSize:  14,
					Tint:      tone,
					LabelFunc: label,
				},
				Style: core.Style{Width: core.Pt(300), Padding: core.All(4), Gap: 2},
				Children: []core.Node{
					keepAwakeIndicator(cx, app, func() { open.Set(false) }),
					hostPressureNotice(cx, app, func() { open.Set(false) }),
					daemonUpdateNotice(cx, app, func() { open.Set(false) }),
				},
			})
		},
	}
}
