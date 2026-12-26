package state

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BotTab identifies the active tab inside a bot's workspace screen.
type BotTab string

const (
	BotTabHome   BotTab = "home"
	BotTabItems  BotTab = "items"
	BotTabMemory BotTab = "memory"
	BotTabAccess BotTab = "access"
)

// BotGroupTab identifies the active tab inside a multi-bot group workspace screen.
type BotGroupTab string

const (
	BotGroupTabChat     BotGroupTab = "chat"
	BotGroupTabWork     BotGroupTab = "work"
	BotGroupTabMemory   BotGroupTab = "memory"
	BotGroupTabSettings BotGroupTab = "settings"
)

// BotsState holds the reactive UI state for Orca Bots: bots, multi-bot groups, templates,
// work items, Look Around suggestions, Soul/Memory files, connectors, Who Can Ask rules,
// and modal/import state.
type BotsState struct {
	StudioItems *core.Signal[[]protocol.BotItem]

	app *AppState

	Bots      *core.Signal[[]protocol.Bot]
	Groups    *core.Signal[[]protocol.BotGroup]
	Templates *core.Signal[[]protocol.BotTemplate]

	SelectedBotID   *core.Signal[string]
	SelectedGroupID *core.Signal[string]
	ActiveTab       *core.Signal[BotTab]
	ActiveGroupTab  *core.Signal[BotGroupTab]

	Items         *core.Signal[[]protocol.BotItem]
	Suggestions   *core.Signal[[]protocol.BotSuggestion]
	Memory        *core.Signal[*protocol.BotMemorySnapshot]
	AccessRules   *core.Signal[[]protocol.BotAccessRule]
	Connectors    *core.Signal[[]protocol.BotConnector]
	GroupMessages *core.Signal[[]protocol.BotGroupMessage]
	GroupItems    *core.Signal[[]protocol.BotItem]
	GroupMemory   *core.Signal[*protocol.BotGroupMemorySnapshot]

	NewBotOpen           *core.Signal[bool]
	NewBotTab            *core.Signal[string] // "scratch" | "templates" | "import"
	NewBotGroupOpen      *core.Signal[bool]
	ImportPlan           *core.Signal[*protocol.BotImportPlan]
	RotatedWebhookSecret *core.Signal[string]
	Busy                 *core.Signal[bool]
	// LookAroundBotIDs lists the bots whose Look Around pass is still running, so one bot's scan does not mark another bot's button busy.
	LookAroundBotIDs *core.Signal[[]string]
	UpkeepBusy       *core.Signal[bool]
	WorkerBusy       *core.Signal[bool]

	// refreshSeq and detailsSeq number the Refresh and LoadBotDetails loads, so a slow older load never lands over a newer one: its lists were read before the change that started the newer load, such as a deleted item, and would bring that back.
	refreshSeq atomic.Uint64
	detailsSeq atomic.Uint64
	// writes numbers the changes applied from the daemon's answers and pushes. A bot or group load notes the number when it starts and, when it lands, reapplies the item changes that came after (itemLog) and leaves the memory alone if the same bot's memory was saved after (memoryAt), so a slow load does not drop a new item, bring back a deleted one, or undo a save.
	writes atomic.Uint64
	// itemLog, memoryAt and memoryBot are only touched on the graph goroutine.
	itemLog   []botItemWrite
	memoryAt  uint64
	memoryBot string
}

// botItemWrite is one item change applied after a load may have started.
type botItemWrite struct {
	at      uint64
	item    protocol.BotItem
	deleted bool
}

// noteItem records an item change for loads that started before it.
func (b *BotsState) noteItem(item protocol.BotItem, deleted bool) {
	b.itemLog = append(b.itemLog, botItemWrite{at: b.writes.Add(1), item: item, deleted: deleted})
	// Loads finish within seconds; the last changes are all one can still need.
	if len(b.itemLog) > 256 {
		b.itemLog = append([]botItemWrite(nil), b.itemLog[len(b.itemLog)-128:]...)
	}
}

// itemsAfter applies to a loaded list the item changes made after since, for the items the list holds (keep).
func (b *BotsState) itemsAfter(list []protocol.BotItem, since uint64, keep func(protocol.BotItem) bool) []protocol.BotItem {
	for _, w := range b.itemLog {
		if w.at <= since {
			continue
		}
		list = slices.DeleteFunc(list, func(x protocol.BotItem) bool { return x.ID == w.item.ID })
		if !w.deleted && keep(w.item) {
			list = append([]protocol.BotItem{w.item}, list...)
		}
	}
	return list
}

// noteMemory records that botID's memory snapshot was set from a save.
func (b *BotsState) noteMemory(botID string) {
	b.memoryAt = b.writes.Add(1)
	b.memoryBot = botID
}

