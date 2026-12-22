package screens

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A compact layout shows Bots as a phone does: one list of bots and groups, and an open bot or group as a page with its actions under ⋯, its tabs as a segmented control and the message field at its foot. A wide window keeps the desktop layout.

// groupConfirm names the destructive group action waiting on its alert ("delete" or "clear") and the group it applies to.
type groupConfirm struct{ action, groupID, name string }

// botsConfirms are the delete and clear alerts of the bot or group on screen, which its own header or, on a phone, the page header's ⋯ asks for, and what else that ⋯ starts on an open bot's page.
type botsConfirms struct {
	deleteBot *core.Signal[string]
	group     *core.Signal[groupConfirm]
	// newChat makes the next message to the bot open a new chat, and worker shows the sheet that delegates a task.
	newChat, worker *core.Signal[bool]
}

func newBotsConfirms(cx *core.Scope) botsConfirms {
	return botsConfirms{deleteBot: core.NewSignal(cx, ""), group: core.NewSignal(cx, groupConfirm{}), newChat: core.NewSignal(cx, false), worker: core.NewSignal(cx, false)}
}

// botsPhoneTitle is the page header's title on a compact layout: the open bot's or group's name, else Bots.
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

func phoneMenu(cx *core.Scope, testID string, icon func() *core.SVG, label func() string, items func(closeThen func(func()) func()) []core.Node) core.Node {
	open := core.NewSignal(cx, false)
	closeThen := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	return motion.Menu{
		TestID:       testID,
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		LabelFunc:    label,
		Trigger:      ui.Button{LabelFunc: label, Style: core.Style{Width: core.Pt(phone.Target), Height: core.Pt(phone.Target)}},
		Face:         phone.IconMenuFace(cx, icon),
		Children:     items(closeThen),
	}
}

