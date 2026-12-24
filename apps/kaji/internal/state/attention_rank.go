package state

import (
	"sort"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// AttentionKind is what an agent or a workspace waits on, the one ranking the sidebar, the inbox, Bots, the Dock badge and OpenAttention share. Kinds order by urgency, most urgent first, so a smaller kind outranks a larger one.
type AttentionKind int

// Attention kinds, most urgent first. A new kind must be placed in every switch over kinds (attentionInboxSection, the theme's glyphs); TestAttentionKindsPlaced fails until it is.
const (
	// AttentionPermission is a permission prompt waiting for the user.
	AttentionPermission AttentionKind = iota
	// AttentionQuestion is a question or a plan waiting for the user's answer.
	AttentionQuestion
	// AttentionFailed is an unread error.
	AttentionFailed
	// AttentionUsageLimited is a turn a usage limit stopped, which continues once the limit resets.
	AttentionUsageLimited
	// AttentionReady is an unread finish, ready for review.
	AttentionReady
	// AttentionWorking is an agent running its turn.
	AttentionWorking
	// AttentionSnoozed is a workspace snoozed until its wake time.
	AttentionSnoozed
	// AttentionIdle is settled and read: nothing to do.
	AttentionIdle
)

// AttentionKinds lists every kind, most urgent first.
var AttentionKinds = []AttentionKind{AttentionPermission, AttentionQuestion, AttentionFailed, AttentionUsageLimited, AttentionReady, AttentionWorking, AttentionSnoozed, AttentionIdle}

// NeedsUser reports whether the kind asks something of the user: everything up to an unread finish. The Dock badge counts workspaces of kinds up to AttentionUsageLimited.
func (k AttentionKind) NeedsUser() bool { return k <= AttentionReady }

// Provider work can outlive the turn that launched it.
func hasRunningSubagent(a protocol.AgentSnapshot) bool {
	for _, sub := range a.ProviderSubagents {
		if sub.Status == protocol.ProviderSubagentRunning && !sub.Dismissed {
			return true
		}
	}
	return false
}

// AgentAttention classifies one agent, as protocol.AgentStateBucket does, telling a question or plan apart from a permission prompt. An archived agent is idle.
func AgentAttention(a protocol.AgentSnapshot) AttentionKind {
	switch {
	case a.Archived:
		return AttentionIdle
	case protocol.AgentNeedsInput(a):
		if len(a.PendingPermissions) == 0 && (len(a.PendingQuestions) > 0 || strings.HasPrefix(a.AttentionReason, "question:")) {
			return AttentionQuestion
		}
		return AttentionPermission
	case a.UsageLimit.WaitingForReset() && a.Status == protocol.AgentStatusError:
		return AttentionUsageLimited
	case a.AttentionRequired && a.AttentionReason == protocol.AttentionError:
		return AttentionFailed
	case a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing || hasRunningSubagent(a):
		return AttentionWorking
	case a.AttentionRequired:
		return AttentionReady
	}
	return AttentionIdle
}

// RankedWorkspace is a workspace with its place in the ranking: its kind, the top-level agent that carries it (the zero agent when the workspace has none), how many other top-level agents also need the user, and since when it waits (for a kind that needs the user) or was last active (otherwise).
type RankedWorkspace struct {
	// HostID is the remote host the workspace belongs to (RemoteHost), "" for the active host's.
	HostID    string
	Workspace protocol.Workspace
	Kind      AttentionKind
	Top       protocol.AgentSnapshot
	Others    int
	Since     time.Time
}

// WorkspaceAttention ranks one workspace at now: its most urgent agent's kind, or AttentionSnoozed while it is snoozed; top is the top-level agent that kind belongs to, since a child agent or side chat waits through its top-level agent, whose chat carries its approvals; others counts the other top-level agents that need the user. An archived workspace is idle.
func WorkspaceAttention(ws protocol.Workspace, agents []protocol.AgentSnapshot, now time.Time) (kind AttentionKind, top protocol.AgentSnapshot, others int) {
	r := rankWorkspace(ws, agents, now)
	return r.Kind, r.Top, r.Others
}

// RankWorkspace ranks one workspace at now: its kind, the agent that carries it, and since when it waits or was last active.
func RankWorkspace(ws protocol.Workspace, agents []protocol.AgentSnapshot, now time.Time) RankedWorkspace {
	return rankWorkspace(ws, agents, now)
}

// RankWorkspaces orders workspaces by kind, most urgent first. Within a kind that needs the user the longest waiting comes first; within the others the most recently active.
func RankWorkspaces(workspaces []protocol.Workspace, agents []protocol.AgentSnapshot, now time.Time) []RankedWorkspace {
	out := rankHost("", workspaces, agents, now, nil)
	sortRanked(out)
	return out
}

// RankAllWorkspaces ranks the active host's workspaces (when local) together with those of the remote hosts, in one order as RankWorkspaces ranks one host's; each host's workspaces rank against its own agents, and a remote one carries its host's ID.
func RankAllWorkspaces(local bool, workspaces []protocol.Workspace, agents []protocol.AgentSnapshot, remote []RemoteHost, now time.Time) []RankedWorkspace {
	var out []RankedWorkspace
	if local {
		out = rankHost("", workspaces, agents, now, out)
	}
	for _, h := range remote {
		out = rankHost(h.ID, h.Workspaces, h.Agents, now, out)
	}
	sortRanked(out)
	return out
}

// rankHost appends host hostID's workspaces, unsorted, each ranked against its agents.
func rankHost(hostID string, workspaces []protocol.Workspace, agents []protocol.AgentSnapshot, now time.Time, out []RankedWorkspace) []RankedWorkspace {
	byWS := map[string][]protocol.AgentSnapshot{}
	for _, a := range agents {
		byWS[a.WorkspaceID] = append(byWS[a.WorkspaceID], a)
	}
	for _, w := range workspaces {
		r := rankWorkspace(w, byWS[w.ID], now)
		r.HostID = hostID
		out = append(out, r)
	}
	return out
}

// sortRanked orders a ranking by kind, then by how long it waits or how recently it was active.
func sortRanked(out []RankedWorkspace) {
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Kind.NeedsUser() {
			return a.Since.Before(b.Since)
		}
		return a.Since.After(b.Since)
	})
}

