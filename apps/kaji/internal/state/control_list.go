package state

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type controlHostScratch struct {
	wsIdx    map[string]int
	liveIdx  map[string]int
	intBuf   []int
	owned    [][]string
	keySpans []int // packed pairs: (start, end) into keySlab for row keys and request keys
}

var controlHostScratchPool = sync.Pool{
	New: func() any {
		return &controlHostScratch{
			wsIdx:   make(map[string]int, 64),
			liveIdx: make(map[string]int, 128),
		}
	},
}

var controlCardedPool = sync.Pool{
	New: func() any {
		return make(map[string]struct{}, 64)
	},
}

// The phone's Control list has one row for everything that works for the user. Three things can own a row, and what one owns shows nowhere else:
//   - a mission owns its workspace, the workspaces under it, and the sessions in its seats and tasks;
//   - a bot owns the workspace of its home session;
//   - any other workspace is a row by itself, with its sessions, their sub-agents and their side chats.
// A row follows its owner and not a session, so it stays the same row while another session of the workspace takes over.

// ControlOwner is what a row stands for.
type ControlOwner int

const (
	ControlWorkspace ControlOwner = iota
	ControlMission
	ControlBot
)

// ControlRow is one row of the list.
type ControlRow struct {
	// Key identifies the row: "workspace:", "mission:" or "bot:" and the owner's ID, a remote host's under its RemoteHostKey.
	Key   string
	Owner ControlOwner
	// HostID is the remote host the row belongs to, "" for the active one, and Offline marks a remote host the app cannot reach.
	HostID  string
	Offline bool
	// Workspace is the zero one for a mission still waiting for its own.
	Workspace protocol.Workspace
	// Session carries the row's Kind: the top-level session that waits, failed, works or finished, else the one that was active last.
	Session protocol.SessionSnapshot
	Mission protocol.BotItem
	Bot     protocol.Bot
	// Staff is the person who does the work, the zero one when it is nobody of the company.
	Staff protocol.StudioEmployee
	Kind  AttentionKind
	// Requests are what the row asks, the oldest first. A row can wait without one: a mission stopped for its owner, or a session whose request has not arrived. A snoozed row keeps them, as its conversation can still answer, but neither waits nor has a card in the deck.
	Requests []ControlRequest
	// At is when the row's last turn event was: it asked, finished, failed or started, or the user wrote.
	At time.Time
	// Queued is how many messages wait for the row's sessions to finish.
	Queued int
	// workspaces are the IDs of the workspaces the row stands for.
	workspaces []string
}

// ControlRequestKind is what a request asks.
type ControlRequestKind int

const (
	ControlPermission ControlRequestKind = iota
	ControlQuestion
	ControlPlan
	// ControlAccept is a mission whose result waits to be accepted.
	ControlAccept
)

// ControlRequest is one thing a row asks of the user.
type ControlRequest struct {
	Key string
	// Row is the Key of the row that asks.
	Row  string
	Kind ControlRequestKind
	// Card is the permission, question or plan, for AppState.DecidePermission, ApproveCard and DenyCard.
	Card SlotCard
	// Mission is what ControlAccept asks about.
	Mission protocol.BotItem
	Since   time.Time
}

// Waits reports whether the row waits on the user to act.
func (r ControlRow) Waits() bool { return r.Kind == AttentionPermission || r.Kind == AttentionQuestion }

// ControlInput is what BuildControlList reads.
type ControlInput struct {
	Origin     string // the active host's ID, which answers are tied to
	Workspaces []protocol.Workspace
	Sessions   []protocol.SessionSnapshot
	Remote     []RemoteHost
	Missions   []protocol.BotItem
	Staff      []protocol.StudioEmployee
	Bots       []protocol.Bot
	// Completed are the active host's workspaces the user marked Done.
	Completed map[string]bool
	Clock     *TurnClock
	Now       time.Time
}

