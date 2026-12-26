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

func (ix *idIndex) findSession(list []protocol.SessionSnapshot, id string) int {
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

// timelineStreamMeta tracks streaming mutations applied via applyStreamEvent so derived memos (like DiffReview.Turns, Prompts, and composer todos) can skip full-slice rescans on unrelated text tokens while still recomputing on any direct Signal.Set or relevant mutation. UI goroutine only.
type timelineStreamMeta struct {
	applySeq      uint64
	checkpointSeq uint64
	promptSeq     uint64
	todoSeq       uint64
	slicePtr      uintptr
	sliceLen      int
}

func rowAffectsTurnDiff(r *protocol.TimelineRow) bool {
	if r == nil {
		return false
	}
	return r.Item.CheckpointRef != "" || r.Item.EndCheckpointRef != "" || r.Item.TurnDiff != nil
}

func rowAffectsPrompts(r *protocol.TimelineRow) bool {
	return r != nil && r.Item.Type == protocol.TimelineUserMessage
}

func rowAffectsTodos(r *protocol.TimelineRow) bool {
	return r != nil && r.Item.Type == protocol.TimelineTodo
}

// idxSpan stores head and tail indices of a flat intrusive linked list in a single map value (halving map allocations and hash lookups).
type idxSpan struct {
	head int
	tail int
}

// sessionNeedsInputPtr is protocol.SessionNeedsInput taking a pointer to avoid copying ~600-byte SessionSnapshot structs in tight loops.
func sessionNeedsInputPtr(a *protocol.SessionSnapshot) bool {
	if len(a.PendingPermissions) > 0 || len(a.PendingQuestions) > 0 {
		return true
	}
	return a.AttentionRequired && protocol.AttentionKind(a.AttentionReason) == protocol.AttentionPermission
}

// sessionWorkingPtr is protocol.SessionWorking taking a pointer to avoid copying ~600-byte SessionSnapshot structs in tight loops.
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

// sessionAttentionPtr is SessionAttention taking a pointer to avoid copying 600-byte SessionSnapshot structs in tight loops.
func sessionAttentionPtr(a *protocol.SessionSnapshot) AttentionKind {
	switch {
	case a.Archived:
		return AttentionIdle
	case sessionNeedsInputPtr(a):
		if len(a.PendingPermissions) == 0 && (len(a.PendingQuestions) > 0 || strings.HasPrefix(a.AttentionReason, "question:")) {
			return AttentionQuestion
		}
		return AttentionPermission
	case a.UsageLimit.WaitingForReset() && a.Status == protocol.SessionStatusError:
		return AttentionUsageLimited
	case a.AttentionRequired && a.AttentionReason == protocol.AttentionError:
		return AttentionFailed
	case sessionWorkingPtr(a):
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

// wsSessionSummary holds pre-aggregated per-workspace session metrics computed in one O(A) pass.
type wsSessionSummary struct {
	bucket       string
	bucketRank   int
	kind         AttentionKind // non-snoozed kind (AttentionIdle when none)
	hasAttention bool
	hasRunning   bool
	hasCompleted bool
	firstLiveIdx int // index into Sessions of first non-archived session, -1 if none
}

// wsSessionSummaryIndex caches per-workspace session summaries behind a lazy core.Memo so UI callers (EffectiveBoardStatus, WorkspaceStateBucket, WorkspaceAttentionKind, SelectWorkspace) run in O(1) per lookup.
type wsSessionSummaryIndex struct {
	sessions []protocol.SessionSnapshot
	byWS     map[string]wsSessionSummary
}

func buildWSAgentSummaryIndex(sessions []protocol.SessionSnapshot) *wsSessionSummaryIndex {
	byWS := make(map[string]wsSessionSummary, len(sessions)/2+1)
	for i := range sessions {
		a := &sessions[i]
		if a.Archived || a.WorkspaceID == "" {
			continue
		}
		st, ok := byWS[a.WorkspaceID]
		if !ok {
			st = wsSessionSummary{
				bucket:       protocol.BucketDone,
				bucketRank:   5,
				kind:         AttentionIdle,
				firstLiveIdx: i,
			}
		}
		b := sessionBucketPtr(a)
		if r := wsBucketRank(b); r < st.bucketRank {
			st.bucket = b
			st.bucketRank = r
		}
		if k := sessionAttentionPtr(a); k < st.kind {
			st.kind = k
		}
		if sessionNeedsInputPtr(a) {
			st.hasAttention = true
		}
		if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
			st.hasRunning = true
		} else if a.LastSequence > 0 && a.Status == protocol.SessionStatusIdle {
			st.hasCompleted = true
		}
		byWS[a.WorkspaceID] = st
	}
	return &wsSessionSummaryIndex{sessions: sessions, byWS: byWS}
}

// sessionUpsertDelta records the most recent single-session in-place mutation in upsertSession so reactive observers (badge count, notification retirement) can short-circuit in O(1) instead of rescanning all sessions. UI goroutine only.
type sessionUpsertDelta struct {
	seq            uint64
	listPtr        uintptr
	listLen        int
	idx            int
	id             string
	prevWSID       string
	newWSID        string
	prevParentID   string
	newParentID    string
	prevSideChatOf string
	newSideChatOf  string
	prevBadge      bool
	newBadge       bool
	prevRetireKind string
	newRetireKind  string
}

// badgeWSIndex caches non-archived, non-snoozed workspace indices for O(A) zero-alloc badge counting while Workspaces does not change and no snooze wakes, plus an O(1) fast path when a single session upserts in place without changing badge eligibility. UI goroutine only.
type badgeWSIndex struct {
	ptr            uintptr
	length         int
	nextWake       time.Time
	hasPast        bool // true if a snooze had already expired when built
	byID           map[string]int
	count          int
	sessPtr        uintptr
	sessLen        int
	sessUpsertSeq  uint64
	lastBadgeCount int
	hasLastBadge   bool
}

func (bx *badgeWSIndex) countBadge(workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, now time.Time, delta *sessionUpsertDelta) int {
	if len(workspaces) == 0 || len(sessions) == 0 {
		bx.hasLastBadge = false
		return 0
	}
	ptr := sliceDataPtr(workspaces)
	wsValid := bx.ptr == ptr && bx.length == len(workspaces) && bx.byID != nil && (bx.nextWake.IsZero() || now.Before(bx.nextWake))
	if !wsValid {
		bx.hasLastBadge = false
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
		bx.hasLastBadge = false
		return 0
	}
	sPtr := sliceDataPtr(sessions)
	if wsValid && bx.hasLastBadge && delta != nil &&
		delta.seq == bx.sessUpsertSeq+1 &&
		sPtr == bx.sessPtr && len(sessions) == bx.sessLen &&
		sPtr == delta.listPtr && len(sessions) == delta.listLen &&
		delta.prevWSID == delta.newWSID && delta.prevBadge == delta.newBadge {
		bx.sessUpsertSeq = delta.seq
		return bx.lastBadgeCount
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
	for i := range sessions {
		a := &sessions[i]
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
		if sessionAttentionPtr(a) <= AttentionUsageLimited {
			bits[wIdx] |= mask
			n++
			if n == bx.count {
				break
			}
		}
	}
	bx.sessPtr = sPtr
	bx.sessLen = len(sessions)
	if delta != nil {
		bx.sessUpsertSeq = delta.seq
	} else {
		bx.sessUpsertSeq = 0
	}
	bx.lastBadgeCount = n
	bx.hasLastBadge = true
	return n
}

// sessionTreeIndex pre-indexes sessions by workspace, parent ID, and side-chat parent in O(A) using flat linked lists so per-workspace tree traversals (slotCards, HomeView, completionStamp, ChildSessionsOf, SideChatsOf) run in O(tree size).
type sessionTreeIndex struct {
	sessions     []protocol.SessionSnapshot
	wsSpan       map[string]idxSpan
	wsNext       []int
	childSpan    map[string]idxSpan
	childNext    []int
	sideChatSpan map[string]idxSpan
	sideChatNext []int
}

func buildSessionTreeIndex(sessions []protocol.SessionSnapshot) *sessionTreeIndex {
	ix := &sessionTreeIndex{}
	ix.reset(sessions)
	return ix
}

// reset rebuilds ix in-place over sessions, reusing existing map buckets and slice backing arrays.
func (ix *sessionTreeIndex) reset(sessions []protocol.SessionSnapshot) {
	n := len(sessions)
	ix.sessions = sessions
	if ix.wsSpan == nil {
		ix.wsSpan = make(map[string]idxSpan, n/2+1)
	} else {
		clear(ix.wsSpan)
	}
	if len(ix.childSpan) > 0 {
		clear(ix.childSpan)
	}
	if len(ix.sideChatSpan) > 0 {
		clear(ix.sideChatSpan)
	}
	if cap(ix.wsNext) < n {
		ix.wsNext = make([]int, n)
	} else {
		ix.wsNext = ix.wsNext[:n]
	}
	hasChild := false
	hasSideChat := false
	for i := range sessions {
		ix.wsNext[i] = -1
		a := &sessions[i]
		if wsID := a.WorkspaceID; wsID != "" {
			if sp, ok := ix.wsSpan[wsID]; ok {
				ix.wsNext[sp.tail] = i
				sp.tail = i
				ix.wsSpan[wsID] = sp
			} else {
				ix.wsSpan[wsID] = idxSpan{head: i, tail: i}
			}
		}
		if p := a.ParentSessionID; p != "" {
			if !hasChild {
				hasChild = true
				if ix.childSpan == nil {
					ix.childSpan = make(map[string]idxSpan, n/2+1)
				}
				if cap(ix.childNext) < n {
					ix.childNext = make([]int, n)
				} else {
					ix.childNext = ix.childNext[:n]
				}
			}
			ix.childNext[i] = -1
			if sp, ok := ix.childSpan[p]; ok {
				ix.childNext[sp.tail] = i
				sp.tail = i
				ix.childSpan[p] = sp
			} else {
				ix.childSpan[p] = idxSpan{head: i, tail: i}
			}
		}
		if sc := a.SideChatOf; sc != "" {
			if !hasSideChat {
				hasSideChat = true
				if ix.sideChatSpan == nil {
					ix.sideChatSpan = make(map[string]idxSpan, 8)
				}
				if cap(ix.sideChatNext) < n {
					ix.sideChatNext = make([]int, n)
				} else {
					ix.sideChatNext = ix.sideChatNext[:n]
				}
			}
			ix.sideChatNext[i] = -1
			if sp, ok := ix.sideChatSpan[sc]; ok {
				ix.sideChatNext[sp.tail] = i
				sp.tail = i
				ix.sideChatSpan[sc] = sp
			} else {
				ix.sideChatSpan[sc] = idxSpan{head: i, tail: i}
			}
		}
	}
}

func (ix *sessionTreeIndex) clearForPool() {
	ix.sessions = nil
	clear(ix.wsSpan)
	clear(ix.childSpan)
	clear(ix.sideChatSpan)
}

// scopeIndices appends to buf the indices in ix.agents belonging to wsID or reachable via ParentSessionID from any session in wsID, in original slice order.
func (ix *sessionTreeIndex) scopeIndices(wsID string, buf []int) []int {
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
		if _, ok := ix.childSpan[ix.sessions[queue[i]].ID]; ok {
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
		ch, ok := ix.childSpan[ix.sessions[queue[pos]].ID]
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
	// wsSchedState maps workspaceID -> 1 if every session seen so far has LabelScheduleRun, 2 if any session lacks it.
	wsSchedState map[string]uint8
}

func newProvenanceIndex(sessions []protocol.SessionSnapshot, hidden []string) provenanceIndex {
	px := provenanceIndex{hidden: hidden}
	if len(hidden) == 0 {
		return px
	}
	px.hideSchedule = containsID(hidden, SidebarHideAutomation)
	if !px.hideSchedule {
		return px
	}
	px.wsSchedState = make(map[string]uint8, len(sessions))
	for i := range sessions {
		a := &sessions[i]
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

// hasNonASCIIByte reports whether s contains any byte >= 0x80 using 8-byte SWAR checks.
func hasNonASCIIByte(s string) bool {
	i := 0
	for ; i+8 <= len(s); i += 8 {
		v := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
			uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
		if v&0x8080808080808080 != 0 {
			return true
		}
	}
	for ; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

// lowerQueryMatcher precomputes ASCII case-insensitive search metadata for a lowercased query so loops over hundreds of workspaces avoid repeating per-query work.
type lowerQueryMatcher struct {
	query            string
	ascii            bool
	hasUnicodeFoldKS bool // true iff query contains 'k' or 's' (the only ASCII letters that non-ASCII UTF-8 runes fold to under strings.ToLower: U+212A, U+017F)
	firstLo, firstHi byte
	lastLo           byte
}

func newLowerQueryMatcher(lowerQuery string) lowerQueryMatcher {
	m := lowerQueryMatcher{query: lowerQuery}
	if lowerQuery == "" {
		m.ascii = true
		return m
	}
	ascii := true
	hasKS := false
	for i := 0; i < len(lowerQuery); i++ {
		c := lowerQuery[i]
		if c >= 0x80 {
			ascii = false
			break
		}
		if c == 'k' || c == 's' {
			hasKS = true
		}
	}
	m.ascii = ascii
	m.hasUnicodeFoldKS = hasKS
	if ascii {
		first := lowerQuery[0]
		m.firstLo = first
		if first >= 'a' && first <= 'z' {
			m.firstHi = first - 32
		} else {
			m.firstHi = first
		}
		m.lastLo = lowerQuery[len(lowerQuery)-1]
	}
	return m
}

func (m lowerQueryMatcher) matches(s string) bool {
	qlen := len(m.query)
	if qlen == 0 {
		return true
	}
	if len(s) < qlen {
		return false
	}
	if !m.ascii {
		return strings.Contains(strings.ToLower(s), m.query)
	}
	firstLo, firstHi, lastLo := m.firstLo, m.firstHi, m.lastLo
	q := m.query
	limit := len(s) - qlen
	for i := 0; i <= limit; {
		rem := s[i : limit+1]
		var idx int
		if firstLo == firstHi {
			idx = strings.IndexByte(rem, firstLo)
		} else {
			iLo := strings.IndexByte(rem, firstLo)
			switch {
			case iLo == 0:
				idx = 0
			case iLo > 0:
				if iHi := strings.IndexByte(rem[:iLo], firstHi); iHi >= 0 {
					idx = iHi
				} else {
					idx = iLo
				}
			default:
				idx = strings.IndexByte(rem, firstHi)
			}
		}
		if idx < 0 {
			if m.hasUnicodeFoldKS && hasNonASCIIByte(s[i:]) {
				return strings.Contains(strings.ToLower(s), q)
			}
			return false
		}
		i += idx
		if qlen == 1 {
			return true
		}
		// Quick reject on the last byte before scanning the middle.
		lc := s[i+qlen-1]
		if lc >= 'A' && lc <= 'Z' {
			lc += 32
		} else if lc >= 0x80 && m.hasUnicodeFoldKS {
			return strings.Contains(strings.ToLower(s), q)
		}
		if lc != lastLo {
			i++
			continue
		}
		matched := true
		for j := 1; j < qlen-1; j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 32
			} else if c >= 0x80 {
				if m.hasUnicodeFoldKS {
					return strings.Contains(strings.ToLower(s), q)
				}
				matched = false
				break
			}
			if c != q[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
		i++
	}
	if m.hasUnicodeFoldKS && hasNonASCIIByte(s) {
		return strings.Contains(strings.ToLower(s), q)
	}
	return false
}

// containsLower reports whether s contains lowerQuery (which must already be lowercased) case-insensitively. Falls back to strings.ToLower for non-ASCII strings.
func containsLower(s, lowerQuery string) bool {
	return newLowerQueryMatcher(lowerQuery).matches(s)
}
