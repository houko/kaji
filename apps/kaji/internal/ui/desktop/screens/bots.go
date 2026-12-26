package screens

import (
	"fmt"
	"hash/crc32"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BotsScreen renders the Orca Bots shell header plus either the selected Bot workspace,
// the selected Bot Group chat, the Bots Hub directory (when bots/groups exist), or the empty welcome screen.
func BotsScreen(cx *core.Scope, app *state.AppState) core.Node {
	confirms := screens.NewBotsConfirms(cx)
	headerTrailing := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					return app.Bots.SelectedBot() == nil && app.Bots.SelectedGroup() == nil
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							motion.Action{
								TestID:   "bots-header-new-group-btn",
								TextFunc: func() string { return locales.BotsNewGroup(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Bots.NewBotGroupOpen.Set(true) },
							},
							motion.Action{
								TestID:   "bots-header-new-btn",
								TextFunc: func() string { return locales.BotsNewBot(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Bots.OpenNewBot("templates") },
							},
						},
					}
				},
			},
		},
	}

	return core.View{
		TestID: "screen-bots",
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Animated: motion.Swap(cx, func() {
			if app.Bots.SelectedGroupID.Get() != "" {
				app.Bots.ActiveGroupTab.Get()
			} else if app.Bots.SelectedBotID.Get() != "" {
				app.Bots.ActiveTab.Get()
			}
		})},
		Children: []core.Node{
			screens.ScreenHeader(cx, app, lucide.Crown, func() string { return locales.BotsSectionTitle(cx) }, headerTrailing),
			core.Show{
				When: func() bool { return app.Bots.SelectedGroup() != nil },
				Then: func(cx *core.Scope) core.Node { return botGroupScreen(cx, app, confirms.Group) },
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return app.Bots.SelectedBot() != nil },
						Then: func(cx *core.Scope) core.Node { return botWorkspaceScreen(cx, app, confirms.DeleteBot) },
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return len(app.Bots.Bots.Get()) > 0 || len(app.Bots.Groups.Get()) > 0 },
								Then: func(cx *core.Scope) core.Node { return botsHubListScreen(cx, app) },
								Else: func(cx *core.Scope) core.Node { return botsEmptyScreen(cx, app) },
							}
						},
					}
				},
			},
		},
	}
}

func botsHubListScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.View{
				TestID: "bots-hub-list",
				Style:  core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Top: 20, Right: 24, Bottom: 72, Left: 24}, Gap: 20},
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(app.Bots.Bots.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "guild-party", StyleFunc: func() core.Style {
									if len(app.Bots.Bots.Get()) <= 3 && len(app.Bots.Groups.Get()) == 0 {
										return core.Style{MinHeight: core.Pt(min(680, cx.Env().Window().Height*.70)), AlignItems: core.AlignCenter, AlignContent: core.AlignCenter}
									}
									return core.Style{}
								},
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 16}, Children: []core.Node{
									core.EachFunc(app.Bots.SortedBots, func(b protocol.Bot) string { return b.ID }, screens.EqualBot,
										func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
											b0 := item()
											return motion.Button{
												TestID:    "bots-hub-row-" + b0.Handle,
												LabelFunc: func() string { return item().Name },
												OnPress:   func(core.PressEvent) { app.Bots.SelectBot(item().ID) },
												Style:     core.Style{AlignItems: core.AlignCenter, Width: core.Pt(250), MaxWidth: core.Pct(100), Gap: 6, Padding: core.Symmetric(10, 8), CornerRadius: 28, Hover: &core.Style{Background: core.RGBA(0x52decc, .12)}, Gradients: []core.Gradient{core.RadialGradient(core.RGBA(0x52decc, .24), core.Transparent)}},
												Children: []core.Node{
													core.Dynamic(func(cx *core.Scope) core.Node {
														w := core.Points(162)
														if len(app.Bots.Bots.Get()) <= 3 {
															w = 230
														}
														return motion.Miniature([]string{"party-maker", "party-pilot", "party-scout"}[crc32.ChecksumIEEE([]byte(b0.ID))%3], w, w*1.4)
													}),
													core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, CornerRadius: 25, Padding: core.Symmetric(7, 14), Background: motion.Deep(), BorderWidth: 1, BorderColor: motion.Gilt()}, Children: []core.Node{
														core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FlexShrink: core.Shrink(1), FontSize: 16, Color: motion.Gilt(), FontWeight: core.FontWeightSemibold}},
														core.Show{When: func() bool { return item().NeedsYouCount > 0 }, Then: func(cx *core.Scope) core.Node {
															return motion.Badge{TextFunc: func() string { return strconv.Itoa(item().NeedsYouCount) }, Variant: ui.BadgeAccent}
														}},
													}},
													core.Text{ContentFunc: func() string { return "@" + item().Handle }, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)},
													core.Show{When: func() bool { return item().IsPrimary }, Then: func(cx *core.Scope) core.Node {
														return motion.Badge{TestID: "bots-hub-primary-badge", TextFunc: func() string { return locales.BotsPrimaryBadge(cx) }, Variant: ui.BadgeAccent}
													}},
													core.Show{When: func() bool { return strings.TrimSpace(item().Purpose) != "" }, Then: func(cx *core.Scope) core.Node {
														return core.Text{ContentFunc: func() string { return item().Purpose }, MaxLines: 2, Style: core.Style{FontSize: 13, TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(colors.Text)}
													}},
												},
											}
										}),
								}}
						},
					},
					core.Show{
						When: func() bool { return len(app.Bots.Groups.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
								theme.Textf(func() string { return locales.BotsGroupsHeading(cx) }, 15, ui.Semibold, colors.Accent),
								core.EachFunc(app.Bots.Groups.Get, func(g protocol.BotGroup) string { return g.ID }, screens.EqualBotGroup,
									func(cx *core.Scope, item func() protocol.BotGroup, _ func() int) core.Node {
										g0 := item()
										return motion.Button{
											TestID:    "bots-hub-group-" + g0.ID,
											LabelFunc: func() string { return item().Name },
											OnPress:   func(core.PressEvent) { app.Bots.SelectGroup(item().ID) },
											Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(10, 12), CornerRadius: 10, BorderWidth: 1, Gap: 10},
											StyleFunc: func() core.Style {
												return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Text()}
											},
											Children: []core.Node{
												core.View{
													Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
													Children: []core.Node{
														motion.Miniature("guild", 74, 52),
														core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold}},
													},
												},
												core.View{
													Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
													Children: []core.Node{
														core.Text{ContentFunc: func() string { return strconv.Itoa(len(item().MemberBotIDs)) }, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Faint)},
														theme.Icon(lucide.ChevronRight, 14, colors.Faint),
													},
												},
											},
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

func botsEmptyScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "bots-empty-state",
		Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24), Gap: 12},
		Children: []core.Node{
			motion.Miniature("guild", 206, 124),
			core.Text{
				ContentFunc: func() string { return locales.BotsEmptyTitle(cx) },
				Style:       core.Style{FontSize: 20, FontWeight: core.FontWeightSemibold, TextAlign: core.TextAlignCenter},
				StyleFunc:   theme.Colored(colors.Text),
			},
			core.Text{
				ContentFunc: func() string { return locales.BotsEmptyBody(cx) },
				Style:       core.Style{FontSize: 13.5, MaxWidth: core.Pt(460), TextAlign: core.TextAlignCenter},
				StyleFunc:   theme.Colored(colors.Muted),
			},
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 8},
				Children: []core.Node{
					motion.Action{
						TestID:   "bots-empty-new-btn",
						TextFunc: func() string { return locales.BotsNewBot(cx) },
						Variant:  ui.ButtonPrimary,
						OnPress:  func() { app.Bots.OpenNewBot("templates") },
					},
					motion.Action{
						TestID:   "bots-empty-import-btn",
						TextFunc: func() string { return locales.BotsModalTabImport(cx) },
						Variant:  ui.ButtonSecondary,
						OnPress:  func() { app.Bots.OpenNewBot("import") },
					},
				},
			},
		},
	}
}