func newBotsState(cx *core.Scope, app *AppState) *BotsState {
	return &BotsState{
		StudioItems:          core.NewSignalFunc(cx, []protocol.BotItem(nil), nil),
		app:                  app,
		Bots:                 core.NewSignalFunc(cx, []protocol.Bot(nil), nil),
		Groups:               core.NewSignalFunc(cx, []protocol.BotGroup(nil), nil),
		Templates:            core.NewSignalFunc(cx, []protocol.BotTemplate(nil), nil),
		SelectedBotID:        core.NewSignal(cx, ""),
		SelectedGroupID:      core.NewSignal(cx, ""),
		ActiveTab:            core.NewSignal(cx, BotTabHome),
		ActiveGroupTab:       core.NewSignal(cx, BotGroupTabChat),
		Items:                core.NewSignalFunc(cx, []protocol.BotItem(nil), nil),
		Suggestions:          core.NewSignalFunc(cx, []protocol.BotSuggestion(nil), nil),
		Memory:               core.NewSignalFunc(cx, (*protocol.BotMemorySnapshot)(nil), nil),
		AccessRules:          core.NewSignalFunc(cx, []protocol.BotAccessRule(nil), nil),
		Connectors:           core.NewSignalFunc(cx, []protocol.BotConnector(nil), nil),
		GroupMessages:        core.NewSignalFunc(cx, []protocol.BotGroupMessage(nil), nil),
		GroupItems:           core.NewSignalFunc(cx, []protocol.BotItem(nil), nil),
		GroupMemory:          core.NewSignalFunc(cx, (*protocol.BotGroupMemorySnapshot)(nil), nil),
		NewBotOpen:           core.NewSignal(cx, false),
		NewBotTab:            core.NewSignal(cx, "templates"),
		NewBotGroupOpen:      core.NewSignal(cx, false),
		ImportPlan:           core.NewSignalFunc(cx, (*protocol.BotImportPlan)(nil), nil),
		RotatedWebhookSecret: core.NewSignal(cx, ""),
		Busy:                 core.NewSignal(cx, false),
		LookAroundBotIDs:     core.NewSignalFunc(cx, []string(nil), nil),
		UpkeepBusy:           core.NewSignal(cx, false),
		WorkerBusy:           core.NewSignal(cx, false),
	}
}

// Enabled reports whether Orca Bots are enabled on the active daemon (tracked).
func (b *BotsState) Enabled() bool {
	return b.app.DaemonConfig.Get().Bots.EffectiveEnabled()
}

// PrimaryBot returns the global primary (chief-of-staff) bot, or nil (tracked).
func (b *BotsState) PrimaryBot() *protocol.Bot {
	for _, bot := range b.Bots.Get() {
		if bot.IsPrimary {
			cp := bot
			return &cp
		}
	}
	return nil
}

// SortedBots returns all bots with the primary bot pinned first, the rest in creation order (tracked). The daemon lists bots most recently updated first and live events keep positions, so without a stable order a row would jump whenever its bot is paused, renamed or scanned.
func (b *BotsState) SortedBots() []protocol.Bot {
	list := b.Bots.Get()
	if len(list) <= 1 {
		return list
	}
	list = slices.Clone(list)
	slices.SortStableFunc(list, func(x, y protocol.Bot) int {
		if c := x.CreatedAt.Compare(y.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(x.ID, y.ID)
	})
	out := make([]protocol.Bot, 0, len(list))
	for _, bot := range list {
		if bot.IsPrimary {
			out = append(out, bot)
		}
	}
	for _, bot := range list {
		if !bot.IsPrimary {
			out = append(out, bot)
		}
	}
	return out
}

// SelectedBot returns the currently selected bot, or nil (tracked).
func (b *BotsState) SelectedBot() *protocol.Bot {
	id := b.SelectedBotID.Get()
	if id == "" {
		return nil
	}
	for _, bot := range b.Bots.Get() {
		if bot.ID == id {
			cp := bot
			return &cp
		}
	}
	return nil
}

// DetailOpen reports whether a bot or bot group is open rather than the list of them (tracked).
func (b *BotsState) DetailOpen() bool {
	return b.SelectedBot() != nil || b.SelectedGroup() != nil
}

// SelectedGroup returns the currently selected bot group, or nil (tracked).
func (b *BotsState) SelectedGroup() *protocol.BotGroup {
	id := b.SelectedGroupID.Get()
	if id == "" {
		return nil
	}
	for _, g := range b.Groups.Get() {
		if g.ID == id {
			cp := g
			return &cp
		}
	}
	return nil
}

// OpenNewBot opens the New Bot dialog on the requested tab ("scratch", "templates", or "import").
func (b *BotsState) OpenNewBot(tab string) {
	if tab == "" {
		tab = "templates"
	}
	b.NewBotTab.Set(tab)
	b.ImportPlan.Set(nil)
	b.NewBotOpen.Set(true)
	if len(b.Templates.GetUntracked()) == 0 {
		b.Refresh()
	}
}

// SelectBot navigates to a bot's workspace screen and loads its items, suggestions, memory, access rules, connectors, and home timeline.
func (b *BotsState) SelectBot(botID string) {
	b.SelectedGroupID.Set("")
	b.SelectedBotID.Set(botID)
	b.RotatedWebhookSecret.Set("")
	b.app.ActiveNav.Set(NavBotHub)
	if botID != "" {
		b.LoadBotDetails(botID)
		for _, bot := range b.Bots.GetUntracked() {
			if bot.ID == botID && bot.HomeSessionID != "" {
				b.app.LoadTimeline(bot.HomeSessionID)
				break
			}
		}
	}
}

// BotHomeSession returns the live SessionSnapshot for a bot's home session, if present (tracked).
func (b *BotsState) BotHomeSession(bot protocol.Bot) *protocol.SessionSnapshot {
	if bot.HomeSessionID == "" {
		return nil
	}
	for _, ag := range b.app.Sessions.Get() {
		if ag.ID == bot.HomeSessionID {
			cp := ag
			return &cp
		}
	}
	return nil
}

// StopSession aborts a running bot home or worker session turn.
func (b *BotsState) StopSession(sessionID string) { b.app.abortSession(sessionID) }

// BotWorkers returns all worker sessions linked to botID via the kaji.bot_id label (tracked).
func (b *BotsState) BotWorkers(botID string) []protocol.SessionSnapshot {
	if botID == "" {
		return nil
	}
	var out []protocol.SessionSnapshot
	for _, ag := range b.app.Sessions.Get() {
		if ag.Archived || ag.Labels == nil {
			continue
		}
		if ag.Labels["kaji.bot_id"] == botID && ag.Labels["kaji.bot_role"] == "worker" {
			out = append(out, ag)
		}
	}
	return out
}

// SelectGroup navigates to a multi-bot group screen and loads its messages, work items, shared memory, and active timelines.
func (b *BotsState) SelectGroup(groupID string) {
	changed := b.SelectedGroupID.GetUntracked() != groupID
	b.SelectedBotID.Set("")
	b.SelectedGroupID.Set(groupID)
	if changed {
		b.ActiveGroupTab.Set(BotGroupTabChat)
	}
	b.app.ActiveNav.Set(NavBotHub)
	if groupID != "" {
		b.LoadGroupDetails(groupID)
		for _, g := range b.Groups.GetUntracked() {
			if g.ID == groupID {
				for _, agID := range g.MemberSessions {
					if agID != "" {
						b.app.LoadTimeline(agID)
					}
				}
				break
			}
		}
	}
}

// LoadGroupDetails loads messages, group work items, and shared memory/files for groupID.
func (b *BotsState) LoadGroupDetails(groupID string) {
	cl := b.app.Client()
	if cl == nil || groupID == "" {
		return
	}
	since := b.writes.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		msgs, msgErr := cl.ListBotGroupMessages(ctx, groupID, 150)
		items, itemErr := cl.ListBotItems(ctx, protocol.BotItemListRequest{GroupID: groupID, IncludeClosed: true})
		mem, memErr := cl.GetBotGroupMemory(ctx, groupID)
		b.app.Scope.Post(func() {
			if b.SelectedGroupID.GetUntracked() != groupID {
				return
			}
			if msgErr == nil {
				b.GroupMessages.Set(msgs)
			}
			if itemErr == nil {
				b.GroupItems.Set(b.itemsAfter(items, since, func(it protocol.BotItem) bool { return it.GroupID == groupID }))
			}
			if memErr == nil {
				cp := mem
				b.GroupMemory.Set(&cp)
			}
		})
	}()
}

