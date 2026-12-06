package state

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/packages/protocol"
)

// Sections of the sidebar's status list, in the order it shows them (Cindy task inbox, split by the attention ranking): Drafts are workspaces nothing was started in yet, Pinned the ones the user pinned, Needs you waits on a permission or an answer, Failed on a look at an error or a usage limit, Ready holds finished work until the user marks it Done, Working is the agent's or an automation's move, Snoozed waits for its wake time, Done is archived.
const (
	InboxDrafts   = "drafts"
	InboxPinned   = "pinned"
	InboxNeedsYou = "needs"
	InboxFailed   = "failed"
	InboxReady    = "ready"
	InboxWorking  = "working"
	InboxSnoozed  = "snoozed"
	InboxDone     = "done"
)

var inboxSectionOrder = []string{InboxDrafts, InboxPinned, InboxNeedsYou, InboxFailed, InboxReady, InboxWorking, InboxSnoozed, InboxDone}

// inboxAttentionSections are the sections whose rows wait on the user, in order: Done and mod+shift+u walk them (inboxNeedsOrder).
var inboxAttentionSections = []string{InboxNeedsYou, InboxFailed, InboxReady}

// inboxCollapsedByDefault lists the sections that start collapsed: Working needs nothing from the user, Snoozed waits for later, and Done grows with every archive.
var inboxCollapsedByDefault = map[string]bool{"inbox:" + InboxWorking: true, "inbox:" + InboxSnoozed: true, "inbox:" + InboxDone: true}

// InboxAgentSection is one agent's inbox section: InboxNeedsYou while it waits on the user or has an unread finish or error, InboxWorking while it runs, "" once settled and read. Bots and the sidebar inbox share it through AgentAttention, so the two cannot disagree on who needs the user.
func InboxAgentSection(a protocol.AgentSnapshot) string {
	switch k := AgentAttention(a); {
	case k.NeedsUser():
		return InboxNeedsYou
	case k == AttentionWorking:
		return InboxWorking
	}
	return ""
}

// InboxAgents splits agents into the Needs you and Working lists of the Bots screen, each most recently active first; agents of a workspace snoozed at now wait with it.
func InboxAgents(agents []protocol.AgentSnapshot, workspaces []protocol.Workspace, now time.Time) (needs, working []protocol.AgentSnapshot) {
	snoozed := map[string]bool{}
	for _, w := range workspaces {
		if w.IsSnoozed(now) {
			snoozed[w.ID] = true
		}
	}
	needs, working = []protocol.AgentSnapshot{}, []protocol.AgentSnapshot{}
	for _, a := range agents {
		if snoozed[a.WorkspaceID] {
			continue
		}
		switch InboxAgentSection(a) {
		case InboxNeedsYou:
			needs = append(needs, a)
		case InboxWorking:
			working = append(working, a)
		}
	}
	newest := func(list []protocol.AgentSnapshot) {
		sort.SliceStable(list, func(i, j int) bool { return list[i].UpdatedAt.After(list[j].UpdatedAt) })
	}
	newest(needs)
	newest(working)
	return needs, working
}

// AutomatedWorkspaces returns the workspaces an active automation still works on: an unpaused, unfinished schedule that targets one of their agents or runs in them, or an agent's watch on an open PR. Done only marks these read, since archiving would recycle the worktree the automation's next round needs (Cindy task inbox).
func AutomatedWorkspaces(schedules []protocol.Schedule, watches []protocol.ChangeRequestWatch, agents []protocol.AgentSnapshot) map[string]bool {
	agentWS := make(map[string]string, len(agents))
	for _, a := range agents {
		if !a.Archived {
			agentWS[a.ID] = a.WorkspaceID
		}
	}
	out := map[string]bool{}
	for _, sc := range schedules {
		if sc.Paused || sc.Completed {
			continue
		}
		if sc.TargetAgentID != "" {
			if ws := agentWS[sc.TargetAgentID]; ws != "" {
				out[ws] = true
			}
			continue
		}
		if sc.Isolation == "" && sc.WorkspaceID != "" {
			out[sc.WorkspaceID] = true
		}
	}
	for _, w := range watches {
		if w.State != "" && w.State != "open" {
			continue
		}
		if ws := agentWS[w.AgentID]; ws != "" {
			out[ws] = true
		}
	}
	return out
}

