package state

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SlotCardKind is what an attention slot card waits on. Kinds order by urgency, as AttentionKind does: permissions, then questions and plans, then the stops that need the user to continue, then the offers.
type SlotCardKind int

const (
	// SlotPermission is a permission request.
	SlotPermission SlotCardKind = iota
	// SlotQuestion is a question form or a plan waiting for approval.
	SlotQuestion
	// SlotTurnLimit is a turn limit, cost cap or budget that stopped the session's turn or holds its next one.
	SlotTurnLimit
	// SlotGitRecovery is the workspace's failed commit hook, rejected push or conflicted merge, rebase or cherry-pick a session can fix.
	SlotGitRecovery
	// SlotUsageLimit is a turn the account's usage limit stopped.
	SlotUsageLimit
	// SlotCompactHandoff is the fresh-start offer for a session whose provider cannot compact.
	SlotCompactHandoff
	// SlotMoveProposal is a session's request to move to another host.
	SlotMoveProposal
	// SlotMoved is the selected session, moved to another host and read-only here.
	SlotMoved
	// SlotRuleProposal is a rule for the project's later sessions that a session offers, once it is at rest.
	SlotRuleProposal
)

// SlotCard is one card of the attention slot: what waits, the session that waits (the zero session for the workspace's git recovery), and since when.
type SlotCard struct {
	Origin, HostID, ServerID string
	// Key identifies the card while it waits.
	Key        string
	Kind       SlotCardKind
	Session    protocol.SessionSnapshot
	Permission protocol.SessionPermissionRequest
	Question   protocol.SessionQuestionRequest
	Since      time.Time
}

// AttentionSlotState is the attention slot above the composer: every wait on the user in the selected workspace, its sessions' child sessions and side chats included, one card at a time, and once the last is handled the next workspace that needs the user.
type AttentionSlotState struct {
	app *AppState
	// Cards are the selected workspace's waits, most urgent first, the longest waiting first within a kind. A card's request does not change while it waits; its views read the session's other state live.
	Cards *core.Memo[[]SlotCard]
	// current is the key of the card on show; while no card has it the first shows.
	current *core.Signal[string]
	// Next is the workspace the slot offers once it has emptied ("" for none), for nextDuration or until the user types.
	Next *core.Signal[string]
	// Open is whether the slot shows: while it has cards or offers Next. It changes in the same step as Next, so the slot that hands its last card over to the offer stays put and keeps the keyboard focus.
	Open *core.Signal[bool]
	// stopNext stops the timer that ends the offer.
	stopNext func() bool
}

// nextDuration is how long the emptied slot offers the next workspace.
const nextDuration = 3 * time.Second