// BuildControlList builds the rows of every host, the last turn event first.
func BuildControlList(in ControlInput) []ControlRow {
	rows := controlHost(in, RemoteHost{Workspaces: in.Workspaces, Sessions: in.Sessions})
	in.Missions, in.Staff, in.Bots, in.Completed = nil, nil, nil, nil
	for _, h := range in.Remote {
		rows = append(rows, controlHost(in, h)...)
	}
	if len(rows) <= 1 {
		return rows
	}
	// Sort lightweight L1-resident keys and apply in-place via cycle permutation to avoid touching 1.8 KB ControlRow cache lines during sort.
	type rowOrderKey struct {
		idx  int
		sec  int64
		nsec int32
	}
	var orderBuf [256]rowOrderKey
	var order []rowOrderKey
	if len(rows) <= len(orderBuf) {
		order = orderBuf[:len(rows)]
	} else {
		order = make([]rowOrderKey, len(rows))
	}
	for i := range rows {
		at := rows[i].At
		order[i] = rowOrderKey{idx: i, sec: at.Unix(), nsec: int32(at.Nanosecond())}
	}
	slices.SortStableFunc(order, func(a, b rowOrderKey) int {
		if a.sec != b.sec {
			if b.sec < a.sec {
				return -1
			}
			return 1
		}
		if a.nsec != b.nsec {
			if b.nsec < a.nsec {
				return -1
			}
			return 1
		}
		return cmp.Compare(rows[a.idx].Key, rows[b.idx].Key)
	})
	for i := range order {
		if order[i].idx < 0 || order[i].idx == i {
			order[i].idx = -1
			continue
		}
		tmp := rows[i]
		dst := i
		for {
			src := order[dst].idx
			order[dst].idx = -1
			if src == i {
				rows[dst] = tmp
				break
			}
			rows[dst] = rows[src]
			dst = src
		}
	}
	return rows
}