// GroupActiveSessions returns all currently running, initializing, or permission-waiting member sessions in groupID (tracked).
func (b *BotsState) GroupActiveSessions(groupID string) []protocol.SessionSnapshot {
	if groupID == "" {
		return nil
	}
	var out []protocol.SessionSnapshot
	for _, ag := range b.app.Sessions.Get() {
		if ag.Archived || ag.Labels == nil {
			continue
		}
		if ag.Labels["kaji.bot_role"] == "group" && ag.Labels["kaji.bot_group_id"] == groupID &&
			(ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing || len(ag.PendingPermissions) > 0) {
			out = append(out, ag)
		}
	}
	return out
}

// IsGroupBotActive reports whether botID currently has a running or permission-waiting turn in groupID (tracked).
func (b *BotsState) IsGroupBotActive(groupID, botID string) bool {
	if groupID == "" || botID == "" {
		return false
	}
	for _, ag := range b.GroupActiveSessions(groupID) {
		if ag.Labels["kaji.bot_id"] == botID {
			return true
		}
	}
	return false
}

// Refresh fetches bots, groups, and built-in templates from the daemon.
func (b *BotsState) Refresh() {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	seq := b.refreshSeq.Add(1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		botsList, bErr := cl.ListBots(ctx)
		groupsList, gErr := cl.ListBotGroups(ctx)
		tpls, tErr := cl.ListBotTemplates(ctx)
		b.app.Scope.Post(func() {
			if b.refreshSeq.Load() != seq {
				return
			}
			b.app.Scope.Batch(func() {
				if bErr == nil {
					b.Bots.Set(botsList)
				}
				if gErr == nil {
					b.Groups.Set(groupsList)
				}
				if tErr == nil {
					b.Templates.Set(tpls)
				}
			})
			if id := b.SelectedBotID.GetUntracked(); id != "" {
				b.LoadBotDetails(id)
			} else if gid := b.SelectedGroupID.GetUntracked(); gid != "" {
				b.LoadGroupMessages(gid)
			}
		})
	}()
}

// LoadBotDetails loads items, suggestions, memory snapshot, access rules, and connectors for botID.
func (b *BotsState) LoadBotDetails(botID string) {
	cl := b.app.Client()
	if cl == nil || botID == "" {
		return
	}
	seq := b.detailsSeq.Add(1)
	since := b.writes.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		items, iErr := cl.ListBotItems(ctx, protocol.BotItemListRequest{BotID: botID, IncludeClosed: true})
		sugs, sErr := cl.ListBotSuggestions(ctx, botID, false)
		mem, mErr := cl.GetBotMemory(ctx, botID)
		rules, rErr := cl.ListBotAccessRules(ctx, botID)
		conns, cErr := cl.ListBotConnectors(ctx, botID)
		b.app.Scope.Post(func() {
			if b.SelectedBotID.GetUntracked() != botID || b.detailsSeq.Load() != seq {
				return
			}
			b.app.Scope.Batch(func() {
				if iErr == nil {
					b.Items.Set(b.itemsAfter(items, since, func(it protocol.BotItem) bool { return it.BotID == botID }))
				}
				if sErr == nil {
					b.Suggestions.Set(sugs)
				}
				if mErr == nil && (b.memoryBot != botID || b.memoryAt <= since) {
					cp := mem
					b.Memory.Set(&cp)
				}
				if rErr == nil {
					b.AccessRules.Set(rules)
				}
				if cErr == nil {
					b.Connectors.Set(conns)
				}
			})
		})
	}()
}