func newAttentionSlotState(cx *core.Scope, s *AppState) *AttentionSlotState {
	sl := &AttentionSlotState{app: s, current: core.NewSignal(cx, ""), Next: core.NewSignal(cx, ""), Open: core.NewSignal(cx, false)}
	type sessionStamp struct {
		id       string
		epoch    int
		sequence int64
		title    string
		perms    int
		quests   int
		status   protocol.SessionStatus
	}
	var (
		hasPrev       bool
		prevWSID      string
		prevSelID     string
		prevHost      string
		prevHand      string
		prevFail      *GitFailure
		prevSessPtr   uintptr
		prevSessLen   int
		prevUpsertSeq uint64
		prevIndices   []int
		prevStamps    []sessionStamp
		prevCards     []SlotCard
	)
	sl.Cards = core.NewMemoFunc(cx, func() []SlotCard {
		var failure *GitFailure
		if s.GitRecovery != nil {
			failure = s.GitRecovery.Active()
		}
		wsID := s.SelectedWorkspaceID.Get()
		selectedID := s.SelectedSessionID.Get()
		sessions := s.Sessions.Get()
		handoff := s.Compaction.HandoffOffer.Get()
		host := s.ActiveHostID.Get()

		sPtr := sliceDataPtr(sessions)
		delta := &s.lastSessionUpsert
		// O(1) fast path when a single session upserts in place outside the selected workspace's scope.
		if hasPrev &&
			wsID == prevWSID && selectedID == prevSelID && host == prevHost && handoff == prevHand && failure == prevFail &&
			delta.seq == prevUpsertSeq+1 &&
			sPtr == prevSessPtr && len(sessions) == prevSessLen &&
			sPtr == delta.listPtr && len(sessions) == delta.listLen &&
			delta.prevWSID != wsID && delta.newWSID != wsID && delta.prevParentID == delta.newParentID &&
			!slices.Contains(prevIndices, delta.idx) {
			prevUpsertSeq = delta.seq
			return prevCards
		}

		var idxBuf [16]int
		var indices []int
		if wsID != "" && len(sessions) > 0 {
			if s.sessionTree != nil {
				indices = s.sessionTree.Get().scopeIndices(wsID, idxBuf[:0])
			} else {
				indices = collectSlotIndices(wsID, sessions, idxBuf[:0])
			}
		}
		if hasPrev && wsID == prevWSID && selectedID == prevSelID && host == prevHost && handoff == prevHand && failure == prevFail && len(indices) == len(prevStamps) {
			same := true
			for i, ai := range indices {
				a := &sessions[ai]
				st := &prevStamps[i]
				if a.ID != st.id || a.Epoch != st.epoch || a.Sequence != st.sequence || a.Title != st.title ||
					len(a.PendingPermissions) != st.perms || len(a.PendingQuestions) != st.quests || a.Status != st.status {
					same = false
					break
				}
			}
			if same {
				prevSessPtr = sPtr
				prevSessLen = len(sessions)
				prevUpsertSeq = delta.seq
				return prevCards
			}
		}

		cards := slotCardsFromIndices(wsID, selectedID, sessions, indices, failure, handoff)
		for i := range cards {
			cards[i].Origin = host
		}
		hasPrev = true
		prevWSID, prevSelID, prevHost, prevHand, prevFail = wsID, selectedID, host, handoff, failure
		prevSessPtr, prevSessLen, prevUpsertSeq = sPtr, len(sessions), delta.seq
		if cap(prevIndices) < len(indices) {
			prevIndices = make([]int, len(indices))
		} else {
			prevIndices = prevIndices[:len(indices)]
		}
		copy(prevIndices, indices)
		if cap(prevStamps) < len(indices) {
			prevStamps = make([]sessionStamp, len(indices))
		} else {
			prevStamps = prevStamps[:len(indices)]
		}
		for i, ai := range indices {
			a := &sessions[ai]
			prevStamps[i] = sessionStamp{
				id:       a.ID,
				epoch:    a.Epoch,
				sequence: a.Sequence,
				title:    a.Title,
				perms:    len(a.PendingPermissions),
				quests:   len(a.PendingQuestions),
				status:   a.Status,
			}
		}
		prevCards = cards
		return cards
	}, func(a, b []SlotCard) bool {
		if len(a) != len(b) {
			return false
		}
		if len(a) == 0 || unsafe.SliceData(a) == unsafe.SliceData(b) {
			return true
		}
		return slices.EqualFunc(a, b, func(x, y SlotCard) bool {
			return x.Origin == y.Origin && x.Session.ID == y.Session.ID && x.Session.Epoch == y.Session.Epoch && x.Key == y.Key && x.Session.Title == y.Session.Title
		})
	})
	// The slot offers the next workspace when its last card goes, and stops offering it when another workspace opens or a card arrives.
	prevWS, prevCount := "", 0
	cx.Effect(func() {
		ws, n := s.SelectedWorkspaceID.Get(), len(sl.Cards.Get())
		cx.Untrack(func() {
			switch {
			case ws != prevWS || n > 0:
				sl.clearNext()
			case prevCount > 0:
				sl.offerNext(ws)
			}
			sl.updateOpen()
			prevWS, prevCount = ws, n
		})
	})
	// Typing in the composer ends the offer.
	cx.Effect(func() {
		if s.ComposerDraft.Get() != "" {
			cx.Untrack(sl.clearNext)
		}
	})
	return sl
}