// botPhoneMenu is an open bot's ⋯: a new chat, a task for a worker, look around, pause or resume, and delete.
func botPhoneMenu(cx *core.Scope, app *state.AppState, confirms botsConfirms) core.Node {
	more := func() string { return locales.WorkspaceHeaderMore(cx) }
	return phoneMenu(cx, "bot-more", lucide.Ellipsis, more, func(closeThen func(func()) func()) []core.Node {
		return []core.Node{
			core.Show{
				When: func() bool {
					b := app.Bots.SelectedBot()
					return b != nil && b.HomeAgentID != ""
				},
				Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{TestID: "bot-chat-new-btn", Icon: lucide.MessageCirclePlus, TextFunc: func() string { return locales.BotsNewChat(cx) }, OnSelect: closeThen(func() {
						app.Bots.ActiveTab.Set(state.BotTabHome)
						confirms.newChat.Set(true)
					})}
				},
			},
			motion.MenuItem{TestID: "bot-worker-toggle-btn", Icon: lucide.GitBranch, TextFunc: func() string { return locales.BotsSpawnWorker(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnSelect: closeThen(func() { confirms.worker.Set(true) })},
			motion.MenuItem{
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
			motion.MenuItem{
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
			motion.MenuItem{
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
	return phoneMenu(cx, "bot-group-more", lucide.Ellipsis, more, func(closeThen func(func()) func()) []core.Node {
		return []core.Node{
			core.Show{
				When: func() bool {
					g := app.Bots.SelectedGroup()
					return g != nil && len(app.Bots.GroupActiveAgents(g.ID)) > 0
				},
				Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{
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
			motion.MenuItem{TestID: "bot-group-clear-btn", Icon: lucide.RefreshCw, TextFunc: func() string { return locales.BotsGroupClear(cx) }, OnSelect: closeThen(func() { ask("clear") })},
			ui.MenuSeparator{},
			motion.MenuItem{TestID: "bot-group-delete-btn", Icon: lucide.Trash, Variant: ui.MenuItemDanger, TextFunc: func() string { return locales.ActionDelete(cx) }, OnSelect: closeThen(func() { ask("delete") })},
		}
	})
}

// botBadge is a bot's status in the list: what waits for the owner first, then what its agent is doing.
func botBadge(app *state.AppState, b protocol.Bot) phone.Badge {
	ag := app.Bots.BotHomeAgent(b)
	switch {
	case ag != nil && len(ag.PendingPermissions) > 0:
		return phone.Approve
	case b.NeedsYouCount > 0:
		return phone.Question
	case ag != nil && ag.Status == protocol.AgentStatusError:
		return phone.Failed
	case botAgentBusy(ag) || b.ActiveWorkers > 0:
		return phone.Working
	}
	return phone.NoBadge
}

func botAgentBusy(ag *protocol.AgentSnapshot) bool {
	return ag != nil && (ag.Status == protocol.AgentStatusRunning || ag.Status == protocol.AgentStatusInitializing)
}

// botAvatar is the bot's agent as every list draws it.
func botAvatar(cx *core.Scope, app *state.AppState, bot func() protocol.Bot, size core.Points, badge func() phone.Badge) phone.Avatar {
	return phone.Avatar{Name: func() string { return bot().Name }, Size: size, Badge: badge, Logo: func() *core.SVG {
		b := bot()
		return theme.ProviderIcon(cx, b.Provider, app.ProviderExtends(b.Provider))()
	}}
}

// botsHubPhoneList is the bots and, under them, the groups.
func botsHubPhoneList(cx *core.Scope, app *state.AppState) core.Node {
	few := func() bool { return len(app.Bots.Bots.Get())+len(app.Bots.Groups.Get()) <= 6 }
	list := phone.Column("bots-hub-list",
		core.View{Style: core.Style{Padding: core.Edges{Top: 6}}, Children: []core.Node{core.Each(app.Bots.SortedBots, func(b protocol.Bot) string { return b.ID }, func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
			return phone.Lined(cx, phone.Row{
				TestID: "bots-hub-row-" + item().Handle,
				LabelFunc: func() string {
					label := item().Name
					if n := item().NeedsYouCount; n > 0 {
						label += ", " + locales.BotsNeedsYou(cx) + " " + strconv.Itoa(n)
					}
					return label
				},
				Avatar: botAvatar(cx, app, item, 0, func() phone.Badge { return botBadge(app, item()) }),
				Title:  func() string { return item().Name },
				Place: func() string {
					switch b := item(); {
					case b.Paused:
						return locales.BotsPausedBadge(cx)
					case b.IsPrimary:
						return locales.BotsPrimaryBadge(cx)
					}
					return ""
				},
				Detail: func() string {
					if p := strings.TrimSpace(item().Purpose); p != "" {
						return p
					}
					return "@" + item().Handle
				},
				Quiet:   func() bool { return botBadge(app, item()) == phone.NoBadge },
				Roomy:   few,
				OnPress: func() { app.Bots.SelectBot(item().ID) },
			})
		})}},
		core.Show{When: func() bool { return len(app.Bots.Groups.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{Children: []core.Node{
				phone.SectionHeader(cx, func() string { return locales.BotsGroupsHeading(cx) }, nil),
				core.View{Children: []core.Node{core.Each(app.Bots.Groups.Get, func(g protocol.BotGroup) string { return g.ID }, func(cx *core.Scope, item func() protocol.BotGroup, _ func() int) core.Node {
					active := core.NewMemoFunc(cx, func() []protocol.AgentSnapshot { return app.Bots.GroupActiveAgents(item().ID) }, nil)
					badge := func() phone.Badge {
						for _, ag := range active.Get() {
							if len(ag.PendingPermissions) > 0 {
								return phone.Approve
							}
						}
						if len(active.Get()) > 0 {
							return phone.Working
						}
						return phone.NoBadge
					}
					return phone.Lined(cx, phone.Row{
						TestID: "bots-hub-group-" + item().ID,
						Avatar: phone.Avatar{Name: func() string { return item().Name }, Logo: lucide.Users, Badge: badge},
						Title:  func() string { return item().Name },
						Detail: func() string {
							var names []string
							for _, id := range item().MemberBotIDs {
								for _, b := range app.Bots.Bots.Get() {
									if b.ID == id {
										names = append(names, b.Name)
									}
								}
							}
							return strings.Join(names, " · ")
						},
						Quiet:   func() bool { return badge() == phone.NoBadge },
						Roomy:   few,
						OnPress: func() { app.Bots.SelectGroup(item().ID) },
					})
				})}},
			}}
		}},
	)
	list.OnRefresh = app.Bots.Refresh
	return list
}

func botsPhoneEmpty(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { return phone.Online(app) }, Then: func(cx *core.Scope) core.Node {
		return phone.Empty(cx, "bots-empty-state", lucide.Bot, func() string { return locales.BotsEmptyTitle(cx) }, func() string { return locales.BotsEmptyBody(cx) },
			phone.Button{TestID: "bots-empty-new-btn", Kind: phone.Primary, Text: func() string { return locales.BotsNewBot(cx) }, OnPress: func() { app.Bots.OpenNewBot("templates") }},
			phone.Button{TestID: "bots-empty-import-btn", Text: func() string { return locales.BotsModalTabImport(cx) }, OnPress: func() { app.Bots.OpenNewBot("import") }},
		)
	}, Else: func(cx *core.Scope) core.Node { return phone.Unreached(cx, app) }}
}

// counted is a tab's label with how many of its items wait for the owner.
func counted(label string, n int) string {
	if n == 0 {
		return label
	}
	return label + " " + strconv.Itoa(n)
}

// phoneTabs is a bot's or group's tabs under its page header.
func phoneTabs(tabs core.Node) core.Node {
	return core.View{Style: core.Style{Padding: core.Edges{Top: 4, Right: phone.Inset, Bottom: 8, Left: phone.Inset}, Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{tabs}}
}

func botPhoneTabs(cx *core.Scope, app *state.AppState) core.Node {
	return phoneTabs(phone.Segments(cx, "bot-tab-", []state.BotTab{state.BotTabHome, state.BotTabItems, state.BotTabMemory, state.BotTabAccess}, func(t state.BotTab) string {
		switch t {
		case state.BotTabItems:
			n := 0
			if b := app.Bots.SelectedBot(); b != nil {
				n = b.NeedsYouCount
			}
			return counted(locales.BotsTabItems(cx), n)
		case state.BotTabMemory:
			return locales.BotsTabMemoryShort(cx)
		case state.BotTabAccess:
			return locales.BotsTabAccessShort(cx)
		}
		return locales.BotsTabHome(cx)
	}, func(t state.BotTab) string { return string(t) }, app.Bots.ActiveTab.Get, func(t state.BotTab) {
		app.Bots.ActiveTab.Set(t)
		if b := app.Bots.SelectedBot(); b != nil {
			app.Bots.LoadBotDetails(b.ID)
		}
	}))
}

func botGroupPhoneTabs(cx *core.Scope, app *state.AppState, needsYou func() int) core.Node {
	return phoneTabs(phone.Segments(cx, "bot-group-tab-", []state.BotGroupTab{state.BotGroupTabChat, state.BotGroupTabWork, state.BotGroupTabMemory, state.BotGroupTabSettings}, func(t state.BotGroupTab) string {
		switch t {
		case state.BotGroupTabWork:
			return counted(locales.BotsGroupTabWork(cx), needsYou())
		case state.BotGroupTabMemory:
			return locales.BotsTabMemoryShort(cx)
		case state.BotGroupTabSettings:
			return locales.BotsGroupTabSettingsShort(cx)
		}
		return locales.BotsGroupTabChat(cx)
	}, func(t state.BotGroupTab) string { return string(t) }, app.Bots.ActiveGroupTab.Get, func(t state.BotGroupTab) {
		app.Bots.ActiveGroupTab.Set(t)
		if g := app.Bots.SelectedGroup(); g != nil {
			app.Bots.LoadGroupDetails(g.ID)
		}
	}))
}
