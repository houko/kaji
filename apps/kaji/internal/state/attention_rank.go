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
	// AttentionWorking is an agent running its turn, or waiting between two turns for other agents, its own subagents or a lock.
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
	case protocol.AgentWorking(a):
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
	if len(workspaces) == 0 {
		return nil
	}
	metas := rankHostMetas(0, workspaces, agents, now, nil)
	sortRankMetas(metas)
	out := make([]RankedWorkspace, len(metas))
	for i := range metas {
		m := &metas[i]
		r := RankedWorkspace{
			Workspace: workspaces[m.wsIdx],
			Kind:      m.kind,
			Others:    m.others,
			Since:     m.since,
		}
		if m.topIdx >= 0 {
			r.Top = agents[m.topIdx]
		}
		out[i] = r
	}
	return out
}

// RankAllWorkspaces ranks the active host's workspaces (when local) together with those of the remote hosts, in one order as RankWorkspaces ranks one host's; each host's workspaces rank against its own agents, and a remote one carries its host's ID.
func RankAllWorkspaces(local bool, workspaces []protocol.Workspace, agents []protocol.AgentSnapshot, remote []RemoteHost, now time.Time) []RankedWorkspace {
	total := 0
	if local {
		total += len(workspaces)
	}
	for i := range remote {
		total += len(remote[i].Workspaces)
	}
	if total == 0 {
		return nil
	}
	metas := make([]rankMeta, 0, total)
	if local {
		metas = rankHostMetas(-1, workspaces, agents, now, metas)
	}
	for i := range remote {
		metas = rankHostMetas(i, remote[i].Workspaces, remote[i].Agents, now, metas)
	}
	sortRankMetas(metas)
	out := make([]RankedWorkspace, len(metas))
	for i := range metas {
		m := &metas[i]
		if m.hostIdx < 0 {
			r := RankedWorkspace{
				Workspace: workspaces[m.wsIdx],
				Kind:      m.kind,
				Others:    m.others,
				Since:     m.since,
			}
			if m.topIdx >= 0 {
				r.Top = agents[m.topIdx]
			}
			out[i] = r
		} else {
			h := &remote[m.hostIdx]
			r := RankedWorkspace{
				HostID:    h.ID,
				Workspace: h.Workspaces[m.wsIdx],
				Kind:      m.kind,
				Others:    m.others,
				Since:     m.since,
			}
			if m.topIdx >= 0 {
				r.Top = h.Agents[m.topIdx]
			}
			out[i] = r
		}
	}
	return out
}

// rankMeta holds the compact ~48-byte ranking key for a workspace so sorting runs in L1 cache without moving 1.1 KB RankedWorkspace structs.
type rankMeta struct {
	hostIdx int
	wsIdx   int
	topIdx  int
	others  int
	kind    AttentionKind
	started bool
	since   time.Time
}

func rankHostMetas(hostIdx int, workspaces []protocol.Workspace, agents []protocol.AgentSnapshot, now time.Time, out []rankMeta) []rankMeta {
	if len(workspaces) == 0 {
		return out
	}
	wsSpan := make(map[string]idxSpan, len(workspaces))
	nextIdx := make([]int, len(agents))
	liveIdx := make(map[string]int, len(agents))
	for i := range agents {
		nextIdx[i] = -1
		a := &agents[i]
		wsID := a.WorkspaceID
		if sp, ok := wsSpan[wsID]; ok {
			nextIdx[sp.tail] = i
			sp.tail = i
			wsSpan[wsID] = sp
		} else {
			wsSpan[wsID] = idxSpan{head: i, tail: i}
		}
		if !a.Archived {
			liveIdx[a.ID] = i
		}
	}
	return rankHostMetasIndexed(hostIdx, workspaces, agents, wsSpan, nextIdx, liveIdx, now, true, out)
}

func rankHostMetasIndexed(hostIdx int, workspaces []protocol.Workspace, agents []protocol.AgentSnapshot, wsSpan map[string]idxSpan, nextIdx []int, liveIdx map[string]int, now time.Time, needTop bool, out []rankMeta) []rankMeta {
	if cap(out)-len(out) < len(workspaces) {
		grown := make([]rankMeta, len(out), len(out)+len(workspaces))
		copy(grown, out)
		out = grown
	}
	for wi := range workspaces {
		out = append(out, rankWorkspaceMeta(hostIdx, wi, &workspaces[wi], agents, wsSpan, nextIdx, liveIdx, now, needTop))
	}
	return out
}

func sortRankMetas(out []rankMeta) {
	sort.SliceStable(out, func(i, j int) bool {
		a, b := &out[i], &out[j]
		if a.kind != b.kind {
			return a.kind < b.kind
		}
		if a.kind.NeedsUser() {
			return a.since.Before(b.since)
		}
		return a.since.After(b.since)
	})
}

