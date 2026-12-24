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
	// Since is when the state began: the request was asked, or the turn started.
	Since time.Time
	Muted bool
	// Asker is the agent that carries the state, which may be a child of ID; its pending permission is what an answer names.
	Asker  protocol.AgentSnapshot
	Answer livePhase
}

func (a liveAgent) key() string { return RemoteHostKey(a.ServerID, a.ID) }

// active reports whether the agent keeps an activity going: it works, or it waits for an answer to go on.
func (a liveAgent) active() bool {
	return a.Kind == AttentionPermission || a.Kind == AttentionQuestion || a.Kind == AttentionWorking
}

// liveAgentsOf lists the conversations of one host that are not idle, unsorted. A snoozed or archived workspace has none: the user put it away.
func liveAgentsOf(serverID string, workspaces []protocol.Workspace, agents []protocol.AgentSnapshot, now time.Time, clock *TurnClock) []liveAgent {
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
		// Every agent goes through the clock, so it knows when an idle one starts.
		since := clock.agent(serverID, a)
		kind := AgentAttention(a)
		if kind == AttentionIdle || away[a.WorkspaceID] {
			continue
		}
		if kind == AttentionPermission && len(a.PendingPermissions) > 0 && !a.PendingPermissions[0].CreatedAt.IsZero() {
			since = a.PendingPermissions[0].CreatedAt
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