func rankWorkspace(ws protocol.Workspace, agents []protocol.AgentSnapshot, now time.Time) RankedWorkspace {
	r := RankedWorkspace{Workspace: ws, Kind: AttentionIdle, Since: ws.UpdatedAt}
	for _, a := range agents {
		if a.WorkspaceID == ws.ID && a.UpdatedAt.After(r.Since) {
			r.Since = a.UpdatedAt
		}
	}
	if ws.Archived {
		return r
	}
	var waiting protocol.AgentSnapshot
	r.Kind, r.Top, waiting, r.Others = agentsAttention(agents, ws.ID)
	if r.Kind.NeedsUser() {
		r.Since = waitingSince(waiting)
	}
	if ws.IsSnoozed(now) {
		r.Kind = AttentionSnoozed
	}
	return r
}

// waitingSince is since when an agent that needs the user does.
func waitingSince(a protocol.AgentSnapshot) time.Time {
	if a.AttentionRequired && a.AttentionTimestamp != nil {
		return *a.AttentionTimestamp
	}
	return a.UpdatedAt
}

// liveAgents are the agents of workspace wsID that are not archived, by ID.
func liveAgents(agents []protocol.AgentSnapshot, wsID string) map[string]protocol.AgentSnapshot {
	live := map[string]protocol.AgentSnapshot{}
	for _, a := range agents {
		if a.WorkspaceID == wsID && !a.Archived {
			live[a.ID] = a
		}
	}
	return live
}

// topAgent is the top-level agent a belongs to among live, a itself when it is one.
func topAgent(live map[string]protocol.AgentSnapshot, a protocol.AgentSnapshot) protocol.AgentSnapshot {
	seen := map[string]bool{a.ID: true}
	for {
		parent, ok := live[a.ParentAgentID]
		if !ok || seen[parent.ID] {
			return a
		}
		seen[parent.ID] = true
		a = parent
	}
}

// agentsAttention collapses the live agents of workspace wsID into its most urgent kind, the most recently active agent on a tie. top is the top-level agent the winner waits through, waiting the winner itself, and others the number of other top-level agents that need the user.
func agentsAttention(agents []protocol.AgentSnapshot, wsID string) (kind AttentionKind, top, waiting protocol.AgentSnapshot, others int) {
	live := liveAgents(agents, wsID)
	topOf := func(a protocol.AgentSnapshot) protocol.AgentSnapshot { return topAgent(live, a) }
	kind = AttentionIdle
	needing := map[string]bool{}
	for _, a := range agents {
		if _, ok := live[a.ID]; !ok {
			continue
		}
		k := AgentAttention(a)
		if k.NeedsUser() {
			needing[topOf(a).ID] = true
		}
		if k < kind || (k == kind && k != AttentionIdle && a.UpdatedAt.After(waiting.UpdatedAt)) {
			kind, waiting = k, a
		}
	}
	if kind == AttentionIdle {
		return kind, top, waiting, 0
	}
	top = topOf(waiting)
	others = len(needing)
	if needing[top.ID] {
		others--
	}
	return kind, top, waiting, others
}

// attentionInboxSection places a workspace kind in the sidebar's status list: a permission or a question is Needs you, an error or a usage limit Failed, an unread finish Ready, running agents Working, a snoozed workspace Snoozed, and an idle one Ready until the user marks it Done, unless an active automation keeps it Working.
func attentionInboxSection(k AttentionKind, automated bool) string {
	switch k {
	case AttentionPermission, AttentionQuestion:
		return InboxNeedsYou
	case AttentionFailed, AttentionUsageLimited:
		return InboxFailed
	case AttentionReady:
		return InboxReady
	case AttentionWorking:
		return InboxWorking
	case AttentionSnoozed:
		return InboxSnoozed
	case AttentionIdle:
		if automated {
			return InboxWorking
		}
		return InboxReady
	}
	return ""
}

// BadgeCount is the number on the app's icon: the workspaces whose kind is at most AttentionUsageLimited, those that wait on the user to act. Archived and snoozed workspaces never count.
func BadgeCount(workspaces []protocol.Workspace, agents []protocol.AgentSnapshot, now time.Time) int {
	n := 0
	for _, r := range RankWorkspaces(workspaces, agents, now) {
		if r.Kind <= AttentionUsageLimited {
			n++
		}
	}
	return n
}