func collectSlotIndices(wsID string, sessions []protocol.SessionSnapshot, buf []int) []int {
	if wsID == "" {
		return buf[:0]
	}
	direct := buf[:0]
	hasParents := false
	for i := range sessions {
		if sessions[i].WorkspaceID == wsID {
			direct = append(direct, i)
		}
		if sessions[i].ParentSessionID != "" {
			hasParents = true
		}
	}
	indices := direct
	if hasParents && len(direct) > 0 {
		var inScopeArr [16]string
		inScopeIDs := inScopeArr[:0]
		for _, idx := range direct {
			inScopeIDs = append(inScopeIDs, sessions[idx].ID)
		}
		var inScopeSet map[string]struct{}
		containsID := func(id string) bool {
			if inScopeSet != nil {
				_, ok := inScopeSet[id]
				return ok
			}
			for _, s := range inScopeIDs {
				if s == id {
					return true
				}
			}
			return false
		}
		addID := func(id string) {
			if inScopeSet != nil {
				inScopeSet[id] = struct{}{}
				return
			}
			inScopeIDs = append(inScopeIDs, id)
			if len(inScopeIDs) > 12 {
				inScopeSet = make(map[string]struct{}, len(inScopeIDs)*2)
				for _, s := range inScopeIDs {
					inScopeSet[s] = struct{}{}
				}
			}
		}
		directLen := len(direct)
		for grew := true; grew; {
			grew = false
			for i := range sessions {
				p := sessions[i].ParentSessionID
				if p == "" || !containsID(p) || containsID(sessions[i].ID) {
					continue
				}
				addID(sessions[i].ID)
				indices = append(indices, i)
				grew = true
			}
		}
		if len(indices) > directLen {
			slices.Sort(indices)
		}
	}
	return indices
}

// slotCards lists the waits of workspace wsID, most urgent first: its live sessions' permissions, questions, turn limit stops, usage limits, move proposals and the compact handoff offer to session handoff, the selected session's move away, and the checkout's git failure. Its sessions' child sessions and side chats count as its own, at any depth, even those a session placed in another workspace, so the parent unblocks its delegated tree without opening each child.
func slotCards(wsID, selectedID string, sessions []protocol.SessionSnapshot, failure *GitFailure, handoff string) []SlotCard {
	if wsID == "" {
		return nil
	}
	var buf [16]int
	indices := collectSlotIndices(wsID, sessions, buf[:0])
	return slotCardsFromIndices(wsID, selectedID, sessions, indices, failure, handoff)
}

func slotCardsFromIndices(wsID, selectedID string, sessions []protocol.SessionSnapshot, indices []int, failure *GitFailure, handoff string) []SlotCard {
	nCards := 0
	for _, idx := range indices {
		a := &sessions[idx]
		if a.Archived {
			continue
		}
		nCards += len(a.PendingPermissions) + len(a.PendingQuestions)
		if a.Limits != nil && a.Limits.Stop != nil && a.Limits.Stop.StopID != "" {
			nCards++
		}
		if a.UsageLimit != nil && a.Status == protocol.SessionStatusError {
			nCards++
		}
		if a.ID == handoff {
			nCards++
		}
		_, _, _, moved := protocol.SessionMovedTo(*a)
		if (moved && a.ID == selectedID) || (!moved && a.MoveProposal != nil) {
			nCards++
		}
		if len(a.RuleProposals) > 0 && a.ActiveTurnID == "" {
			nCards++
		}
	}
	if failure != nil && failure.WorkspaceID == wsID {
		nCards++
	}
	if nCards == 0 {
		return nil
	}
	out := make([]SlotCard, 0, nCards)
	for _, idx := range indices {
		a := &sessions[idx]
		if a.Archived {
			continue
		}
		for _, p := range a.PendingPermissions {
			out = append(out, SlotCard{Key: "permission:" + p.ID, Kind: SlotPermission, Session: *a, Permission: p, Since: p.CreatedAt})
		}
		for _, q := range a.PendingQuestions {
			out = append(out, SlotCard{Key: "question:" + q.ID, Kind: SlotQuestion, Session: *a, Question: q, Since: q.CreatedAt})
		}
		if a.Limits != nil && a.Limits.Stop != nil && a.Limits.Stop.StopID != "" {
			out = append(out, SlotCard{Key: "limit:" + a.Limits.Stop.StopID, Kind: SlotTurnLimit, Session: *a, Since: a.UpdatedAt})
		}
		if a.UsageLimit != nil && a.Status == protocol.SessionStatusError {
			out = append(out, SlotCard{Key: "usage:" + a.ID, Kind: SlotUsageLimit, Session: *a, Since: a.UpdatedAt})
		}
		if a.ID == handoff {
			out = append(out, SlotCard{Key: "handoff:" + a.ID, Kind: SlotCompactHandoff, Session: *a, Since: a.UpdatedAt})
		}
		_, _, _, moved := protocol.SessionMovedTo(*a)
		switch {
		case moved && a.ID == selectedID:
			out = append(out, SlotCard{Key: "moved:" + a.ID, Kind: SlotMoved, Session: *a, Since: a.UpdatedAt})
		case !moved && a.MoveProposal != nil:
			out = append(out, SlotCard{Key: "move:" + a.ID, Kind: SlotMoveProposal, Session: *a, Since: a.UpdatedAt})
		}
		// One at a time, and not while the session works: nothing waits for the answer.
		if len(a.RuleProposals) > 0 && a.ActiveTurnID == "" {
			out = append(out, SlotCard{Key: "rule:" + a.RuleProposals[0].ID, Kind: SlotRuleProposal, Session: *a, Since: a.RuleProposals[0].CreatedAt})
		}
	}
	if failure != nil && failure.WorkspaceID == wsID {
		out = append(out, SlotCard{Key: "git:" + string(failure.Kind) + ":" + string(failure.Operation), Kind: SlotGitRecovery})
	}
	if len(out) > 1 {
		slices.SortStableFunc(out, func(a, b SlotCard) int {
			if a.Kind != b.Kind {
				return cmp.Compare(a.Kind, b.Kind)
			}
			return a.Since.Compare(b.Since)
		})
	}
	return out
}

