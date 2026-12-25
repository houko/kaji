package state

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type rankScratch struct {
	wsSpan  map[string]idxSpan
	liveIdx map[string]int
	nextIdx []int
	metas   []rankMeta
}

var rankScratchPool = sync.Pool{
	New: func() any {
		return &rankScratch{
			wsSpan:  make(map[string]idxSpan, 64),
			liveIdx: make(map[string]int, 128),
		}
	},
}

// AttentionKind is what a session or a workspace waits on, the one ranking the sidebar, the inbox, Bots, the Dock badge and OpenAttention share. Kinds order by urgency, most urgent first, so a smaller kind outranks a larger one.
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
	// AttentionWorking is a session running its turn, or waiting between two turns for other sessions, its own subagents or a lock.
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

// SessionAttention classifies one session, as protocol.SessionStateBucket does, telling a question or plan apart from a permission prompt. An archived session is idle.
func SessionAttention(a protocol.SessionSnapshot) AttentionKind {
	switch {
	case a.Archived:
		return AttentionIdle
	case protocol.SessionNeedsInput(a):
		if len(a.PendingPermissions) == 0 && (len(a.PendingQuestions) > 0 || strings.HasPrefix(a.AttentionReason, "question:")) {
			return AttentionQuestion
		}
		return AttentionPermission
	case a.UsageLimit.WaitingForReset() && a.Status == protocol.SessionStatusError:
		return AttentionUsageLimited
	case a.AttentionRequired && a.AttentionReason == protocol.AttentionError:
		return AttentionFailed
	case protocol.SessionWorking(a):
		return AttentionWorking
	case a.AttentionRequired:
		return AttentionReady
	}
	return AttentionIdle
}

// RankedWorkspace is a workspace with its place in the ranking: its kind, the top-level session that carries it (the zero session when the workspace has none), how many other top-level sessions also need the user, and since when it waits (for a kind that needs the user) or was last active (otherwise).
type RankedWorkspace struct {
	// HostID is the remote host the workspace belongs to (RemoteHost), "" for the active host's.
	HostID    string
	Workspace protocol.Workspace
	Kind      AttentionKind
	Top       protocol.SessionSnapshot
	Others    int
	Since     time.Time
}

// WorkspaceAttention ranks one workspace at now: its most urgent session's kind, or AttentionSnoozed while it is snoozed; top is the top-level session that kind belongs to, since a child session or side chat waits through its top-level session, whose chat carries its approvals; others counts the other top-level sessions that need the user. An archived workspace is idle.
func WorkspaceAttention(ws protocol.Workspace, sessions []protocol.SessionSnapshot, now time.Time) (kind AttentionKind, top protocol.SessionSnapshot, others int) {
	r := rankWorkspace(ws, sessions, now)
	return r.Kind, r.Top, r.Others
}

// RankWorkspace ranks one workspace at now: its kind, the session that carries it, and since when it waits or was last active.
func RankWorkspace(ws protocol.Workspace, sessions []protocol.SessionSnapshot, now time.Time) RankedWorkspace {
	return rankWorkspace(ws, sessions, now)
}

// RankWorkspaces orders workspaces by kind, most urgent first. Within a kind that needs the user the longest waiting comes first, among those at work the one that began last, and within the others the most recently active.
func RankWorkspaces(workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, now time.Time) []RankedWorkspace {
	if len(workspaces) == 0 {
		return nil
	}
	sc := rankScratchPool.Get().(*rankScratch)
	defer func() {
		clear(sc.wsSpan)
		clear(sc.liveIdx)
		sc.metas = sc.metas[:0]
		rankScratchPool.Put(sc)
	}()
	metas := rankHostMetasScratch(sc, 0, workspaces, sessions, now, sc.metas[:0])
	sc.metas = metas
	setBegan(metas, workStarts(nil, sessions, nil), "", workspaces)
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
			r.Top = sessions[m.topIdx]
		}
		out[i] = r
	}
	return out
}

// RankAllWorkspaces ranks the active host's workspaces (when local) together with those of the remote hosts, in one order as RankWorkspaces ranks one host's; each host's workspaces rank against its own sessions, and a remote one carries its host's ID.
func RankAllWorkspaces(local bool, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, remote []RemoteHost, now time.Time) []RankedWorkspace {
	return rankAllWorkspaces(local, workspaces, sessions, remote, workStarts(nil, sessions, remote), now)
}

