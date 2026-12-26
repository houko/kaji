package sidebar

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wsSessionSummary holds pre-aggregated per-workspace session state computed in one O(A) pass without copying SessionSnapshots or calling state.liveSessions per row.
type wsSessionSummary struct {
	bucket              string
	bucketRank          int
	kind                state.AttentionKind // non-snoozed base kind
	latestAt            time.Time           // max UpdatedAt across all sessions in workspace
	waitingSince        time.Time           // waitingSince of winning session when kind.NeedsUser()
	workingSince        time.Time           // earliest TurnStartedAt of running/initializing session
	activity            protocol.ActivityKind
	hasWaitingOn        bool
	waitingLock         string
	waitingCount        int
	rowSessionID        string
	rowSessionTitle     string
	splitOnlyID         string
	splitCandidateCount uint8
	hasSettled          bool
	scheduleOnly        bool // true iff workspace has >=1 session and every session has LabelScheduleRun
	hasAny              bool
}

type wsSummaryEntry struct {
	head    int
	summary wsSessionSummary
}

type wsBuildTrack struct {
	tail         int
	winIdx       int
	winAt        time.Time
	hasWin       bool
	bestRootAt   time.Time
	hasRoot      bool
	fallAt       time.Time
	hasFall      bool
	workingWaits bool
}

var wsBuildTrackPool = sync.Pool{
	New: func() any {
		s := make([]wsBuildTrack, 0, 128)
		return &s
	},
}