func rankWorkspaceMeta(hostIdx, wsIdx int, ws *protocol.Workspace, agents []protocol.AgentSnapshot, wsSpan map[string]idxSpan, nextIdx []int, liveIdx map[string]int, now time.Time, needTop bool) rankMeta {
	m := rankMeta{hostIdx: hostIdx, wsIdx: wsIdx, topIdx: -1, kind: AttentionIdle, since: ws.UpdatedAt}
	sp, hasAgents := wsSpan[ws.ID]
	if !hasAgents {
		if !ws.Archived && ws.IsSnoozed(now) {
			m.kind = AttentionSnoozed
		}
		return m
	}
	m.started = true
	if ws.Archived {
		for i := sp.head; i >= 0; i = nextIdx[i] {
			if agents[i].UpdatedAt.After(m.since) {
				m.since = agents[i].UpdatedAt
			}
		}
		return m
	}
	kind := AttentionIdle
	waitingIdx := -1
	var needBuf [4]string
	needCount := 0
	var needOverflow map[string]struct{}
	addNeed := func(topID string) {
		if needOverflow != nil {
			needOverflow[topID] = struct{}{}
			return
		}
		for j := 0; j < needCount; j++ {
			if needBuf[j] == topID {
				return
			}
		}
		if needCount < len(needBuf) {
			needBuf[needCount] = topID
			needCount++
			return
		}
		needOverflow = make(map[string]struct{}, 8)
		for j := 0; j < needCount; j++ {
			needOverflow[needBuf[j]] = struct{}{}
		}
		needOverflow[topID] = struct{}{}
	}
	hasNeed := func(topID string) bool {
		if needOverflow != nil {
			_, ok := needOverflow[topID]
			return ok
		}
		for j := 0; j < needCount; j++ {
			if needBuf[j] == topID {
				return true
			}
		}
		return false
	}

	for i := sp.head; i >= 0; i = nextIdx[i] {
		a := &agents[i]
		if a.UpdatedAt.After(m.since) {
			m.since = a.UpdatedAt
		}
		if a.Archived {
			continue
		}
		k := agentAttentionPtr(a)
		if needTop && k.NeedsUser() {
			topI := topAgentIndex(agents, liveIdx, ws.ID, i)
			addNeed(agents[topI].ID)
		}
		if k < kind || (k == kind && k != AttentionIdle && (waitingIdx < 0 || a.UpdatedAt.After(agents[waitingIdx].UpdatedAt))) {
			kind, waitingIdx = k, i
		}
	}
	m.kind = kind
	if kind != AttentionIdle && waitingIdx >= 0 {
		if needTop {
			topI := topAgentIndex(agents, liveIdx, ws.ID, waitingIdx)
			m.topIdx = topI
			totalNeeding := needCount
			if needOverflow != nil {
				totalNeeding = len(needOverflow)
			}
			m.others = totalNeeding
			if hasNeed(agents[topI].ID) {
				m.others--
			}
		}
		if kind.NeedsUser() {
			m.since = waitingSincePtr(&agents[waitingIdx])
		}
	}
	if ws.IsSnoozed(now) {
		m.kind = AttentionSnoozed
	}
	return m
}

func waitingSincePtr(a *protocol.AgentSnapshot) time.Time {
	if a.AttentionRequired && a.AttentionTimestamp != nil {
		return *a.AttentionTimestamp
	}
	return a.UpdatedAt
}

func topAgentIndex(agents []protocol.AgentSnapshot, liveIdx map[string]int, wsID string, idx int) int {
	a := &agents[idx]
	if a.ParentAgentID == "" {
		return idx
	}
	var visited [8]int
	visited[0] = idx
	nVisited := 1
	var overflow map[int]struct{}
	cur := idx
	for {
		parentID := agents[cur].ParentAgentID
		if parentID == "" {
			return cur
		}
		pIdx, ok := liveIdx[parentID]
		if !ok || agents[pIdx].WorkspaceID != wsID {
			return cur
		}
		if overflow != nil {
			if _, seen := overflow[pIdx]; seen {
				return cur
			}
			overflow[pIdx] = struct{}{}
		} else {
			seen := false
			for j := 0; j < nVisited; j++ {
				if visited[j] == pIdx {
					seen = true
					break
				}
			}
			if seen {
				return cur
			}
			if nVisited < len(visited) {
				visited[nVisited] = pIdx
				nVisited++
			} else {
				overflow = make(map[int]struct{}, 16)
				for j := 0; j < nVisited; j++ {
					overflow[visited[j]] = struct{}{}
				}
				overflow[pIdx] = struct{}{}
			}
		}
		cur = pIdx
	}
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
	if len(live) == 0 {
		return AttentionIdle, top, waiting, 0
	}
	topOf := func(a protocol.AgentSnapshot) protocol.AgentSnapshot {
		if a.ParentAgentID == "" {
			return a
		}
		return topAgent(live, a)
	}
	kind = AttentionIdle
	var needing map[string]bool
	for _, a := range agents {
		if a.WorkspaceID != wsID || a.Archived {
			continue
		}
		k := AgentAttention(a)
		if k.NeedsUser() {
			if needing == nil {
				needing = make(map[string]bool, 4)
			}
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
	if len(workspaces) == 0 || len(agents) == 0 {
		return 0
	}
	// A workspace counts iff it is neither archived nor snoozed and has at least one live agent with AgentAttention <= AttentionUsageLimited.
	var eligible map[string]struct{}
	for i := range workspaces {
		w := &workspaces[i]
		if w.Archived || w.IsSnoozed(now) {
			continue
		}
		if eligible == nil {
			eligible = make(map[string]struct{}, len(workspaces))
		}
		eligible[w.ID] = struct{}{}
	}
	if len(eligible) == 0 {
		return 0
	}
	n := 0
	for i := range agents {
		a := &agents[i]
		if a.Archived {
			continue
		}
		if _, ok := eligible[a.WorkspaceID]; !ok {
			continue
		}
		if AgentAttention(*a) <= AttentionUsageLimited {
			n++
			delete(eligible, a.WorkspaceID)
			if len(eligible) == 0 {
				break
			}
		}
	}
	return n
}