func botWorkspaceScreen(cx *core.Scope, app *state.AppState, confirmDeleteID *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)

	tabBtn := func(tab state.BotTab, labelFn func() string, badgeFn func() int) core.Node {
		active := func() bool { return app.Bots.ActiveTab.Get() == tab }
		return motion.Button{
			TestID:    "bot-tab-" + string(tab),
			LabelFunc: labelFn,
			OnPress: func(core.PressEvent) {
				app.Bots.ActiveTab.Set(tab)
				if b := app.Bots.SelectedBot(); b != nil {
					app.Bots.LoadBotDetails(b.ID)
				}
			},
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        6,
				Padding:    core.Edges{Top: 8, Right: 12, Bottom: 9, Left: 12},
				Borders:    core.Edges{Bottom: 2},
			},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{
						Color:        colors.Text(),
						BorderColors: core.EdgeColors{Bottom: colors.Accent()},
					}
				}
				return core.Style{
					Color:        colors.Muted(),
					BorderColors: core.EdgeColors{Bottom: core.Transparent},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: labelFn,
					Style:       core.Style{FontSize: 13},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{FontWeight: core.FontWeightSemibold}
						}
						return core.Style{FontWeight: core.FontWeightMedium}
					},
				},
				core.Show{
					When: func() bool { return badgeFn != nil && badgeFn() > 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:     core.Style{Padding: core.Symmetric(1, 6), CornerRadius: 10},
							StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string { return strconv.Itoa(badgeFn()) },
									Style:       core.Style{FontSize: 10.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.OnAccent),
								},
							},
						}
					},
				},
			},
		}
	}

	return core.View{
		TestID: "bot-workspace",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screens.BotDeleteDialog(cx, app, confirmDeleteID),
			core.View{
				TestID: "bot-header",
				Style:  core.Style{Padding: core.Edges{Top: 16, Bottom: 0}, Borders: core.Edges{Bottom: 1}},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Right: 24, Left: 24}, Gap: 10},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 3, FlexGrow: 1, MinWidth: core.Pt(200)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													theme.Icon(lucide.Bot, 18, colors.Accent),
													core.Text{
														TestID: "bot-header-name",
														ContentFunc: func() string {
															if b := app.Bots.SelectedBot(); b != nil {
																return b.Name
															}
															return ""
														},
														Style:     core.Style{FontSize: 18, FontWeight: core.FontWeightSemibold},
														StyleFunc: theme.Colored(colors.Text),
													},
													core.Text{
														ContentFunc: func() string {
															if b := app.Bots.SelectedBot(); b != nil {
																return "@" + b.Handle
															}
															return ""
														},
														Style:     core.Style{FontSize: 13},
														StyleFunc: theme.Colored(colors.Faint),
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															return b != nil && b.IsPrimary
														},
														Then: func(cx *core.Scope) core.Node {
															return motion.Badge{
																TestID:   "bot-header-primary-badge",
																TextFunc: func() string { return locales.BotsPrimaryBadge(cx) },
																Variant:  ui.BadgeAccent,
															}
														},
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															return b != nil && b.Provider != ""
														},
														Then: func(cx *core.Scope) core.Node {
															return motion.Badge{
																TestID: "bot-header-provider-badge",
																TextFunc: func() string {
																	b := app.Bots.SelectedBot()
																	if b == nil {
																		return ""
																	}
																	label := b.Provider
																	if p := app.ProviderByID(b.Provider); p != nil && p.Label != "" {
																		label = p.Label
																	}
																	if b.Model != "" {
																		return label + " · " + b.Model
																	}
																	return label
																},
															}
														},
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															return b != nil && b.Paused
														},
														Then: func(cx *core.Scope) core.Node {
															return motion.Badge{
																TestID:   "bot-paused-badge",
																TextFunc: func() string { return locales.BotsPausedBadge(cx) },
																Variant:  ui.BadgeWarn,
															}
														},
													},
												},
											},
											core.Text{
												ContentFunc: func() string {
													if b := app.Bots.SelectedBot(); b != nil {
														return b.Purpose
													}
													return ""
												},
												MaxLines:  2,
												Style:     core.Style{FontSize: 12.5},
												StyleFunc: theme.Colored(colors.Muted),
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
										Children: []core.Node{
											motion.Action{
												TestID:   "bot-look-around-btn",
												TextFunc: func() string { return locales.BotsLookAround(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												Busy: func() bool {
													b := app.Bots.SelectedBot()
													return b != nil && app.Bots.LookAroundRunning(b.ID)
												},
												BusyLabelFunc: func() string { return locales.BotsLookingAround(cx) },
												OnPress: func() {
													if b := app.Bots.SelectedBot(); b != nil {
														app.Bots.RunLookAround(b.ID)
													}
												},
											},
											motion.Action{
												TestID: "bot-pause-toggle-btn",
												TextFunc: func() string {
													if b := app.Bots.SelectedBot(); b != nil && b.Paused {
														return locales.BotsResume(cx)
													}
													return locales.BotsPause(cx)
												},
												Variant: ui.ButtonSecondary,
												Size:    ui.SizeSmall,
												OnPress: func() {
													if b := app.Bots.SelectedBot(); b != nil {
														next := !b.Paused
														app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, Paused: &next})
													}
												},
											},
											motion.IconButton{
												TestID:    "bot-delete-btn",
												Icon:      lucide.Trash,
												LabelFunc: func() string { return locales.ActionDelete(cx) },
												OnPress: func() {
													if b := app.Bots.SelectedBot(); b != nil {
														confirmDeleteID.Set(b.ID)
													}
												},
											},
										},
									},
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4},
								Children: []core.Node{
									tabBtn(state.BotTabHome, func() string { return locales.BotsTabHome(cx) }, nil),
									tabBtn(state.BotTabItems, func() string { return locales.BotsTabItems(cx) }, func() int {
										if b := app.Bots.SelectedBot(); b != nil {
											return b.NeedsYouCount
										}
										return 0
									}),
									tabBtn(state.BotTabMemory, func() string { return locales.BotsTabMemory(cx) }, nil),
									tabBtn(state.BotTabAccess, func() string { return locales.BotsTabAccess(cx) }, nil),
								},
							},
						},
					},
				},
			},

			// Tab Content
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Gap: 20, Padding: core.Edges{Top: 20, Right: 24, Bottom: 72, Left: 24}},
						Children: []core.Node{
							core.Show{
								When: func() bool { return app.Bots.ActiveTab.Get() == state.BotTabHome },
								Then: func(cx *core.Scope) core.Node { return BotHomeTab(cx, app) },
							},
							core.Show{
								When: func() bool { return app.Bots.ActiveTab.Get() == state.BotTabItems },
								Then: func(cx *core.Scope) core.Node { return botItemsTab(cx, app) },
							},
							core.Show{
								When: func() bool { return app.Bots.ActiveTab.Get() == state.BotTabMemory },
								Then: func(cx *core.Scope) core.Node { return botMemoryTab(cx, app) },
							},
							core.Show{
								When: func() bool { return app.Bots.ActiveTab.Get() == state.BotTabAccess },
								Then: func(cx *core.Scope) core.Node { return botAccessTab(cx, app) },
							},
						},
					},
				},
			},
		},
	}
}

// botHomeMessages is what the open bot's home conversation shows (tracked): its last 30 messages, tool calls and errors.
func botHomeMessages(app *state.AppState) []protocol.TimelineRow {
	b := app.Bots.SelectedBot()
	if b == nil {
		return nil
	}
	return botMessages(app, *b)
}

func botMessages(app *state.AppState, b protocol.Bot) []protocol.TimelineRow {
	return screens.LastOf(screens.BotRows(app, b), screens.BotMessagesShown)
}

func BotHomeTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	chatPrompt := core.NewSignal(cx, "")
	pendingNewChat := core.NewSignal(cx, false)
	workerOpen := core.NewSignal(cx, false)
	workerPrompt := core.NewSignal(cx, "")
	workerProject := core.NewSignal(cx, "")

	cx.Effect(func() {
		_ = app.Bots.SelectedBotID.Get()
		cx.Untrack(func() { pendingNewChat.Set(false) })
	})
	app.ReturnUnsent(cx, func() string { return state.UnsentToBot(app.Bots.SelectedBotID.Get()) }, chatPrompt, func(u state.Unsent) { pendingNewChat.Set(u.NewChat) })

	needsYou := core.NewMemoFunc(cx, func() []protocol.BotItem {
		var out []protocol.BotItem
		for _, it := range app.Bots.Items.Get() {
			if it.Status == protocol.BotItemNeedsYou {
				out = append(out, it)
			}
		}
		return out
	}, nil)

	sendChat := func(forceNew bool) {
		b := app.Bots.SelectedBot()
		if b == nil {
			return
		}
		text := strings.TrimSpace(chatPrompt.GetUntracked())
		if text == "" {
			if forceNew {
				pendingNewChat.Set(true)
			}
			return
		}
		useNew := forceNew || pendingNewChat.GetUntracked()
		pendingNewChat.Set(false)
		app.Bots.ChatWithOptions(b.ID, text, useNew)
		chatPrompt.Set("")
	}

	homeMessages := core.NewMemoFunc(cx, func() []protocol.TimelineRow { return botHomeMessages(app) }, nil)

	homePendingPerms := core.NewMemoFunc(cx, func() []protocol.SessionPermissionRequest {
		b := app.Bots.SelectedBot()
		if b == nil {
			return nil
		}
		if ag := app.Bots.BotHomeSession(*b); ag != nil {
			return ag.PendingPermissions
		}
		return nil
	}, nil)

	workers := core.NewMemoFunc(cx, func() []protocol.SessionSnapshot {
		b := app.Bots.SelectedBot()
		if b == nil {
			return nil
		}
		return app.Bots.BotWorkers(b.ID)
	}, nil)

	// The conversation follows its newest message, as a chat does, when a message arrives or another bot is selected.
	messagesRef := &core.Ref{}
	cx.Effect(func() {
		_ = homeMessages.Get()
		cx.Post(func() { messagesRef.ScrollToEnd(false) })
	})

	return core.View{
		TestID: "bot-home-tab",
		Style:  core.Style{Gap: 18},
		Children: []core.Node{
			// Unified quick chat composer card + Delegate worker toggle
			core.View{
				Style: core.Style{Gap: 10},
				Children: []core.Node{
					core.View{
						TestID: "bot-home-chat-card",
						Style:  core.Style{CornerRadius: 12, BorderWidth: 1, Overflow: core.Hidden},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool {
									b := app.Bots.SelectedBot()
									return b != nil && b.HomeSessionID != "" && !pendingNewChat.Get()
								},
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "bot-home-session-card",
										Style:  core.Style{Padding: core.Edges{Top: 12, Right: 14, Bottom: 12, Left: 14}, Gap: 10},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
												Children: []core.Node{
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string { return locales.BotsHomeSessionTitle(cx) },
																Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold},
																StyleFunc:   theme.Colored(colors.Text),
															},
															core.Show{
																When: func() bool {
																	b := app.Bots.SelectedBot()
																	if b == nil {
																		return false
																	}
																	ag := app.Bots.BotHomeSession(*b)
																	return ag != nil && (ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing)
																},
																Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 12} },
															},
															core.Text{
																ContentFunc: func() string {
																	b := app.Bots.SelectedBot()
																	if b == nil {
																		return ""
																	}
																	if ag := app.Bots.BotHomeSession(*b); ag != nil {
																		return screens.BotSessionStatusLabel(cx, ag.Status)
																	}
																	return ""
																},
																Style:     core.Style{FontSize: 11.5},
																StyleFunc: theme.Colored(colors.Faint),
															},
														},
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															if b == nil {
																return false
															}
															ag := app.Bots.BotHomeSession(*b)
															return ag != nil && (ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing)
														},
														Then: func(cx *core.Scope) core.Node {
															return motion.Action{
																TestID:   "bot-home-stop-btn",
																TextFunc: func() string { return locales.SessionStop(cx) },
																Variant:  ui.ButtonSecondary,
																Size:     ui.SizeSmall,
																OnPress: func() {
																	if b := app.Bots.SelectedBot(); b != nil && b.HomeSessionID != "" {
																		app.Bots.StopSession(b.HomeSessionID)
																	}
																},
															}
														},
													},
												},
											},
											core.Show{
												When: func() bool { return len(homePendingPerms.Get()) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														TestID: "bot-home-permissions",
														Style:  core.Style{Gap: 6},
														Children: []core.Node{
															core.EachFunc(homePendingPerms.Get, func(p protocol.SessionPermissionRequest) string { return p.ID }, screens.EqualPermissionRequest,
																func(cx *core.Scope, item func() protocol.SessionPermissionRequest, _ func() int) core.Node {
																	p0 := item()
																	return core.View{
																		TestID: "bot-home-perm-" + p0.ID,
																		Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
																		StyleFunc: func() core.Style {
																			return core.Style{Background: colors.Surface(), BorderColor: colors.Accent()}
																		},
																		Children: []core.Node{
																			core.Text{
																				ContentFunc: func() string {
																					p := item()
																					if strings.TrimSpace(p.Command) != "" {
																						return p.ToolName + " · " + p.Command
																					}
																					if strings.TrimSpace(p.Description) != "" {
																						return p.ToolName + " · " + p.Description
																					}
																					return p.ToolName
																				},
																				Style:     core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
																				StyleFunc: theme.Colored(colors.Text),
																			},
																			core.View{
																				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
																				Children: []core.Node{
																					motion.Action{
																						TestID:   "bot-home-perm-allow-" + p0.ID,
																						TextFunc: func() string { return locales.PermissionAllowOnce(cx) },
																						Variant:  ui.ButtonPrimary,
																						Size:     ui.SizeSmall,
																						OnPress: func() {
																							if b := app.Bots.SelectedBot(); b != nil && b.HomeSessionID != "" {
																								app.ResolvePermission(b.HomeSessionID, item().ID, protocol.PermissionAllowOnce)
																							}
																						},
																					},
																					motion.Action{
																						TestID:   "bot-home-perm-always-" + p0.ID,
																						TextFunc: func() string { return locales.PermissionAllowAlways(cx) },
																						Variant:  ui.ButtonSecondary,
																						Size:     ui.SizeSmall,
																						OnPress: func() {
																							if b := app.Bots.SelectedBot(); b != nil && b.HomeSessionID != "" {
																								app.ResolvePermission(b.HomeSessionID, item().ID, protocol.PermissionAllowAlways)
																							}
																						},
																					},
																					motion.Action{
																						TestID:   "bot-home-perm-deny-" + p0.ID,
																						TextFunc: func() string { return locales.PermissionDeny(cx) },
																						Variant:  ui.ButtonGhost,
																						Size:     ui.SizeSmall,
																						OnPress: func() {
																							if b := app.Bots.SelectedBot(); b != nil && b.HomeSessionID != "" {
																								app.DenyPermission(b.HomeSessionID, item().ID, "")
																							}
																						},
																					},
																				},
																			},
																		},
																	}
																}),
														},
													}
												},
											},
											core.Show{
												When: func() bool { return len(homeMessages.Get()) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return core.Scroll{
														TestID: "bot-home-messages",
														Ref:    messagesRef,
														Style:  core.Style{MaxHeight: core.Pt(440), Width: core.Pct(100)},
														Children: []core.Node{
															core.View{
																Style: core.Style{Gap: 12, Width: core.Pct(100), MinWidth: core.Pt(0), Padding: core.Edges{Right: 4}},
																Children: []core.Node{
																	core.EachFunc(homeMessages.Get, func(r protocol.TimelineRow) string { return fmt.Sprintf("%d-%s", r.Sequence, r.Item.ID) }, screens.EqualTimelineRow,
																		func(cx *core.Scope, item func() protocol.TimelineRow, _ func() int) core.Node {
																			r0 := item()
																			switch r0.Item.Type {
																			case protocol.TimelineUserMessage:
																				// The owner's messages read as compact bubbles at the end of the row, apart from the bot's replies.
																				return core.View{
																					Style: core.Style{AlignSelf: core.AlignEnd, MaxWidth: core.Pct(80), Padding: core.Symmetric(8, 12), CornerRadius: 12},
																					StyleFunc: func() core.Style {
																						// A faint tint of the accent, which the card's surface does not wash out in either theme.
																						if cx.Dark() {
																							return core.Style{Background: core.RGBA(0x0a84ff, 0.22)}
																						}
																						return core.Style{Background: core.RGBA(0x007aff, 0.10)}
																					},
																					Children: []core.Node{
																						core.Text{
																							ContentFunc: func() string { return screens.StripBotInternalContext(item().Item.Text) },
																							Style:       core.Style{FontSize: 13},
																							StyleFunc:   theme.Colored(colors.Text),
																							Selectable:  core.SelectableOn,
																						},
																					},
																				}
																			case protocol.TimelineToolCall:
																				return core.View{
																					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8), CornerRadius: 6, BorderWidth: 1},
																					StyleFunc: func() core.Style {
																						return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
																					},
																					Children: []core.Node{
																						theme.Icon(lucide.Wrench, 12, colors.Muted),
																						core.Text{
																							ContentFunc: func() string { return item().Item.ToolName },
																							MaxLines:    1,
																							Style:       core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexShrink: core.Shrink(1)},
																							StyleFunc:   theme.Colored(colors.Muted),
																						},
																						theme.ToolStatusMark(cx, func() protocol.TimelineItem { return item().Item }),
																					},
																				}
																			case protocol.TimelineError:
																				return core.View{
																					Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 6},
																					Children: []core.Node{
																						theme.Icon(lucide.CircleAlert, 13, colors.Danger),
																						core.Text{
																							ContentFunc: func() string { return strings.TrimSpace(item().Item.Text) },
																							Style:       core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
																							StyleFunc:   theme.Colored(colors.Danger),
																						},
																					},
																				}
																			case protocol.TimelineTurnInterrupted:
																				return workspace.TurnInterruptedRow(cx, item)
																			default:
																				return reading.Text(cx, app, ui.TextView{
																					MarkdownFunc: func() string { return strings.TrimSpace(item().Item.Text) },
																					Selectable:   true,
																				})
																			}
																		}),
																},
															},
														},
													}
												},
											},
										},
									}
								},
							},
							core.Show{
								When: func() bool {
									b := app.Bots.SelectedBot()
									return b != nil && b.HomeSessionID != "" && !pendingNewChat.Get()
								},
								Then: func(cx *core.Scope) core.Node {
									return core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} }}
								},
							},
							core.View{
								Style: core.Style{Padding: core.All(10), Gap: 8},
								Children: []core.Node{
									motion.Input{
										TestID:          "bot-chat-input",
										Value:           chatPrompt.Get,
										OnChange:        chatPrompt.Set,
										OnSubmit:        func(string) { sendChat(false) },
										PlaceholderFunc: func() string { return locales.BotsChatPlaceholder(cx) },
									},
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													motion.Action{
														TestID:   "bot-worker-toggle-btn",
														Icon:     lucide.GitBranch,
														TextFunc: func() string { return locales.BotsSpawnWorker(cx) },
														Variant:  ui.ButtonSecondary,
														Size:     ui.SizeSmall,
														OnPress:  func() { workerOpen.Update(func(v bool) bool { return !v }) },
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															return b != nil && b.HomeSessionID != ""
														},
														Then: func(cx *core.Scope) core.Node {
															return motion.Action{
																TestID:   "bot-chat-new-btn",
																TextFunc: func() string { return locales.BotsNewChat(cx) },
																Variant:  ui.ButtonGhost,
																Size:     ui.SizeSmall,
																OnPress:  func() { sendChat(true) },
															}
														},
													},
												},
											},
											motion.Action{
												TestID:   "bot-chat-send-btn",
												TextFunc: func() string { return locales.BotsSendChat(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												OnPress:  func() { sendChat(false) },
											},
										},
									},
								},
							},
						},
					},

					// Inline Delegate Worker drawer
					motion.Reveal{
						When: workerOpen.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "bot-worker-panel",
								Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
										Children: []core.Node{
											core.Show{
												When: func() bool { return len(app.Projects.Get()) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return motion.Select[string]{
														TestID:   "bot-worker-project",
														Value:    workerProject.Get,
														OnChange: workerProject.Set,
														OptionsFunc: func() []ui.Option[string] {
															projs := app.Projects.Get()
															opts := make([]ui.Option[string], 0, len(projs)+1)
															opts = append(opts, ui.Option[string]{Value: "", Label: "—"})
															for _, p := range projs {
																opts = append(opts, ui.Option[string]{Value: p.ID, Label: p.Name})
															}
															return opts
														},
													}
												},
											},
											core.View{
												Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(180)},
												Children: []core.Node{
													motion.Input{
														TestID:          "bot-worker-prompt",
														Value:           workerPrompt.Get,
														OnChange:        workerPrompt.Set,
														PlaceholderFunc: func() string { return locales.BotsWorkerPromptPlaceholder(cx) },
													},
												},
											},
											motion.Action{
												TestID:   "bot-worker-spawn-btn",
												TextFunc: func() string { return locales.BotsWorkerStart(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												Busy:     app.Bots.WorkerBusy.Get,
												OnPress: func() {
													b := app.Bots.SelectedBot()
													p := strings.TrimSpace(workerPrompt.GetUntracked())
													if b == nil || p == "" {
														return
													}
													app.Bots.SpawnWorker(protocol.BotWorkerSpawnRequest{
														BotID:     b.ID,
														ProjectID: workerProject.GetUntracked(),
														Prompt:    p,
													})
													workerPrompt.Set("")
													workerOpen.Set(false)
												},
											},
										},
									},
								},
							}
						},
					},

					// Active Workers spawned by this bot
					core.Show{
						When: func() bool { return len(workers.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "bot-active-workers",
								Style:  core.Style{Gap: 6},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.BotsActiveWorkers(cx) },
										Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold},
										StyleFunc:   theme.Colored(colors.Muted),
									},
									core.EachFunc(workers.Get, func(a protocol.SessionSnapshot) string { return a.ID }, screens.EqualSessionSnapshot,
										func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
											ag0 := item()
											return motion.Button{
												TestID:    "bot-worker-row-" + ag0.ID,
												LabelFunc: func() string { return item().Title },
												OnPress: func(core.PressEvent) {
													ag := item()
													if ag.WorkspaceID != "" {
														app.SelectWorkspace(ag.WorkspaceID)
														app.SelectSession(ag.ID)
													}
												},
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(8, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Text()}
												},
												Children: []core.Node{
													core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)}},
													core.Text{ContentFunc: func() string { return screens.BotSessionStatusLabel(cx, item().Status) }, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Faint)},
												},
											}
										}),
								},
							}
						},
					},
				},
			},

			// Needs You section
			core.View{
				TestID: "bot-needs-you-section",
				Style:  core.Style{Gap: 8},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.BotsNeedsYou(cx) },
						Style:       core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold},
						StyleFunc:   theme.Colored(colors.Text),
					},
					core.Show{
						When: func() bool { return len(needsYou.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return locales.BotsNeedsYouEmpty(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   theme.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 8},
								Children: []core.Node{
									core.EachFunc(needsYou.Get, func(it protocol.BotItem) string { return it.ID }, screens.EqualBotItem,
										func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
											return botItemCard(cx, app, item, true)
										}),
								},
							}
						},
					},
				},
			},

			// Look Around Suggestions section
			core.View{
				TestID: "bot-suggestions-section",
				Style:  core.Style{Gap: 8},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.BotsLookAroundTitle(cx) },
						Style:       core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold},
						StyleFunc:   theme.Colored(colors.Text),
					},
					core.Show{
						When: func() bool { return len(app.Bots.Suggestions.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return locales.BotsLookAroundEmpty(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   theme.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 8},
								Children: []core.Node{
									core.EachFunc(app.Bots.Suggestions.Get, func(s protocol.BotSuggestion) string { return s.ID }, screens.EqualBotSuggestion,
										func(cx *core.Scope, item func() protocol.BotSuggestion, _ func() int) core.Node {
											sug := item()
											return core.View{
												TestID: "bot-suggestion-" + sug.ID,
												Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 6},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													core.Text{ContentFunc: func() string { return item().Title }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
													core.Text{ContentFunc: func() string { return protocol.PlainMarkdown(item().Reason) }, Style: core.Style{FontSize: 12.5, LineHeight: 18}, StyleFunc: theme.Colored(colors.Muted)},
													core.View{
														Style: core.Style{Direction: core.Row, Gap: 6},
														Children: []core.Node{
															motion.Action{
																TestID:   "bot-suggestion-accept-" + sug.ID,
																TextFunc: func() string { return locales.BotsSuggestionAccept(cx) },
																Variant:  ui.ButtonPrimary,
																Size:     ui.SizeSmall,
																OnPress:  func() { app.Bots.AcceptSuggestion(sug.ID) },
															},
															motion.Action{
																TestID:   "bot-suggestion-dismiss-" + sug.ID,
																TextFunc: func() string { return locales.BotsSuggestionDismiss(cx) },
																Variant:  ui.ButtonGhost,
																Size:     ui.SizeSmall,
																OnPress:  func() { app.Bots.DismissSuggestion(sug.ID) },
															},
														},
													},
												},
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

func botItemsTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	newTitle := core.NewSignal(cx, "")
	newStatus := core.NewSignal(cx, string(protocol.BotItemPlanned))

	groupSection := func(status protocol.BotItemStatus, labelFn func() string) core.Node {
		filtered := core.NewMemoFunc(cx, func() []protocol.BotItem {
			var out []protocol.BotItem
			for _, it := range app.Bots.Items.Get() {
				if it.Status == status {
					out = append(out, it)
				}
			}
			return out
		}, nil)
		return core.Show{
			When: func() bool { return len(filtered.Get()) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Gap: 6},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return fmt.Sprintf("%s (%d)", labelFn(), len(filtered.Get())) },
							Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold},
							StyleFunc:   theme.Colored(colors.Muted),
						},
						core.EachFunc(filtered.Get, func(it protocol.BotItem) string { return it.ID }, screens.EqualBotItem,
							func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
								return botItemCard(cx, app, item, status == protocol.BotItemNeedsYou)
							}),
					},
				}
			},
		}
	}

	return core.View{
		TestID: "bot-items-tab",
		Style:  core.Style{Gap: 14},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
						Children: []core.Node{
							motion.Input{
								TestID:          "bot-item-new-title",
								Value:           newTitle.Get,
								OnChange:        newTitle.Set,
								PlaceholderFunc: func() string { return locales.BotsCreateItemPlaceholder(cx) },
							},
						},
					},
					motion.Select[string]{
						TestID:   "bot-item-new-status",
						Value:    newStatus.Get,
						OnChange: newStatus.Set,
						OptionsFunc: func() []ui.Option[string] {
							return []ui.Option[string]{
								{Value: string(protocol.BotItemNeedsYou), Label: locales.BotsNeedsYou(cx)},
								{Value: string(protocol.BotItemInProgress), Label: locales.BotsInProgress(cx)},
								{Value: string(protocol.BotItemWaiting), Label: locales.BotsWaiting(cx)},
								{Value: string(protocol.BotItemPlanned), Label: locales.BotsPlanned(cx)},
							}
						},
					},
					motion.Action{
						TestID:   "bot-item-create-btn",
						TextFunc: func() string { return locales.BotsCreateItemAdd(cx) },
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress: func() {
							b := app.Bots.SelectedBot()
							title := strings.TrimSpace(newTitle.GetUntracked())
							if b == nil || title == "" {
								return
							}
							app.Bots.UpsertItem(protocol.BotItem{
								BotID:  b.ID,
								Title:  title,
								Status: protocol.BotItemStatus(newStatus.GetUntracked()),
							})
							newTitle.Set("")
						},
					},
				},
			},
			groupSection(protocol.BotItemNeedsYou, func() string { return locales.BotsNeedsYou(cx) }),
			groupSection(protocol.BotItemInProgress, func() string { return locales.BotsInProgress(cx) }),
			groupSection(protocol.BotItemWaiting, func() string { return locales.BotsWaiting(cx) }),
			groupSection(protocol.BotItemPlanned, func() string { return locales.BotsPlanned(cx) }),
			groupSection(protocol.BotItemClosed, func() string { return locales.BotsClosed(cx) }),
		},
	}
}