// InboxWorkspaceSection places a workspace in the status list from its attention kind (attentionInboxSection): a permission or a question is Needs you, an error or a usage limit Failed, finished work Ready; otherwise running agents or an active automation make it Working; an idle, read workspace stays in Ready until the user marks it Done, as Cindy's inbox keeps it. Drafts and Pinned are BuildInbox's, as they depend on the other workspaces' agents and the pin.
func InboxWorkspaceSection(w protocol.Workspace, agents []protocol.AgentSnapshot, automated bool, now time.Time) string {
	if w.Archived {
		return InboxDone
	}
	kind, _, _ := WorkspaceAttention(w, agents, now)
	return attentionInboxSection(kind, automated)
}

// InboxInput is what the status list projection reads.
type InboxInput struct {
	Workspaces []protocol.Workspace
	Agents     []protocol.AgentSnapshot
	Automated  map[string]bool
	Query      string
	LabelID    string
	Now        time.Time
}

// BuildInbox projects workspaces into the sidebar's status list through the attention ranking (RankWorkspaces), the sidebar's one list. A workspace without agents that no automation works on is a Draft, and a pinned one stays in Pinned whatever its state, until either is archived or snoozed. Needs you is always present, so its empty state can show; the other sections only when they have rows. Needs you, Failed and Ready list by rank: the longest waiting first within a kind, then idle workspaces most recently active first. Drafts and Working list the most recently active first, Pinned by rank, Snoozed the next to wake first, Done the most recently archived first.
func BuildInbox(in InboxInput) []SidebarSection {
	query := strings.ToLower(strings.TrimSpace(in.Query))
	var listed []protocol.Workspace
	for _, w := range in.Workspaces {
		if in.LabelID != "" && !containsID(w.LabelIDs, in.LabelID) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(w.Title+" "+w.Branch+" "+w.Cwd+" "+WorkspacePreview(in.Agents, w.ID)), query) {
			continue
		}
		listed = append(listed, w)
	}
	started := map[string]bool{}
	for _, a := range in.Agents {
		started[a.WorkspaceID] = true
	}
	buckets := map[string][]protocol.Workspace{}
	since := map[string]time.Time{}
	for _, r := range RankWorkspaces(listed, in.Agents, in.Now) {
		w := r.Workspace
		automated := in.Automated[w.ID]
		sec := InboxDone
		switch {
		case w.Archived:
		case r.Kind == AttentionSnoozed:
			sec = InboxSnoozed
		case w.Pinned:
			sec = InboxPinned
		case !started[w.ID] && !automated:
			sec = InboxDrafts
		default:
			sec = attentionInboxSection(r.Kind, automated)
		}
		buckets[sec] = append(buckets[sec], w)
		since[w.ID] = r.Since
	}
	for _, sec := range []string{InboxDrafts, InboxWorking} {
		rows := buckets[sec]
		sort.SliceStable(rows, func(i, j int) bool { return since[rows[i].ID].After(since[rows[j].ID]) })
	}
	snoozed := buckets[InboxSnoozed]
	sort.SliceStable(snoozed, func(i, j int) bool { return snoozed[i].SnoozedUntil.Before(*snoozed[j].SnoozedUntil) })
	done := buckets[InboxDone]
	archivedAt := func(w protocol.Workspace) time.Time {
		if w.ArchivedAt != nil {
			return *w.ArchivedAt
		}
		return since[w.ID]
	}
	sort.SliceStable(done, func(i, j int) bool { return archivedAt(done[i]).After(archivedAt(done[j])) })

	out := make([]SidebarSection, 0, len(inboxSectionOrder))
	for _, sec := range inboxSectionOrder {
		if sec != InboxNeedsYou && len(buckets[sec]) == 0 {
			continue
		}
		out = append(out, SidebarSection{Kind: "inbox", Key: "inbox:" + sec, Name: sec, Workspaces: buckets[sec]})
	}
	return out
}

// WorkspacePreview is the inbox row's preview line: the last reply of the workspace's most recently active top-level agent that has one.
func WorkspacePreview(agents []protocol.AgentSnapshot, wsID string) string {
	var text string
	var at time.Time
	for _, a := range agents {
		if a.WorkspaceID != wsID || a.ParentAgentID != "" || a.LastAssistantText == "" {
			continue
		}
		if text == "" || a.UpdatedAt.After(at) {
			text, at = a.LastAssistantText, a.UpdatedAt
		}
	}
	return text
}