// controlHost builds the rows of host h, the active one when it has no ID.
func controlHost(in ControlInput, h RemoteHost) []ControlRow {
	sc := controlHostScratchPool.Get().(*controlHostScratch)
	defer func() {
		clear(sc.wsIdx)
		clear(sc.liveIdx)
		clear(sc.owned)
		sc.owned = sc.owned[:0]
		sc.keySpans = sc.keySpans[:0]
		controlHostScratchPool.Put(sc)
	}()

	hasMissionsOrBots := len(in.Missions) > 0 || len(in.Bots) > 0
	key := func(kind, id string) string {
		if h.ID != "" {
			id = RemoteHostKey(h.ID, id)
		}
		return kind + ":" + id
	}
	wsIdx := sc.wsIdx
	var children map[string][]string
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		if !w.Archived {
			wsIdx[w.ID] = i
			if hasMissionsOrBots && w.ParentWorkspaceID != "" {
				if children == nil {
					children = make(map[string][]string)
				}
				children[w.ParentWorkspaceID] = append(children[w.ParentWorkspaceID], w.ID)
			}
		}
	}
	hasParentSession := false
	for i := range h.Sessions {
		if !h.Sessions[i].Archived && h.Sessions[i].ParentSessionID != "" {
			hasParentSession = true
			break
		}
	}
	liveIdx := sc.liveIdx
	if hasMissionsOrBots || hasParentSession {
		for i := range h.Sessions {
			if !h.Sessions[i].Archived {
				liveIdx[h.Sessions[i].ID] = i
			}
		}
	}

	var staffByID map[string]protocol.StudioEmployee
	if len(in.Staff) > 0 && hasMissionsOrBots {
		staffByID = make(map[string]protocol.StudioEmployee, len(in.Staff))
		for _, p := range in.Staff {
			if _, ok := staffByID[p.ID]; !ok {
				staffByID[p.ID] = p
			}
		}
	}
	// Each row gets an integer slot: [0 .. nSpecial-1] for missions/bots, [nSpecial + i] for h.Workspaces[i].
	var takenSlot, seatedSlot map[string]int
	var claim func(ws string, slot int)
	var specialRows []ControlRow
	if hasMissionsOrBots {
		takenSlot = make(map[string]int)
		seatedSlot = make(map[string]int)
		claim = func(ws string, slot int) {
			if _, ok := takenSlot[ws]; ws == "" || ok {
				return
			}
			takenSlot[ws] = slot
			for _, child := range children[ws] {
				claim(child, slot)
			}
		}
		for _, it := range controlMissions(in.Missions) {
			var ws protocol.Workspace
			if wi, ok := wsIdx[it.WorkspaceID]; ok {
				ws = h.Workspaces[wi]
			}
			var lead protocol.StudioEmployee
			if id := it.StudioEmployeeID(0); id != "" {
				if emp, ok := staffByID[id]; ok {
					lead = emp
				} else {
					lead = missionLead(it, nil)
				}
			} else {
				lead = missionLead(it, nil)
			}
			row := ControlRow{Key: key("mission", it.ID), Owner: ControlMission, Mission: it, Workspace: ws, Staff: lead}
			if closed := it.Status == protocol.BotItemClosed; closed && (row.Workspace.ID == "" || takenSlot[it.WorkspaceID] > 0) {
				continue // its workspace is gone, or later work took it over
			}
			slot := len(specialRows) + 1 // 1-based in takenSlot/seatedSlot so 0 means unclaimed
			claim(it.WorkspaceID, slot)
			m := it.Studio
			seats := []string{it.SessionID, m.ActiveID}
			for _, hire := range m.Hires {
				seats = append(seats, hire.SessionID)
			}
			for _, task := range m.Tasks {
				seats = append(seats, task.SessionID)
				claim(task.WorkspaceID, slot)
			}
			for _, id := range seats {
				if _, ok := seatedSlot[id]; id != "" && !ok {
					seatedSlot[id] = slot
				}
			}
			specialRows = append(specialRows, row)
		}
		for _, b := range in.Bots {
			ai, ok := liveIdx[b.HomeSessionID]
			if !ok {
				continue
			}
			a := &h.Sessions[ai]
			if seatedSlot[a.ID] > 0 || takenSlot[a.WorkspaceID] > 0 {
				continue
			}
			var ws protocol.Workspace
			if wi, ok := wsIdx[a.WorkspaceID]; ok {
				ws = h.Workspaces[wi]
			}
			row := ControlRow{Key: key("bot", b.ID), Owner: ControlBot, Bot: b, Workspace: ws, Staff: staffByID[b.ID]}
			slot := len(specialRows) + 1
			claim(a.WorkspaceID, slot)
			seatedSlot[a.ID] = slot
			specialRows = append(specialRows, row)
		}
	}

	// Partition one pooled []int scratch buffer into topIdx, nextSession, rowHead, rowTail, ownedCounts.
	nSess := len(h.Sessions)
	nSpecial := len(specialRows)
	nSlots := nSpecial + len(h.Workspaces)
	needInts := 2*nSess + 3*nSlots
	if cap(sc.intBuf) < needInts {
		sc.intBuf = make([]int, needInts)
	} else {
		sc.intBuf = sc.intBuf[:needInts]
	}
	topIdx := sc.intBuf[0:nSess]
	nextSession := sc.intBuf[nSess : 2*nSess]
	rowHead := sc.intBuf[2*nSess : 2*nSess+nSlots]
	rowTail := sc.intBuf[2*nSess+nSlots : 2*nSess+2*nSlots]
	ownedCounts := sc.intBuf[2*nSess+2*nSlots : needInts]
	for i := range rowHead {
		rowHead[i] = -1
		rowTail[i] = -1
		ownedCounts[i] = 0
	}

	// Precompute top-level session index for each live session once, using stack-allocated cycle detection.
	for i := range h.Sessions {
		if h.Sessions[i].Archived {
			topIdx[i] = -1
			continue
		}
		if h.Sessions[i].ParentSessionID == "" {
			topIdx[i] = i
			continue
		}
		cur := i
		var visited [8]int
		visited[0] = i
		nVis := 1
		var overflow map[int]struct{}
		for {
			pid := h.Sessions[cur].ParentSessionID
			if pid == "" {
				break
			}
			pIdx, ok := liveIdx[pid]
			if !ok {
				break
			}
			seen := false
			if overflow != nil {
				_, seen = overflow[pIdx]
				if !seen {
					overflow[pIdx] = struct{}{}
				}
			} else {
				for j := 0; j < nVis; j++ {
					if visited[j] == pIdx {
						seen = true
						break
					}
				}
				if !seen {
					if nVis < len(visited) {
						visited[nVis] = pIdx
						nVis++
					} else {
						overflow = make(map[int]struct{}, 16)
						for j := 0; j < nVis; j++ {
							overflow[visited[j]] = struct{}{}
						}
						overflow[pIdx] = struct{}{}
					}
				}
			}
			if seen {
				break
			}
			cur = pIdx
		}
		topIdx[i] = cur
	}

	// Build flat integer-indexed linked list of session indices per row slot.
	for i := range h.Sessions {
		nextSession[i] = -1
		a := &h.Sessions[i]
		if a.Archived {
			continue
		}
		t := &h.Sessions[topIdx[i]]
		slot := -1
		if hasMissionsOrBots {
			if s1 := seatedSlot[a.ID]; s1 > 0 {
				slot = s1 - 1
			} else if s2 := seatedSlot[t.ID]; s2 > 0 {
				slot = s2 - 1
			} else if s3 := takenSlot[a.WorkspaceID]; s3 > 0 {
				slot = s3 - 1
			} else if s4 := takenSlot[t.WorkspaceID]; s4 > 0 {
				slot = s4 - 1
			}
		}
		if slot < 0 {
			wi, ok := wsIdx[t.WorkspaceID]
			if !ok {
				continue
			}
			slot = nSpecial + wi
		}
		if prev := rowTail[slot]; prev >= 0 {
			nextSession[prev] = i
		} else {
			rowHead[slot] = i
		}
		rowTail[slot] = i
	}

	// Build direct workspace ownership per slot in one flat string slab (avoiding 200+ 1-element slice allocs).
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		slot := nSpecial + i
		if hasMissionsOrBots {
			if s := takenSlot[w.ID]; s > 0 {
				slot = s - 1
			}
		}
		ownedCounts[slot]++
	}
	ownedSlab := make([]string, len(h.Workspaces))
	if cap(sc.owned) < nSlots {
		sc.owned = make([][]string, nSlots)
	} else {
		sc.owned = sc.owned[:nSlots]
	}
	owned := sc.owned
	off := 0
	for s, cnt := range ownedCounts {
		if cnt > 0 {
			owned[s] = ownedSlab[off : off : off+cnt]
			off += cnt
		} else {
			owned[s] = nil
		}
	}
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		slot := nSpecial + i
		if hasMissionsOrBots {
			if s := takenSlot[w.ID]; s > 0 {
				slot = s - 1
			}
		}
		owned[slot] = append(owned[slot], w.ID)
	}
	// A worktree whose sessions all answer to one elsewhere is part of that one's row.
	for slot, head := range rowHead {
		for ai := head; ai >= 0; ai = nextSession[ai] {
			wsID := h.Sessions[ai].WorkspaceID
			if hasMissionsOrBots && takenSlot[wsID] > 0 {
				continue
			}
			if wi, ok := wsIdx[wsID]; ok {
				if rowHead[nSpecial+wi] >= 0 {
					continue
				}
			}
			if !slices.Contains(owned[slot], wsID) {
				owned[slot] = append(owned[slot], wsID)
			}
		}
	}

	// Count surviving rows, total requests, and total key bytes up front so out, reqSlab, and keySlab are each allocated once.
	wsRows := 0
	totalReqs := 0
	totalKeyBytes := 0
	remotePrefixLen := 0
	if h.ID != "" {
		remotePrefixLen = len(h.ID) + 1
	}
	for slot := range specialRows {
		for ai := rowHead[slot]; ai >= 0; ai = nextSession[ai] {
			a := &h.Sessions[ai]
			for pi := range a.PendingPermissions {
				totalReqs++
				totalKeyBytes += remotePrefixLen + len("permission:") + len(a.PendingPermissions[pi].ID)
			}
			for qi := range a.PendingQuestions {
				totalReqs++
				totalKeyBytes += remotePrefixLen + len("question:") + len(a.PendingQuestions[qi].ID)
			}
		}
		if specialRows[slot].Owner == ControlMission && specialRows[slot].Mission.Status == protocol.BotItemNeedsYou && specialRows[slot].Mission.Studio.Phase == "review" {
			totalReqs++
		}
	}
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		if w.Archived || (hasMissionsOrBots && takenSlot[w.ID] > 0) || in.Completed[w.ID] {
			continue
		}
		head := rowHead[nSpecial+i]
		if head < 0 {
			continue
		}
		wsRows++
		totalKeyBytes += len("workspace:") + remotePrefixLen + len(w.ID)
		for ai := head; ai >= 0; ai = nextSession[ai] {
			a := &h.Sessions[ai]
			for pi := range a.PendingPermissions {
				totalReqs++
				totalKeyBytes += remotePrefixLen + len("permission:") + len(a.PendingPermissions[pi].ID)
			}
			for qi := range a.PendingQuestions {
				totalReqs++
				totalKeyBytes += remotePrefixLen + len("question:") + len(a.PendingQuestions[qi].ID)
			}
		}
	}

	// Build all workspace row keys and request keys into one flat string slab.
	var keyB strings.Builder
	if totalKeyBytes > 0 {
		keyB.Grow(totalKeyBytes)
	}
	keySpans := sc.keySpans[:0]
	addKey := func(kind, id string) {
		start := keyB.Len()
		if h.ID != "" {
			if kind == "workspace" {
				keyB.WriteString("workspace:")
				keyB.WriteString(h.ID)
				keyB.WriteByte(':')
				keyB.WriteString(id)
			} else {
				keyB.WriteString(h.ID)
				keyB.WriteByte(':')
				keyB.WriteString(kind)
				keyB.WriteByte(':')
				keyB.WriteString(id)
			}
		} else {
			keyB.WriteString(kind)
			keyB.WriteByte(':')
			keyB.WriteString(id)
		}
		keySpans = append(keySpans, start, keyB.Len())
	}
	for slot := range specialRows {
		for ai := rowHead[slot]; ai >= 0; ai = nextSession[ai] {
			a := &h.Sessions[ai]
			for pi := range a.PendingPermissions {
				addKey("permission", a.PendingPermissions[pi].ID)
			}
			for qi := range a.PendingQuestions {
				addKey("question", a.PendingQuestions[qi].ID)
			}
		}
	}
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		if w.Archived || (hasMissionsOrBots && takenSlot[w.ID] > 0) || in.Completed[w.ID] {
			continue
		}
		head := rowHead[nSpecial+i]
		if head < 0 {
			continue
		}
		addKey("workspace", w.ID)
		for ai := head; ai >= 0; ai = nextSession[ai] {
			a := &h.Sessions[ai]
			for pi := range a.PendingPermissions {
				addKey("permission", a.PendingPermissions[pi].ID)
			}
			for qi := range a.PendingQuestions {
				addKey("question", a.PendingQuestions[qi].ID)
			}
		}
	}
	sc.keySpans = keySpans
	keySlab := keyB.String()
	spanPos := 0
	nextKey := func() string {
		s := keySlab[keySpans[spanPos]:keySpans[spanPos+1]]
		spanPos += 2
		return s
	}

	var reqSlab []ControlRequest
	if totalReqs > 0 {
		reqSlab = make([]ControlRequest, 0, totalReqs)
	}
	out := make([]ControlRow, 0, nSpecial+wsRows)
	offline := h.Status == RemoteOffline
	for slot := range specialRows {
		out = out[:len(out)+1]
		r := &out[len(out)-1]
		*r = specialRows[slot]
		r.workspaces = owned[slot]
		r.HostID, r.Offline = h.ID, offline
		var ok bool
		reqSlab, ok = r.settleIndexed(in, h, rowHead[slot], nextSession, topIdx, reqSlab, nextKey)
		if !ok {
			out = out[:len(out)-1]
		}
	}
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		if w.Archived || (hasMissionsOrBots && takenSlot[w.ID] > 0) || in.Completed[w.ID] {
			continue
		}
		slot := nSpecial + i
		head := rowHead[slot]
		if head < 0 {
			continue
		}
		out = out[:len(out)+1]
		r := &out[len(out)-1]
		*r = ControlRow{
			Key:        nextKey(),
			Workspace:  *w,
			HostID:     h.ID,
			Offline:    offline,
			workspaces: owned[slot],
		}
		var ok bool
		reqSlab, ok = r.settleIndexed(in, h, head, nextSession, topIdx, reqSlab, nextKey)
		if !ok {
			out = out[:len(out)-1]
		}
	}
	return out
}

