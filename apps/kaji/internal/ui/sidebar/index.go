package sidebar

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wsAgentSummary holds pre-aggregated per-workspace agent state computed in one O(A) pass without copying AgentSnapshots or calling state.liveAgents per row.
type wsAgentSummary struct {
	bucket        string
	bucketRank    int
	kind          state.AttentionKind // non-snoozed base kind
	latestAt      time.Time           // max UpdatedAt across all agents in workspace
	waitingSince  time.Time           // waitingSince of winning agent when kind.NeedsUser()
	workingSince  time.Time           // earliest TurnStartedAt of running/initializing agent
	rowAgentID    string
	rowAgentTitle string
	hasSettled    bool
	scheduleOnly  bool // true iff workspace has >=1 agent and every agent has LabelScheduleRun
	hasAny        bool
}

type wsEntry struct {
	head       int
	tail       int
	winAt      time.Time
	hasWin     bool
	bestRootAt time.Time
	hasRoot    bool
	fallAt     time.Time
	hasFall    bool
	summary    wsAgentSummary
}

// agentIndex indexes agents by workspace using a single flat linked list and one per-workspace map (zero AgentSnapshot copies) so unchanged rows skip reactive updates.
type agentIndex struct {
	all    []protocol.AgentSnapshot
	wsNext []int
	byWS   map[string]wsEntry
}

func bucketRankOf(b string) int {
	switch b {
	case protocol.BucketNeedsInput:
		return 0
	case protocol.BucketFailed:
		return 1
	case protocol.BucketRunning:
		return 2
	case protocol.BucketWaitingReset:
		return 3
	case protocol.BucketAttention:
		return 4
	default:
		return 5
	}
}

func agentBucketPtr(a *protocol.AgentSnapshot) string {
	switch {
	case protocol.AgentNeedsInput(*a):
		return protocol.BucketNeedsInput
	case a.UsageLimit.WaitingForReset() && a.Status == protocol.AgentStatusError:
		return protocol.BucketWaitingReset
	case a.AttentionRequired && a.AttentionReason == protocol.AttentionError:
		return protocol.BucketFailed
	case protocol.AgentWorking(*a):
		return protocol.BucketRunning
	case a.AttentionRequired:
		return protocol.BucketAttention
	}
	return protocol.BucketDone
}

func agentAttentionPtr(a *protocol.AgentSnapshot) state.AttentionKind {
	switch {
	case a.Archived:
		return state.AttentionIdle
	case protocol.AgentNeedsInput(*a):
		if len(a.PendingPermissions) == 0 && (len(a.PendingQuestions) > 0 || strings.HasPrefix(a.AttentionReason, "question:")) {
			return state.AttentionQuestion
		}
		return state.AttentionPermission
	case a.UsageLimit.WaitingForReset() && a.Status == protocol.AgentStatusError:
		return state.AttentionUsageLimited
	case a.AttentionRequired && a.AttentionReason == protocol.AttentionError:
		return state.AttentionFailed
	case protocol.AgentWorking(*a):
		return state.AttentionWorking
	case a.AttentionRequired:
		return state.AttentionReady
	}
	return state.AttentionIdle
}

func buildAgentIndex(all []protocol.AgentSnapshot) agentIndex {
	if len(all) == 0 {
		return agentIndex{}
	}
	n := len(all)
	wsNext := make([]int, n)
	byWS := make(map[string]wsEntry, n/2+1)

	for i := range all {
		wsNext[i] = -1
		a := &all[i]
		wsID := a.WorkspaceID
		e, ok := byWS[wsID]
		if !ok {
			e = wsEntry{
				head: i,
				tail: i,
				summary: wsAgentSummary{
					bucket:       protocol.BucketDone,
					bucketRank:   5,
					kind:         state.AttentionIdle,
					scheduleOnly: true,
					hasAny:       true,
				},
			}
		} else {
			wsNext[e.tail] = i
			e.tail = i
		}
		if a.UpdatedAt.After(e.summary.latestAt) {
			e.summary.latestAt = a.UpdatedAt
		}
		if a.Labels[protocol.LabelScheduleRun] == "" {
			e.summary.scheduleOnly = false
		}
		// Match rowAgentFrom: prefer newest non-archived root agent, else newest agent overall.
		if !e.hasFall || a.UpdatedAt.After(e.fallAt) {
			e.hasFall = true
			e.fallAt = a.UpdatedAt
			if !e.hasRoot {
				e.summary.rowAgentID = a.ID
				e.summary.rowAgentTitle = a.Title
			}
		}
		if !a.Archived {
			if a.ParentAgentID == "" {
				if !e.hasRoot || a.UpdatedAt.After(e.bestRootAt) {
					e.hasRoot = true
					e.bestRootAt = a.UpdatedAt
					e.summary.rowAgentID = a.ID
					e.summary.rowAgentTitle = a.Title
				}
				switch a.Status {
				case protocol.AgentStatusIdle, protocol.AgentStatusClosed, protocol.AgentStatusError:
					e.summary.hasSettled = true
				}
			}
			b := agentBucketPtr(a)
			if r := bucketRankOf(b); r < e.summary.bucketRank {
				e.summary.bucket = b
				e.summary.bucketRank = r
			}
			k := agentAttentionPtr(a)
			if k < e.summary.kind || (k == e.summary.kind && k != state.AttentionIdle && (!e.hasWin || a.UpdatedAt.After(e.winAt))) {
				e.summary.kind = k
				e.hasWin = true
				e.winAt = a.UpdatedAt
				if k.NeedsUser() {
					if a.AttentionRequired && a.AttentionTimestamp != nil {
						e.summary.waitingSince = *a.AttentionTimestamp
					} else {
						e.summary.waitingSince = a.UpdatedAt
					}
				}
			}
			if (a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing) && a.TurnStartedAt != nil {
				if e.summary.workingSince.IsZero() || a.TurnStartedAt.Before(e.summary.workingSince) {
					e.summary.workingSince = *a.TurnStartedAt
				}
			}
		}
		byWS[wsID] = e
	}
	return agentIndex{all: all, wsNext: wsNext, byWS: byWS}
}

