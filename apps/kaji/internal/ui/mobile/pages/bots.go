package pages

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	"strconv"
	"strings"
	// The phone's pages of a bot and of a group: who it is and the actions under ⋯ in the header, the tabs as a segmented control, and the message field at the foot. The Team tab lists them.
	prefsui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/preferences"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
)

// PhoneBot is the page of the selected bot, whose ID is id.
func PhoneBot(cx *core.Scope, app *state.AppState, id string) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		confirms := screens.NewBotsConfirms(cx)
		// The page keeps its bot on its way out, when nothing is selected any more.
		kept := protocol.Bot{ID: id}
		bot := core.NewMemoFunc(cx, func() protocol.Bot {
			if b := botNamed(app, id); b.Name != "" {
				kept = b
			}
			return kept
		}, nil).Get
		return core.View{TestID: "bot-workspace", Style: phone.Fill, Children: []core.Node{
			phone.PushHeader{
				Title:   func() string { return bot().Name },
				Detail:  func() string { return botAbout(cx, app, bot()) },
				Avatar:  phone.FaceAvatar{Size: phone.AvatarThread, Face: func() string { return phone.BotFace(app, bot()) }, Badge: func() phone.Badge { return botBadge(app, bot()) }},
				TitleID: "bot-about", OnTitle: func() { app.Shell.OpenContact(id) },
				Lined: true, Trailing: botPhoneMenu(cx, app, confirms), Back: phone.Back(cx, app),
			},
			core.Show{When: func() bool { return bot().Name != "" }, Then: func(cx *core.Scope) core.Node { return botPhonePage(cx, app, bot, confirms) }, Else: func(cx *core.Scope) core.Node {
				return core.Show{When: func() bool { return !phone.Online(app) }, Then: func(cx *core.Scope) core.Node { return phone.Unreached(cx, app) }}
			}},
			screens.BotDeleteDialog(cx, app, confirms.DeleteBot),
		}}
	})
}

// PhoneGroup is the page of the selected bot group, whose ID is id.
func PhoneGroup(cx *core.Scope, app *state.AppState, id string) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		confirms, g := screens.NewBotsConfirms(cx), screens.NewBotGroupPage(cx, app)
		var kept protocol.BotGroup
		var with []protocol.Bot
		group := core.NewMemoFunc(cx, func() protocol.BotGroup {
			if sel := app.Bots.SelectedGroup(); sel != nil && sel.ID == id {
				kept = *sel
			}
			return kept
		}, nil).Get
		members := g.Members
		g.Members = core.NewMemoFunc(cx, func() []protocol.Bot {
			if app.Bots.SelectedGroupID.Get() == id {
				with = members.Get()
			}
			return with
		}, nil)
		return core.View{TestID: "bot-group-screen", Style: phone.Fill, Children: []core.Node{
			phone.PushHeader{
				Title: func() string { return group().Name },
				Detail: func() string {
					var names []string
					for _, b := range g.Members.Get() {
						names = append(names, b.Name)
					}
					return strings.Join(names, " · ")
				},
				Avatar: groupFaces(cx, app, phone.AvatarThread, g.Members.Get, nil),
				Lined:  true, Trailing: botGroupPhoneMenu(cx, app, confirms), Back: phone.Back(cx, app),
			},
			core.Show{When: func() bool { return group().ID != "" }, Then: func(cx *core.Scope) core.Node { return botGroupPhonePage(cx, app, g) }, Else: func(cx *core.Scope) core.Node {
				return core.Show{When: func() bool { return !phone.Online(app) }, Then: func(cx *core.Scope) core.Node { return phone.Unreached(cx, app) }}
			}},
			screens.BotGroupConfirmDialog(cx, app, confirms.Group, g.ReplyTo),
		}}
	})
}