// settleIndexed works out what row r is doing from its sessions (linked via head/nextSession) and its mission, and reports whether it belongs in the list.
func (r *ControlRow) settleIndexed(in ControlInput, h RemoteHost, head int, nextSession, topIdx []int, reqSlab []ControlRequest, nextKey func() string) ([]ControlRequest, bool) {
	open := r.Owner == ControlMission && r.Mission.Status != protocol.BotItemClosed
	if !open && in.Completed[r.Workspace.ID] {
		// Advance nextKey past any requests belonging to skipped special rows so slab offsets stay aligned.
		for ai := head; ai >= 0; ai = nextSession[ai] {
			a := &h.Sessions[ai]
			for range a.PendingPermissions {
				nextKey()
			}
			for range a.PendingQuestions {
				nextKey()
			}
		}
		return reqSlab, false
	}
	r.Kind = AttentionIdle
	if r.Owner == ControlMission {
		r.At = in.Clock.mission(r.Mission)
	}
	carrierIdx := -1
	activeIdx := -1
	activeID := ""
	if open {
		activeID = r.Mission.Studio.ActiveID
	}
	reqStart := len(reqSlab)
	for ai := head; ai >= 0; ai = nextSession[ai] {
		a := &h.Sessions[ai]
		if activeID != "" && activeIdx < 0 && a.ID == activeID {
			activeIdx = ai
		}
		at := in.Clock.sessionPtr(h.ID, a)
		k := sessionAttentionPtr(a)
		if r.Owner == ControlMission && k > AttentionQuestion {
			// The mission says how its own work goes. Once it is closed its sessions count again, from what they do after that.
			if open || !at.After(r.Mission.UpdatedAt) {
				k = AttentionIdle
			}
		}
		if topIdx[ai] == ai || k <= AttentionQuestion {
			if at.After(r.At) {
				r.At = at
			}
		}
		if k < r.Kind || carrierIdx < 0 || (k == r.Kind && a.UpdatedAt.After(h.Sessions[carrierIdx].UpdatedAt)) {
			r.Kind, carrierIdx = k, ai
		}
		r.Queued += len(a.QueuedMessages)
		for i := range a.PendingPermissions {
			p := &a.PendingPermissions[i]
			rk := nextKey()
			reqSlab = append(reqSlab, ControlRequest{
				Key:   rk,
				Row:   r.Key,
				Kind:  ControlPermission,
				Since: p.CreatedAt,
				Card: SlotCard{
					Origin:     in.Origin,
					HostID:     h.ID,
					ServerID:   h.ServerID,
					Key:        rk,
					Kind:       SlotPermission,
					Session:    *a,
					Permission: *p,
					Since:      p.CreatedAt,
				},
			})
		}
		for i := range a.PendingQuestions {
			q := &a.PendingQuestions[i]
			kind := ControlQuestion
			if q.Kind == QuestionKindPlan {
				kind = ControlPlan
			}
			rk := nextKey()
			reqSlab = append(reqSlab, ControlRequest{
				Key:   rk,
				Row:   r.Key,
				Kind:  kind,
				Since: q.CreatedAt,
				Card: SlotCard{
					Origin:   in.Origin,
					HostID:   h.ID,
					ServerID: h.ServerID,
					Key:      rk,
					Kind:     SlotQuestion,
					Session:  *a,
					Question: *q,
					Since:    q.CreatedAt,
				},
			})
		}
	}
	if carrierIdx >= 0 {
		r.Session = h.Sessions[topIdx[carrierIdx]]
	}
	if open && !r.Waits() && activeIdx >= 0 {
		// The seat whose turn it is speaks for the mission.
		r.Session = h.Sessions[activeIdx]
	}
	if open && !r.Waits() {
		phase := r.Mission.Studio.Phase
		switch {
		case phase == "stopped" || phase == "queue-error":
			r.Kind = AttentionFailed
		case r.Mission.Status == protocol.BotItemNeedsYou:
			r.Kind = AttentionPermission
			if phase == "review" {
				reqSlab = append(reqSlab, ControlRequest{Key: "mission:" + r.Mission.ID, Row: r.Key, Kind: ControlAccept, Mission: r.Mission, Since: r.At})
			}
		case r.Mission.Status == protocol.BotItemInProgress:
			r.Kind = AttentionWorking
		}
	}
	if len(reqSlab) > reqStart {
		r.Requests = reqSlab[reqStart:len(reqSlab):len(reqSlab)]
		if len(r.Requests) > 1 {
			slices.SortStableFunc(r.Requests, func(a, b ControlRequest) int { return a.Since.Compare(b.Since) })
		}
	}
	if r.Workspace.IsSnoozed(in.Now) {
		r.Kind = AttentionSnoozed
	}
	return reqSlab, true
}

