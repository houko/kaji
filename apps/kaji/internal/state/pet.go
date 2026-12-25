package state

import (
	"cmp"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PetMood is what the desktop pet acts out, one reading of every session the app knows.
type PetMood int

const (
	// PetIdle is nothing running and nothing unread.
	PetIdle PetMood = iota
	// PetWorking is a session running its turn.
	PetWorking
	// PetWaiting is a permission prompt, a question or a plan waiting for the user.
	PetWaiting
	// PetDone is an unread finish.
	PetDone
	// PetFailed is an unread error, or a turn a usage limit stopped.
	PetFailed
)

// petFresh is how long an unread finish or error covers the sessions that still run. After it the pet works along with them again, and shows what is unread once they rest.
const petFresh = 2 * time.Minute

// PetSession is the place a click on the pet opens: a top-level session and its workspace, on a remote host or, with no HostID, on the active one.
type PetSession struct {
	HostID, WorkspaceID, SessionID string
	// Title is the session's, or its workspace's while it has none.
	Title string
	Kind  AttentionKind
}

// PetStatus is what the pet shows. Target is the session behind it: the one the user has to answer or read, else the last active one, the zero one when there is no workspace at all. Until is when the mood changes by itself, the zero time for never.
type PetStatus struct {
	Mood   PetMood
	Target PetSession
	Until  time.Time
}

// PetStatus reads the pet's status at now from the ranking the sidebar, the inbox and the Dock badge share (tracked).
func (s *AppState) PetStatus(now time.Time) PetStatus {
	return petStatus(s.petHosts(), now)
}

// petHosts are the hosts the pet speaks for, the active one first and with no ID (tracked).
func (s *AppState) petHosts() []RemoteHost {
	return reachableHosts(RemoteHost{Workspaces: s.Workspaces.Get(), Sessions: s.Sessions.Get()}, s.RemoteHosts(), !s.LostAt.Get().IsZero())
}

// reachableHosts leaves out what nobody can vouch for: a host the app lost keeps its last lists, whose sessions may have finished long ago. Of a lost active host the workspaces stay, as a click still opens the last one, and the hosts reached through it go too.
func reachableHosts(active RemoteHost, remote []RemoteHost, lost bool) []RemoteHost {
	if lost {
		active.Sessions = nil
	}
	out := []RemoteHost{active}
	for _, h := range remote {
		if h.Status != RemoteOffline && (!lost || !h.Hub) {
			out = append(out, h)
		}
	}
	return out
}

func petStatus(hosts []RemoteHost, now time.Time) PetStatus {
	ranked := RankAllWorkspaces(false, nil, nil, hosts, now)
	unread := len(ranked) > 0 && ranked[0].Kind.NeedsUser()
	if unread && petMood(ranked[0].Kind) == PetWaiting {
		return PetStatus{Mood: PetWaiting, Target: petSessionOf(ranked[0])}
	}
	busy := petSessions(hosts, now)
	working := slices.IndexFunc(busy, func(a PetSession) bool { return a.Kind == AttentionWorking })
	if a, since, ok := freshUnread(hosts, now); ok {
		status := PetStatus{Mood: petMood(a.Kind), Target: a, Until: since.Add(petFresh)}
		if working < 0 && a == petSessionOf(ranked[0]) {
			status.Until = time.Time{}
		}
		return status
	}
	if working >= 0 {
		return PetStatus{Mood: PetWorking, Target: busy[working]}
	}
	if unread {
		return PetStatus{Mood: petMood(ranked[0].Kind), Target: petSessionOf(ranked[0])}
	}
	for _, r := range ranked {
		if r.Kind == AttentionIdle && !r.Workspace.Archived {
			return PetStatus{Target: petSessionOf(r)}
		}
	}
	return PetStatus{}
}

// freshUnread is the error or finish of the last petFresh to show, and since when it is unread: errors first, and the longest unread of a kind. It looks at the sessions, as the ranking has one kind for a workspace and an old error there would hide what another of its sessions just finished.
func freshUnread(hosts []RemoteHost, now time.Time) (fresh PetSession, since time.Time, ok bool) {
	for _, h := range hosts {
		for _, w := range h.Workspaces {
			if w.Archived || w.IsSnoozed(now) {
				continue
			}
			live := liveSessions(h.Sessions, w.ID)
			for _, a := range h.Sessions {
				if _, here := live[a.ID]; !here {
					continue
				}
				k, at := SessionAttention(a), waitingSince(a)
				if mood := petMood(k); mood != PetFailed && mood != PetDone || !now.Before(at.Add(petFresh)) {
					continue
				}
				if !ok || k < fresh.Kind || k == fresh.Kind && at.Before(since) {
					top := topSession(live, a)
					fresh, since, ok = PetSession{HostID: h.ID, WorkspaceID: w.ID, SessionID: top.ID, Title: cmp.Or(top.Title, w.Title), Kind: k}, at, true
				}
			}
		}
	}
	return fresh, since, ok
}

func petMood(k AttentionKind) PetMood {
	switch k {
	case AttentionPermission, AttentionQuestion:
		return PetWaiting
	case AttentionFailed, AttentionUsageLimited:
		return PetFailed
	case AttentionReady:
		return PetDone
	case AttentionWorking:
		return PetWorking
	case AttentionSnoozed, AttentionIdle:
		return PetIdle
	}
	return PetIdle
}

func petSessionOf(r RankedWorkspace) PetSession {
	return PetSession{HostID: r.HostID, WorkspaceID: r.Workspace.ID, SessionID: r.Top.ID, Title: cmp.Or(r.Top.Title, r.Workspace.Title), Kind: r.Kind}
}

// PetSessions are the sessions in the middle of a turn, which the pet's menu lists: those waiting for the user first, then those working, the most recently active first within a workspace (tracked).
func (s *AppState) PetSessions(now time.Time) []PetSession {
	return petSessions(s.petHosts(), now)
}

func petSessions(hosts []RemoteHost, now time.Time) []PetSession {
	var out []PetSession
	for _, h := range hosts {
		for _, w := range h.Workspaces {
			if !w.Archived && !w.IsSnoozed(now) {
				out = append(out, busySessions(h.ID, w, h.Sessions)...)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b PetSession) int { return cmp.Compare(a.Kind, b.Kind) })
	return out
}

// busySessions are workspace w's top-level sessions that run or wait for an answer in their turn, themselves or through a child session, the most recently active first.
func busySessions(hostID string, w protocol.Workspace, sessions []protocol.SessionSnapshot) []PetSession {
	live := liveSessions(sessions, w.ID)
	kinds := map[string]AttentionKind{}
	var tops []protocol.SessionSnapshot
	for _, a := range sessions {
		if _, ok := live[a.ID]; !ok {
			continue
		}
		k := SessionAttention(a)
		if k > AttentionQuestion && k != AttentionWorking {
			continue
		}
		top := topSession(live, a)
		if was, ok := kinds[top.ID]; ok {
			kinds[top.ID] = min(was, k)
			continue
		}
		kinds[top.ID] = k
		tops = append(tops, top)
	}
	slices.SortStableFunc(tops, func(a, b protocol.SessionSnapshot) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	out := make([]PetSession, len(tops))
	for i, a := range tops {
		out[i] = PetSession{HostID: hostID, WorkspaceID: w.ID, SessionID: a.ID, Title: cmp.Or(a.Title, w.Title), Kind: kinds[a.ID]}
	}
	return out
}

// OpenPetSession opens a, on its chat with the attention slot asked to take focus when it waits for the user, and then calls opened. A remote host's session opens once the app has switched to that host, and a session that is gone by then leaves its workspace. The zero session opens nothing.
func (s *AppState) OpenPetSession(a PetSession, opened func()) {
	open := func(wsID string) {
		if a.SessionID == "" || !s.OpenSession(a.SessionID) {
			s.OpenAttention(wsID)
		} else if a.Kind.NeedsUser() {
			s.Shell.FocusAttentionSlot.Set(true)
		}
		opened()
	}
	switch {
	case a.WorkspaceID == "":
	case a.HostID != "":
		s.openOnRemoteHost(a.HostID, a.WorkspaceID, open)
	default:
		open(a.WorkspaceID)
	}
}

// PetPlace is where the pet's window stands, its top left corner in desktop screen points; the zero value is the pet's own corner of the screen.
type PetPlace struct {
	X, Y  core.Points
	Moved bool
}