// LoadGroupMessages loads recent messages for a bot group.
func (b *BotsState) LoadGroupMessages(groupID string) {
	cl := b.app.Client()
	if cl == nil || groupID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		msgs, err := cl.ListBotGroupMessages(ctx, groupID, 100)
		b.app.Scope.Post(func() {
			if err == nil && b.SelectedGroupID.GetUntracked() == groupID {
				b.GroupMessages.Set(msgs)
			}
		})
	}()
}

// ApplyBotChanged handles real-time bot.changed broadcast events.
func (b *BotsState) ApplyBotChanged(ev protocol.BotChangedEvent) {
	list := append([]protocol.Bot(nil), b.Bots.GetUntracked()...)
	if ev.Deleted {
		list = slices.DeleteFunc(list, func(x protocol.Bot) bool { return x.ID == ev.BotID })
		b.Bots.Set(list)
		if b.SelectedBotID.GetUntracked() == ev.BotID {
			b.SelectedBotID.Set("")
		}
		return
	}
	if ev.Bot == nil {
		return
	}
	if b.SelectedBotID.GetUntracked() == ev.BotID && b.HasChatServices() {
		// What a chat connector reports, as who was refused, comes with this event.
		b.loadConnectors(ev.BotID)
	}
	if ev.Bot.IsPrimary {
		for i := range list {
			if list[i].ID != ev.Bot.ID && list[i].IsPrimary {
				list[i].IsPrimary = false
			}
		}
	}
	replaced := false
	for i := range list {
		if list[i].ID == ev.Bot.ID {
			list[i] = *ev.Bot
			replaced = true
			break
		}
	}
	if !replaced {
		list = append(list, *ev.Bot)
	}
	b.Bots.Set(list)
}

// ApplyItemChanged handles real-time bot.item.changed broadcast events.
func (b *BotsState) ApplyItemChanged(item protocol.BotItem) {
	b.noteItem(item, false)
	if item.Studio != nil {
		b.notifyStudio(item)
		b.noteStudio(item)
	}
	if selGroup := b.SelectedGroupID.GetUntracked(); selGroup != "" && item.GroupID == selGroup {
		glist := append([]protocol.BotItem(nil), b.GroupItems.GetUntracked()...)
		replaced := false
		for i := range glist {
			if glist[i].ID == item.ID {
				glist[i] = item
				replaced = true
				break
			}
		}
		if !replaced {
			glist = append([]protocol.BotItem{item}, glist...)
		}
		b.GroupItems.Set(glist)
	}
	if b.SelectedBotID.GetUntracked() != item.BotID {
		cur := b.Items.GetUntracked()
		if slices.ContainsFunc(cur, func(x protocol.BotItem) bool { return x.ID == item.ID }) {
			list := slices.DeleteFunc(append([]protocol.BotItem(nil), cur...), func(x protocol.BotItem) bool { return x.ID == item.ID })
			b.Items.Set(list)
		}
		return
	}
	list := append([]protocol.BotItem(nil), b.Items.GetUntracked()...)
	replaced := false
	for i := range list {
		if list[i].ID == item.ID {
			list[i] = item
			replaced = true
			break
		}
	}
	if !replaced {
		list = append([]protocol.BotItem{item}, list...)
	}
	b.Items.Set(list)
}

// ApplyGroupChanged handles real-time bot.group.changed broadcast events.
func (b *BotsState) ApplyGroupChanged(ev protocol.BotGroupChangedEvent) {
	cur := append([]protocol.BotGroup(nil), b.Groups.GetUntracked()...)
	if ev.Deleted {
		cur = slices.DeleteFunc(cur, func(x protocol.BotGroup) bool { return x.ID == ev.GroupID })
		b.Groups.Set(cur)
		if b.SelectedGroupID.GetUntracked() == ev.GroupID {
			b.SelectedGroupID.Set("")
			b.GroupMessages.Set(nil)
		}
		return
	}
	if ev.Group != nil {
		replaced := false
		for i := range cur {
			if cur[i].ID == ev.Group.ID {
				cur[i] = *ev.Group
				replaced = true
				break
			}
		}
		if !replaced {
			cur = append([]protocol.BotGroup{*ev.Group}, cur...)
		}
		b.Groups.Set(cur)
		if b.SelectedGroupID.GetUntracked() == ev.Group.ID {
			if ev.Cleared {
				b.GroupMessages.Set(nil)
			}
			for _, agID := range ev.Group.MemberSessions {
				if agID != "" {
					b.app.LoadTimeline(agID)
				}
			}
		}
	}
}