// controlMissions are the missions that own a row, the latest first: a retry stands for the attempt it replaces, and one called off stands for nothing.
func controlMissions(items []protocol.BotItem) []protocol.BotItem {
	replaced := map[string]bool{}
	for _, it := range items {
		if it.Studio != nil && it.Studio.Previous != "" && it.Studio.QueuedAt == nil {
			replaced[it.Studio.Previous] = true
		}
	}
	var out []protocol.BotItem
	for _, it := range items {
		if it.Studio == nil || it.Studio.Phase == "cancelled" || replaced[it.ID] && (it.Status == protocol.BotItemClosed || it.Studio.Phase == "stopped" || it.Studio.Phase == "returned") {
			continue
		}
		out = append(out, it)
	}
	slices.SortStableFunc(out, func(a, b protocol.BotItem) int {
		// Work that goes on keeps its workspace from what was accepted there before.
		if x, y := a.Status == protocol.BotItemClosed, b.Status == protocol.BotItemClosed; x != y {
			if x {
				return 1
			}
			return -1
		}
		return b.CreatedAt.Compare(a.CreatedAt)
	})
	return out
}

// missionLead is who leads mission it, with the look the office gives a lead it keeps no record of.
func missionLead(it protocol.BotItem, staff []protocol.StudioEmployee) protocol.StudioEmployee {
	if id := it.StudioEmployeeID(0); id != "" {
		if i := slices.IndexFunc(staff, func(p protocol.StudioEmployee) bool { return p.ID == id }); i >= 0 {
			return staff[i]
		}
	}
	m := it.Studio
	return protocol.StudioEmployee{ID: it.BotID, Name: m.Lead, Room: m.Room, Level: m.Level, Provider: m.Provider, Model: m.Model, Look: protocol.DefaultStudioLeadLook(m.Room, m.Lead)}
}