type decisionCardRef struct {
	sessionIdx int
	itemIdx    int
	kind       SlotCardKind
	since      time.Time
}

// collectHomeRowDecisionRefs resolves a HomeNeedsYou workspace's primary decision card and deduped sub-row decision cards as lightweight descriptors (zero SlotCard or string allocations).
func collectHomeRowDecisionRefs(wsID string, ix *sessionTreeIndex, subRefs []decisionCardRef, scopeBuf []int, refsBuf []decisionCardRef) (hasCard bool, primary decisionCardRef, nextSubRefs []decisionCardRef, nextScopeBuf []int, nextRefsBuf []decisionCardRef) {
	indices := ix.scopeIndices(wsID, scopeBuf)
	if len(indices) == 0 {
		return false, decisionCardRef{}, subRefs, indices, refsBuf
	}
	total := 0
	var single decisionCardRef
	for _, idx := range indices {
		a := &ix.sessions[idx]
		if a.Archived {
			continue
		}
		if n := len(a.PendingPermissions); n > 0 {
			if total == 0 {
				single = decisionCardRef{sessionIdx: idx, itemIdx: 0, kind: SlotPermission, since: a.PendingPermissions[0].CreatedAt}
			}
			total += n
		}
		if n := len(a.PendingQuestions); n > 0 {
			if total == 0 {
				single = decisionCardRef{sessionIdx: idx, itemIdx: 0, kind: SlotQuestion, since: a.PendingQuestions[0].CreatedAt}
			}
			total += n
		}
	}
	if total == 0 {
		return false, decisionCardRef{}, subRefs, indices, refsBuf
	}
	if total == 1 {
		return true, single, subRefs, indices, refsBuf
	}
	refs := refsBuf[:0]
	for _, idx := range indices {
		a := &ix.sessions[idx]
		if a.Archived {
			continue
		}
		for pi := range a.PendingPermissions {
			refs = append(refs, decisionCardRef{sessionIdx: idx, itemIdx: pi, kind: SlotPermission, since: a.PendingPermissions[pi].CreatedAt})
		}
		for qi := range a.PendingQuestions {
			refs = append(refs, decisionCardRef{sessionIdx: idx, itemIdx: qi, kind: SlotQuestion, since: a.PendingQuestions[qi].CreatedAt})
		}
	}
	slices.SortStableFunc(refs, func(a, b decisionCardRef) int {
		if a.kind != b.kind {
			return cmp.Compare(a.kind, b.kind)
		}
		return a.since.Compare(b.since)
	})
	primary = refs[0]
	var seenArr [4]string
	seenArr[0] = ix.sessions[primary.sessionIdx].ID
	nSeen := 1
	var seenMap map[string]struct{}
	for _, r := range refs[1:] {
		aid := ix.sessions[r.sessionIdx].ID
		dup := false
		if seenMap != nil {
			_, dup = seenMap[aid]
			if !dup {
				seenMap[aid] = struct{}{}
			}
		} else {
			for j := 0; j < nSeen; j++ {
				if seenArr[j] == aid {
					dup = true
					break
				}
			}
			if !dup {
				if nSeen < len(seenArr) {
					seenArr[nSeen] = aid
					nSeen++
				} else {
					seenMap = make(map[string]struct{}, 8)
					for j := 0; j < nSeen; j++ {
						seenMap[seenArr[j]] = struct{}{}
					}
					seenMap[aid] = struct{}{}
				}
			}
		}
		if !dup {
			subRefs = append(subRefs, r)
		}
	}
	return true, primary, subRefs, indices, refs
}

