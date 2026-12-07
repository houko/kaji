package screens

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

// A compact layout shows Bots as a phone does: the list of bots and groups as grouped rows, an open bot or group titled in the navigation bar with its actions under ⋯, and its tabs as a segmented control. A wide window keeps the desktop layout.

// groupConfirm names the destructive group action waiting on its alert ("delete" or "clear") and the group it applies to.
type groupConfirm struct{ action, groupID, name string }

// botsConfirms are the delete and clear alerts of the bot or group on screen, which its own header or, on a phone, the navigation bar's ⋯ asks for.
type botsConfirms struct {
	deleteBot *core.Signal[string]
	group     *core.Signal[groupConfirm]
}

func botsCompactMemo(cx *core.Scope) *core.Memo[bool] {
	return core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		return w > 0 && w < theme.CompactBreakpoint
	})
}

// compactPadding is a screen's content inset on a compact layout, where the desktop's 24 points waste a phone's width.
func compactPadding(compact *core.Memo[bool], wide core.Edges) func() core.Style {
	return func() core.Style {
		if compact.Get() {
			return core.Style{Padding: core.Edges{Top: 12, Right: 16, Bottom: wide.Bottom, Left: 16}}
		}
		return core.Style{Padding: wide}
	}
}

// botsPhoneTitle is the navigation bar's title on a compact layout: the open bot's or group's name, else Bots.
func botsPhoneTitle(cx *core.Scope, app *state.AppState, compact *core.Memo[bool]) func() string {
	return func() string {
		if compact.Get() {
			if g := app.Bots.SelectedGroup(); g != nil {
				return g.Name
			}
			if b := app.Bots.SelectedBot(); b != nil {
				return b.Name
			}
		}
		return locales.BotsSectionTitle(cx)
	}
}

func botsPhoneMenu(cx *core.Scope, testID string, icon func() *core.SVG, label func() string, items func(closeThen func(func()) func()) []core.Node) core.Node {
	open := core.NewSignal(cx, false)
	closeThen := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	return ui.Menu{
		TestID:       testID,
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Presentation: base.PresentSheet,
		LabelFunc:    label,
		Trigger:      ui.Button{Icon: icon, Variant: ui.ButtonGhost, Size: ui.SizeSmall, LabelFunc: label},
		Children:     items(closeThen),
	}
}

// botsPhoneAddMenu is the list's ＋: a new bot or a new group.
func botsPhoneAddMenu(cx *core.Scope, app *state.AppState) core.Node {
	return botsPhoneMenu(cx, "bots-header-add", lucide.Plus, func() string { return locales.BotsNewBot(cx) }, func(closeThen func(func()) func()) []core.Node {
		return []core.Node{
			ui.MenuItem{TestID: "bots-header-new-btn", Icon: lucide.Bot, TextFunc: func() string { return locales.BotsNewBot(cx) }, OnSelect: closeThen(func() { app.Bots.OpenNewBot("templates") })},
			ui.MenuItem{TestID: "bots-header-new-group-btn", Icon: lucide.Users, TextFunc: func() string { return locales.BotsNewGroup(cx) }, OnSelect: closeThen(func() { app.Bots.NewBotGroupOpen.Set(true) })},
		}
	})
}

// botPhoneMenu is an open bot's ⋯: look around, pause or resume, and delete.
func botPhoneMenu(cx *core.Scope, app *state.AppState, confirms botsConfirms) core.Node {
	more := func() string { return locales.WorkspaceHeaderMore(cx) }
	return botsPhoneMenu(cx, "bot-more", lucide.Ellipsis, more, func(closeThen func(func()) func()) []core.Node {
		return []core.Node{
			ui.MenuItem{
				TestID: "bot-look-around-btn",
				Icon:   lucide.Telescope,
				TextFunc: func() string {
					if b := app.Bots.SelectedBot(); b != nil && app.Bots.LookAroundRunning(b.ID) {
						return locales.BotsLookingAround(cx)
					}
					return locales.BotsLookAround(cx)
				},
				Disabled: func() bool {
					b := app.Bots.SelectedBot()
					return b == nil || app.Bots.LookAroundRunning(b.ID)
				},
				OnSelect: closeThen(func() {
					if b := app.Bots.SelectedBot(); b != nil {
						app.Bots.RunLookAround(b.ID)
					}
				}),
			},
			ui.MenuItem{
				TestID: "bot-pause-toggle-btn",
				Icon:   lucide.Pause,
				TextFunc: func() string {
					if b := app.Bots.SelectedBot(); b != nil && b.Paused {
						return locales.BotsResume(cx)
					}
					return locales.BotsPause(cx)
				},
				OnSelect: closeThen(func() {
					if b := app.Bots.SelectedBot(); b != nil {
						next := !b.Paused
						app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, Paused: &next})
					}
				}),
			},
			ui.MenuSeparator{},
			ui.MenuItem{
				TestID:   "bot-delete-btn",
				Icon:     lucide.Trash,
				Variant:  ui.MenuItemDanger,
				TextFunc: func() string { return locales.ActionDelete(cx) },
				OnSelect: closeThen(func() {
					if b := app.Bots.SelectedBot(); b != nil {
						confirms.deleteBot.Set(b.ID)
					}
				}),
			},
		}
	})
}