// ApplyGroupMessage handles real-time bot.group.message broadcast events.
func (b *BotsState) ApplyGroupMessage(msg protocol.BotGroupMessage) {
	if b.SelectedGroupID.GetUntracked() != msg.GroupID {
		return
	}
	list := append([]protocol.BotGroupMessage(nil), b.GroupMessages.GetUntracked()...)
	for _, existing := range list {
		if existing.ID == msg.ID {
			return
		}
	}
	list = append(list, msg)
	b.GroupMessages.Set(list)
}

// ApplySuggestionChanged handles real-time bot.suggestion.changed broadcast events.
func (b *BotsState) ApplySuggestionChanged(sug protocol.BotSuggestion) {
	if b.SelectedBotID.GetUntracked() != sug.BotID {
		return
	}
	list := append([]protocol.BotSuggestion(nil), b.Suggestions.GetUntracked()...)
	if sug.Status != protocol.BotSuggestionOpen {
		list = slices.DeleteFunc(list, func(x protocol.BotSuggestion) bool { return x.ID == sug.ID })
		b.Suggestions.Set(list)
		return
	}
	replaced := false
	for i := range list {
		if list[i].ID == sug.ID {
			list[i] = sug
			replaced = true
			break
		}
	}
	if !replaced {
		list = append([]protocol.BotSuggestion{sug}, list...)
	}
	b.Suggestions.Set(list)
}

// CreateBot creates a new bot (from scratch or template) and opens it.
func (b *BotsState) CreateBot(req protocol.BotCreateRequest, onDone func(protocol.Bot)) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	b.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		created, err := cl.CreateBot(ctx, req)
		b.app.Scope.Post(func() {
			b.Busy.Set(false)
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyBotChanged(protocol.BotChangedEvent{BotID: created.ID, Bot: &created})
			b.NewBotOpen.Set(false)
			b.SelectBot(created.ID)
			if onDone != nil {
				onDone(created)
			}
		})
	}()
}

// HasChatServices reports whether the daemon can connect a bot to chat services (tracked).
func (b *BotsState) HasChatServices() bool { return b.app.ServerInfo.Get().Features.ChatBots }

// HasChatService reports whether the daemon can connect a bot to this chat service (tracked).
func (b *BotsState) HasChatService(kind protocol.BotConnectorKind) bool {
	f := b.app.ServerInfo.Get().Features
	return f.ChatBots && (f.ChatApps || !kind.NeedsApp())
}

func (b *BotsState) loadConnectors(botID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		conns, err := cl.ListBotConnectors(ctx, botID)
		b.app.Scope.Post(func() {
			if err == nil && b.SelectedBotID.GetUntracked() == botID {
				b.Connectors.Set(conns)
			}
		})
	}()
}

// UpdateBot patches a bot's properties.
func (b *BotsState) UpdateBot(req protocol.BotUpdateRequest) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		updated, err := cl.UpdateBot(ctx, req)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyBotChanged(protocol.BotChangedEvent{BotID: updated.ID, Bot: &updated})
		})
	}()
}

// SetPrimaryBot designates botID as the global primary bot, or clears it when botID is empty.
func (b *BotsState) SetPrimaryBot(botID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		bot, err := cl.SetPrimaryBot(ctx, botID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			if b.app.Client() != cl {
				return
			}
			primaryID := ""
			if bot != nil {
				primaryID = bot.ID
			}
			b.app.mirrorDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.Bots.PrimaryBotID = primaryID })

			list := append([]protocol.Bot(nil), b.Bots.GetUntracked()...)
			for i := range list {
				list[i].IsPrimary = (primaryID != "" && list[i].ID == primaryID)
			}
			b.Bots.Set(list)
		})
	}()
}

// DeleteBot deletes a bot and refreshes the list.
func (b *BotsState) DeleteBot(botID string, removeFiles bool) {
	cl := b.app.Client()
	if cl == nil || botID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.DeleteBot(ctx, botID, removeFiles)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyBotChanged(protocol.BotChangedEvent{BotID: botID, Deleted: true})
		})
	}()
}

// Chat sends a prompt to a bot's home session (or starts a fresh session when newChat is true).
func (b *BotsState) Chat(botID, prompt string) {
	b.ChatWithOptions(botID, prompt, false)
}

// ChatWithOptions sends a prompt to a bot's home session with optional fresh-chat reset.
func (b *BotsState) ChatWithOptions(botID, prompt string, newChat bool) {
	cl := b.app.Client()
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return
	}
	unsent := Unsent{Text: prompt, NewChat: newChat}
	if cl == nil {
		b.app.NotifyError(locales.DaemonNotConnected(b.app.Scope))
		b.app.keepUnsent(UnsentToBot(botID), unsent)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.ChatBot(ctx, protocol.BotChatRequest{
			BotID:   botID,
			Prompt:  prompt,
			NewChat: newChat,
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				b.app.keepUnsent(UnsentToBot(botID), unsent)
				return
			}
			b.ApplyBotChanged(protocol.BotChangedEvent{BotID: res.Bot.ID, Bot: &res.Bot})
			if res.Session.ID != "" {
				b.app.LoadTimeline(res.Session.ID)
				b.app.refreshAll(func() {})
			}
		})
	}()
}