// FreezeLayout keeps rows where frozen had them while the sidebar holds its layout (FreezeReason), so rows do not jump under the pointer, the keyboard focus or a held mod (Cindy taskInboxPlacement freezeInboxLayout). Rows still show their fresh data; a row the user moved into the inbox's Snoozed or Done takes effect at once (Done at the top, Snoozed at the end); rows that are gone leave, and new rows wait until the freeze ends (PendingWhileFrozen counts them). Sections keep frozen's order, one only fresh has joins after the fresh section before it, and a section left without rows goes, except the inbox's Needs you, which always shows.
func FreezeLayout(fresh, frozen []SidebarSection) []SidebarSection {
	freshSec := map[string]string{}
	freshWS := map[string]protocol.Workspace{}
	depth, children := map[string]int{}, map[string]int{}
	meta := map[string]SidebarSection{}
	for _, sec := range frozen {
		meta[sec.Key] = sec
	}
	for _, sec := range fresh {
		meta[sec.Key] = sec
		for _, w := range sec.Workspaces {
			freshSec[w.ID] = sec.Key
			freshWS[w.ID] = w
			depth[w.ID] = sec.Depth[w.ID]
			if n := sec.Children[w.ID]; n > 0 {
				children[w.ID] = n
			}
		}
	}
	explicit := func(key string) bool { return key == "inbox:"+InboxSnoozed || key == "inbox:"+InboxDone }
	placed := map[string]bool{}
	rows := map[string][]protocol.Workspace{}
	keys := make([]string, 0, len(frozen)+len(fresh))
	for _, sec := range frozen {
		keys = append(keys, sec.Key)
		for _, w := range sec.Workspaces {
			key, ok := freshSec[w.ID]
			if !ok || (key != sec.Key && explicit(key)) {
				continue
			}
			rows[sec.Key] = append(rows[sec.Key], freshWS[w.ID])
			placed[w.ID] = true
		}
	}
	after := -1
	for _, sec := range fresh {
		if i := slices.Index(keys, sec.Key); i >= 0 {
			after = i
			continue
		}
		after++
		keys = slices.Insert(keys, after, sec.Key)
	}
	for _, sec := range fresh {
		if !explicit(sec.Key) {
			continue
		}
		var moved []protocol.Workspace
		for _, w := range sec.Workspaces {
			if !placed[w.ID] {
				moved = append(moved, w)
			}
		}
		if sec.Key == "inbox:"+InboxDone {
			rows[sec.Key] = append(moved, rows[sec.Key]...)
		} else {
			rows[sec.Key] = append(rows[sec.Key], moved...)
		}
	}
	out := make([]SidebarSection, 0, len(keys))
	for _, key := range keys {
		if key != "inbox:"+InboxNeedsYou && len(rows[key]) == 0 {
			continue
		}
		sec := meta[key]
		sec.Workspaces = rows[key]
		if sec.Depth != nil {
			sec.Depth, sec.Children = map[string]int{}, map[string]int{}
			for _, w := range sec.Workspaces {
				sec.Depth[w.ID] = depth[w.ID]
				if n := children[w.ID]; n > 0 {
					sec.Children[w.ID] = n
				}
			}
		}
		out = append(out, sec)
	}
	return out
}

// FreezeInboxLayout is FreezeLayout under its first name.
func FreezeInboxLayout(fresh, frozen []SidebarSection) []SidebarSection {
	return FreezeLayout(fresh, frozen)
}

// PendingWhileFrozen counts the rows of fresh that shown, the frozen layout on screen, holds back until the freeze ends.
func PendingWhileFrozen(fresh, shown []SidebarSection) int {
	on := map[string]bool{}
	for _, sec := range shown {
		for _, w := range sec.Workspaces {
			on[w.ID] = true
		}
	}
	n := 0
	for _, sec := range fresh {
		for _, w := range sec.Workspaces {
			if !on[w.ID] {
				n++
			}
		}
	}
	return n
}

// NextAfterDone picks the workspace to open after Done on wsID: the Needs you row after it in visible order, the one before it when it was last, "" when it was the only one (or not in the list).
func NextAfterDone(needs []string, wsID string) string {
	for i, id := range needs {
		if id != wsID {
			continue
		}
		if i+1 < len(needs) {
			return needs[i+1]
		}
		if i > 0 {
			return needs[i-1]
		}
		return ""
	}
	return ""
}

// NextAttention picks the next Needs you workspace after current in visible order, wrapping around; "" when nothing needs the user.
func NextAttention(needs []string, current string) string {
	if len(needs) == 0 {
		return ""
	}
	for i, id := range needs {
		if id == current {
			return needs[(i+1)%len(needs)]
		}
	}
	return needs[0]
}