// botGroupPhoneMenu is an open group's ⋯: stop its running turns, clear the chat, and delete. Its settings are the Settings tab.
func botGroupPhoneMenu(cx *core.Scope, app *state.AppState, confirms botsConfirms) core.Node {
	ask := func(action string) {
		if g := app.Bots.SelectedGroup(); g != nil {
			confirms.group.Set(groupConfirm{action: action, groupID: g.ID, name: g.Name})
		}
	}
	more := func() string { return locales.WorkspaceHeaderMore(cx) }
	return botsPhoneMenu(cx, "bot-group-more", lucide.Ellipsis, more, func(closeThen func(func()) func()) []core.Node {
		return []core.Node{
			core.Show{
				When: func() bool {
					g := app.Bots.SelectedGroup()
					return g != nil && len(app.Bots.GroupActiveAgents(g.ID)) > 0
				},
				Then: func(cx *core.Scope) core.Node {
					return ui.MenuItem{
						TestID:   "bot-group-stop-btn",
						Icon:     lucide.Square,
						TextFunc: func() string { return locales.AgentStop(cx) },
						OnSelect: closeThen(func() {
							if g := app.Bots.SelectedGroup(); g != nil {
								app.Bots.StopGroup(g.ID)
							}
						}),
					}
				},
			},
			ui.MenuItem{TestID: "bot-group-clear-btn", Icon: lucide.RefreshCw, TextFunc: func() string { return locales.BotsGroupClear(cx) }, OnSelect: closeThen(func() { ask("clear") })},
			ui.MenuSeparator{},
			ui.MenuItem{TestID: "bot-group-delete-btn", Icon: lucide.Trash, Variant: ui.MenuItemDanger, TextFunc: func() string { return locales.ActionDelete(cx) }, OnSelect: closeThen(func() { ask("delete") })},
		}
	})
}

// countBubble is a needs-you count, hidden at zero.
func countBubble(cx *core.Scope, n func() int) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return n() > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style:     core.Style{Padding: core.Symmetric(1, 6), CornerRadius: 10},
				StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return strconv.Itoa(n()) }, Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: core.RGB(0xffffff)}},
				},
			}
		},
	}
}