// MissionOfSession is the mission session id works on, the latest of several, and who of staff the session is there. It is false for a session of no mission.
func MissionOfSession(missions []protocol.BotItem, id string, staff []protocol.StudioEmployee) (protocol.BotItem, protocol.StudioEmployee, bool) {
	var found protocol.BotItem
	who := ""
	for _, it := range missions {
		m := it.Studio
		if m == nil || id == "" || found.ID != "" && !it.UpdatedAt.After(found.UpdatedAt) {
			continue
		}
		seat := slices.IndexFunc(m.Hires, func(h protocol.StudioHire) bool { return h.SessionID == id })
		task := slices.IndexFunc(m.Tasks, func(t protocol.StudioTask) bool { return t.SessionID == id && t.EmployeeID != "" })
		switch {
		case task >= 0:
			who = m.Tasks[task].EmployeeID
		case seat >= 0:
			who = it.StudioEmployeeID(seat + 1)
		case it.SessionID == id:
			who = it.BotID
		default:
			continue
		}
		found = it
	}
	if found.ID == "" {
		return found, protocol.StudioEmployee{}, false
	}
	if i := slices.IndexFunc(staff, func(p protocol.StudioEmployee) bool { return p.ID == who }); i >= 0 {
		return found, staff[i], true
	}
	if who == found.BotID {
		return found, missionLead(found, staff), true
	}
	return found, protocol.StudioEmployee{}, false
}

