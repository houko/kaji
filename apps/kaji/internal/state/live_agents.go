package state

import (
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// liveTitleRunes bounds a title, as ActivityKit refuses content past 4 KB.
const liveTitleRunes = 48

// liveAgent is a conversation as the Live Activity and the widgets list it: the most urgent state among a top-level agent and those working under it.
type liveAgent struct {
	// ServerID and ID name the conversation a tap opens.
	ServerID, ID string
	Title        string
	Kind         AttentionKind
	// Since is when the state began: the request was asked, or the turn started. It is zero when the computer does not say.
	Since time.Time
	// Confirmed is when the agent's computer last told that this is so.
	Confirmed time.Time
	Muted     bool
	// Asker is the agent that carries the state, which may be a child of ID; its pending permission is what an answer names.
	Asker  protocol.AgentSnapshot
	Answer livePhase
}

func (a liveAgent) key() string { return RemoteHostKey(a.ServerID, a.ID) }

// active reports whether the agent keeps an activity going: it works, or it waits for an answer to go on.
func (a liveAgent) active() bool {
	return a.Kind == AttentionPermission || a.Kind == AttentionQuestion || a.Kind == AttentionWorking
}

// timer is what the running clock of a counts from, zero for none. A computer's clock may run ahead, and a timer counts down to a time that has not come.
func (a liveAgent) timer(now time.Time) time.Time {
	switch {
	case !a.active():
		return time.Time{}
	case a.Since.After(now):
		return now
	}
	return a.Since
}

// liveAgentsOf lists the conversations of one host that are not idle, unsorted. A snoozed or archived workspace has none: the user put it away.
func liveAgentsOf(serverID string, workspaces []protocol.Workspace, agents []protocol.AgentSnapshot, now time.Time) []liveAgent {
	muted, away := map[string]bool{}, map[string]bool{}
	for _, w := range workspaces {
		muted[w.ID] = w.IsMuted(now)
		away[w.ID] = w.Archived || w.IsSnoozed(now)
	}
	live := map[string]protocol.AgentSnapshot{}
	for _, a := range agents {
		if !a.Archived {
			live[a.ID] = a
		}
	}
	var out []liveAgent
	at := map[string]int{}
	for _, a := range agents {
		if a.Archived {
			continue
		}
		kind := AgentAttention(a)
		if kind == AttentionIdle || away[a.WorkspaceID] {
			continue
		}
		// A daemon before 0.1.0.18 does not say when a turn started, and what the app saw of it may be long after.
		var since time.Time
		switch {
		case kind == AttentionPermission && len(a.PendingPermissions) > 0 && !a.PendingPermissions[0].CreatedAt.IsZero():
			since = a.PendingPermissions[0].CreatedAt
		case kind == AttentionQuestion && len(a.PendingQuestions) > 0 && !a.PendingQuestions[0].CreatedAt.IsZero():
			since = a.PendingQuestions[0].CreatedAt
		case a.TurnStartedAt != nil:
			since = *a.TurnStartedAt
		}
		top := topAgent(live, a)
		it := liveAgent{ServerID: serverID, ID: top.ID, Title: liveTitle(a, top), Kind: kind, Since: since, Muted: muted[a.WorkspaceID] || a.IsMuted(now) || top.IsMuted(now), Asker: a}
		i, listed := at[top.ID]
		switch {
		case !listed:
			at[top.ID] = len(out)
			out = append(out, it)
		case it.Kind < out[i].Kind || it.Kind == out[i].Kind && a.ID == top.ID:
			out[i] = it
		}
	}
	return out
}

// liveTitle names the agent that asks, or the conversation when a child of it only works.
func liveTitle(a, top protocol.AgentSnapshot) string {
	if !AgentAttention(a).NeedsUser() {
		a = top
	}
	if t := strings.TrimSpace(a.Title); t != "" {
		return clipRunes(t, liveTitleRunes)
	}
	if t := strings.TrimSpace(top.Title); t != "" {
		return clipRunes(t, liveTitleRunes)
	}
	return nonEmptyString(a.Provider, "Kaji")
}

// liveHost is what the app last knew of one computer.
type liveHost struct {
	// id is the computer's saved host, or, for hub, its connected-host ID on the active daemon.
	id  string
	hub bool
	// online is whether its lists are those of a live connection.
	online     bool
	workspaces []protocol.Workspace
	agents     []protocol.AgentSnapshot
	fetched    time.Time
	// confirmed is when the computer last told that the lists are right.
	confirmed time.Time
	// lostAt is when its connection went, zero while it is online.
	lostAt time.Time
}

// lost reports whether the connection has been gone for longer than reconnecting takes.
func (h *liveHost) lost(now time.Time) bool {
	return !h.lostAt.IsZero() && now.Sub(h.lostAt) >= liveHold
}

// syncHosts brings hosts up to date with the app's lists (tracked). A computer the app is reconnecting to, or switching away from, keeps the lists it had.
func (l *LiveState) syncHosts(now time.Time) {
	s := l.app
	here := map[string]bool{}
	note := func(server, id string, hub, online bool, workspaces []protocol.Workspace, agents []protocol.AgentSnapshot, fetched time.Time) {
		h := l.hosts[server]
		if h == nil {
			if !online {
				return
			}
			h = &liveHost{confirmed: now}
			l.hosts[server] = h
		}
		here[server] = true
		// Lists are replaced, never edited, so another one is word from the computer, unlike a change of status.
		if online && (!sameList(h.agents, agents) || !fetched.Equal(h.fetched)) {
			h.confirmed = now
		}
		h.id, h.hub, h.workspaces, h.agents, h.fetched = id, hub, workspaces, agents, fetched
		l.setOnline(h, online, now)
	}
	connected, workspaces, agents := s.ConnStatus.Get() == "connected", s.Workspaces.Get(), s.Agents.Get()
	server, active := s.ServerInfo.Get().ServerID, s.ActiveHostID.Get()
	if active != "" && server != "" && s.Home.directoryReady {
		note(server, active, false, connected, workspaces, agents, time.Time{})
	}
	for _, h := range s.RemoteHosts() {
		if h.ServerID != "" {
			note(h.ServerID, h.ID, h.Hub, h.Status == RemoteOnline, h.Workspaces, h.Agents, h.Fetched)
		}
	}
	saved := map[string]bool{active: true}
	for _, h := range s.Hosts.Get() {
		saved[h.ID] = true
	}
	for server, h := range l.hosts {
		if here[server] {
			continue
		}
		if h.hub || !saved[h.id] {
			delete(l.hosts, server)
			continue
		}
		l.setOnline(h, false, now)
	}
}

func (l *LiveState) setOnline(h *liveHost, online bool, now time.Time) {
	h.online = online
	switch {
	case online:
		h.lostAt = time.Time{}
	case h.lostAt.IsZero():
		h.lostAt = now
	}
}

// sameList reports whether a and b are the same slice.
func sameList(a, b []protocol.AgentSnapshot) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// sortLive orders conversations as sortRanked orders workspaces: by urgency, the longest waiting first, and among the working the latest started first.
func sortLive(list []liveAgent) {
	slices.SortStableFunc(list, func(a, b liveAgent) int {
		if a.Kind != b.Kind {
			return int(a.Kind) - int(b.Kind)
		}
		if a.Kind.NeedsUser() {
			return a.Since.Compare(b.Since)
		}
		return b.Since.Compare(a.Since)
	})
}