func botItemCard(cx *core.Scope, app *state.AppState, item func() protocol.BotItem, showReplyBox bool) core.Node {
	colors := ui.ColorsOf(cx)
	it0 := item()
	replyVal := core.NewSignal(cx, "")
	handoffTarget := core.NewSignal(cx, "")

	otherBots := core.NewMemoFunc(cx, func() []protocol.Bot {
		curBotID := item().BotID
		var out []protocol.Bot
		for _, b := range app.Bots.Bots.Get() {
			if b.ID != curBotID {
				out = append(out, b)
			}
		}
		return out
	}, nil)

	return core.View{
		TestID: "bot-item-" + it0.ID,
		Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							it := item()
							return fmt.Sprintf("#%d %s", it.Number, it.Title)
						},
						Style:     core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, MinWidth: core.Pt(140)},
						StyleFunc: theme.Colored(colors.Text),
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(otherBots.Get()) > 0 && item().Status != protocol.BotItemClosed },
								Then: func(cx *core.Scope) core.Node {
									return motion.Select[string]{
										TestID: "bot-item-handoff-" + it0.ID,
										Value:  handoffTarget.Get,
										OnChange: func(targetID string) {
											if targetID == "" {
												return
											}
											handoffTarget.Set("")
											app.Bots.ReassignItem(it0.ID, "bot", targetID, "")
										},
										OptionsFunc: func() []ui.Option[string] {
											bots := otherBots.Get()
											opts := make([]ui.Option[string], 0, len(bots)+1)
											opts = append(opts, ui.Option[string]{Value: "", Label: locales.BotsHandOffSelect(cx)})
											for _, ob := range bots {
												opts = append(opts, ui.Option[string]{Value: ob.ID, Label: "@" + ob.Handle})
											}
											return opts
										},
									}
								},
							},
							motion.Action{
								TestID:   "bot-item-reassign-owner-" + it0.ID,
								TextFunc: func() string { return locales.BotsReassignOwner(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Bots.ReassignItem(it0.ID, "owner", "", "") },
							},
							core.Show{
								When: func() bool { return item().Status != protocol.BotItemClosed },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID:   "bot-item-close-" + it0.ID,
										TextFunc: func() string { return locales.BotsCloseItem(cx) },
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress: func() {
											cp := item()
											cp.Status = protocol.BotItemClosed
											app.Bots.UpsertItem(cp)
										},
									}
								},
							},
							motion.IconButton{
								TestID:    "bot-item-delete-" + it0.ID,
								Icon:      lucide.Trash,
								LabelFunc: func() string { return locales.ActionDelete(cx) },
								OnPress:   func() { app.Bots.DeleteItem(it0.ID) },
							},
						},
					},
				},
			},
			core.Show{
				When: func() bool { return strings.TrimSpace(item().WaitReason) != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return locales.BotsWaiting(cx) + ": " + item().WaitReason },
						Style:       core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium},
						StyleFunc:   theme.Colored(colors.Accent),
					}
				},
			},
			core.Show{
				When: func() bool { return strings.TrimSpace(item().Summary) != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return item().Summary },
						Style:       core.Style{FontSize: 12.5},
						StyleFunc:   theme.Colored(colors.Muted),
					}
				},
			},
			core.Show{
				When: func() bool { return len(item().Comments) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 4, Padding: core.Edges{Left: 8}, Borders: core.Edges{Left: 2}},
						StyleFunc: func() core.Style {
							return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}}
						},
						Children: []core.Node{
							core.EachFunc(func() []protocol.BotItemComment { return item().Comments }, func(c protocol.BotItemComment) string { return c.ID }, screens.EqualBotItemComment,
								func(cx *core.Scope, ci func() protocol.BotItemComment, _ func() int) core.Node {
									c := ci()
									return core.Text{
										Content:   fmt.Sprintf("%s: %s", c.AuthorName, c.Body),
										Style:     core.Style{FontSize: 12},
										StyleFunc: theme.Colored(colors.Muted),
									}
								}),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return len(item().SuggestedReplies) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
						Children: []core.Node{
							core.Each(func() []string { return item().SuggestedReplies }, func(s string) string { return s },
								func(cx *core.Scope, opt func() string, idx func() int) core.Node {
									return motion.Action{
										TestID:   fmt.Sprintf("bot-item-reply-chip-%s-%d", it0.ID, idx()),
										TextFunc: opt,
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.Bots.ReplyItem(it0.ID, opt()) },
									}
								}),
						},
					}
				},
			},
			motion.Reveal{
				When: func() bool { return showReplyBox },
				Then: func(cx *core.Scope) core.Node {
					sendReply := func() {
						txt := strings.TrimSpace(replyVal.GetUntracked())
						if txt == "" {
							return
						}
						app.Bots.ReplyItem(it0.ID, txt)
						replyVal.Set("")
					}
					app.ReturnUnsent(cx, func() string { return state.UnsentToItem(it0.ID) }, replyVal, nil)
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									motion.Input{
										TestID:          "bot-item-reply-input-" + it0.ID,
										Value:           replyVal.Get,
										OnChange:        replyVal.Set,
										OnSubmit:        func(string) { sendReply() },
										PlaceholderFunc: func() string { return locales.BotsReplyPlaceholder(cx) },
									},
								},
							},
							motion.Action{
								TestID:   "bot-item-reply-send-" + it0.ID,
								TextFunc: func() string { return locales.BotsSendReply(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  sendReply,
							},
						},
					}
				},
			},
		},
	}
}

func botMemoryTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	soulDraft, memDraft := screens.BotMemoryDrafts(cx, app)
	topicSlug := core.NewSignal(cx, "")
	topicBody := core.NewSignal(cx, "")
	skillSlug := core.NewSignal(cx, "")
	skillBody := core.NewSignal(cx, "")

	return core.View{
		TestID: "bot-memory-tab",
		Style:  core.Style{Gap: 16},
		Children: []core.Node{
			// Disk folder path indicator.
			core.Show{
				When: func() bool {
					s := app.Bots.Memory.Get()
					return s != nil && s.Dir != ""
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
						},
						Children: []core.Node{
							core.Text{
								TestID: "bot-memory-dir",
								ContentFunc: func() string {
									if s := app.Bots.Memory.Get(); s != nil {
										return locales.BotsFolderLabel(cx) + ": " + s.Dir
									}
									return ""
								},
								MaxLines:  1,
								Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
								StyleFunc: theme.Colored(colors.Faint),
							},
							motion.IconButton{
								Icon:      lucide.Copy,
								Size:      22,
								LabelFunc: func() string { return locales.ActionCopy(cx) },
								OnPress: func() {
									if s := app.Bots.Memory.Get(); s != nil && s.Dir != "" {
										cx.SetClipboard(s.Dir)
									}
								},
							},
						},
					}
				},
			},

			// Soul editor
			core.View{
				Style: core.Style{Gap: 6},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.Text{ContentFunc: func() string { return locales.BotsSoulTitle(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
							motion.Action{
								TestID:   "bot-soul-save-btn",
								TextFunc: func() string { return locales.ActionSave(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress: func() {
									if b := app.Bots.SelectedBot(); b != nil {
										app.Bots.SaveSoul(b.ID, soulDraft.GetUntracked())
									}
								},
							},
						},
					},
					motion.Input{
						TestID:    "bot-soul-editor",
						Value:     soulDraft.Get,
						OnChange:  soulDraft.Set,
						Multiline: true,
						Style:     core.Style{Height: core.Pt(140), FontFamily: ui.Mono},
					},
				},
			},

			// Memory editor + Upkeep + Undo
			core.View{
				Style: core.Style{Gap: 6},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.Text{ContentFunc: func() string { return locales.BotsMemoryTitle(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
								Children: []core.Node{
									motion.Action{
										TestID:   "bot-memory-upkeep-btn",
										TextFunc: func() string { return locales.BotsMemoryUpkeep(cx) },
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										Busy:     app.Bots.UpkeepBusy.Get,
										OnPress: func() {
											if b := app.Bots.SelectedBot(); b != nil {
												app.Bots.RunMemoryUpkeep(b.ID)
											}
										},
									},
									core.Show{
										When: func() bool {
											s := app.Bots.Memory.Get()
											return s != nil && s.CanUndoMemory
										},
										Then: func(cx *core.Scope) core.Node {
											return motion.Action{
												TestID:   "bot-memory-undo-btn",
												TextFunc: func() string { return locales.BotsMemoryUndo(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress: func() {
													if b := app.Bots.SelectedBot(); b != nil {
														app.Bots.UndoMemory(b.ID)
													}
												},
											}
										},
									},
									motion.Action{
										TestID:   "bot-memory-save-btn",
										TextFunc: func() string { return locales.ActionSave(cx) },
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											if b := app.Bots.SelectedBot(); b != nil {
												app.Bots.SaveMemory(b.ID, memDraft.GetUntracked())
											}
										},
									},
								},
							},
						},
					},
					motion.Input{
						TestID:    "bot-memory-editor",
						Value:     memDraft.Get,
						OnChange:  memDraft.Set,
						Multiline: true,
						Style:     core.Style{Height: core.Pt(130), FontFamily: ui.Mono},
					},
					core.Show{
						When: func() bool {
							s := app.Bots.Memory.Get()
							return s != nil && strings.TrimSpace(s.LastMemoryDiff) != ""
						},
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID: "bot-memory-diff",
								ContentFunc: func() string {
									if s := app.Bots.Memory.Get(); s != nil {
										return s.LastMemoryDiff
									}
									return ""
								},
								Style:     core.Style{FontSize: 11.5},
								StyleFunc: theme.Colored(colors.Faint),
							}
						},
					},
				},
			},

			// Topics CRUD
			core.View{
				Style: core.Style{Gap: 6},
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return locales.BotsTopicsTitle(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
					core.Show{
						When: func() bool {
							s := app.Bots.Memory.Get()
							return s != nil && len(s.Topics) > 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 4},
								Children: []core.Node{
									core.Each(func() []protocol.BotMemoryTopic {
										if s := app.Bots.Memory.Get(); s != nil {
											return s.Topics
										}
										return nil
									}, func(t protocol.BotMemoryTopic) string { return t.Slug },
										func(cx *core.Scope, item func() protocol.BotMemoryTopic, _ func() int) core.Node {
											t0 := item()
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													motion.Button{
														TestID:    "bot-topic-edit-" + t0.Slug,
														LabelFunc: func() string { return "memory/" + item().Slug + ".md" },
														OnPress: func(core.PressEvent) {
															cur := item()
															topicSlug.Set(cur.Slug)
															topicBody.Set(cur.Content)
														},
														Style: core.Style{Gap: 3, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Width: core.Pct(100), AlignItems: core.AlignStretch},
														Children: []core.Node{
															core.Text{ContentFunc: func() string { return "memory/" + item().Slug + ".md" }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, FontFamily: ui.Mono}, StyleFunc: theme.Colored(colors.Text)},
															core.Text{ContentFunc: func() string { return protocol.PreviewText(protocol.PlainMarkdown(item().Content)) }, MaxLines: 2, Style: core.Style{FontSize: 12, Width: core.Pct(100)}, StyleFunc: theme.Colored(colors.Muted)},
														},
													},
													motion.IconButton{
														TestID:    "bot-topic-delete-" + t0.Slug,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															if b := app.Bots.SelectedBot(); b != nil {
																app.Bots.SaveTopic(b.ID, item().Slug, "")
															}
														},
													},
												},
											}
										}),
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pt(160), FlexShrink: core.NoShrink},
								Children: []core.Node{
									motion.Input{TestID: "bot-topic-slug", Value: topicSlug.Get, OnChange: topicSlug.Set, PlaceholderFunc: func() string { return locales.BotsTopicSlugPlaceholder(cx) }},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									motion.Input{
										TestID:   "bot-topic-content",
										Value:    topicBody.Get,
										OnChange: topicBody.Set,
										OnSubmit: func(string) {
											if b := app.Bots.SelectedBot(); b != nil && strings.TrimSpace(topicSlug.GetUntracked()) != "" {
												app.Bots.SaveTopic(b.ID, topicSlug.GetUntracked(), topicBody.GetUntracked())
												topicSlug.Set("")
												topicBody.Set("")
											}
										},
										PlaceholderFunc: func() string { return locales.BotsTopicContentPlaceholder(cx) },
									},
								},
							},
							core.View{
								Style: core.Style{FlexShrink: core.NoShrink},
								Children: []core.Node{
									motion.Action{
										TestID:   "bot-topic-save-btn",
										TextFunc: func() string { return locales.ActionSave(cx) },
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											if b := app.Bots.SelectedBot(); b != nil && strings.TrimSpace(topicSlug.GetUntracked()) != "" {
												app.Bots.SaveTopic(b.ID, topicSlug.GetUntracked(), topicBody.GetUntracked())
												topicSlug.Set("")
												topicBody.Set("")
											}
										},
									},
								},
							},
						},
					},
				},
			},

			// Skills CRUD
			core.View{
				TestID: "bot-skills-list",
				Style:  core.Style{Gap: 6},
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return locales.BotsSkillsTitle(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
					core.Show{
						When: func() bool {
							s := app.Bots.Memory.Get()
							return s != nil && len(s.Skills) > 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 4},
								Children: []core.Node{
									core.Each(func() []protocol.BotSkillFile {
										if s := app.Bots.Memory.Get(); s != nil {
											return s.Skills
										}
										return nil
									}, func(sk protocol.BotSkillFile) string { return sk.Slug },
										func(cx *core.Scope, item func() protocol.BotSkillFile, _ func() int) core.Node {
											sk0 := item()
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													motion.Button{
														TestID:    "bot-skill-edit-" + sk0.Slug,
														LabelFunc: func() string { return "skills/" + item().Slug + "/SKILL.md" },
														OnPress: func(core.PressEvent) {
															cur := item()
															skillSlug.Set(cur.Slug)
															skillBody.Set(cur.Content)
														},
														Style: core.Style{Gap: 3, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Width: core.Pct(100), AlignItems: core.AlignStretch},
														Children: []core.Node{
															core.Text{ContentFunc: func() string { return "skills/" + item().Slug + "/SKILL.md" }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, FontFamily: ui.Mono}, StyleFunc: theme.Colored(colors.Text)},
															core.Text{ContentFunc: func() string { return protocol.PreviewText(protocol.PlainMarkdown(item().Content)) }, MaxLines: 2, Style: core.Style{FontSize: 12, Width: core.Pct(100)}, StyleFunc: theme.Colored(colors.Muted)},
														},
													},
													motion.IconButton{
														TestID:    "bot-skill-delete-" + sk0.Slug,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															if b := app.Bots.SelectedBot(); b != nil {
																app.Bots.SaveSkill(b.ID, item().Slug, "")
															}
														},
													},
												},
											}
										}),
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pt(160), FlexShrink: core.NoShrink},
								Children: []core.Node{
									motion.Input{TestID: "bot-skill-slug", Value: skillSlug.Get, OnChange: skillSlug.Set, PlaceholderFunc: func() string { return locales.BotsSkillSlugPlaceholder(cx) }},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									motion.Input{
										TestID:   "bot-skill-content",
										Value:    skillBody.Get,
										OnChange: skillBody.Set,
										OnSubmit: func(string) {
											if b := app.Bots.SelectedBot(); b != nil && strings.TrimSpace(skillSlug.GetUntracked()) != "" {
												app.Bots.SaveSkill(b.ID, skillSlug.GetUntracked(), skillBody.GetUntracked())
												skillSlug.Set("")
												skillBody.Set("")
											}
										},
										PlaceholderFunc: func() string { return locales.BotsSkillContentPlaceholder(cx) },
									},
								},
							},
							core.View{
								Style: core.Style{FlexShrink: core.NoShrink},
								Children: []core.Node{
									motion.Action{
										TestID:   "bot-skill-save-btn",
										TextFunc: func() string { return locales.ActionSave(cx) },
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											if b := app.Bots.SelectedBot(); b != nil && strings.TrimSpace(skillSlug.GetUntracked()) != "" {
												app.Bots.SaveSkill(b.ID, skillSlug.GetUntracked(), skillBody.GetUntracked())
												skillSlug.Set("")
												skillBody.Set("")
											}
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func botAccessTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	connKind := core.NewSignal(cx, string(protocol.BotConnectorSlack))
	connTarget := core.NewSignal(cx, "")
	connToken := core.NewSignal(cx, "")
	accessSource := core.NewSignal(cx, string(protocol.BotConnectorSlack))
	accessPrincipal := core.NewSignal(cx, "")
	accessName := core.NewSignal(cx, "")

	return core.View{
		TestID: "bot-access-tab",
		Style:  core.Style{Gap: 20},
		Children: []core.Node{
			screens.BotProfileSection(cx, app),

			// Connectors
			core.View{
				Style: core.Style{Gap: 8},
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return locales.BotsConnectorsTitle(cx) }, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							motion.Select[string]{
								TestID:   "bot-connector-kind",
								Value:    connKind.Get,
								OnChange: connKind.Set,
								Options:  screens.ConnectorKindsOf(cx, app),
							},
							screens.ChatToken(connKind, connToken, core.Style{FlexGrow: 1, MinWidth: core.Pt(160)}),
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									motion.Input{TestID: "bot-connector-target", Value: connTarget.Get, OnChange: connTarget.Set, PlaceholderFunc: func() string { return screens.ConnectorTargetHint(cx, connKind.Get()) }},
								},
							},
							motion.Action{
								TestID:   "bot-connector-add-btn",
								TextFunc: func() string { return locales.BotsConnectorAdd(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								Disabled: func() bool { return screens.TokenMissing(connKind.Get(), connToken.Get()) },
								OnPress: func() {
									if b := app.Bots.SelectedBot(); b != nil {
										app.Bots.UpsertConnector(protocol.BotConnector{
											BotID:         b.ID,
											Kind:          protocol.BotConnectorKind(connKind.GetUntracked()),
											Enabled:       true,
											ChannelOrRepo: strings.TrimSpace(connTarget.GetUntracked()),
											SigningSecret: screens.ConnectorToken(connKind.GetUntracked(), connToken.GetUntracked()),
										}, nil)
										connTarget.Set("")
										connToken.Set("")
									}
								},
							},
						},
					},
					core.Show{
						When: func() bool { return app.Bots.RotatedWebhookSecret.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "bot-rotated-secret-banner",
								Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Accent()}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
										Children: []core.Node{
											core.Text{ContentFunc: func() string { return locales.BotsConnectorNewSecret(cx) }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Accent)},
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 6},
												Children: []core.Node{
													motion.Action{
														TestID:   "bot-secret-copy-btn",
														TextFunc: func() string { return locales.BotsCopySecret(cx) },
														Variant:  ui.ButtonSecondary,
														Size:     ui.SizeSmall,
														OnPress:  func() { cx.SetClipboard(app.Bots.RotatedWebhookSecret.GetUntracked()) },
													},
													motion.Action{
														TestID:   "bot-secret-dismiss-btn",
														TextFunc: func() string { return locales.BotsDismissBanner(cx) },
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														OnPress:  func() { app.Bots.RotatedWebhookSecret.Set("") },
													},
												},
											},
										},
									},
									core.Text{ContentFunc: app.Bots.RotatedWebhookSecret.Get, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Text)},
								},
							}
						},
					},
					core.EachFunc(app.Bots.Connectors.Get, func(c protocol.BotConnector) string { return c.ID }, screens.EqualBotConnector,
						func(cx *core.Scope, item func() protocol.BotConnector, _ func() int) core.Node {
							c0 := item()
							connChecked, connPressed, connFailed := screens.PressedSwitch(cx, func() bool { return item().Enabled })
							return core.View{
								TestID: "bot-connector-row-" + c0.ID,
								Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(160)},
												Children: []core.Node{
													motion.Badge{
														TextFunc: func() string { return strings.ToUpper(string(item().Kind)) },
													},
													core.Text{
														ContentFunc: func() string {
															handle := ""
															if b := app.Bots.SelectedBot(); b != nil {
																handle = b.Handle
															}
															return screens.LocalizedConnectorHint(cx, item(), handle)
														},
														Style:     core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
														StyleFunc: theme.Colored(colors.Text),
													},
												},
											},
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
												Children: []core.Node{
													core.Show{
														When: func() bool { return item().WebhookURL != "" },
														Then: func(cx *core.Scope) core.Node {
															return motion.Action{
																TestID:   "bot-connector-rotate-" + c0.ID,
																TextFunc: func() string { return locales.BotsConnectorRotateKey(cx) },
																Variant:  ui.ButtonSecondary,
																Size:     ui.SizeSmall,
																OnPress: func() {
																	c := item()
																	app.Bots.RotateConnectorKey(c.BotID, c.ID)
																},
															}
														},
													},
													motion.Switch{
														TestID:    "bot-connector-enabled-" + c0.ID,
														LabelFunc: func() string { return strings.ToUpper(string(item().Kind)) + " " + locales.ProviderEnabled(cx) },
														Checked:   connChecked,
														OnChange: func(v bool) {
															cp := item()
															cp.Enabled = v
															connPressed(v)
															app.Bots.UpsertConnector(cp, connFailed)
														},
													},
													motion.IconButton{
														TestID:    "bot-connector-delete-" + c0.ID,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															c := item()
															app.Bots.DeleteConnector(c.BotID, c.ID)
														},
													},
												},
											},
										},
									},
									screens.ChatConnectorState(cx, app, item, func(id string, text func() string, press func()) core.Node {
										return motion.Action{TestID: id, TextFunc: text, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: press}
									}),
									core.Show{
										When: func() bool { return item().WebhookURL != "" },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(4, 8), CornerRadius: 6, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Surface()}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															c := item()
															if c.WebhookKeyHint != "" {
																return c.WebhookURL + " · " + c.WebhookKeyHint
															}
															return c.WebhookURL
														},
														MaxLines:  1,
														Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
														StyleFunc: theme.Colored(colors.Faint),
													},
													motion.Action{
														TestID:   "bot-connector-copy-url-" + c0.ID,
														Icon:     lucide.Copy,
														TextFunc: func() string { return locales.BotsCopyUrl(cx) },
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														OnPress:  func() { cx.SetClipboard(item().WebhookURL) },
													},
												},
											}
										},
									},
								},
							}
						}),
				},
			},

			// Who Can Ask
			core.View{
				TestID: "bot-who-can-ask-section",
				Style:  core.Style{Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						Children: []core.Node{
							core.Text{ContentFunc: func() string { return locales.BotsWhoCanAskTitle(cx) }, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
							motion.Action{
								TestID:   "bot-keep-only-me-btn",
								TextFunc: func() string { return locales.BotsKeepOnlyMe(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress: func() {
									if b := app.Bots.SelectedBot(); b != nil {
										app.Bots.KeepOnlyMe(b.ID)
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexShrink: core.NoShrink},
								Children: []core.Node{
									motion.Select[string]{
										TestID:   "bot-access-source",
										Value:    accessSource.Get,
										OnChange: accessSource.Set,
										Options:  screens.AccessSourcesOf(cx, app),
									},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(140)},
								Children: []core.Node{
									motion.Input{TestID: "bot-access-principal", Value: accessPrincipal.Get, OnChange: accessPrincipal.Set, PlaceholderFunc: func() string { return locales.BotsAccessPrincipalPlaceholder(cx) }},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(120)},
								Children: []core.Node{
									motion.Input{TestID: "bot-access-name", Value: accessName.Get, OnChange: accessName.Set, PlaceholderFunc: func() string { return locales.BotsAccessNamePlaceholder(cx) }},
								},
							},
							core.View{
								Style: core.Style{FlexShrink: core.NoShrink},
								Children: []core.Node{
									motion.Action{
										TestID:   "bot-access-add-btn",
										TextFunc: func() string { return locales.BotsWhoCanAskAdd(cx) },
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											b := app.Bots.SelectedBot()
											p := strings.TrimSpace(accessPrincipal.GetUntracked())
											if b == nil || p == "" {
												return
											}
											app.Bots.AddAccessRule(protocol.BotAccessRule{
												BotID:       b.ID,
												Source:      protocol.BotConnectorKind(accessSource.GetUntracked()),
												Principal:   p,
												DisplayName: strings.TrimSpace(accessName.GetUntracked()),
											})
											accessPrincipal.Set("")
											accessName.Set("")
										},
									},
								},
							},
						},
					},
					core.Show{
						When: func() bool { return len(app.Bots.AccessRules.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "bot-who-can-ask-empty",
								ContentFunc: func() string { return locales.BotsWhoCanAskEmpty(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   theme.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 6},
								Children: []core.Node{
									core.EachFunc(app.Bots.AccessRules.Get, func(r protocol.BotAccessRule) string { return r.ID }, screens.EqualBotAccessRule,
										func(cx *core.Scope, item func() protocol.BotAccessRule, _ func() int) core.Node {
											r := item()
											return core.View{
												TestID: "bot-access-rule-" + r.ID,
												Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															r := item()
															if strings.TrimSpace(r.DisplayName) != "" {
																return fmt.Sprintf("%s · %s (%s)", r.Source, r.Principal, r.DisplayName)
															}
															return fmt.Sprintf("%s · %s", r.Source, r.Principal)
														},
														Style:     core.Style{FontSize: 12.5},
														StyleFunc: theme.Colored(colors.Text),
													},
													motion.IconButton{
														TestID:    "bot-access-rule-delete-" + r.ID,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															r := item()
															app.Bots.RemoveAccessRule(r.BotID, r.ID)
														},
													},
												},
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