// SpawnWorker delegates coding work from a bot to an isolated git worktree worker session.
func (b *BotsState) SpawnWorker(req protocol.BotWorkerSpawnRequest) {
	cl := b.app.Client()
	if cl == nil || strings.TrimSpace(req.Prompt) == "" {
		return
	}
	b.WorkerBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.SpawnBotWorker(ctx, req)
		b.app.Scope.Post(func() {
			b.WorkerBusy.Set(false)
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyBotChanged(protocol.BotChangedEvent{BotID: res.Bot.ID, Bot: &res.Bot})
			if res.Item != nil {
				b.ApplyItemChanged(*res.Item)
			}
			b.app.refreshAll(func() {})
		})
	}()
}

// SaveSoul updates SOUL.md for the bot.
func (b *BotsState) SaveSoul(botID, content string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.SetBotSoul(ctx, botID, content)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			cp := snap
			b.noteMemory(botID)
			b.Memory.Set(&cp)
			b.app.NotifyInfo(locales.BotsSavedSoul(b.app.Scope))
		})
	}()
}

// SaveMemory updates MEMORY.md for the bot.
func (b *BotsState) SaveMemory(botID, content string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.SetBotMemory(ctx, botID, content)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			cp := snap
			b.noteMemory(botID)
			b.Memory.Set(&cp)
			b.app.NotifyInfo(locales.BotsSavedMemory(b.app.Scope))
		})
	}()
}

// SaveTopic updates or deletes a memory/<slug>.md file.
func (b *BotsState) SaveTopic(botID, slug, content string) {
	cl := b.app.Client()
	if cl == nil || strings.TrimSpace(slug) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.SetBotMemoryTopic(ctx, botID, slug, content)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			cp := snap
			b.noteMemory(botID)
			b.Memory.Set(&cp)
		})
	}()
}

// SaveSkill updates or deletes a skills/<slug>/SKILL.md file.
func (b *BotsState) SaveSkill(botID, slug, content string) {
	cl := b.app.Client()
	if cl == nil || strings.TrimSpace(slug) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.SetBotSkill(ctx, botID, slug, content)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			cp := snap
			b.noteMemory(botID)
			b.Memory.Set(&cp)
		})
	}()
}

// RunMemoryUpkeep runs a no-tools memory tidy-up pass.
func (b *BotsState) RunMemoryUpkeep(botID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	b.UpkeepBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.RunBotMemoryUpkeep(ctx, botID)
		b.app.Scope.Post(func() {
			b.UpkeepBusy.Set(false)
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			cp := res.Snapshot
			b.noteMemory(botID)
			b.Memory.Set(&cp)
			// The daemon's summary is English or the model's diff, so the toast says what happened in the app's language.
			if res.Changed {
				b.app.NotifyInfo(locales.BotsMemoryUpkeepDone(b.app.Scope))
			} else {
				b.app.NotifyInfo(locales.BotsMemoryUpkeepTidy(b.app.Scope))
			}
		})
	}()
}

// UndoMemory restores the previous MEMORY.md snapshot.
func (b *BotsState) UndoMemory(botID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.UndoBotMemory(ctx, botID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			cp := snap
			b.noteMemory(botID)
			b.Memory.Set(&cp)
			b.app.NotifyInfo(locales.BotsRestoredMemory(b.app.Scope))
		})
	}()
}

// UpsertItem creates or updates a bot work item.
func (b *BotsState) UpsertItem(item protocol.BotItem) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		timeout := 10 * time.Second
		if item.Studio != nil {
			timeout = 40 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		saved, err := cl.UpsertBotItem(ctx, item)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyItemChanged(saved)
			b.Refresh()
		})
	}()
}

// ReplyItem answers a Needs You item and wakes the bot.
func (b *BotsState) ReplyItem(itemID, reply string) {
	cl := b.app.Client()
	reply = strings.TrimSpace(reply)
	if reply == "" {
		return
	}
	keep := func() {
		// A suggested reply is still there to press again.
		for _, list := range [][]protocol.BotItem{b.Items.GetUntracked(), b.GroupItems.GetUntracked(), b.StudioItems.GetUntracked()} {
			for _, it := range list {
				if it.ID == itemID && slices.Contains(it.SuggestedReplies, reply) {
					return
				}
			}
		}
		b.app.keepUnsent(UnsentToItem(itemID), Unsent{Text: reply})
	}
	if cl == nil {
		b.app.NotifyError(locales.DaemonNotConnected(b.app.Scope))
		keep()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		saved, err := cl.ReplyBotItem(ctx, protocol.BotItemReplyRequest{ItemID: itemID, Reply: reply})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				keep()
				return
			}
			b.ApplyItemChanged(saved)
			b.Refresh()
		})
	}()
}

// ReassignItem hands an item to the owner or another bot.
func (b *BotsState) ReassignItem(itemID, assigneeType, assigneeID, note string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		saved, err := cl.ReassignBotItem(ctx, protocol.BotItemReassignRequest{
			ItemID:       itemID,
			AssigneeType: assigneeType,
			AssigneeID:   assigneeID,
			Note:         note,
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyItemChanged(saved)
			b.Refresh()
		})
	}()
}

// DeleteItem deletes a work item.
func (b *BotsState) DeleteItem(itemID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.DeleteBotItem(ctx, itemID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.noteItem(protocol.BotItem{ID: itemID}, true)
			list := slices.DeleteFunc(append([]protocol.BotItem(nil), b.Items.GetUntracked()...), func(x protocol.BotItem) bool { return x.ID == itemID })
			b.Items.Set(list)
			b.Refresh()
		})
	}()
}