func (ix agentIndex) agentsFor(wsID string) []protocol.AgentSnapshot {
	e, ok := ix.byWS[wsID]
	if !ok {
		return nil
	}
	n := 0
	for i := e.head; i >= 0; i = ix.wsNext[i] {
		n++
	}
	out := make([]protocol.AgentSnapshot, 0, n)
	for i := e.head; i >= 0; i = ix.wsNext[i] {
		out = append(out, ix.all[i])
	}
	return out
}

func (ix agentIndex) provenanceOf(w protocol.Workspace) protocol.WorkspaceProvenance {
	if w.ArenaGroupID != "" {
		return protocol.ProvenanceArena
	}
	if w.CreatedBy != "" {
		return w.CreatedBy
	}
	if e, ok := ix.byWS[w.ID]; ok && e.summary.hasAny && e.summary.scheduleOnly {
		return protocol.ProvenanceSchedule
	}
	return protocol.ProvenanceUser
}

func (ix agentIndex) agentTitle(agentID string) string {
	for i := range ix.all {
		if ix.all[i].ID == agentID {
			return ix.all[i].Title
		}
	}
	return ""
}

// sidebarIndex holds list-wide indexed memos and O(1) selectors shared by every row in a sidebar mount.
type sidebarIndex struct {
	agents     *core.Memo[agentIndex]
	hasChild   *core.Memo[map[string]bool]
	openTabs   *core.Memo[map[string]bool]
	jumpSlots  *core.Memo[map[string]int]
	isSelected func(string) bool
	isCursor   func(string) bool
	snoozeOpen func(string) bool
}

func newSidebarIndex(cx *core.Scope, app *state.AppState, order func() []string, cursor func() string) *sidebarIndex {
	sh := app.Shell
	agents := core.NewMemoFunc(cx, func() agentIndex {
		return buildAgentIndex(app.Agents.Get())
	}, nil)

	hasChild := core.NewMemoFunc(cx, func() map[string]bool {
		all := app.Workspaces.Get()
		m := make(map[string]bool)
		for _, w := range all {
			if !w.Archived && w.ParentWorkspaceID != "" && w.ParentWorkspaceID != w.ID {
				m[w.ParentWorkspaceID] = true
			}
		}
		return m
	}, maps.Equal)

	openTabs := core.NewMemoFunc(cx, func() map[string]bool {
		tabs := app.OpenWorkspaceTabs.Get()
		m := make(map[string]bool, len(tabs))
		for _, id := range tabs {
			m[id] = true
		}
		return m
	}, maps.Equal)

	jumpSlots := core.NewMemoFunc(cx, func() map[string]int {
		ids := order()
		limit := min(len(ids), state.JumpSlots)
		m := make(map[string]int, limit)
		for i := range limit {
			if sh.ShortcutCombo(state.WorkspaceJumpAction(i+1)) != "" {
				m[ids[i]] = i + 1
			}
		}
		return m
	}, maps.Equal)

	isSelected := core.NewSelector(cx, func() string {
		if app.ActiveNav.Get() == state.NavWorkspace {
			return app.SelectedWorkspaceID.Get()
		}
		return ""
	})
	isCursor := core.NewSelector(cx, cursor)
	snoozeOpen := core.NewSelector(cx, sh.SidebarSnoozeMenu.Get)

	return &sidebarIndex{
		agents:     agents,
		hasChild:   hasChild,
		openTabs:   openTabs,
		jumpSlots:  jumpSlots,
		isSelected: isSelected,
		isCursor:   isCursor,
		snoozeOpen: snoozeOpen,
	}
}

func (idx *sidebarIndex) summaryFor(wsID string) wsAgentSummary {
	if e, ok := idx.agents.Get().byWS[wsID]; ok {
		return e.summary
	}
	return wsAgentSummary{bucket: protocol.BucketDone, bucketRank: 5, kind: state.AttentionIdle}
}