// --- Snooze presets (Cindy taskSnoozeOptions, T3 Code Sidebar.snooze) ---

// Snooze preset IDs, in the order the menu lists them.
const (
	SnoozeOneHour    = "1h"
	SnoozeThreeHours = "3h"
	SnoozeTonight    = "tonight"
	SnoozeTomorrow   = "tomorrow"
	SnoozeNextWeek   = "next_week"
)

// SnoozePreset is one quick snooze choice and the wake time it saves.
type SnoozePreset struct {
	ID    string
	Until time.Time
}

// SnoozePresets computes the quick choices at now, in now's time zone: in 1 hour, in 3 hours, tonight at 18:00 (left out once 18:00 has passed), tomorrow at 09:00 and next Monday at 09:00. Calendar presets keep their clock time across daylight saving changes.
func SnoozePresets(now time.Time) []SnoozePreset {
	y, m, d := now.Date()
	loc := now.Location()
	out := []SnoozePreset{
		{ID: SnoozeOneHour, Until: now.Add(time.Hour)},
		{ID: SnoozeThreeHours, Until: now.Add(3 * time.Hour)},
	}
	if tonight := time.Date(y, m, d, 18, 0, 0, 0, loc); now.Before(tonight) {
		out = append(out, SnoozePreset{ID: SnoozeTonight, Until: tonight})
	}
	out = append(out, SnoozePreset{ID: SnoozeTomorrow, Until: time.Date(y, m, d+1, 9, 0, 0, 0, loc)})
	days := (8 - int(now.Weekday())) % 7
	if days == 0 {
		days = 7
	}
	out = append(out, SnoozePreset{ID: SnoozeNextWeek, Until: time.Date(y, m, d+days, 9, 0, 0, 0, loc)})
	return out
}

// ValidCustomSnooze reports whether a custom wake time can be saved: in the future and within a year.
func ValidCustomSnooze(t, now time.Time) bool {
	return t.After(now) && t.Sub(now) <= protocol.MaxSnoozeAhead
}

// Wake time label kinds for SnoozeWakeKind.
const (
	WakeToday    = "today"
	WakeTomorrow = "tomorrow"
	WakeLater    = "later"
)

// SnoozeWakeKind says how to name a wake time relative to now: today, tomorrow or a later date.
func SnoozeWakeKind(t, now time.Time) string {
	t = t.In(now.Location())
	y, m, d := now.Date()
	ty, tm, td := t.Date()
	if ty == y && tm == m && td == d {
		return WakeToday
	}
	if tomorrow := time.Date(y, m, d+1, 0, 0, 0, 0, now.Location()); ty == tomorrow.Year() && tm == tomorrow.Month() && td == tomorrow.Day() {
		return WakeTomorrow
	}
	return WakeLater
}

// --- Inbox actions ---

// SnoozeWorkspace snoozes the workspace until until, or until woken when indefinite.
func (s *AppState) SnoozeWorkspace(workspaceID string, until time.Time, indefinite bool) {
	req := protocol.WorkspaceSnoozeRequest{WorkspaceID: workspaceID, Indefinite: indefinite}
	if !indefinite {
		u := until
		req.Until = &u
	}
	s.setWorkspaceSnooze(req)
}

// WakeWorkspace ends the workspace's snooze now.
func (s *AppState) WakeWorkspace(workspaceID string) {
	s.setWorkspaceSnooze(protocol.WorkspaceSnoozeRequest{WorkspaceID: workspaceID, Clear: true})
}

func (s *AppState) setWorkspaceSnooze(req protocol.WorkspaceSnoozeRequest) {
	cl := s.Client()
	if cl == nil || req.WorkspaceID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ws, err := cl.SetWorkspaceSnooze(ctx, req)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertWorkspace(ws)
		})
	}()
}

// inboxNeedsOrder is the rows of the status list that wait on the user (inboxAttentionSections), in the order it shows them right now, held in place while the sidebar shows it frozen.
func (sh *ShellUIState) inboxNeedsOrder() []string {
	secs := sh.InboxSections()
	if sh.SidebarGrouping.Get() == SidebarGroupStatus {
		secs = sh.SidebarSections()
	}
	var ids []string
	for _, name := range inboxAttentionSections {
		for _, sec := range secs {
			if sec.Key != "inbox:"+name {
				continue
			}
			for _, w := range sec.Workspaces {
				ids = append(ids, w.ID)
			}
		}
	}
	return ids
}