func rankAllWorkspaces(local bool, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, remote []RemoteHost, starts map[string]workStart, now time.Time) []RankedWorkspace {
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
	sc := rankScratchPool.Get().(*rankScratch)
	defer func() {
		clear(sc.wsSpan)
		clear(sc.liveIdx)
		sc.metas = sc.metas[:0]
		rankScratchPool.Put(sc)
	}()
	if cap(sc.metas) < total {
		sc.metas = make([]rankMeta, 0, total)
	} else {
		sc.metas = sc.metas[:0]
	}
	metas := sc.metas
	if local {
		metas = rankHostMetasScratch(sc, -1, workspaces, sessions, now, metas)
		setBegan(metas, starts, "", workspaces)
	}
	for i := range remote {
		n := len(metas)
		clear(sc.wsSpan)
		clear(sc.liveIdx)
		metas = rankHostMetasScratch(sc, i, remote[i].Workspaces, remote[i].Sessions, now, metas)
		setBegan(metas[n:], starts, remote[i].ID, remote[i].Workspaces)
	}
	sc.metas = metas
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
				r.Top = sessions[m.topIdx]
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
				r.Top = h.Sessions[m.topIdx]
			}
			out[i] = r
		}
	}
	return out
}

// rankMeta holds the compact ranking key for a workspace so sorting runs in L1 cache without moving 1.1 KB RankedWorkspace structs.
type rankMeta struct {
	hostIdx int
	wsIdx   int
	topIdx  int
	others  int
	kind    AttentionKind
	started bool
	since   time.Time
	// id and began, when its work began, order the workspaces at work (setBegan), since every update moves since.
	id    string
	began time.Time
}