// botAbout is a bot's session and model, and how it stands in the company when that is out of the ordinary.
func botAbout(cx *core.Scope, app *state.AppState, b protocol.Bot) string {
	session := b.Provider
	if p := app.ProviderByID(b.Provider); p != nil && p.Label != "" {
		session = p.Label
	}
	var parts []string
	if b.Paused {
		parts = append(parts, locales.BotsPausedBadge(cx))
	}
	if b.IsPrimary {
		parts = append(parts, locales.BotsPrimaryBadge(cx))
	}
	for _, s := range []string{session, b.Model} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " · ")
}

// botPhoneMenu is an open bot's ⋯: a new chat, a task for a worker, look around, pause or resume, and delete.
func botPhoneMenu(cx *core.Scope, app *state.AppState, confirms screens.BotsConfirms) core.Node {
	more := func() string { return locales.WorkspaceHeaderMore(cx) }
	return prefsui.PhoneMenu(cx, "bot-more", lucide.Ellipsis, more, func(closeThen func(func()) func()) []core.Node {
		return []core.Node{
			core.Show{
				When: func() bool {
					b := app.Bots.SelectedBot()
					return b != nil && b.HomeSessionID != ""
				},
				Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{TestID: "bot-chat-new-btn", Icon: lucide.MessageCirclePlus, TextFunc: func() string { return locales.BotsNewChat(cx) }, OnSelect: closeThen(func() {
						app.Bots.ActiveTab.Set(state.BotTabHome)
						confirms.NewChat.Set(true)
					})}
				},
			},
			motion.MenuItem{TestID: "bot-worker-toggle-btn", Icon: lucide.GitBranch, TextFunc: func() string { return locales.BotsSpawnWorker(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnSelect: closeThen(func() { confirms.Worker.Set(true) })},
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
						confirms.DeleteBot.Set(b.ID)
					}
				}),
			},
		}
	})
}

// botGroupPhoneMenu is an open group's ⋯: stop its running turns, clear the chat, and delete. Its settings are the Settings tab.
func botGroupPhoneMenu(cx *core.Scope, app *state.AppState, confirms screens.BotsConfirms) core.Node {
	ask := func(action string) {
		if g := app.Bots.SelectedGroup(); g != nil {
			confirms.Group.Set(screens.GroupConfirm{Action: action, GroupID: g.ID, Name: g.Name})
		}
	}
	more := func() string { return locales.WorkspaceHeaderMore(cx) }
	return prefsui.PhoneMenu(cx, "bot-group-more", lucide.Ellipsis, more, func(closeThen func(func()) func()) []core.Node {
		return []core.Node{
			core.Show{
				When: func() bool {
					g := app.Bots.SelectedGroup()
					return g != nil && len(app.Bots.GroupActiveSessions(g.ID)) > 0
				},
				Then: func(cx *core.Scope) core.Node {
					return motion.MenuItem{
						TestID:   "bot-group-stop-btn",
						Icon:     lucide.Square,
						TextFunc: func() string { return locales.SessionStop(cx) },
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

// botBadge is a bot's status in the list: what waits for the owner first, then what its session is doing.
func botBadge(app *state.AppState, b protocol.Bot) phone.Badge {
	ag := app.Bots.BotHomeSession(b)
	switch {
	case ag != nil && len(ag.PendingPermissions) > 0:
		return phone.Approve
	case b.NeedsYouCount > 0:
		return phone.Question
	case ag != nil && ag.Status == protocol.SessionStatusError:
		return phone.Failed
	case botSessionBusy(ag) || b.ActiveWorkers > 0:
		return phone.Working
	}
	return phone.NoBadge
}

func botSessionBusy(ag *protocol.SessionSnapshot) bool {
	return ag != nil && (ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing)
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

func botPhoneTabs(cx *core.Scope, app *state.AppState, bot func() protocol.Bot) core.Node {
	return phoneTabs(phone.Segments(cx, "bot-tab-", []state.BotTab{state.BotTabHome, state.BotTabItems, state.BotTabMemory, state.BotTabAccess}, func(t state.BotTab) string {
		switch t {
		case state.BotTabItems:
			return counted(locales.BotsTabItems(cx), bot().NeedsYouCount)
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