// LookAroundRunning reports whether botID's Look Around pass is still running (tracked).
func (b *BotsState) LookAroundRunning(botID string) bool {
	return botID != "" && slices.Contains(b.LookAroundBotIDs.Get(), botID)
}

// RunLookAround triggers a read-only Look Around pass.
func (b *BotsState) RunLookAround(botID string) {
	cl := b.app.Client()
	if cl == nil || slices.Contains(b.LookAroundBotIDs.GetUntracked(), botID) {
		return
	}
	b.LookAroundBotIDs.Set(append(slices.Clone(b.LookAroundBotIDs.GetUntracked()), botID))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
		defer cancel()
		res, err := cl.RunBotLookAround(ctx, botID)
		b.app.Scope.Post(func() {
			b.LookAroundBotIDs.Set(slices.DeleteFunc(slices.Clone(b.LookAroundBotIDs.GetUntracked()), func(id string) bool { return id == botID }))
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.LoadBotDetails(botID)
			b.app.NotifyInfo(locales.BotsLookAroundDone(b.app.Scope, strconv.Itoa(res.NewSuggestions), strconv.Itoa(len(res.Suggestions))))
		})
	}()
}

// AcceptSuggestion turns an open suggestion into an active work item.
func (b *BotsState) AcceptSuggestion(suggestionID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		item, err := cl.AcceptBotSuggestion(ctx, suggestionID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyItemChanged(item)
			if id := b.SelectedBotID.GetUntracked(); id != "" {
				b.LoadBotDetails(id)
			}
			b.Refresh()
		})
	}()
}

// DismissSuggestion dismisses a Look Around suggestion.
func (b *BotsState) DismissSuggestion(suggestionID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sug, err := cl.DismissBotSuggestion(ctx, suggestionID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplySuggestionChanged(sug)
		})
	}()
}

// UpdateGroup updates an existing bot group's settings/members in place without resetting UI state.
func (b *BotsState) UpdateGroup(g protocol.BotGroup) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := cl.UpsertBotGroup(ctx, g)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyGroupChanged(protocol.BotGroupChangedEvent{GroupID: saved.ID, Group: &saved})
		})
	}()
}

// SaveGroupMemory replaces a group's shared SHARED_MEMORY.md and refreshes the snapshot.
func (b *BotsState) SaveGroupMemory(groupID, content string) {
	cl := b.app.Client()
	if cl == nil || groupID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.SetBotGroupMemory(ctx, protocol.BotGroupMemoryUpdateRequest{
			GroupID: groupID,
			Content: content,
			Mode:    "replace",
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			if b.SelectedGroupID.GetUntracked() == groupID {
				cp := snap
				b.GroupMemory.Set(&cp)
			}
		})
	}()
}

// WriteGroupFile writes a shared document inside a group's workspace folder.
func (b *BotsState) WriteGroupFile(groupID, name, content string) {
	cl := b.app.Client()
	if cl == nil || groupID == "" || strings.TrimSpace(name) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.WriteBotGroupFile(ctx, protocol.BotGroupFileWriteRequest{
			GroupID: groupID,
			Name:    name,
			Content: content,
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			if b.SelectedGroupID.GetUntracked() == groupID {
				cp := snap
				b.GroupMemory.Set(&cp)
			}
		})
	}()
}

// DeleteGroupFile removes a shared document from a group's workspace folder.
func (b *BotsState) DeleteGroupFile(groupID, name string) {
	cl := b.app.Client()
	if cl == nil || groupID == "" || strings.TrimSpace(name) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.DeleteBotGroupFile(ctx, protocol.BotGroupFileDeleteRequest{
			GroupID: groupID,
			Name:    name,
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			if b.SelectedGroupID.GetUntracked() == groupID {
				cp := snap
				b.GroupMemory.Set(&cp)
			}
		})
	}()
}

// CreateGroup creates or updates a bot group and navigates to it.
func (b *BotsState) CreateGroup(g protocol.BotGroup) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := cl.UpsertBotGroup(ctx, g)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			list := append([]protocol.BotGroup(nil), b.Groups.GetUntracked()...)
			replaced := false
			for i := range list {
				if list[i].ID == saved.ID {
					list[i] = saved
					replaced = true
					break
				}
			}
			if !replaced {
				list = append(list, saved)
			}
			b.Groups.Set(list)
			b.NewBotGroupOpen.Set(false)
			b.SelectGroup(saved.ID)
		})
	}()
}

// DeleteGroup removes a bot group.
func (b *BotsState) DeleteGroup(groupID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.DeleteBotGroup(ctx, groupID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			list := slices.DeleteFunc(append([]protocol.BotGroup(nil), b.Groups.GetUntracked()...), func(x protocol.BotGroup) bool { return x.ID == groupID })
			b.Groups.Set(list)
			if b.SelectedGroupID.GetUntracked() == groupID {
				b.SelectedGroupID.Set("")
			}
		})
	}()
}

// SendGroupMessage posts a message in a bot group and wakes targeted member bots.
func (b *BotsState) SendGroupMessage(groupID, content, replyToID string) {
	cl := b.app.Client()
	content = strings.TrimSpace(content)
	if content == "" {
		return
	}
	unsent := Unsent{Text: content, ReplyToID: replyToID}
	if cl == nil {
		b.app.NotifyError(locales.DaemonNotConnected(b.app.Scope))
		b.app.keepUnsent(UnsentToGroup(groupID), unsent)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.SendBotGroupMessage(ctx, protocol.BotGroupSendRequest{
			GroupID:   groupID,
			Content:   content,
			ReplyToID: strings.TrimSpace(replyToID),
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				b.app.keepUnsent(UnsentToGroup(groupID), unsent)
				return
			}
			b.ApplyGroupMessage(res.Message)
			for _, agID := range res.SessionIDs {
				if agID != "" {
					b.app.LoadTimeline(agID)
				}
			}
		})
	}()
}