// DoneWorkspace is the inbox's Done: it archives the workspace, or only marks it read while an automation still works on it, and when it was the open workspace opens the next Needs you row in visible order (the previous one when it was last, the new workspace page when none is left) and closes its tab. A workspace whose archive needs confirmation (uncommitted changes, unpushed work) goes through the usual archive confirmation instead, which leaves it open if the user cancels.
func (sh *ShellUIState) DoneWorkspace(wsID string) {
	app := sh.app
	var target *protocol.Workspace
	for _, w := range app.Workspaces.GetUntracked() {
		if w.ID == wsID {
			cp := w
			target = &cp
		}
	}
	if target == nil {
		return
	}
	needs := sh.untrackedNeedsOrder()
	automated := sh.automatedUntracked()[wsID]
	open := app.ActiveNav.GetUntracked() == NavWorkspace && app.SelectedWorkspaceID.GetUntracked() == wsID
	if automated {
		if next := NextAfterDone(needs, wsID); open && next != "" {
			app.SelectWorkspace(next)
		}
		app.MarkWorkspaceRead(wsID)
		return
	}
	if (target.CheckoutStatus != nil && target.CheckoutStatus.Dirty) || WorkspaceArchiveRisk(*target).Risky() {
		app.ArchiveConfirmWS.Set(target)
		return
	}
	if open {
		if next := NextAfterDone(needs, wsID); next != "" {
			app.SelectWorkspace(next)
		} else {
			app.SelectedWorkspaceID.Set("")
		}
		app.CloseWorkspaceTab(wsID)
	}
	sh.ArchiveWorkspacesNow([]protocol.Workspace{*target}, false)
}

// DoneAndNext is Done on the open workspace followed by OpenAttention on the workspace Done opens next, the next one that needs the user (workspace.done_next). It reports false when no workspace is open.
func (sh *ShellUIState) DoneAndNext() bool {
	app := sh.app
	wsID := app.SelectedWorkspaceID.GetUntracked()
	if app.ActiveNav.GetUntracked() != NavWorkspace || wsID == "" {
		return false
	}
	sh.DoneWorkspace(wsID)
	if next := app.SelectedWorkspaceID.GetUntracked(); next != "" && next != wsID {
		app.OpenAttention(next)
	}
	return true
}

// NavigateNextAttention opens the next workspace that needs the user, in the inbox's order, on the agent that waits there (workspace.navigate.next_attention).
func (sh *ShellUIState) NavigateNextAttention() {
	if next := NextAttention(sh.untrackedNeedsOrder(), sh.app.SelectedWorkspaceID.GetUntracked()); next != "" {
		sh.app.OpenAttention(next)
	}
}

func (sh *ShellUIState) untrackedNeedsOrder() []string {
	return core.Untracked(sh.app.Scope, sh.inboxNeedsOrder)
}

func (sh *ShellUIState) automatedUntracked() map[string]bool {
	app := sh.app
	return AutomatedWorkspaces(app.Schedules.GetUntracked(), sh.ChangeRequestWatches.GetUntracked(), app.Agents.GetUntracked())
}

// InboxSections is the status list of the sidebar's workspaces, those the provenance filters hide left out (tracked); SidebarSections holds it in place while the sidebar is frozen.
func (sh *ShellUIState) InboxSections() []SidebarSection {
	app := sh.app
	agents := app.Agents.Get()
	hidden := sh.HiddenProvenance.Get()
	var shown []protocol.Workspace
	for _, w := range app.Workspaces.Get() {
		if !workspaceHiddenByProvenance(w, agents, hidden) {
			shown = append(shown, w)
		}
	}
	return BuildInbox(InboxInput{
		Workspaces: shown,
		Agents:     app.Agents.Get(),
		Automated:  AutomatedWorkspaces(app.Schedules.Get(), sh.ChangeRequestWatches.Get(), app.Agents.Get()),
		Query:      app.SidebarFilter.Get(),
		LabelID:    app.SelectedLabelID.Get(),
		Now:        time.Now(),
	})
}

// refreshChangeRequestWatches loads the PR watches the inbox counts as active automation; the daemon pushes changes afterwards.
func (sh *ShellUIState) refreshChangeRequestWatches(ctx context.Context) {
	cl := sh.app.Client()
	if cl == nil {
		return
	}
	if list, err := cl.ListChangeRequestWatches(ctx, ""); err == nil {
		sh.app.Scope.Post(func() { sh.ChangeRequestWatches.Set(list) })
	}
}