// botsHubPhoneList is the list of bots and groups as grouped rows.
func botsHubPhoneList(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.View{
				TestID: "bots-hub-list",
				Style:  core.Style{Padding: core.Edges{Top: 12, Right: 16, Bottom: 32, Left: 16}, Gap: 24},
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(app.Bots.Bots.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return ui.FormSection{
								TitleFunc: func() string { return locales.BotsSectionTitle(cx) },
								Children: []core.Node{
									core.Each(app.Bots.SortedBots, func(b protocol.Bot) string { return b.ID },
										func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
											return ui.FormRow{
												TestID:        "bots-hub-row-" + item().Handle,
												Icon:          lucide.Bot,
												TitleFunc:     func() string { return item().Name },
												TitleMaxLines: 1,
												Below: core.Text{
													ContentFunc: func() string {
														if p := strings.TrimSpace(item().Purpose); p != "" {
															return p
														}
														return "@" + item().Handle
													},
													MaxLines:  1,
													Style:     core.Style{FontSize: 13},
													StyleFunc: ui.Colored(colors.Muted),
												},
												Control: core.View{
													Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
													Children: []core.Node{
														core.Show{
															When: func() bool { return item().IsPrimary },
															Then: func(cx *core.Scope) core.Node {
																return ui.Badge{TestID: "bots-hub-primary-badge", TextFunc: func() string { return locales.BotsPrimaryBadge(cx) }, Variant: ui.BadgeAccent}
															},
														},
														countBubble(cx, func() int { return item().NeedsYouCount }),
													},
												},
												OnPress: func() { app.Bots.SelectBot(item().ID) },
											}
										}),
								},
							}
						},
					},
					core.Show{
						When: func() bool { return len(app.Bots.Groups.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return ui.FormSection{
								TitleFunc: func() string { return locales.BotsGroupsHeading(cx) },
								Children: []core.Node{
									core.Each(app.Bots.Groups.Get, func(g protocol.BotGroup) string { return g.ID },
										func(cx *core.Scope, item func() protocol.BotGroup, _ func() int) core.Node {
											return ui.FormRow{
												TestID:        "bots-hub-group-" + item().ID,
												Icon:          lucide.Users,
												TitleFunc:     func() string { return item().Name },
												TitleMaxLines: 1,
												Control: core.Text{
													ContentFunc: func() string { return strconv.Itoa(len(item().MemberBotIDs)) },
													Style:       core.Style{FontSize: 15},
													StyleFunc:   ui.Colored(colors.Faint),
												},
												OnPress: func() { app.Bots.SelectGroup(item().ID) },
											}
										}),
								},
							}
						},
					},
				},
			},
		},
	}
}

// phoneTabs is a bot's or group's tabs as a segmented control filling the width under the navigation bar.
func phoneTabs[T comparable](cx *core.Scope, testID string, value func() T, onChange func(T), options []ui.Option[T]) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style:     core.Style{Padding: core.Edges{Top: 8, Right: 16, Bottom: 8, Left: 16}, Borders: core.Edges{Bottom: 1}},
		StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
		Children: []core.Node{
			ui.Tabs[T]{TestID: testID, Variant: ui.TabsSegmented, Equal: true, Options: options, Value: value, OnChange: onChange},
		},
	}
}

func botPhoneTabs(cx *core.Scope, app *state.AppState) core.Node {
	tab := func(t state.BotTab, label func() string) ui.Option[state.BotTab] {
		return ui.Option[state.BotTab]{Value: t, LabelFunc: label, TestID: "bot-tab-" + string(t)}
	}
	items := tab(state.BotTabItems, func() string { return locales.BotsTabItems(cx) })
	items.Trailing = countBubble(cx, func() int {
		if b := app.Bots.SelectedBot(); b != nil {
			return b.NeedsYouCount
		}
		return 0
	})
	return phoneTabs(cx, "bot-tabs", app.Bots.ActiveTab.Get, func(t state.BotTab) {
		app.Bots.ActiveTab.Set(t)
		if b := app.Bots.SelectedBot(); b != nil {
			app.Bots.LoadBotDetails(b.ID)
		}
	}, []ui.Option[state.BotTab]{
		tab(state.BotTabHome, func() string { return locales.BotsTabHome(cx) }),
		items,
		tab(state.BotTabMemory, func() string { return locales.BotsTabMemoryShort(cx) }),
		tab(state.BotTabAccess, func() string { return locales.BotsTabAccessShort(cx) }),
	})
}

func botGroupPhoneTabs(cx *core.Scope, app *state.AppState, needsYou func() int) core.Node {
	tab := func(t state.BotGroupTab, label func() string) ui.Option[state.BotGroupTab] {
		return ui.Option[state.BotGroupTab]{Value: t, LabelFunc: label, TestID: "bot-group-tab-" + string(t)}
	}
	work := tab(state.BotGroupTabWork, func() string { return locales.BotsGroupTabWork(cx) })
	work.Trailing = countBubble(cx, needsYou)
	return phoneTabs(cx, "bot-group-tabs", app.Bots.ActiveGroupTab.Get, func(t state.BotGroupTab) {
		app.Bots.ActiveGroupTab.Set(t)
		if g := app.Bots.SelectedGroup(); g != nil {
			app.Bots.LoadGroupDetails(g.ID)
		}
	}, []ui.Option[state.BotGroupTab]{
		tab(state.BotGroupTabChat, func() string { return locales.BotsGroupTabChat(cx) }),
		work,
		tab(state.BotGroupTabMemory, func() string { return locales.BotsTabMemoryShort(cx) }),
		tab(state.BotGroupTabSettings, func() string { return locales.BotsGroupTabSettingsShort(cx) }),
	})
}
