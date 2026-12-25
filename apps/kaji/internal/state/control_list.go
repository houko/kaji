package state

import (
	"cmp"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The phone's Control list has one row for everything that works for the user. Three things can own a row, and what one owns shows nowhere else:
//   - a mission owns its workspace, the workspaces under it, and the sessions in its seats and tasks;
//   - a bot owns the workspace of its home session;
//   - any other workspace is a row by itself, with its sessions, their sub-agents and their side chats.
// A row follows its owner and not a session, so it stays the same row while another session of the workspace takes over.

// ControlOwner is what a row stands for.
type ControlOwner int

const (
	ControlWorkspace ControlOwner = iota
	ControlMission
	ControlBot
)

// ControlRow is one row of the list.
type ControlRow struct {
	// Key identifies the row: "workspace:", "mission:" or "bot:" and the owner's ID, a remote host's under its RemoteHostKey.
	Key   string
	Owner ControlOwner
	// HostID is the remote host the row belongs to, "" for the active one, and Offline marks a remote host the app cannot reach.
	HostID  string
	Offline bool
	// Workspace is the zero one for a mission still waiting for its own.
	Workspace protocol.Workspace
	// Session carries the row's Kind: the top-level session that waits, failed, works or finished, else the one that was active last.
	Session protocol.SessionSnapshot
	Mission protocol.BotItem
	Bot     protocol.Bot
	// Staff is the person who does the work, the zero one when it is nobody of the company.
	Staff protocol.StudioEmployee
	Kind  AttentionKind
	// Requests are what the row asks, the oldest first. A row can wait without one: a mission stopped for its owner, or a session whose request has not arrived. A snoozed row keeps them, as its conversation can still answer, but neither waits nor has a card in the deck.
	Requests []ControlRequest
	// At is when the row's last turn event was: it asked, finished, failed or started, or the user wrote.
	At time.Time
	// Queued is how many messages wait for the row's sessions to finish.
	Queued int
	// workspaces are the IDs of the workspaces the row stands for.
	workspaces []string
}

// ControlRequestKind is what a request asks.
type ControlRequestKind int

const (
	ControlPermission ControlRequestKind = iota
	ControlQuestion
	ControlPlan
	// ControlAccept is a mission whose result waits to be accepted.
	ControlAccept
)

// ControlRequest is one thing a row asks of the user.
type ControlRequest struct {
	Key string
	// Row is the Key of the row that asks.
	Row  string
	Kind ControlRequestKind
	// Card is the permission, question or plan, for AppState.DecidePermission, ApproveCard and DenyCard.
	Card SlotCard
	// Mission is what ControlAccept asks about.
	Mission protocol.BotItem
	Since   time.Time
}

// Waits reports whether the row waits on the user to act.
func (r ControlRow) Waits() bool { return r.Kind == AttentionPermission || r.Kind == AttentionQuestion }

// ControlInput is what BuildControlList reads.
type ControlInput struct {
	Origin     string // the active host's ID, which answers are tied to
	Workspaces []protocol.Workspace
	Sessions   []protocol.SessionSnapshot
	Remote     []RemoteHost
	Missions   []protocol.BotItem
	Staff      []protocol.StudioEmployee
	Bots       []protocol.Bot
	// Completed are the active host's workspaces the user marked Done.
	Completed map[string]bool
	Clock     *TurnClock
	Now       time.Time
}

// BuildControlList builds the rows of every host, the last turn event first.
func BuildControlList(in ControlInput) []ControlRow {
	rows := controlHost(in, RemoteHost{Workspaces: in.Workspaces, Sessions: in.Sessions})
	in.Missions, in.Staff, in.Bots, in.Completed = nil, nil, nil, nil
	for _, h := range in.Remote {
		rows = append(rows, controlHost(in, h)...)
	}
	slices.SortStableFunc(rows, func(a, b ControlRow) int {
		return cmp.Or(b.At.Compare(a.At), cmp.Compare(a.Key, b.Key))
	})
	return rows
}

// controlHost builds the rows of host h, the active one when it has no ID.
func controlHost(in ControlInput, h RemoteHost) []ControlRow {
	key := func(kind, id string) string {
		if h.ID != "" {
			id = RemoteHostKey(h.ID, id)
		}
		return kind + ":" + id
	}
	workspaces := map[string]protocol.Workspace{}
	children := map[string][]string{}
	for _, w := range h.Workspaces {
		if !w.Archived {
			workspaces[w.ID] = w
			children[w.ParentWorkspaceID] = append(children[w.ParentWorkspaceID], w.ID)
		}
	}
	live := map[string]protocol.SessionSnapshot{}
	for _, a := range h.Sessions {
		if !a.Archived {
			live[a.ID] = a
		}
	}
	// top is the top-level session of a, whose row it folds into.
	top := func(a protocol.SessionSnapshot) protocol.SessionSnapshot {
		for seen := map[string]bool{a.ID: true}; ; seen[a.ID] = true {
			parent, ok := live[a.ParentSessionID]
			if !ok || seen[parent.ID] {
				return a
			}
			a = parent
		}
	}
	taken, seated := map[string]string{}, map[string]string{} // the workspaces and sessions a mission or a bot owns, by row key
	var claim func(ws, row string)
	claim = func(ws, row string) {
		if _, ok := taken[ws]; ws == "" || ok {
			return
		}
		taken[ws] = row
		for _, child := range children[ws] {
			claim(child, row)
		}
	}
	var rows []ControlRow
	for _, it := range controlMissions(in.Missions) {
		row := ControlRow{Key: key("mission", it.ID), Owner: ControlMission, Mission: it, Workspace: workspaces[it.WorkspaceID], Staff: missionLead(it, in.Staff)}
		if closed := it.Status == protocol.BotItemClosed; closed && (row.Workspace.ID == "" || taken[it.WorkspaceID] != "") {
			continue // its workspace is gone, or later work took it over
		}
		claim(it.WorkspaceID, row.Key)
		m := it.Studio
		seats := []string{it.SessionID, m.ActiveID}
		for _, hire := range m.Hires {
			seats = append(seats, hire.SessionID)
		}
		for _, task := range m.Tasks {
			seats = append(seats, task.SessionID)
			claim(task.WorkspaceID, row.Key)
		}
		for _, id := range seats {
			if _, ok := seated[id]; id != "" && !ok {
				seated[id] = row.Key
			}
		}
		rows = append(rows, row)
	}
	for _, b := range in.Bots {
		a, ok := live[b.HomeSessionID]
		if !ok || seated[a.ID] != "" || taken[a.WorkspaceID] != "" {
			continue
		}
		row := ControlRow{Key: key("bot", b.ID), Owner: ControlBot, Bot: b, Workspace: workspaces[a.WorkspaceID]}
		if i := slices.IndexFunc(in.Staff, func(p protocol.StudioEmployee) bool { return p.ID == b.ID }); i >= 0 {
			row.Staff = in.Staff[i]
		}
		claim(a.WorkspaceID, row.Key)
		seated[a.ID] = row.Key
		rows = append(rows, row)
	}
	// Every session is counted once, in the row that owns it, its top-level session or that one's workspace.
	sessions := map[string][]protocol.SessionSnapshot{}
	for _, a := range h.Sessions {
		if a.Archived {
			continue
		}
		t := top(a)
		row := cmp.Or(seated[a.ID], seated[t.ID], taken[a.WorkspaceID], taken[t.WorkspaceID])
		if row == "" {
			row = key("workspace", t.WorkspaceID)
			if _, ok := workspaces[t.WorkspaceID]; !ok {
				continue
			}
		}
		sessions[row] = append(sessions[row], a)
	}
	for _, w := range h.Workspaces {
		k := key("workspace", w.ID)
		if w.Archived || taken[w.ID] != "" || len(sessions[k]) == 0 || in.Completed[w.ID] {
			continue
		}
		rows = append(rows, ControlRow{Key: k, Workspace: w})
	}
	owned := map[string][]string{}
	for _, w := range h.Workspaces {
		row := cmp.Or(taken[w.ID], key("workspace", w.ID))
		owned[row] = append(owned[row], w.ID)
	}
	for row, list := range sessions {
		for _, a := range list {
			// A worktree whose sessions all answer to one elsewhere is part of that one's row.
			if taken[a.WorkspaceID] == "" && len(sessions[key("workspace", a.WorkspaceID)]) == 0 && !slices.Contains(owned[row], a.WorkspaceID) {
				owned[row] = append(owned[row], a.WorkspaceID)
			}
		}
	}
	out := rows[:0]
	for _, r := range rows {
		r.workspaces = owned[r.Key]
		r.HostID, r.Offline = h.ID, h.Status == RemoteOffline
		if r.settle(in, h, sessions[r.Key], top) {
			out = append(out, r)
		}
	}
	return out
}

// settle works out what row r is doing from its sessions and its mission, and reports whether it belongs in the list.
func (r *ControlRow) settle(in ControlInput, h RemoteHost, sessions []protocol.SessionSnapshot, top func(protocol.SessionSnapshot) protocol.SessionSnapshot) bool {
	open := r.Owner == ControlMission && r.Mission.Status != protocol.BotItemClosed
	if !open && in.Completed[r.Workspace.ID] {
		return false
	}
	r.Kind = AttentionIdle
	if r.Owner == ControlMission {
		r.At = in.Clock.mission(r.Mission)
	}
	var carrier protocol.SessionSnapshot
	for _, a := range sessions {
		at := in.Clock.session(h.ID, a)
		k := SessionAttention(a)
		if r.Owner == ControlMission && k > AttentionQuestion {
			// The mission says how its own work goes. Once it is closed its sessions count again, from what they do after that.
			if open || !at.After(r.Mission.UpdatedAt) {
				k = AttentionIdle
			}
		}
		if t := top(a); t.ID == a.ID || k <= AttentionQuestion {
			if at.After(r.At) {
				r.At = at
			}
		}
		if k < r.Kind || carrier.ID == "" || k == r.Kind && a.UpdatedAt.After(carrier.UpdatedAt) {
			r.Kind, carrier = k, a
		}
		r.Queued += len(a.QueuedMessages)
		for _, p := range a.PendingPermissions {
			r.Requests = append(r.Requests, ControlRequest{Kind: ControlPermission, Since: p.CreatedAt, Card: SlotCard{Key: "permission:" + p.ID, Kind: SlotPermission, Session: a, Permission: p, Since: p.CreatedAt}})
		}
		for _, q := range a.PendingQuestions {
			kind := ControlQuestion
			if q.Kind == QuestionKindPlan {
				kind = ControlPlan
			}
			r.Requests = append(r.Requests, ControlRequest{Kind: kind, Since: q.CreatedAt, Card: SlotCard{Key: "question:" + q.ID, Kind: SlotQuestion, Session: a, Question: q, Since: q.CreatedAt}})
		}
	}
	if carrier.ID != "" {
		r.Session = top(carrier)
	}
	if open && !r.Waits() {
		// The seat whose turn it is speaks for the mission.
		if i := slices.IndexFunc(sessions, func(a protocol.SessionSnapshot) bool { return a.ID == r.Mission.Studio.ActiveID }); i >= 0 {
			r.Session = sessions[i]
		}
	}
	for i := range r.Requests {
		req := &r.Requests[i]
		req.Card.Origin, req.Card.HostID, req.Card.ServerID = in.Origin, h.ID, h.ServerID
		if h.ID != "" {
			req.Card.Key = RemoteHostKey(h.ID, req.Card.Key)
		}
		req.Key, req.Row = req.Card.Key, r.Key
	}
	if open && !r.Waits() {
		phase := r.Mission.Studio.Phase
		switch {
		case phase == "stopped" || phase == "queue-error":
			r.Kind = AttentionFailed
		case r.Mission.Status == protocol.BotItemNeedsYou:
			r.Kind = AttentionPermission
			if phase == "review" {
				r.Requests = append(r.Requests, ControlRequest{Key: "mission:" + r.Mission.ID, Row: r.Key, Kind: ControlAccept, Mission: r.Mission, Since: r.At})
			}
		case r.Mission.Status == protocol.BotItemInProgress:
			r.Kind = AttentionWorking
		}
	}
	slices.SortStableFunc(r.Requests, func(a, b ControlRequest) int { return a.Since.Compare(b.Since) })
	if r.Workspace.IsSnoozed(in.Now) {
		r.Kind = AttentionSnoozed
	}
	return true
}

// controlMissions are the missions that own a row, the latest first: a retry stands for the attempt it replaces, and one called off stands for nothing.
func controlMissions(items []protocol.BotItem) []protocol.BotItem {
	replaced := map[string]bool{}
	for _, it := range items {
		if it.Studio != nil && it.Studio.Previous != "" && it.Studio.QueuedAt == nil {
			replaced[it.Studio.Previous] = true
		}
	}
	var out []protocol.BotItem
	for _, it := range items {
		if it.Studio == nil || it.Studio.Phase == "cancelled" || replaced[it.ID] && (it.Status == protocol.BotItemClosed || it.Studio.Phase == "stopped" || it.Studio.Phase == "returned") {
			continue
		}
		out = append(out, it)
	}
	slices.SortStableFunc(out, func(a, b protocol.BotItem) int {
		// Work that goes on keeps its workspace from what was accepted there before.
		if x, y := a.Status == protocol.BotItemClosed, b.Status == protocol.BotItemClosed; x != y {
			if x {
				return 1
			}
			return -1
		}
		return b.CreatedAt.Compare(a.CreatedAt)
	})
	return out
}

// missionLead is who leads mission it, with the look the office gives a lead it keeps no record of.
func missionLead(it protocol.BotItem, staff []protocol.StudioEmployee) protocol.StudioEmployee {
	if id := it.StudioEmployeeID(0); id != "" {
		if i := slices.IndexFunc(staff, func(p protocol.StudioEmployee) bool { return p.ID == id }); i >= 0 {
			return staff[i]
		}
	}
	m := it.Studio
	return protocol.StudioEmployee{ID: it.BotID, Name: m.Lead, Room: m.Room, Level: m.Level, Provider: m.Provider, Model: m.Model, Look: protocol.DefaultStudioLeadLook(m.Room, m.Lead)}
}

// MissionOfSession is the mission session id works on, the latest of several, and who of staff the session is there. It is false for a session of no mission.
func MissionOfSession(missions []protocol.BotItem, id string, staff []protocol.StudioEmployee) (protocol.BotItem, protocol.StudioEmployee, bool) {
	var found protocol.BotItem
	who := ""
	for _, it := range missions {
		m := it.Studio
		if m == nil || id == "" || found.ID != "" && !it.UpdatedAt.After(found.UpdatedAt) {
			continue
		}
		seat := slices.IndexFunc(m.Hires, func(h protocol.StudioHire) bool { return h.SessionID == id })
		task := slices.IndexFunc(m.Tasks, func(t protocol.StudioTask) bool { return t.SessionID == id && t.EmployeeID != "" })
		switch {
		case task >= 0:
			who = m.Tasks[task].EmployeeID
		case seat >= 0:
			who = it.StudioEmployeeID(seat + 1)
		case it.SessionID == id:
			who = it.BotID
		default:
			continue
		}
		found = it
	}
	if found.ID == "" {
		return found, protocol.StudioEmployee{}, false
	}
	if i := slices.IndexFunc(staff, func(p protocol.StudioEmployee) bool { return p.ID == who }); i >= 0 {
		return found, staff[i], true
	}
	if who == found.BotID {
		return found, missionLead(found, staff), true
	}
	return found, protocol.StudioEmployee{}, false
}

// ControlFilter is a chip over the list.
type ControlFilter string

const (
	ControlAll     ControlFilter = ""
	ControlWaiting ControlFilter = "waiting"
	ControlRunning ControlFilter = "running"
	ControlNew     ControlFilter = "new"
	ControlFailed  ControlFilter = "failed"
	ControlSnoozed ControlFilter = "snoozed"
)

// ControlFilters lists the chips in the order they show.
var ControlFilters = []ControlFilter{ControlAll, ControlWaiting, ControlRunning, ControlNew, ControlFailed, ControlSnoozed}

// In reports whether row r shows under filter f. A snoozed row shows only under its own.
func (r ControlRow) In(f ControlFilter) bool {
	switch r.Kind {
	case AttentionPermission, AttentionQuestion:
		return f == ControlAll || f == ControlWaiting
	case AttentionWorking:
		return f == ControlAll || f == ControlRunning
	case AttentionReady:
		return f == ControlAll || f == ControlNew
	case AttentionFailed, AttentionUsageLimited:
		return f == ControlAll || f == ControlFailed
	case AttentionSnoozed:
		return f == ControlSnoozed
	}
	return f == ControlAll
}

// CountControl is how many rows show under each filter.
func CountControl(rows []ControlRow) map[ControlFilter]int {
	out := map[ControlFilter]int{}
	for _, r := range rows {
		for _, f := range ControlFilters {
			if r.In(f) {
				out[f]++
			}
		}
	}
	return out
}

// ControlDeck is the queue of decisions: the oldest request of each row that is not snoozed and whose host answers, the oldest first. The next request of a row follows once this one is answered, so the deck is as long as the rows that wait.
func ControlDeck(rows []ControlRow) []ControlRequest {
	var out []ControlRequest
	for _, r := range rows {
		if len(r.Requests) > 0 && !r.Offline && r.Kind != AttentionSnoozed {
			out = append(out, r.Requests[0])
		}
	}
	slices.SortStableFunc(out, func(a, b ControlRequest) int {
		return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.Key, b.Key))
	})
	return out
}

