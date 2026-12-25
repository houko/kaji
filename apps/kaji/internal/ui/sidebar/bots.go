package sidebar

import (
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// botsSidebarSection renders the collapsible Orca Bots & Bot Groups list in the left sidebar.
// It is hidden automatically when Bots are disabled in Settings, and on the phone's Spaces page while there are no bots or groups, since More → Bots creates them there.
func botsSidebarSection(cx *core.Scope, app *state.AppState, onDismiss func(), compact bool) core.Node {
	colors := ui.ColorsOf(cx)
	collapsed := core.NewSignal(cx, false)

	return core.Show{
		When: func() bool {
			return app.Bots.Enabled() && (!compact || len(app.Bots.SortedBots()) > 0 || len(app.Bots.Groups.Get()) > 0)
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "sidebar-bots-section",
				Style:  core.Style{Gap: 2, Padding: core.Edges{Top: 6, Bottom: 4}},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Padding:        core.Symmetric(2, 6),
						},
						Children: []core.Node{
							motion.Button{
								TestID:    "sidebar-bots-toggle",
								LabelFunc: func() string { return locales.BotsSectionTitle(cx) },
								OnPress:   func(core.PressEvent) { collapsed.Update(func(v bool) bool { return !v }) },
								Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
								Children: []core.Node{
									core.Show{
										When: collapsed.Get,
										Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.ChevronRight, 12, colors.Faint) },
										Else: func(cx *core.Scope) core.Node { return theme.Icon(lucide.ChevronDown, 12, colors.Faint) },
									},
									core.Text{
										ContentFunc: func() string { return strings.ToUpper(locales.BotsSectionTitle(cx)) },
										Style:       core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, LetterSpacing: 0.4},
										StyleFunc:   theme.Colored(colors.Faint),
									},
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
								Children: []core.Node{
									motion.IconButton{
										TestID:    "sidebar-bots-new-group",
										Icon:      lucide.Users,
										LabelFunc: func() string { return locales.BotsNewGroup(cx) },
										OnPress:   func() { app.Bots.NewBotGroupOpen.Set(true) },
									},
									motion.IconButton{
										TestID:    "sidebar-bots-new",
										Icon:      lucide.Plus,
										LabelFunc: func() string { return locales.BotsNewBot(cx) },
										OnPress:   func() { app.Bots.OpenNewBot("templates") },
									},
								},
							},
						},
					},
					motion.Reveal{
						When: func() bool { return !collapsed.Get() },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 2},
								Children: []core.Node{
									core.EachFunc(app.Bots.SortedBots, func(b protocol.Bot) string { return b.ID }, equalBot,
										func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
											return botSidebarRow(cx, app, item, onDismiss)
										}),
									core.EachFunc(app.Bots.Groups.Get, func(g protocol.BotGroup) string { return g.ID }, equalBotGroup,
										func(cx *core.Scope, item func() protocol.BotGroup, _ func() int) core.Node {
											return botGroupSidebarRow(cx, app, item, onDismiss)
										}),
								},
							}
						},
					},
				},
			}
		},
	}
}

func botSidebarRow(cx *core.Scope, app *state.AppState, item func() protocol.Bot, onDismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	b0 := item()
	isSelected := func() bool {
		return app.ActiveNav.Get() == state.NavBotHub && app.Bots.SelectedBotID.Get() == item().ID
	}
	return motion.Button{
		TestID:    "sidebar-bot-" + b0.Handle,
		LabelFunc: func() string { return item().Name },
		OnPress: func(core.PressEvent) {
			app.Bots.SelectBot(item().ID)
			if onDismiss != nil {
				onDismiss()
			}
		},
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(5, 8),
			CornerRadius:   8,
			Gap:            8,
		},
		StyleFunc: func() core.Style {
			if isSelected() {
				return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
			}
			return core.Style{Color: colors.Muted()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					theme.Icon(lucide.Bot, 14, theme.Inherited),
					core.Text{
						ContentFunc: func() string { return item().Name },
						MaxLines:    1,
						Style:       core.Style{FontSize: 13, FlexGrow: 1, FlexShrink: core.Shrink(1)},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Show{
						When: func() bool { return item().IsPrimary },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "sidebar-bot-primary-badge",
								Style:  core.Style{Padding: core.Symmetric(1, 5), CornerRadius: 6, BorderWidth: 1},
								StyleFunc: func() core.Style {
									return core.Style{
										Background:  ui.Alpha(colors.Accent(), 0.14),
										BorderColor: ui.Alpha(colors.Accent(), 0.32),
									}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.BotsPrimaryShort(cx) },
										Style:       core.Style{FontSize: 10, FontWeight: core.FontWeightSemibold},
										StyleFunc:   theme.Colored(colors.Accent),
									},
								},
							}
						},
					},
					core.Show{
						When: func() bool { return item().NeedsYouCount > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "sidebar-bot-needs-you-" + b0.Handle,
								Style:  core.Style{Padding: core.Symmetric(1, 6), CornerRadius: 10},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Accent()}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return strconv.Itoa(item().NeedsYouCount) },
										Style:       core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.OnAccent),
									},
								},
							}
						},
					},
					core.Show{
						When: func() bool { return item().Paused && item().NeedsYouCount == 0 },
						Then: func(cx *core.Scope) core.Node {
							return theme.Icon(lucide.Pause, 11, colors.Faint)
						},
					},
				},
			},
		},
	}
}

func botGroupSidebarRow(cx *core.Scope, app *state.AppState, item func() protocol.BotGroup, onDismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	g0 := item()
	isSelected := func() bool {
		return app.ActiveNav.Get() == state.NavBotHub && app.Bots.SelectedGroupID.Get() == item().ID
	}
	return motion.Button{
		TestID:    "sidebar-bot-group-" + g0.ID,
		LabelFunc: func() string { return item().Name },
		OnPress: func(core.PressEvent) {
			app.Bots.SelectGroup(item().ID)
			if onDismiss != nil {
				onDismiss()
			}
		},
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(5, 8),
			CornerRadius:   8,
			Gap:            8,
		},
		StyleFunc: func() core.Style {
			if isSelected() {
				return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
			}
			return core.Style{Color: colors.Muted()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					theme.Icon(lucide.Users, 14, theme.Inherited),
					core.Text{
						ContentFunc: func() string { return item().Name },
						MaxLines:    1,
						Style:       core.Style{FontSize: 13, FlexGrow: 1, FlexShrink: core.Shrink(1)},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(app.Bots.GroupActiveSessions(item().ID)) > 0 },
						Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 10} },
					},
					core.Text{
						ContentFunc: func() string { return strconv.Itoa(len(item().MemberBotIDs)) },
						Style:       core.Style{FontSize: 11},
						StyleFunc:   theme.Colored(colors.Faint),
					},
				},
			},
		},
	}
}
