package state

import (
	"cmp"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PetMood is what the desktop pet acts out, one reading of every agent the app knows.
type PetMood int

const (
	// PetIdle is nothing running and nothing unread.
	PetIdle PetMood = iota
	// PetWorking is an agent running its turn.
	PetWorking
	// PetWaiting is a permission prompt, a question or a plan waiting for the user.
	PetWaiting
	// PetDone is an unread finish.
	PetDone
	// PetFailed is an unread error, or a turn a usage limit stopped.
	PetFailed
)

// petFresh is how long an unread finish or error covers the agents that still run. After it the pet works along with them again, and shows what is unread once they rest.
const petFresh = 2 * time.Minute

// PetAgent is the place a click on the pet opens: a top-level agent and its workspace, on a remote host or, with no HostID, on the active one.
type PetAgent struct {
	HostID, WorkspaceID, AgentID string
	// Title is the agent's, or its workspace's while it has none.
	Title string
	Kind  AttentionKind
}

// PetStatus is what the pet shows. Target is the agent behind it: the one the user has to answer or read, else the last active one, the zero one when there is no workspace at all. Until is when the mood changes by itself, the zero time for never.
type PetStatus struct {
	Mood   PetMood
	Target PetAgent
	Until  time.Time
}

// PetStatus reads the pet's status at now from the ranking the sidebar, the inbox and the Dock badge share (tracked).
func (s *AppState) PetStatus(now time.Time) PetStatus {
	return petStatus(RankAllWorkspaces(true, s.Workspaces.Get(), s.Agents.Get(), s.RemoteHosts(), now), s.PetAgents(now), now)
}

func petStatus(ranked []RankedWorkspace, busy []PetAgent, now time.Time) PetStatus {
	working := slices.IndexFunc(busy, func(a PetAgent) bool { return a.Kind == AttentionWorking })
	for _, r := range ranked {
		if !r.Kind.NeedsUser() {
			break
		}
		mood := petMood(r.Kind)
		if mood == PetWaiting || working < 0 {
			return PetStatus{Mood: mood, Target: petAgentOf(r)}
		}
		if until := r.Since.Add(petFresh); now.Before(until) {
			return PetStatus{Mood: mood, Target: petAgentOf(r), Until: until}
		}
	}
	if working >= 0 {
		return PetStatus{Mood: PetWorking, Target: busy[working]}
	}
	for _, r := range ranked {
		if r.Kind == AttentionIdle && !r.Workspace.Archived {
			return PetStatus{Target: petAgentOf(r)}
		}
	}
	return PetStatus{}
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

func petAgentOf(r RankedWorkspace) PetAgent {
	return PetAgent{HostID: r.HostID, WorkspaceID: r.Workspace.ID, AgentID: r.Top.ID, Title: cmp.Or(r.Top.Title, r.Workspace.Title), Kind: r.Kind}
}

// PetAgents are the agents in the middle of a turn, which the pet's menu lists: those waiting for the user first, then those working, the most recently active first within a workspace (tracked).
func (s *AppState) PetAgents(now time.Time) []PetAgent {
	return petAgents(s.Workspaces.Get(), s.Agents.Get(), s.RemoteHosts(), now)
}

func petAgents(workspaces []protocol.Workspace, agents []protocol.AgentSnapshot, remote []RemoteHost, now time.Time) []PetAgent {
	var out []PetAgent
	add := func(hostID string, workspaces []protocol.Workspace, agents []protocol.AgentSnapshot) {
		for _, w := range workspaces {
			if !w.Archived && !w.IsSnoozed(now) {
				out = append(out, busyAgents(hostID, w, agents)...)
			}
		}
	}
	add("", workspaces, agents)
	for _, h := range remote {
		add(h.ID, h.Workspaces, h.Agents)
	}
	slices.SortStableFunc(out, func(a, b PetAgent) int { return cmp.Compare(a.Kind, b.Kind) })
	return out
}

// busyAgents are workspace w's top-level agents that run or wait for an answer in their turn, themselves or through a child agent, the most recently active first.
func busyAgents(hostID string, w protocol.Workspace, agents []protocol.AgentSnapshot) []PetAgent {
	live := liveAgents(agents, w.ID)
	kinds := map[string]AttentionKind{}
	var tops []protocol.AgentSnapshot
	for _, a := range agents {
		if _, ok := live[a.ID]; !ok {
			continue
		}
		k := AgentAttention(a)
		if k > AttentionQuestion && k != AttentionWorking {
			continue
		}
		top := topAgent(live, a)
		if was, ok := kinds[top.ID]; ok {
			kinds[top.ID] = min(was, k)
			continue
		}
		kinds[top.ID] = k
		tops = append(tops, top)
	}
	slices.SortStableFunc(tops, func(a, b protocol.AgentSnapshot) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	out := make([]PetAgent, len(tops))
	for i, a := range tops {
		out[i] = PetAgent{HostID: hostID, WorkspaceID: w.ID, AgentID: a.ID, Title: cmp.Or(a.Title, w.Title), Kind: kinds[a.ID]}
	}
	return out
}

// OpenPetAgent opens a, on its chat with the attention slot asked to take focus when it waits for the user.
func (s *AppState) OpenPetAgent(a PetAgent) {
	switch {
	case a.WorkspaceID == "":
	case a.HostID != "":
		s.OpenRemoteAttention(a.HostID, a.WorkspaceID)
	case a.AgentID != "" && s.OpenAgent(a.AgentID):
		if a.Kind.NeedsUser() {
			s.Shell.FocusAttentionSlot.Set(true)
		}
	default:
		s.OpenAttention(a.WorkspaceID)
	}
}

// PetPlace is where the pet's window stands, its top left corner in desktop screen points; the zero value is the pet's own corner of the screen.
type PetPlace struct {
	X, Y  core.Points
	Moved bool
}