// Current returns the card on show and its index, or false when the slot is empty (tracked).
func (sl *AttentionSlotState) Current() (SlotCard, int, bool) {
	cards := sl.Cards.Get()
	if len(cards) == 0 {
		return SlotCard{}, 0, false
	}
	key := sl.current.Get()
	for i, c := range cards {
		if c.Key == key {
			return c, i, true
		}
	}
	return cards[0], 0, true
}

// currentUntracked is Current, untracked.
func (sl *AttentionSlotState) currentUntracked() (c SlotCard, i int, ok bool) {
	sl.app.Scope.Untrack(func() { c, i, ok = sl.Current() })
	return c, i, ok
}

// Step shows the card delta places away, wrapping around, and reports whether there was another card to show.
func (sl *AttentionSlotState) Step(delta int) bool {
	cards := sl.Cards.GetUntracked()
	if len(cards) < 2 {
		return false
	}
	_, i, _ := sl.currentUntracked()
	i = ((i+delta)%len(cards) + len(cards)) % len(cards)
	sl.current.Set(cards[i].Key)
	return true
}

// Show shows the card with key.
func (sl *AttentionSlotState) Show(key string) { sl.current.Set(key) }

// Approve allows the permission on show, for the rest of the session when always, or sends the question's answer or approves the plan. It reports whether the card took it.
func (sl *AttentionSlotState) Approve(always bool) bool {
	c, _, ok := sl.currentUntracked()
	return ok && sl.app.ApproveCard(c, always)
}

// Deny denies the permission on show or sends the plan back for revision; a question form has no refusal of its own. It reports whether the card took it.
func (sl *AttentionSlotState) Deny() bool {
	c, _, ok := sl.currentUntracked()
	return ok && sl.app.DenyCard(c)
}

// Option picks option n (from 1) of the question on show (AppState.PickQuestionDigit). It reports whether the card had that option.
func (sl *AttentionSlotState) Option(n int) bool {
	c, _, ok := sl.currentUntracked()
	return ok && sl.app.PickCardOption(c, n)
}

// Primary is Enter in the slot: it approves the card on show, or opens the next workspace the emptied slot offers.
func (sl *AttentionSlotState) Primary() bool {
	if next := sl.Next.GetUntracked(); next != "" && len(sl.Cards.GetUntracked()) == 0 {
		sl.clearNext()
		sl.app.OpenAttention(next)
		return true
	}
	return sl.Approve(false)
}

// Offers reports whether the slot action id (shortcuts_attention.go) applies to what the slot shows now (tracked), so the command center lists it only then.
func (sl *AttentionSlotState) Offers(id string) bool {
	c, _, ok := sl.Current()
	switch id {
	case "attention.primary":
		return !ok && sl.Next.Get() != ""
	case "attention.next", "attention.prev":
		return len(sl.Cards.Get()) > 1
	}
	verb, isVerb := strings.CutPrefix(id, "attention.")
	return isVerb && ok && sl.app.CardOffers(c, verb)
}

// ApproveCard allows permission card c, for the rest of the session when always, or sends question card c's answer or approves its plan. It reports whether c took it. The attention slot and Home's list decide their cards through it.
func (s *AppState) ApproveCard(c SlotCard, always bool) bool {
	switch {
	case c.Kind == SlotPermission:
		if always {
			return s.AlwaysAllowCard(c)
		}
		return s.DecidePermission(c, protocol.PermissionAllowOnce, "")
	case c.Kind == SlotQuestion && !always:
		return s.answerCard(c, true)
	}
	return false
}

// DenyCard denies permission card c or sends plan card c back for revision; a question form has no refusal of its own. It reports whether c took it.
func (s *AppState) DenyCard(c SlotCard) bool {
	switch {
	case c.Kind == SlotPermission:
		return s.DecidePermission(c, protocol.PermissionDeny, "")
	case c.Kind == SlotQuestion && c.Question.Kind == QuestionKindPlan:
		return s.answerCard(c, false)
	}
	return false
}

