package state

import (
	"slices"
	"strings"
	"time"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// sliceDataPtr returns the backing array pointer of a non-empty slice as a uintptr, or 0 for an empty slice.
func sliceDataPtr[T any](s []T) uintptr {
	if len(s) == 0 {
		return 0
	}
	return uintptr(unsafe.Pointer(unsafe.SliceData(s)))
}

// idIndex caches an O(1) ID-to-index lookup over a slice signal, self-rebuilding whenever the slice header's backing pointer or length changes. UI goroutine only.
type idIndex struct {
	ptr    uintptr
	length int
	byID   map[string]int
}

func (ix *idIndex) findAgent(list []protocol.AgentSnapshot, id string) int {
	if len(list) == 0 || id == "" {
		return -1
	}
	ptr := sliceDataPtr(list)
	if ix.ptr != ptr || ix.length != len(list) || ix.byID == nil {
		if ix.byID == nil {
			ix.byID = make(map[string]int, len(list))
		} else {
			clear(ix.byID)
		}
		for i := range list {
			// Preserve first-match semantics matching linear scans.
			if _, exists := ix.byID[list[i].ID]; !exists {
				ix.byID[list[i].ID] = i
			}
		}
		ix.ptr = ptr
		ix.length = len(list)
	}
	if idx, ok := ix.byID[id]; ok && idx < len(list) && list[idx].ID == id {
		return idx
	}
	return -1
}

func (ix *idIndex) findWorkspace(list []protocol.Workspace, id string) int {
	if len(list) == 0 || id == "" {
		return -1
	}
	ptr := sliceDataPtr(list)
	if ix.ptr != ptr || ix.length != len(list) || ix.byID == nil {
		if ix.byID == nil {
			ix.byID = make(map[string]int, len(list))
		} else {
			clear(ix.byID)
		}
		for i := range list {
			if _, exists := ix.byID[list[i].ID]; !exists {
				ix.byID[list[i].ID] = i
			}
		}
		ix.ptr = ptr
		ix.length = len(list)
	}
	if idx, ok := ix.byID[id]; ok && idx < len(list) && list[idx].ID == id {
		return idx
	}
	return -1
}

// timelineStreamMeta tracks streaming mutations applied via applyStreamEvent so derived memos (like DiffReview.Turns) can skip full-slice rescans on non-checkpoint text tokens while still recomputing on any direct Signal.Set or checkpoint mutation. UI goroutine only.
type timelineStreamMeta struct {
	applySeq      uint64
	checkpointSeq uint64
	slicePtr      uintptr
	sliceLen      int
}

func rowAffectsTurnDiff(r *protocol.TimelineRow) bool {
	if r == nil {
		return false
	}
	return r.Item.CheckpointRef != "" || r.Item.EndCheckpointRef != "" || r.Item.TurnDiff != nil
}

// idxSpan stores head and tail indices of a flat intrusive linked list in a single map value (halving map allocations and hash lookups).
type idxSpan struct {
	head int
	tail int
}

// agentAttentionPtr is AgentAttention taking a pointer to avoid copying 600-byte AgentSnapshot structs in tight loops.
func agentAttentionPtr(a *protocol.AgentSnapshot) AttentionKind {
	switch {
	case a.Archived:
		return AttentionIdle
	case protocol.AgentNeedsInput(*a):
		if len(a.PendingPermissions) == 0 && (len(a.PendingQuestions) > 0 || strings.HasPrefix(a.AttentionReason, "question:")) {
			return AttentionQuestion
		}
		return AttentionPermission
	case a.UsageLimit.WaitingForReset() && a.Status == protocol.AgentStatusError:
		return AttentionUsageLimited
	case a.AttentionRequired && a.AttentionReason == protocol.AttentionError:
		return AttentionFailed
	case protocol.AgentWorking(*a):
		return AttentionWorking
	case a.AttentionRequired:
		return AttentionReady
	}
	return AttentionIdle
}

func wsBucketRank(b string) int {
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

// wsAgentSummary holds pre-aggregated per-workspace agent metrics computed in one O(A) pass.
type wsAgentSummary struct {
	bucket       string
	bucketRank   int
	kind         AttentionKind // non-snoozed kind (AttentionIdle when none)
	hasAttention bool
	hasRunning   bool
	hasCompleted bool
	firstLiveIdx int // index into Agents of first non-archived agent, -1 if none
}

// wsAgentSummaryIndex caches per-workspace agent summaries behind a lazy core.Memo so UI callers (EffectiveBoardStatus, WorkspaceStateBucket, WorkspaceAttentionKind, SelectWorkspace) run in O(1) per lookup.
type wsAgentSummaryIndex struct {
	agents []protocol.AgentSnapshot
	byWS   map[string]wsAgentSummary
}

func buildWSAgentSummaryIndex(agents []protocol.AgentSnapshot) *wsAgentSummaryIndex {
	byWS := make(map[string]wsAgentSummary, len(agents)/2+1)
	for i := range agents {
		a := &agents[i]
		if a.Archived || a.WorkspaceID == "" {
			continue
		}
		st, ok := byWS[a.WorkspaceID]
		if !ok {
			st = wsAgentSummary{
				bucket:       protocol.BucketDone,
				bucketRank:   5,
				kind:         AttentionIdle,
				firstLiveIdx: i,
			}
		}
		b := agentBucketPtr(a)
		if r := wsBucketRank(b); r < st.bucketRank {
			st.bucket = b
			st.bucketRank = r
		}
		if k := agentAttentionPtr(a); k < st.kind {
			st.kind = k
		}
		if protocol.AgentNeedsInput(*a) {
			st.hasAttention = true
		}
		if a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing {
			st.hasRunning = true
		} else if a.LastSequence > 0 && a.Status == protocol.AgentStatusIdle {
			st.hasCompleted = true
		}
		byWS[a.WorkspaceID] = st
	}
	return &wsAgentSummaryIndex{agents: agents, byWS: byWS}
}

// badgeWSIndex caches non-archived, non-snoozed workspace indices for O(A) zero-alloc badge counting while Workspaces does not change and no snooze wakes. UI goroutine only.
type badgeWSIndex struct {
	ptr      uintptr
	length   int
	nextWake time.Time
	hasPast  bool // true if a snooze had already expired when built
	byID     map[string]int
	count    int
}

func (bx *badgeWSIndex) countBadge(workspaces []protocol.Workspace, agents []protocol.AgentSnapshot, now time.Time) int {
	if len(workspaces) == 0 || len(agents) == 0 {
		return 0
	}
	ptr := sliceDataPtr(workspaces)
	if bx.ptr != ptr || bx.length != len(workspaces) || bx.byID == nil || (!bx.nextWake.IsZero() && !now.Before(bx.nextWake)) {
		if bx.byID == nil {
			bx.byID = make(map[string]int, len(workspaces))
		} else {
			clear(bx.byID)
		}
		var nextWake time.Time
		slot := 0
		for i := range workspaces {
			w := &workspaces[i]
			if w.Archived {
				continue
			}
			if w.IsSnoozed(now) {
				if u := w.SnoozedUntil; u != nil && !protocol.IsSnoozeIndefinite(u) && u.After(now) {
					if nextWake.IsZero() || u.Before(nextWake) {
						nextWake = *u
					}
				}
				continue
			}
			if _, exists := bx.byID[w.ID]; !exists {
				bx.byID[w.ID] = slot
				slot++
			}
		}
		bx.ptr = ptr
		bx.length = len(workspaces)
		bx.nextWake = nextWake
		bx.count = slot
	}
	if bx.count == 0 {
		return 0
	}
	var stackBits [8]uint64
	var bits []uint64
	words := (bx.count + 63) / 64
	if words <= len(stackBits) {
		bits = stackBits[:words]
	} else {
		bits = make([]uint64, words)
	}
	n := 0
	for i := range agents {
		a := &agents[i]
		if a.Archived {
			continue
		}
		slot, ok := bx.byID[a.WorkspaceID]
		if !ok {
			continue
		}
		wIdx, mask := slot>>6, uint64(1)<<(uint(slot)&63)
		if bits[wIdx]&mask != 0 {
			continue
		}
		if agentAttentionPtr(a) <= AttentionUsageLimited {
			bits[wIdx] |= mask
			n++
			if n == bx.count {
				break
			}
		}
	}
	return n
}

// agentTreeIndex pre-indexes agents by workspace and parent ID in O(A) using flat linked lists so per-workspace tree traversals (slotCards, HomeView, completionStamp) run in O(tree size).
type agentTreeIndex struct {
	agents    []protocol.AgentSnapshot
	wsSpan    map[string]idxSpan
	wsNext    []int
	childSpan map[string]idxSpan
	childNext []int
}

func buildAgentTreeIndex(agents []protocol.AgentSnapshot) *agentTreeIndex {
	n := len(agents)
	ix := &agentTreeIndex{
		agents: agents,
		wsSpan: make(map[string]idxSpan, n/2+1),
		wsNext: make([]int, n),
	}
	for i := range agents {
		ix.wsNext[i] = -1
		a := &agents[i]
		if wsID := a.WorkspaceID; wsID != "" {
			if sp, ok := ix.wsSpan[wsID]; ok {
				ix.wsNext[sp.tail] = i
				sp.tail = i
				ix.wsSpan[wsID] = sp
			} else {
				ix.wsSpan[wsID] = idxSpan{head: i, tail: i}
			}
		}
		if p := a.ParentAgentID; p != "" {
			if ix.childSpan == nil {
				ix.childSpan = make(map[string]idxSpan, n/2+1)
				ix.childNext = make([]int, n)
				for j := range ix.childNext {
					ix.childNext[j] = -1
				}
			}
			if sp, ok := ix.childSpan[p]; ok {
				ix.childNext[sp.tail] = i
				sp.tail = i
				ix.childSpan[p] = sp
			} else {
				ix.childSpan[p] = idxSpan{head: i, tail: i}
			}
		}
	}
	return ix
}

// scopeIndices appends to buf the indices in ix.agents belonging to wsID or reachable via ParentAgentID from any agent in wsID, in original slice order.
func (ix *agentTreeIndex) scopeIndices(wsID string, buf []int) []int {
	sp, ok := ix.wsSpan[wsID]
	if !ok {
		return buf[:0]
	}
	queue := buf[:0]
	for idx := sp.head; idx >= 0; idx = ix.wsNext[idx] {
		queue = append(queue, idx)
	}
	if len(ix.childSpan) == 0 {
		return queue
	}
	directLen := len(queue)
	hasKids := false
	for i := 0; i < directLen; i++ {
		if _, ok := ix.childSpan[ix.agents[queue[i]].ID]; ok {
			hasKids = true
			break
		}
	}
	if !hasKids {
		return queue
	}
	// BFS using stack-friendly linear check for small trees, upgrading to a map only when > 16 nodes.
	var seen map[int]struct{}
	for pos := 0; pos < len(queue); pos++ {
		ch, ok := ix.childSpan[ix.agents[queue[pos]].ID]
		if !ok {
			continue
		}
		for cIdx := ch.head; cIdx >= 0; cIdx = ix.childNext[cIdx] {
			if seen != nil {
				if _, dup := seen[cIdx]; dup {
					continue
				}
				seen[cIdx] = struct{}{}
				queue = append(queue, cIdx)
				continue
			}
			dup := false
			for j := 0; j < len(queue); j++ {
				if queue[j] == cIdx {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			queue = append(queue, cIdx)
			if len(queue) > 16 {
				seen = make(map[int]struct{}, len(queue)*2)
				for _, q := range queue {
					seen[q] = struct{}{}
				}
			}
		}
	}
	if len(queue) > directLen {
		slices.Sort(queue)
	}
	return queue
}

// provenanceIndex pre-computes schedule-run provenance across all workspaces in O(A) so provenance filtering across W workspaces runs in O(W + A) instead of O(W * A).
type provenanceIndex struct {
	hidden       []string
	hideSchedule bool
	// wsSchedState maps workspaceID -> 1 if every agent seen so far has LabelScheduleRun, 2 if any agent lacks it.
	wsSchedState map[string]uint8
}

func newProvenanceIndex(agents []protocol.AgentSnapshot, hidden []string) provenanceIndex {
	px := provenanceIndex{hidden: hidden}
	if len(hidden) == 0 {
		return px
	}
	px.hideSchedule = containsID(hidden, SidebarHideAutomation)
	if !px.hideSchedule {
		return px
	}
	px.wsSchedState = make(map[string]uint8, len(agents))
	for i := range agents {
		a := &agents[i]
		wsID := a.WorkspaceID
		if wsID == "" || px.wsSchedState[wsID] == 2 {
			continue
		}
		if a.Labels[protocol.LabelScheduleRun] == "" {
			px.wsSchedState[wsID] = 2
		} else {
			px.wsSchedState[wsID] = 1
		}
	}
	return px
}

func (px *provenanceIndex) hiddenWorkspace(w protocol.Workspace) bool {
	if len(px.hidden) == 0 {
		return false
	}
	var p protocol.WorkspaceProvenance
	switch {
	case w.ArenaGroupID != "":
		p = protocol.ProvenanceArena
	case w.CreatedBy != "":
		p = w.CreatedBy
	case px.hideSchedule && px.wsSchedState[w.ID] == 1:
		p = protocol.ProvenanceSchedule
	default:
		p = protocol.ProvenanceUser
	}
	f := provenanceFilter(p)
	return f != "" && containsID(px.hidden, f)
}

// containsLowerASCII reports whether s contains lowerQuery (which must already be lowercased) case-insensitively. Falls back to strings.ToLower for non-ASCII strings.
func containsLower(s, lowerQuery string) bool {
	if lowerQuery == "" {
		return true
	}
	if len(s) < len(lowerQuery) {
		return false
	}
	for i := 0; i < len(lowerQuery); i++ {
		if lowerQuery[i] >= 0x80 {
			return strings.Contains(strings.ToLower(s), lowerQuery)
		}
	}
	first := lowerQuery[0]
	var firstUpper byte
	if first >= 'a' && first <= 'z' {
		firstUpper = first - 32
	} else {
		firstUpper = first
	}
	qlen := len(lowerQuery)
	limit := len(s) - qlen
	for i := 0; i <= limit; i++ {
		b := s[i]
		if b != first && b != firstUpper {
			if b >= 0x80 {
				return strings.Contains(strings.ToLower(s), lowerQuery)
			}
			continue
		}
		matched := true
		for j := 1; j < qlen; j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 32
			} else if c >= 0x80 {
				return strings.Contains(strings.ToLower(s), lowerQuery)
			}
			if c != lowerQuery[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}