// sessionIndex indexes sessions by workspace using a compact map[string]int and flat wsSummaryEntry slice (zero SessionSnapshot copies, minimal map bucket overhead) so unchanged rows skip reactive updates.
type sessionIndex struct {
	all     []protocol.SessionSnapshot
	byWS    map[string]int
	entries []wsSummaryEntry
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

func sessionNeedsInputPtr(a *protocol.SessionSnapshot) bool {
	if len(a.PendingPermissions) > 0 || len(a.PendingQuestions) > 0 {
		return true
	}
	return a.AttentionRequired && protocol.AttentionKind(a.AttentionReason) == protocol.AttentionPermission
}

func sessionWorkingPtr(a *protocol.SessionSnapshot) bool {
	if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing || a.WaitingOn != nil {
		return true
	}
	for i := range a.ProviderSubagents {
		if a.ProviderSubagents[i].Status == protocol.ProviderSubagentRunning && !a.ProviderSubagents[i].Dismissed {
			return true
		}
	}
	return false
}

func sessionActivityPtr(a *protocol.SessionSnapshot) protocol.ActivityKind {
	switch {
	case a.Archived || a.Status == protocol.SessionStatusClosed:
		return protocol.ActivityIdle
	case sessionNeedsInputPtr(a), a.WaitingOn != nil, a.UsageLimit.WaitingForReset() && a.Status == protocol.SessionStatusError:
		return protocol.ActivityWaiting
	case a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing:
		switch a.Activity {
		case protocol.ActivityTesting, protocol.ActivityBuilding, protocol.ActivityWriting, protocol.ActivityWaiting,
			protocol.ActivityCommand, protocol.ActivityReading, protocol.ActivityWorking, protocol.ActivityIdle:
			return a.Activity
		}
		return protocol.ActivityWorking
	}
	for i := range a.ProviderSubagents {
		if a.ProviderSubagents[i].Status == protocol.ProviderSubagentRunning && !a.ProviderSubagents[i].Dismissed {
			return protocol.ActivityWaiting
		}
	}
	return protocol.ActivityIdle
}

func sessionBucketPtr(a *protocol.SessionSnapshot) string {
	switch {
	case sessionNeedsInputPtr(a):
		return protocol.BucketNeedsInput
	case a.UsageLimit.WaitingForReset() && a.Status == protocol.SessionStatusError:
		return protocol.BucketWaitingReset
	case a.AttentionRequired && a.AttentionReason == protocol.AttentionError:
		return protocol.BucketFailed
	case sessionWorkingPtr(a):
		return protocol.BucketRunning
	case a.AttentionRequired:
		return protocol.BucketAttention
	}
	return protocol.BucketDone
}

func sessionAttentionPtr(a *protocol.SessionSnapshot) state.AttentionKind {
	switch {
	case a.Archived:
		return state.AttentionIdle
	case sessionNeedsInputPtr(a):
		if len(a.PendingPermissions) == 0 && (len(a.PendingQuestions) > 0 || strings.HasPrefix(a.AttentionReason, "question:")) {
			return state.AttentionQuestion
		}
		return state.AttentionPermission
	case a.UsageLimit.WaitingForReset() && a.Status == protocol.SessionStatusError:
		return state.AttentionUsageLimited
	case a.AttentionRequired && a.AttentionReason == protocol.AttentionError:
		return state.AttentionFailed
	case sessionWorkingPtr(a):
		return state.AttentionWorking
	case a.AttentionRequired:
		return state.AttentionReady
	}
	return state.AttentionIdle
}

func fillSessionIndex(all []protocol.SessionSnapshot, byWS map[string]int, entries []wsSummaryEntry) (map[string]int, []wsSummaryEntry) {
	clear(byWS)
	entries = entries[:0]
	if len(all) == 0 {
		return byWS, entries
	}
	n := len(all)
	if byWS == nil {
		capHint := n/2 + 1
		byWS = make(map[string]int, capHint)
		entries = make([]wsSummaryEntry, 0, capHint)
	}

	trackPtr := wsBuildTrackPool.Get().(*[]wsBuildTrack)
	tracks := (*trackPtr)[:0]
	defer func() {
		*trackPtr = tracks[:0]
		wsBuildTrackPool.Put(trackPtr)
	}()

	lastWS := ""
	lastIdx := -1
	for i := range all {
		a := &all[i]
		wsID := a.WorkspaceID
		var idx int
		if lastIdx >= 0 && wsID == lastWS {
			idx = lastIdx
		} else {
			var ok bool
			idx, ok = byWS[wsID]
			if !ok {
				idx = len(entries)
				byWS[wsID] = idx
				entries = append(entries, wsSummaryEntry{
					head: i,
					summary: wsSessionSummary{
						bucket:       protocol.BucketDone,
						bucketRank:   5,
						kind:         state.AttentionIdle,
						activity:     protocol.ActivityIdle,
						scheduleOnly: true,
						hasAny:       true,
					},
				})
				tracks = append(tracks, wsBuildTrack{tail: i, winIdx: -1})
			}
			lastWS = wsID
			lastIdx = idx
		}
		e := &entries[idx].summary
		tr := &tracks[idx]
		if a.UpdatedAt.After(e.latestAt) {
			e.latestAt = a.UpdatedAt
		}
		if a.Labels[protocol.LabelScheduleRun] == "" {
			e.scheduleOnly = false
		}
		// Match rowSessionFrom: prefer newest non-archived root session, else newest session overall.
		if !tr.hasFall || a.UpdatedAt.After(tr.fallAt) {
			tr.hasFall = true
			tr.fallAt = a.UpdatedAt
			if !tr.hasRoot {
				e.rowSessionID = a.ID
				e.rowSessionTitle = a.Title
			}
		}
		if !a.Archived {
			if a.SideChatOf == "" {
				if e.splitCandidateCount == 0 {
					e.splitOnlyID = a.ID
					e.splitCandidateCount = 1
				} else if e.splitCandidateCount == 1 && a.ID != e.splitOnlyID {
					e.splitOnlyID = ""
					e.splitCandidateCount = 2
				}
			}
			if a.ParentSessionID == "" {
				if !tr.hasRoot || a.UpdatedAt.After(tr.bestRootAt) {
					tr.hasRoot = true
					tr.bestRootAt = a.UpdatedAt
					e.rowSessionID = a.ID
					e.rowSessionTitle = a.Title
				}
				switch a.Status {
				case protocol.SessionStatusIdle, protocol.SessionStatusClosed, protocol.SessionStatusError:
					e.hasSettled = true
				}
			}
			b := sessionBucketPtr(a)
			if r := bucketRankOf(b); r < e.bucketRank {
				e.bucket = b
				e.bucketRank = r
			}
			k := sessionAttentionPtr(a)
			if k == state.AttentionWorking {
				if act := sessionActivityPtr(a); act == protocol.ActivityWaiting {
					tr.workingWaits = true
				} else {
					e.activity = protocol.MoreTelling(e.activity, act)
				}
			}
			if k < e.kind || (k == e.kind && k != state.AttentionIdle && (!tr.hasWin || a.UpdatedAt.After(tr.winAt))) {
				e.kind = k
				tr.hasWin = true
				tr.winIdx = i
				tr.winAt = a.UpdatedAt
				if k.NeedsUser() {
					if a.AttentionRequired && a.AttentionTimestamp != nil {
						e.waitingSince = *a.AttentionTimestamp
					} else {
						e.waitingSince = a.UpdatedAt
					}
				}
			}
			if (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing) && a.TurnStartedAt != nil {
				if e.workingSince.IsZero() || a.TurnStartedAt.Before(e.workingSince) {
					e.workingSince = *a.TurnStartedAt
				}
			}
		}
	}
	for idx := range entries {
		e := &entries[idx].summary
		tr := &tracks[idx]
		if tr.workingWaits && e.activity == protocol.ActivityIdle {
			e.activity = protocol.ActivityWaiting
		}
		if e.kind == state.AttentionWorking && tr.winIdx >= 0 {
			top := &all[tr.winIdx]
			if top.ParentSessionID != "" {
				// Walk parent chain within this workspace (rare: only when a child session is the working winner).
				wsID := top.WorkspaceID
				curIdx := tr.winIdx
				var seen [8]int
				seen[0] = curIdx
				nSeen := 1
				for {
					pid := all[curIdx].ParentSessionID
					if pid == "" {
						break
					}
					pIdx := -1
					for j := entries[idx].head; j < n; j++ {
						if all[j].WorkspaceID == wsID && !all[j].Archived && all[j].ID == pid {
							pIdx = j
							break
						}
					}
					if pIdx < 0 {
						break
					}
					dup := false
					for k := 0; k < nSeen; k++ {
						if seen[k] == pIdx {
							dup = true
							break
						}
					}
					if dup {
						break
					}
					if nSeen < len(seen) {
						seen[nSeen] = pIdx
						nSeen++
					}
					curIdx = pIdx
				}
				top = &all[curIdx]
			}
			if w := top.WaitingOn; w != nil {
				e.hasWaitingOn = true
				e.waitingLock = w.Lock
				e.waitingCount = len(w.SessionIDs) + w.Subagents
			}
		}
	}
	return byWS, entries
}

func buildSessionIndex(all []protocol.SessionSnapshot) sessionIndex {
	if len(all) == 0 {
		return sessionIndex{}
	}
	byWS, entries := fillSessionIndex(all, nil, nil)
	return sessionIndex{all: all, byWS: byWS, entries: entries}
}

func (ix sessionIndex) sessionsFor(wsID string) []protocol.SessionSnapshot {
	idx, ok := ix.byWS[wsID]
	if !ok {
		return nil
	}
	head := ix.entries[idx].head
	var out []protocol.SessionSnapshot
	for i := head; i < len(ix.all); i++ {
		if ix.all[i].WorkspaceID == wsID {
			out = append(out, ix.all[i])
		}
	}
	return out
}

func (ix sessionIndex) provenanceOf(w protocol.Workspace) protocol.WorkspaceProvenance {
	if w.ArenaGroupID != "" {
		return protocol.ProvenanceArena
	}
	if w.CreatedBy != "" {
		return w.CreatedBy
	}
	if idx, ok := ix.byWS[w.ID]; ok && ix.entries[idx].summary.hasAny && ix.entries[idx].summary.scheduleOnly {
		return protocol.ProvenanceSchedule
	}
	return protocol.ProvenanceUser
}

func (ix sessionIndex) sessionTitle(sessionID string) string {
	for i := range ix.all {
		if ix.all[i].ID == sessionID {
			return ix.all[i].Title
		}
	}
	return ""
}

var defaultWSSessionSummary = wsSessionSummary{bucket: protocol.BucketDone, bucketRank: 5, kind: state.AttentionIdle}

type keyedSig[T comparable] struct {
	sig  *core.Signal[T]
	refs int
}

// sidebarIndex holds list-wide indexed memos, keyed per-row signal dispatchers, and O(1) selectors shared by every row in a sidebar mount.
type sidebarIndex struct {
	scope             *core.Scope
	app               *state.AppState
	now               *core.Signal[time.Time]
	byWS              map[string]int
	entries           []wsSummaryEntry
	summarySigs       map[string]*keyedSig[wsSessionSummary]
	curPicked         map[string]struct{}
	nextPicked        map[string]struct{}
	pickedSigs        map[string]*keyedSig[bool]
	projectColors     *core.Memo[map[string]string]
	labelsByID        *core.Memo[map[string]protocol.WorkspaceLabel]
	hasChild          *core.Memo[map[string]bool]
	openTabs          *core.Memo[map[string]bool]
	jumpSlots         *core.Memo[map[string]int]
	isSelected        func(string) bool
	isSelectedSession func(string) bool
	isCursor          func(string) bool
	snoozeOpen        func(string) bool
}

func newSidebarIndex(cx *core.Scope, app *state.AppState, order func() []string, cursor func() string) *sidebarIndex {
	sh := app.Shell
	now := usageview.MinuteClock(cx)

	idx := &sidebarIndex{
		scope:       cx,
		app:         app,
		now:         now,
		summarySigs: make(map[string]*keyedSig[wsSessionSummary], 64),
		curPicked:   make(map[string]struct{}),
		nextPicked:  make(map[string]struct{}),
		pickedSigs:  make(map[string]*keyedSig[bool], 64),
	}

	// Populate initial snapshot synchronously so rows mounted in this render read current values immediately.
	idx.byWS, idx.entries = fillSessionIndex(app.Sessions.GetUntracked(), nil, nil)
	for _, id := range sh.SelectedWorkspaceIDs.GetUntracked() {
		idx.curPicked[id] = struct{}{}
	}

	// Single effect updates only the per-workspace summary signals whose aggregated state actually changed, reusing byWS/entries with zero steady-state map allocations.
	cx.Effect(func() {
		all := app.Sessions.Get()
		idx.byWS, idx.entries = fillSessionIndex(all, idx.byWS, idx.entries)
		for wsID, entry := range idx.summarySigs {
			next := defaultWSSessionSummary
			if i, ok := idx.byWS[wsID]; ok {
				next = idx.entries[i].summary
			}
			if entry.sig.GetUntracked() != next {
				entry.sig.Set(next)
			}
		}
	})

	// Single effect diffs picked workspace IDs and updates only the rows whose picked state flipped.
	cx.Effect(func() {
		ids := sh.SelectedWorkspaceIDs.Get()
		clear(idx.nextPicked)
		for _, id := range ids {
			idx.nextPicked[id] = struct{}{}
			if _, was := idx.curPicked[id]; !was {
				if entry := idx.pickedSigs[id]; entry != nil {
					entry.sig.Set(true)
				}
			}
		}
		for id := range idx.curPicked {
			if _, still := idx.nextPicked[id]; !still {
				if entry := idx.pickedSigs[id]; entry != nil {
					entry.sig.Set(false)
				}
			}
		}
		idx.curPicked, idx.nextPicked = idx.nextPicked, idx.curPicked
	})

	idx.projectColors = core.NewMemoFunc(cx, func() map[string]string {
		projects := app.Projects.Get()
		var m map[string]string
		for i := range projects {
			p := &projects[i]
			if p.ID != "" && protocol.ValidColorToken(p.IconColor) {
				if m == nil {
					m = make(map[string]string, 8)
				}
				m[p.ID] = p.IconColor
			}
		}
		return m
	}, maps.Equal)

	idx.labelsByID = core.NewMemoFunc(cx, func() map[string]protocol.WorkspaceLabel {
		all := app.Labels.Get()
		if len(all) == 0 {
			return nil
		}
		m := make(map[string]protocol.WorkspaceLabel, len(all))
		for i := range all {
			m[all[i].ID] = all[i]
		}
		return m
	}, maps.Equal)

	idx.hasChild = core.NewMemoFunc(cx, func() map[string]bool {
		all := app.Workspaces.Get()
		m := make(map[string]bool)
		for _, w := range all {
			if !w.Archived && w.ParentWorkspaceID != "" && w.ParentWorkspaceID != w.ID {
				m[w.ParentWorkspaceID] = true
			}
		}
		return m
	}, maps.Equal)

	idx.openTabs = core.NewMemoFunc(cx, func() map[string]bool {
		tabs := app.OpenWorkspaceTabs.Get()
		m := make(map[string]bool, len(tabs))
		for _, id := range tabs {
			m[id] = true
		}
		return m
	}, maps.Equal)

	idx.jumpSlots = core.NewMemoFunc(cx, func() map[string]int {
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

	idx.isSelected = core.NewSelector(cx, func() string {
		if app.ActiveNav.Get() == state.NavWorkspace {
			return app.SelectedWorkspaceID.Get()
		}
		return ""
	})
	idx.isSelectedSession = core.NewSelector(cx, app.SelectedSessionID.Get)
	idx.isCursor = core.NewSelector(cx, cursor)
	idx.snoozeOpen = core.NewSelector(cx, sh.SidebarSnoozeMenu.Get)

	return idx
}

func (idx *sidebarIndex) currentSummary(wsID string) wsSessionSummary {
	if i, ok := idx.byWS[wsID]; ok {
		return idx.entries[i].summary
	}
	return defaultWSSessionSummary
}

func (idx *sidebarIndex) summaryFor(rowScope *core.Scope, wsID string) func() wsSessionSummary {
	entry := idx.summarySigs[wsID]
	if entry == nil {
		entry = &keyedSig[wsSessionSummary]{sig: core.NewSignal(idx.scope, idx.currentSummary(wsID))}
		idx.summarySigs[wsID] = entry
	}
	entry.refs++
	rowScope.Cleanup(func() {
		entry.refs--
		if entry.refs == 0 && idx.summarySigs[wsID] == entry {
			delete(idx.summarySigs, wsID)
		}
	})
	return entry.sig.Get
}

func (idx *sidebarIndex) pickedFor(rowScope *core.Scope, wsID string) func() bool {
	entry := idx.pickedSigs[wsID]
	if entry == nil {
		_, initial := idx.curPicked[wsID]
		entry = &keyedSig[bool]{sig: core.NewSignal(idx.scope, initial)}
		idx.pickedSigs[wsID] = entry
	}
	entry.refs++
	rowScope.Cleanup(func() {
		entry.refs--
		if entry.refs == 0 && idx.pickedSigs[wsID] == entry {
			delete(idx.pickedSigs, wsID)
		}
	})
	return entry.sig.Get
}

func (idx *sidebarIndex) tintFor(w protocol.Workspace) string {
	if protocol.ValidColorToken(w.Color) {
		return w.Color
	}
	if w.ProjectID == "" {
		return ""
	}
	return idx.projectColors.Get()[w.ProjectID]
}

func (idx *sidebarIndex) labelsFor(w protocol.Workspace) []protocol.WorkspaceLabel {
	if len(w.LabelIDs) == 0 {
		return nil
	}
	byID := idx.labelsByID.Get()
	if len(byID) == 0 {
		return nil
	}
	out := make([]protocol.WorkspaceLabel, 0, len(w.LabelIDs))
	for _, id := range w.LabelIDs {
		if l, ok := byID[id]; ok {
			out = append(out, l)
		}
	}
	return out
}

func (st wsSessionSummary) canOpenInSplit(selectedSessionID func() string) bool {
	if st.splitCandidateCount >= 2 {
		return true
	}
	return st.splitCandidateCount == 1 && st.splitOnlyID != selectedSessionID()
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

func provenanceOfSummary(w protocol.Workspace, st wsSessionSummary) protocol.WorkspaceProvenance {
	if w.ArenaGroupID != "" {
		return protocol.ProvenanceArena
	}
	if w.CreatedBy != "" {
		return w.CreatedBy
	}
	if st.hasAny && st.scheduleOnly {
		return protocol.ProvenanceSchedule
	}
	return protocol.ProvenanceUser
}

// provenanceTextFromSummary matches state.WorkspaceProvenanceText without subscribing every row to the full session index.
func provenanceTextFromSummary(cx *core.Scope, app *state.AppState, w protocol.Workspace, st wsSessionSummary) string {
	switch provenanceOfSummary(w, st) {
	case protocol.ProvenanceCLI:
		return locales.WorkspaceCreatedByCLI(cx)
	case protocol.ProvenanceMCPSession:
		if w.CreatorSessionID != "" {
			for _, a := range app.Sessions.Get() {
				if a.ID == w.CreatorSessionID && a.Title != "" {
					return locales.WorkspaceCreatedByNamedSession(cx, a.Title)
				}
			}
		}
		return locales.WorkspaceCreatedBySession(cx)
	case protocol.ProvenanceOtherClient:
		return locales.WorkspaceCreatedByOtherClient(cx)
	case protocol.ProvenanceSchedule:
		return locales.WorkspaceCreatedBySchedule(cx)
	case protocol.ProvenanceArena:
		return locales.WorkspaceCreatedByArena(cx)
	}
	return locales.WorkspaceCreatedByUser(cx)
}

// rowSessionFrom mirrors AppState.WorkspaceSessionID + title lookup over a workspace's pre-filtered sessions slice.
func rowSessionFrom(wsSessions []protocol.SessionSnapshot) (string, string) {
	var best, fallback *protocol.SessionSnapshot
	for i := range wsSessions {
		a := &wsSessions[i]
		if fallback == nil || a.UpdatedAt.After(fallback.UpdatedAt) {
			fallback = a
		}
		if !a.Archived && a.ParentSessionID == "" && (best == nil || a.UpdatedAt.After(best.UpdatedAt)) {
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

// provenanceTextFrom matches state.WorkspaceProvenanceText using the indexed sessions for w and creator lookup.
func provenanceTextFrom(cx *core.Scope, w protocol.Workspace, idx sessionIndex) string {
	switch idx.provenanceOf(w) {
	case protocol.ProvenanceCLI:
		return locales.WorkspaceCreatedByCLI(cx)
	case protocol.ProvenanceMCPSession:
		if w.CreatorSessionID != "" {
			if title := idx.sessionTitle(w.CreatorSessionID); title != "" {
				return locales.WorkspaceCreatedByNamedSession(cx, title)
			}
		}
		return locales.WorkspaceCreatedBySession(cx)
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
		a.CreatorSessionID == b.CreatorSessionID &&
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

func kindFromSummary(w protocol.Workspace, st wsSessionSummary, now time.Time) state.AttentionKind {
	if w.Archived {
		return state.AttentionIdle
	}
	if w.IsSnoozed(now) {
		return state.AttentionSnoozed
	}
	return st.kind
}

func kindFromSummaryNow(w protocol.Workspace, st wsSessionSummary) state.AttentionKind {
	if w.Archived {
		return state.AttentionIdle
	}
	if w.SnoozedUntil != nil && w.IsSnoozed(time.Now()) {
		return state.AttentionSnoozed
	}
	return st.kind
}