// PickCardOption picks option n (from 1) of question card c (PickQuestionDigit). It reports whether c had that option.
func (s *AppState) PickCardOption(c SlotCard, n int) bool {
	if _, ok := s.decisionTarget(c); !ok || c.Kind != SlotQuestion {
		return false
	}
	q := c.DraftQuestion()
	i := s.QuestionAnswerOf(q).Active
	if q.Kind == QuestionKindPlan || i < 0 || i >= len(q.Questions) || n < 1 || n > len(q.Questions[i].Options) {
		return false
	}
	item := q.Questions[i]
	s.PickQuestionOption(q, i, item.Options[n-1].Label)
	if !item.MultiSelect && i == len(q.Questions)-1 {
		return s.answerCard(c, true)
	}
	return true
}

// CardOffers reports whether verb applies to card c (tracked): "approve", "approve_always", "deny" or "option.N" with N from 1 to 9.
func (s *AppState) CardOffers(c SlotCard, verb string) bool {
	switch verb {
	case "approve":
		return c.Kind == SlotPermission || c.Kind == SlotQuestion
	case "approve_always":
		return c.Kind == SlotPermission
	case "deny":
		return c.Kind == SlotPermission || (c.Kind == SlotQuestion && c.Question.Kind == QuestionKindPlan)
	}
	n, isOption := strings.CutPrefix(verb, "option.")
	if !isOption || c.Kind != SlotQuestion || c.Question.Kind == QuestionKindPlan {
		return false
	}
	i := s.QuestionAnswerOf(c.DraftQuestion()).Active
	return i < len(c.Question.Questions) && len(n) == 1 && n[0] >= '1' && int(n[0]-'0') <= len(c.Question.Questions[i].Options)
}

// DeniesOnSend reports whether sending the composer's text denies the permission on show with the text as the reason (tracked).
func (sl *AttentionSlotState) DeniesOnSend() bool {
	c, _, ok := sl.Current()
	return ok && c.Kind == SlotPermission && c.HostID == "" && c.Session.ID == sl.app.SelectedSessionID.Get()
}

// DenyWithReason denies the permission on show with text as the reason and clears the composer, when a permission is on show and text is no slash command. It reports whether it did, else the composer sends text as a prompt.
func (sl *AttentionSlotState) DenyWithReason(text string) bool {
	text = strings.TrimSpace(text)
	c, _, ok := sl.currentUntracked()
	if !ok || c.Kind != SlotPermission || c.HostID != "" || c.Session.ID != sl.app.SelectedSessionID.GetUntracked() || text == "" || strings.HasPrefix(text, "/") {
		return false
	}
	// A stale decision must never fall through to sending the reason as a prompt.
	if sl.app.DecidePermission(c, protocol.PermissionDeny, text) {
		sl.app.ComposerDraft.Set("")
	}
	return true
}

// offerNext offers the workspace that needs the user most after wsID, if any, for nextDuration.
func (sl *AttentionSlotState) offerNext(wsID string) {
	s := sl.app
	next := ""
	for _, r := range RankWorkspaces(s.Workspaces.GetUntracked(), s.Sessions.GetUntracked(), time.Now()) {
		if r.Workspace.ID != wsID && r.Kind.NeedsUser() {
			next = r.Workspace.ID
			break
		}
	}
	if next == "" {
		return
	}
	sl.Next.Set(next)
	if sl.stopNext != nil {
		sl.stopNext()
	}
	// The app's clock times the offer, which the scope's timers stop with it.
	sl.stopNext = s.Scope.AfterFunc(nextDuration, func() {
		if sl.Next.GetUntracked() == next {
			sl.Next.Set("")
			sl.updateOpen()
		}
	})
}

func (sl *AttentionSlotState) clearNext() {
	if sl.stopNext != nil {
		sl.stopNext()
		sl.stopNext = nil
	}
	if sl.Next.GetUntracked() != "" {
		sl.Next.Set("")
	}
	sl.updateOpen()
}

// updateOpen opens the slot while it has cards or offers the next workspace.
func (sl *AttentionSlotState) updateOpen() {
	sl.Open.Set(len(sl.Cards.GetUntracked()) > 0 || sl.Next.GetUntracked() != "")
}