func rankHostMetasScratch(sc *rankScratch, hostIdx int, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, now time.Time, out []rankMeta) []rankMeta {
	if len(workspaces) == 0 {
		return out
	}
	wsSpan := sc.wsSpan
	liveIdx := sc.liveIdx
	if cap(sc.nextIdx) < len(sessions) {
		sc.nextIdx = make([]int, len(sessions))
	} else {
		sc.nextIdx = sc.nextIdx[:len(sessions)]
	}
	nextIdx := sc.nextIdx
	for i := range sessions {
		nextIdx[i] = -1
		a := &sessions[i]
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
	return rankHostMetasIndexed(hostIdx, workspaces, sessions, wsSpan, nextIdx, liveIdx, now, true, out)
}

func rankHostMetasIndexed(hostIdx int, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, wsSpan map[string]idxSpan, nextIdx []int, liveIdx map[string]int, now time.Time, needTop bool, out []rankMeta) []rankMeta {
	if cap(out)-len(out) < len(workspaces) {
		grown := make([]rankMeta, len(out), len(out)+len(workspaces))
		copy(grown, out)
		out = grown
	}
	for wi := range workspaces {
		out = append(out, rankWorkspaceMeta(hostIdx, wi, &workspaces[wi], sessions, wsSpan, nextIdx, liveIdx, now, needTop))
	}
	return out
}

func sortRankMetas(out []rankMeta) {
	slices.SortStableFunc(out, func(a, b rankMeta) int {
		if a.kind != b.kind {
			if a.kind < b.kind {
				return -1
			}
			return 1
		}
		if a.kind.NeedsUser() {
			return a.since.Compare(b.since)
		}
		if a.kind == AttentionWorking {
			return a.newestFirst(&b)
		}
		return b.since.Compare(a.since)
	})
}

// newestFirst puts m before o when its work began later, by ID when they began together, so two rows never trade places without a reason.
func (m *rankMeta) newestFirst(o *rankMeta) int {
	if c := o.began.Compare(m.began); c != 0 {
		return c
	}
	return strings.Compare(m.id, o.id)
}

// setBegan notes when the work of each workspace of host hostID ("" for the active one) began, its creation while none of its sessions works.
func setBegan(metas []rankMeta, starts map[string]workStart, hostID string, workspaces []protocol.Workspace) {
	for i := range metas {
		m := &metas[i]
		w := &workspaces[m.wsIdx]
		m.id, m.began = w.ID, w.CreatedAt
		if s, ok := starts[workKey(hostID, w.ID)]; ok {
			m.began = s.at
		}
	}
}

// workStart is when the work of a workspace began, and whether a turn began it.
type workStart struct {
	at   time.Time
	turn bool
}

func workKey(hostID, wsID string) string {
	if hostID == "" {
		return wsID
	}
	return RemoteHostKey(hostID, wsID)
}

// workStarts is when the work of each workspace with a session at work began, a remote host's under its RemoteHostKey: the start of its longest running top-level turn, or the creation of a top-level session when all that works goes on between two turns, such as its subagents. A workspace that was at work keeps the beginning it had in was: the snapshots forget it when a turn ends, while its subagents go on or it waits for other sessions and takes its next turn.
func workStarts(was map[string]workStart, sessions []protocol.SessionSnapshot, remote []RemoteHost) map[string]workStart {
	out := map[string]workStart{}
	add := func(hostID string, sessions []protocol.SessionSnapshot) {
		for i := range sessions {
			if sessions[i].Archived || !protocol.SessionWorking(sessions[i]) {
				continue
			}
			top := liveTopSession(sessions, i)
			s := workStart{at: top.CreatedAt}
			if top.TurnStartedAt != nil {
				s = workStart{at: *top.TurnStartedAt, turn: true}
			}
			key := workKey(hostID, top.WorkspaceID)
			if had, ok := out[key]; !ok || s.turn && !had.turn || s.turn == had.turn && s.at.Before(had.at) {
				out[key] = s
			}
		}
	}
	add("", sessions)
	for i := range remote {
		add(remote[i].ID, remote[i].Sessions)
	}
	for key := range out {
		if had, ok := was[key]; ok && had.turn {
			out[key] = had
		}
	}
	return out
}

// liveTopSession is the top-level session that sessions[i] belongs to in its workspace, the session itself when it is one.
func liveTopSession(sessions []protocol.SessionSnapshot, i int) *protocol.SessionSnapshot {
	a := &sessions[i]
	for range sessions {
		if a.ParentSessionID == "" {
			break
		}
		var parent *protocol.SessionSnapshot
		for j := range sessions {
			if p := &sessions[j]; p.ID == a.ParentSessionID && !p.Archived && p.WorkspaceID == a.WorkspaceID {
				parent = p
				break
			}
		}
		if parent == nil {
			break
		}
		a = parent
	}
	return a
}

func rankWorkspaceMeta(hostIdx, wsIdx int, ws *protocol.Workspace, sessions []protocol.SessionSnapshot, wsSpan map[string]idxSpan, nextIdx []int, liveIdx map[string]int, now time.Time, needTop bool) rankMeta {
	m := rankMeta{hostIdx: hostIdx, wsIdx: wsIdx, topIdx: -1, kind: AttentionIdle, since: ws.UpdatedAt}
	sp, hasSessions := wsSpan[ws.ID]
	if !hasSessions {
		if !ws.Archived && ws.IsSnoozed(now) {
			m.kind = AttentionSnoozed
		}
		return m
	}
	m.started = true
	if ws.Archived {
		for i := sp.head; i >= 0; i = nextIdx[i] {
			if sessions[i].UpdatedAt.After(m.since) {
				m.since = sessions[i].UpdatedAt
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
		a := &sessions[i]
		if a.UpdatedAt.After(m.since) {
			m.since = a.UpdatedAt
		}
		if a.Archived {
			continue
		}
		k := sessionAttentionPtr(a)
		if needTop && k.NeedsUser() {
			topI := topSessionIndex(sessions, liveIdx, ws.ID, i)
			addNeed(sessions[topI].ID)
		}
		if k < kind || (k == kind && k != AttentionIdle && (waitingIdx < 0 || a.UpdatedAt.After(sessions[waitingIdx].UpdatedAt))) {
			kind, waitingIdx = k, i
		}
	}
	m.kind = kind
	if kind != AttentionIdle && waitingIdx >= 0 {
		if needTop {
			topI := topSessionIndex(sessions, liveIdx, ws.ID, waitingIdx)
			m.topIdx = topI
			totalNeeding := needCount
			if needOverflow != nil {
				totalNeeding = len(needOverflow)
			}
			m.others = totalNeeding
			if hasNeed(sessions[topI].ID) {
				m.others--
			}
		}
		if kind.NeedsUser() {
			m.since = waitingSincePtr(&sessions[waitingIdx])
		}
	}
	if ws.IsSnoozed(now) {
		m.kind = AttentionSnoozed
	}
	return m
}

func waitingSincePtr(a *protocol.SessionSnapshot) time.Time {
	if a.AttentionRequired && a.AttentionTimestamp != nil {
		return *a.AttentionTimestamp
	}
	return a.UpdatedAt
}

func topSessionIndex(sessions []protocol.SessionSnapshot, liveIdx map[string]int, wsID string, idx int) int {
	a := &sessions[idx]
	if a.ParentSessionID == "" {
		return idx
	}
	var visited [8]int
	visited[0] = idx
	nVisited := 1
	var overflow map[int]struct{}
	cur := idx
	for {
		parentID := sessions[cur].ParentSessionID
		if parentID == "" {
			return cur
		}
		pIdx, ok := liveIdx[parentID]
		if !ok || sessions[pIdx].WorkspaceID != wsID {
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

func rankWorkspace(ws protocol.Workspace, sessions []protocol.SessionSnapshot, now time.Time) RankedWorkspace {
	r := RankedWorkspace{Workspace: ws, Kind: AttentionIdle, Since: ws.UpdatedAt}
	for _, a := range sessions {
		if a.WorkspaceID == ws.ID && a.UpdatedAt.After(r.Since) {
			r.Since = a.UpdatedAt
		}
	}
	if ws.Archived {
		return r
	}
	var waiting protocol.SessionSnapshot
	r.Kind, r.Top, waiting, r.Others = sessionsAttention(sessions, ws.ID)
	if r.Kind.NeedsUser() {
		r.Since = waitingSince(waiting)
	}
	if ws.IsSnoozed(now) {
		r.Kind = AttentionSnoozed
	}
	return r
}

// waitingSince is since when a session that needs the user does.
func waitingSince(a protocol.SessionSnapshot) time.Time {
	if a.AttentionRequired && a.AttentionTimestamp != nil {
		return *a.AttentionTimestamp
	}
	return a.UpdatedAt
}

// liveSessions are the sessions of workspace wsID that are not archived, by ID.
func liveSessions(sessions []protocol.SessionSnapshot, wsID string) map[string]protocol.SessionSnapshot {
	live := map[string]protocol.SessionSnapshot{}
	for _, a := range sessions {
		if a.WorkspaceID == wsID && !a.Archived {
			live[a.ID] = a
		}
	}
	return live
}

// topSession is the top-level session a belongs to among live, a itself when it is one.
func topSession(live map[string]protocol.SessionSnapshot, a protocol.SessionSnapshot) protocol.SessionSnapshot {
	seen := map[string]bool{a.ID: true}
	for {
		parent, ok := live[a.ParentSessionID]
		if !ok || seen[parent.ID] {
			return a
		}
		seen[parent.ID] = true
		a = parent
	}
}

// sessionsAttention collapses the live sessions of workspace wsID into its most urgent kind, the most recently active session on a tie. top is the top-level session the winner waits through, waiting the winner itself, and others the number of other top-level sessions that need the user.
func sessionsAttention(sessions []protocol.SessionSnapshot, wsID string) (kind AttentionKind, top, waiting protocol.SessionSnapshot, others int) {
	live := liveSessions(sessions, wsID)
	if len(live) == 0 {
		return AttentionIdle, top, waiting, 0
	}
	topOf := func(a protocol.SessionSnapshot) protocol.SessionSnapshot {
		if a.ParentSessionID == "" {
			return a
		}
		return topSession(live, a)
	}
	kind = AttentionIdle
	var needing map[string]bool
	for _, a := range sessions {
		if a.WorkspaceID != wsID || a.Archived {
			continue
		}
		k := SessionAttention(a)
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

// attentionInboxSection places a workspace kind in the sidebar's status list: a permission or a question is Needs you, an error or a usage limit Failed, an unread finish Ready, running sessions Working, a snoozed workspace Snoozed, and an idle one Ready until the user marks it Done, unless an active automation keeps it Working.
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
func BadgeCount(workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, now time.Time) int {
	if len(workspaces) == 0 || len(sessions) == 0 {
		return 0
	}
	// A workspace counts iff it is neither archived nor snoozed and has at least one live session with SessionAttention <= AttentionUsageLimited.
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
	for i := range sessions {
		a := &sessions[i]
		if a.Archived {
			continue
		}
		if _, ok := eligible[a.WorkspaceID]; !ok {
			continue
		}
		if SessionAttention(*a) <= AttentionUsageLimited {
			n++
			delete(eligible, a.WorkspaceID)
			if len(eligible) == 0 {
				break
			}
		}
	}
	return n
}