// StopGroup aborts all active member bot turns and pending handoffs in a group.
func (b *BotsState) StopGroup(groupID string) {
	cl := b.app.Client()
	if cl == nil || groupID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := cl.StopBotGroup(ctx, groupID); err != nil {
			b.app.Scope.Post(func() { b.app.NotifyError(err.Error()) })
		}
	}()
}

// ClearGroup resets a bot group's shared transcript and member group sessions.
func (b *BotsState) ClearGroup(groupID string) {
	cl := b.app.Client()
	if cl == nil || groupID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		saved, err := cl.ClearBotGroupMessages(ctx, groupID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyGroupChanged(protocol.BotGroupChangedEvent{GroupID: saved.ID, Cleared: true, Group: &saved})
		})
	}()
}

// ContinueWithBot transfers recent group chat context into a 1-on-1 chat with one member bot and navigates there.
func (b *BotsState) ContinueWithBot(groupID, botID, prompt string) {
	cl := b.app.Client()
	if cl == nil || groupID == "" || botID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.ContinueBotGroupWithBot(ctx, protocol.BotGroupContinueRequest{
			GroupID: groupID,
			BotID:   botID,
			Prompt:  strings.TrimSpace(prompt),
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyBotChanged(protocol.BotChangedEvent{BotID: res.Bot.ID, Bot: &res.Bot})
			b.ActiveTab.Set(BotTabHome)
			b.SelectBot(res.Bot.ID)
			if res.Session.ID != "" {
				b.app.LoadTimeline(res.Session.ID)
			}
		})
	}()
}

// AddAccessRule adds a Who Can Ask allowlist rule.
func (b *BotsState) AddAccessRule(rule protocol.BotAccessRule) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := cl.AddBotAccessRule(ctx, rule)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.LoadBotDetails(rule.BotID)
		})
	}()
}

// RemoveAccessRule deletes one Who Can Ask rule.
func (b *BotsState) RemoveAccessRule(botID, ruleID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.RemoveBotAccessRule(ctx, ruleID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.LoadBotDetails(botID)
		})
	}()
}

// KeepOnlyMe clears all external Who Can Ask rules for a bot.
func (b *BotsState) KeepOnlyMe(botID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.KeepBotOwnerOnly(ctx, botID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.AccessRules.Set(nil)
		})
	}()
}

// UpsertConnector creates or updates a bot connector. failed, when set, runs on the graph goroutine if the daemon refused it.
func (b *BotsState) UpsertConnector(conn protocol.BotConnector, failed func()) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := cl.UpsertBotConnector(ctx, conn)
		b.app.Scope.Post(func() {
			if err != nil {
				if failed != nil {
					failed()
				}
				b.app.NotifyError(err.Error())
				return
			}
			b.LoadBotDetails(conn.BotID)
		})
	}()
}

// RotateConnectorKey rotates a webhook connector's signing key and surfaces the secret once.
func (b *BotsState) RotateConnectorKey(botID, connectorID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := cl.RotateBotConnectorKey(ctx, connectorID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.RotatedWebhookSecret.Set(res.WebhookSecret)
			b.LoadBotDetails(botID)
		})
	}()
}

// DeleteConnector deletes a bot connector.
func (b *BotsState) DeleteConnector(botID, connectorID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.DeleteBotConnector(ctx, connectorID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.LoadBotDetails(botID)
		})
	}()
}

// ScanImport inspects a local folder read-only and stores the plan preview.
func (b *BotsState) ScanImport(dir, reply string) {
	cl := b.app.Client()
	if cl == nil || strings.TrimSpace(dir) == "" {
		return
	}
	b.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		plan, err := cl.ScanBotImport(ctx, protocol.BotImportScanRequest{SourceDir: strings.TrimSpace(dir), PastedReply: reply})
		b.app.Scope.Post(func() {
			b.Busy.Set(false)
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			cp := plan
			b.ImportPlan.Set(&cp)
		})
	}()
}

// ApplyImport imports a scanned bot with all schedules paused and selects it.
func (b *BotsState) ApplyImport(req protocol.BotImportApplyRequest) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	b.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := cl.ApplyBotImport(ctx, req)
		b.app.Scope.Post(func() {
			b.Busy.Set(false)
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyBotChanged(protocol.BotChangedEvent{BotID: res.Bot.ID, Bot: &res.Bot})
			b.ImportPlan.Set(nil)
			b.NewBotOpen.Set(false)
			b.SelectBot(res.Bot.ID)
		})
	}()
}

// SaveBotsConfig persists daemon-wide Orca Bots settings.
func (b *BotsState) SaveBotsConfig(update func(*protocol.BotsConfig)) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	b.app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { update(&cfg.Bots) }, func(saved protocol.DaemonConfig) {
		if saved.Bots.Disabled && b.app.ActiveNav.GetUntracked() == NavBotHub {
			b.app.ActiveNav.Set(NavHome)
		}
	})
}