// ControlFilter is a chip over the list.
type ControlFilter string

const (
	ControlAll     ControlFilter = ""
	ControlWaiting ControlFilter = "waiting"
	ControlRunning ControlFilter = "running"
	ControlNew     ControlFilter = "new"
	ControlFailed  ControlFilter = "failed"
	ControlSnoozed ControlFilter = "snoozed"
)

// ControlFilters lists the chips in the order they show.
var ControlFilters = []ControlFilter{ControlAll, ControlWaiting, ControlRunning, ControlNew, ControlFailed, ControlSnoozed}

// In reports whether row r shows under filter f. A snoozed row shows only under its own.
func (r ControlRow) In(f ControlFilter) bool {
	switch r.Kind {
	case AttentionPermission, AttentionQuestion:
		return f == ControlAll || f == ControlWaiting
	case AttentionWorking:
		return f == ControlAll || f == ControlRunning
	case AttentionReady:
		return f == ControlAll || f == ControlNew
	case AttentionFailed, AttentionUsageLimited:
		return f == ControlAll || f == ControlFailed
	case AttentionSnoozed:
		return f == ControlSnoozed
	}
	return f == ControlAll
}

// CountControl is how many rows show under each filter.
func CountControl(rows []ControlRow) map[ControlFilter]int {
	var all, waiting, running, ready, failed, snoozed int
	for i := range rows {
		switch rows[i].Kind {
		case AttentionPermission, AttentionQuestion:
			all++
			waiting++
		case AttentionWorking:
			all++
			running++
		case AttentionReady:
			all++
			ready++
		case AttentionFailed, AttentionUsageLimited:
			all++
			failed++
		case AttentionSnoozed:
			snoozed++
		default:
			all++
		}
	}
	out := make(map[ControlFilter]int, len(ControlFilters))
	if all > 0 {
		out[ControlAll] = all
	}
	if waiting > 0 {
		out[ControlWaiting] = waiting
	}
	if running > 0 {
		out[ControlRunning] = running
	}
	if ready > 0 {
		out[ControlNew] = ready
	}
	if failed > 0 {
		out[ControlFailed] = failed
	}
	if snoozed > 0 {
		out[ControlSnoozed] = snoozed
	}
	return out
}