func (idx *sidebarIndex) agentsFor(wsID string) []protocol.AgentSnapshot {
	return idx.agents.Get().agentsFor(wsID)
}

func (idx *sidebarIndex) hasSettled(wsID string) bool {
	return idx.agents.Get().byWS[wsID].summary.hasSettled
}

func (idx *sidebarIndex) hasActiveDescendant(wsID string) bool {
	return idx.hasChild.Get()[wsID]
}

func (idx *sidebarIndex) isOpenTab(wsID string) bool {
	return idx.openTabs.Get()[wsID]
}

func (idx *sidebarIndex) jumpHint(wsID string) int {
	return idx.jumpSlots.Get()[wsID]
}

// rowAgentFrom mirrors AppState.WorkspaceAgentID + title lookup over a workspace's pre-filtered agents slice.
func rowAgentFrom(wsAgents []protocol.AgentSnapshot) (string, string) {
	var best, fallback *protocol.AgentSnapshot
	for i := range wsAgents {
		a := &wsAgents[i]
		if fallback == nil || a.UpdatedAt.After(fallback.UpdatedAt) {
			fallback = a
		}
		if !a.Archived && a.ParentAgentID == "" && (best == nil || a.UpdatedAt.After(best.UpdatedAt)) {
			best = a
		}
	}
	if best != nil {
		return best.ID, best.Title
	}
	if fallback != nil {
		return fallback.ID, fallback.Title
	}
	return "", ""
}

// provenanceTextFrom matches state.WorkspaceProvenanceText using the indexed agents for w and creator lookup.
func provenanceTextFrom(cx *core.Scope, w protocol.Workspace, idx agentIndex) string {
	switch idx.provenanceOf(w) {
	case protocol.ProvenanceCLI:
		return locales.WorkspaceCreatedByCLI(cx)
	case protocol.ProvenanceMCPAgent:
		if w.CreatorAgentID != "" {
			if title := idx.agentTitle(w.CreatorAgentID); title != "" {
				return locales.WorkspaceCreatedByNamedAgent(cx, title)
			}
		}
		return locales.WorkspaceCreatedByAgent(cx)
	case protocol.ProvenanceOtherClient:
		return locales.WorkspaceCreatedByOtherClient(cx)
	case protocol.ProvenanceSchedule:
		return locales.WorkspaceCreatedBySchedule(cx)
	case protocol.ProvenanceArena:
		return locales.WorkspaceCreatedByArena(cx)
	}
	return locales.WorkspaceCreatedByUser(cx)
}

func timePtrEqual(a, b *time.Time) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Equal(*b)
}

func checkoutStatusEqual(a, b *protocol.CheckoutStatus) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Additions == b.Additions && a.Deletions == b.Deletions && a.Dirty == b.Dirty
}

func sidebarWorkspaceEqual(a, b protocol.Workspace) bool {
	return a.ID == b.ID &&
		a.ProjectID == b.ProjectID &&
		a.ParentWorkspaceID == b.ParentWorkspaceID &&
		a.Title == b.Title &&
		a.Branch == b.Branch &&
		a.Comment == b.Comment &&
		a.Cwd == b.Cwd &&
		a.Kind == b.Kind &&
		a.Pinned == b.Pinned &&
		a.Archived == b.Archived &&
		a.Color == b.Color &&
		a.CreatedBy == b.CreatedBy &&
		a.CreatorAgentID == b.CreatorAgentID &&
		a.ArenaGroupID == b.ArenaGroupID &&
		a.UpdatedAt.Equal(b.UpdatedAt) &&
		timePtrEqual(a.ArchivedAt, b.ArchivedAt) &&
		timePtrEqual(a.SnoozedUntil, b.SnoozedUntil) &&
		timePtrEqual(a.MutedUntil, b.MutedUntil) &&
		checkoutStatusEqual(a.CheckoutStatus, b.CheckoutStatus) &&
		slices.Equal(a.LabelIDs, b.LabelIDs)
}

func sidebarSectionsEqual(a, b []state.SidebarSection) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		sa, sb := &a[i], &b[i]
		if sa.Kind != sb.Kind || sa.Key != sb.Key || sa.Name != sb.Name || sa.ProjectID != sb.ProjectID {
			return false
		}
		if !slices.EqualFunc(sa.Workspaces, sb.Workspaces, sidebarWorkspaceEqual) {
			return false
		}
		if !maps.Equal(sa.Depth, sb.Depth) || !maps.Equal(sa.Children, sb.Children) {
			return false
		}
	}
	return true
}

func kindFromSummary(w protocol.Workspace, st wsAgentSummary, now time.Time) state.AttentionKind {
	if w.Archived {
		return state.AttentionIdle
	}
	if w.IsSnoozed(now) {
		return state.AttentionSnoozed
	}
	return st.kind
}