// ControlThreads are the rows under filter f as they show below deck: those that wait without a card there first, the longest waiting first, then the pinned ones, then the others, each by their last turn event. A row whose request is a card is not repeated.
func ControlThreads(rows []ControlRow, f ControlFilter, deck []ControlRequest) []ControlRow {
	carded := map[string]bool{}
	for _, req := range deck {
		carded[req.Row] = true
	}
	var out []ControlRow
	for _, r := range rows {
		if r.In(f) && !carded[r.Key] {
			out = append(out, r)
		}
	}
	rank := func(r ControlRow) int {
		switch {
		case r.Waits():
			return 0
		case r.Workspace.Pinned:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(out, func(a, b ControlRow) int {
		if n := cmp.Compare(rank(a), rank(b)); n != 0 || rank(a) != 0 {
			return n
		}
		return a.At.Compare(b.At)
	})
	return out
}

// HoldControl keeps next in the order prev had while the list is scrolled or touched: rows that left go, and new ones wait at the end.
func HoldControl(prev, next []ControlRow) []ControlRow {
	at := map[string]int{}
	for i, r := range prev {
		at[r.Key] = i
	}
	out := slices.Clone(next)
	place := func(r ControlRow) int {
		if i, ok := at[r.Key]; ok {
			return i
		}
		return len(prev)
	}
	slices.SortStableFunc(out, func(a, b ControlRow) int { return cmp.Compare(place(a), place(b)) })
	return out
}