// ControlDeck is the queue of decisions: the oldest request of each row that is not snoozed and whose host answers, the oldest first. The next request of a row follows once this one is answered, so the deck is as long as the rows that wait.
func ControlDeck(rows []ControlRow) []ControlRequest {
	type deckOrderKey struct {
		rowIdx int
		sec    int64
		nsec   int32
	}
	var stackIdx [256]deckOrderKey
	indices := stackIdx[:0]
	for i := range rows {
		r := &rows[i]
		if len(r.Requests) > 0 && !r.Offline && r.Kind != AttentionSnoozed {
			since := r.Requests[0].Since
			indices = append(indices, deckOrderKey{rowIdx: i, sec: since.Unix(), nsec: int32(since.Nanosecond())})
		}
	}
	if len(indices) == 0 {
		return nil
	}
	if len(indices) > 1 {
		slices.SortStableFunc(indices, func(a, b deckOrderKey) int {
			if a.sec != b.sec {
				if a.sec < b.sec {
					return -1
				}
				return 1
			}
			if a.nsec != b.nsec {
				if a.nsec < b.nsec {
					return -1
				}
				return 1
			}
			return cmp.Compare(rows[a.rowIdx].Requests[0].Key, rows[b.rowIdx].Requests[0].Key)
		})
	}
	out := make([]ControlRequest, len(indices))
	for i, k := range indices {
		out[i] = rows[k.rowIdx].Requests[0]
	}
	return out
}

// ControlThreads are the rows under filter f as they show below deck: those that wait without a card there first, the longest waiting first, then the pinned ones, then the others, each by their last turn event. A row whose request is a card is not repeated.
func ControlThreads(rows []ControlRow, f ControlFilter, deck []ControlRequest) []ControlRow {
	var carded map[string]struct{}
	if len(deck) > 0 {
		carded = controlCardedPool.Get().(map[string]struct{})
		defer func() {
			clear(carded)
			controlCardedPool.Put(carded)
		}()
		for i := range deck {
			carded[deck[i].Row] = struct{}{}
		}
	}
	// Partition directly into the 3 rank buckets (0=waiting, 1=pinned, 2=other) without sorting ~1.8 KB structs across buckets.
	var n0, n1, n2 int
	for i := range rows {
		r := &rows[i]
		if !r.In(f) {
			continue
		}
		if _, ok := carded[r.Key]; ok {
			continue
		}
		switch {
		case r.Waits():
			n0++
		case r.Workspace.Pinned:
			n1++
		default:
			n2++
		}
	}
	total := n0 + n1 + n2
	if total == 0 {
		return nil
	}
	out := make([]ControlRow, total)
	p0, p1, p2 := 0, n0, n0+n1
	for i := range rows {
		r := &rows[i]
		if !r.In(f) {
			continue
		}
		if _, ok := carded[r.Key]; ok {
			continue
		}
		switch {
		case r.Waits():
			out[p0] = *r
			p0++
		case r.Workspace.Pinned:
			out[p1] = *r
			p1++
		default:
			out[p2] = *r
			p2++
		}
	}
	if n0 > 1 {
		slices.SortStableFunc(out[:n0], func(a, b ControlRow) int {
			return a.At.Compare(b.At)
		})
	}
	return out
}

// HoldControl keeps next in the order prev had while the list is scrolled or touched: rows that left go, and new ones wait at the end.
func HoldControl(prev, next []ControlRow) []ControlRow {
	if len(next) <= 1 || len(prev) == 0 {
		return slices.Clone(next)
	}
	at := make(map[string]int, len(prev))
	for i := range prev {
		at[prev[i].Key] = i
	}
	type rankEntry struct {
		idx  int
		rank int
	}
	var stackBuf [256]rankEntry
	var order []rankEntry
	if len(next) <= len(stackBuf) {
		order = stackBuf[:len(next)]
	} else {
		order = make([]rankEntry, len(next))
	}
	fallback := len(prev)
	for i := range next {
		rank, ok := at[next[i].Key]
		if !ok {
			rank = fallback
		}
		order[i] = rankEntry{idx: i, rank: rank}
	}
	slices.SortStableFunc(order, func(a, b rankEntry) int { return cmp.Compare(a.rank, b.rank) })
	out := make([]ControlRow, len(next))
	for i, e := range order {
		out[i] = next[e.idx]
	}
	return out
}
