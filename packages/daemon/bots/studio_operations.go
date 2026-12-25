//go:build !js

package bots

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (s *Service) StudioOperations() (protocol.StudioOperations, error) {
	op, err := s.studioAccounts(time.Now())
	if err != nil {
		return op, err
	}
	all, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil {
		return op, err
	}
	op.Practice = s.deps.StudioPractice
	studioFindings(&op, all)
	return op, nil
}

func isASCIIPrefix(s string, n int) bool {
	i := 0
	for ; i+8 <= n; i += 8 {
		if (s[i] | s[i+1] | s[i+2] | s[i+3] | s[i+4] | s[i+5] | s[i+6] | s[i+7]) >= utf8.RuneSelf {
			return false
		}
	}
	for ; i < n; i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func trimLeftASCIISpace(s string) string {
	i := 0
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			i++
			continue
		}
		break
	}
	return s[i:]
}

// writeExcerptJoinedRunes appends the trimmed, rune-excerped join of (a, b, c) into sb.
// It returns true if any non-empty content was written.
func writeExcerptJoinedRunes(sb *strings.Builder, limit int, a, b, c string) bool {
	// Fast path: when a (left-trimmed) already exceeds limit pure-ASCII bytes, b and c cannot affect output.
	if len(a) > limit {
		ta := trimLeftASCIISpace(a)
		if len(ta) > limit && isASCIIPrefix(ta, limit) {
			sb.WriteString(ta[:limit])
			sb.WriteString("…")
			return true
		}
	}
	parts := [5]string{a, " ", b, " ", c}
	endPart := 4
	for endPart >= 0 {
		trimmed := strings.TrimRight(parts[endPart], " \t\n\r\v\f")
		parts[endPart] = trimmed
		if trimmed != "" {
			break
		}
		endPart--
	}
	if endPart < 0 {
		return false
	}
	startPart := 0
	for startPart <= endPart {
		trimmed := trimLeftASCIISpace(parts[startPart])
		parts[startPart] = trimmed
		if trimmed != "" {
			break
		}
		startPart++
	}
	remaining := limit
	for p := startPart; p <= endPart; p++ {
		s := parts[p]
		if len(s) == 0 {
			continue
		}
		if remaining == 0 {
			sb.WriteString("…")
			return true
		}
		// Fast ASCII path.
		checkLen := min(len(s), remaining)
		if isASCIIPrefix(s, checkLen) {
			if len(s) > remaining {
				sb.WriteString(s[:remaining])
				sb.WriteString("…")
				return true
			}
			sb.WriteString(s)
			remaining -= len(s)
			continue
		}
		for idx := range s {
			if remaining == 0 {
				sb.WriteString(s[:idx])
				sb.WriteString("…")
				return true
			}
			remaining--
		}
		sb.WriteString(s)
	}
	return true
}

// excerptJoinedRunes joins non-empty parts with spaces, trims whitespace, and excerpts to limit runes without allocating the full concatenation when truncated.
func excerptJoinedRunes(limit int, a, b, c string) string {
	ta := strings.TrimSpace(a)
	tb := strings.TrimSpace(b)
	tc := strings.TrimSpace(c)
	if tb == "" && tc == "" {
		return excerptRunes(ta, limit)
	}
	if ta == "" && tc == "" {
		return excerptRunes(tb, limit)
	}
	if ta == "" && tb == "" {
		return excerptRunes(tc, limit)
	}
	var sb strings.Builder
	est := len(a) + len(b) + len(c) + 2
	if est > limit+16 {
		est = limit + 16
	}
	sb.Grow(est)
	writeExcerptJoinedRunes(&sb, limit, a, b, c)
	return sb.String()
}

// Materialize an agenda from actual assignments. Only the first unfinished handoff can represent a project.
func studioFindings(op *protocol.StudioOperations, all []protocol.BotItem) {
	active := make(map[string]int, min(len(all), 64))
	var busy map[string]string
	var feedback map[string]bool
	var knowledgeArena strings.Builder
	var knowledgeSpans [100][2]int
	knowledgeStartIdx := len(op.Knowledge)
	knowledgeCount := 0

	for i := range all {
		it := &all[i]
		m := it.Studio
		if m == nil {
			continue
		}
		makeEntry := func() protocol.StudioFinding {
			return protocol.StudioFinding{ItemID: it.ID, Title: excerptRunes(it.Title, 150), ProjectID: m.ProjectID, Lead: m.Lead, Room: m.Room}
		}
		// Proposed external actions wait for the owner even after the stage closed.
		if len(m.Actions) > 0 && len(op.Attention) < 50 {
			var proposed []string
			for _, a := range m.Actions {
				if a.Status == actionProposed {
					proposed = append(proposed, a.Command)
				}
			}
			if len(proposed) > 0 {
				action := makeEntry()
				action.Kind, action.Detail = "action", excerptRunes(strings.Join(proposed, "\n"), 400)
				op.Attention = append(op.Attention, action)
			}
		}
		if it.Status == protocol.BotItemClosed {
			if m.Phase == "review" && len(op.Knowledge) < 100 {
				isRelease := m.Stage == protocol.StudioReleaseStage && m.Cycle != "" && m.QualityApproved() && m.Evidence.Passed() && m.Evidence.Checkpoint != ""
				if knowledgeCount == 0 && knowledgeArena.Cap() == 0 {
					knowledgeArena.Grow(min(len(all), 100) * 604)
				}
				start := knowledgeArena.Len()
				hasDetail := writeExcerptJoinedRunes(&knowledgeArena, 600, it.Summary, m.Minutes, m.Feedback)
				end := knowledgeArena.Len()
				if hasDetail || isRelease {
					entry := makeEntry()
					if isRelease {
						entry.Kind = "release"
					} else {
						entry.Kind = "accepted"
					}
					if op.Knowledge == nil {
						op.Knowledge = make([]protocol.StudioFinding, 0, min(len(all), 100))
					}
					knowledgeSpans[knowledgeCount] = [2]int{start, end}
					knowledgeCount++
					op.Knowledge = append(op.Knowledge, entry)
				}
			}
			continue
		}
		if it.Status == protocol.BotItemInProgress {
			if busy == nil {
				busy = make(map[string]string, 16)
			}
			busy[it.BotID] = it.ID
		}
		key := cmp.Or(m.Cycle, it.ID)
		if oldIdx, ok := active[key]; !ok || m.Stage < all[oldIdx].Studio.Stage {
			active[key] = i
		}
		recordFeedback := func(body string) {
			body = strings.TrimSpace(body)
			if body == "" || len(op.Attention) >= 50 {
				return
			}
			fbKey := m.ProjectID + "\n" + body
			if feedback[fbKey] {
				return
			}
			entry := makeEntry()
			entry.Kind = "feedback"
			entry.Detail = excerptRunes(body, 500)
			op.Attention = append(op.Attention, entry)
			if feedback == nil {
				feedback = make(map[string]bool, 8)
			}
			feedback[fbKey] = true
		}
		if m.Fallback != "" && len(op.Attention) < 50 {
			// A covered stage still runs, but on the manager instead of the department head.
			staffing := makeEntry()
			staffing.Kind, staffing.Detail = "staffing", excerptRunes(m.Fallback, 300)
			op.Attention = append(op.Attention, staffing)
		}
		if m.Feedback != "" {
			recordFeedback(m.Feedback)
		}
		for _, note := range it.Comments {
			if note.AuthorType == "owner" || note.AuthorType == "user" {
				recordFeedback(note.Body)
			}
		}
	}
	if knowledgeCount > 0 {
		buf := knowledgeArena.String()
		for k := 0; k < knowledgeCount; k++ {
			sp := knowledgeSpans[k]
			if sp[1] > sp[0] {
				op.Knowledge[knowledgeStartIdx+k].Detail = buf[sp[0]:sp[1]]
			}
		}
	}
	if len(active) > 0 {
		if cap(op.Minutes) < len(op.Minutes)+len(active) {
			grown := make([]protocol.StudioFinding, len(op.Minutes), len(op.Minutes)+len(active))
			copy(grown, op.Minutes)
			op.Minutes = grown
		}
		if wantAtt := len(op.Attention) + min(len(active), 16); cap(op.Attention) < wantAtt {
			grown := make([]protocol.StudioFinding, len(op.Attention), wantAtt)
			copy(grown, op.Attention)
			op.Attention = grown
		}
	}
	for _, idx := range active {
		it := &all[idx]
		m := it.Studio
		f := protocol.StudioFinding{ItemID: it.ID, Title: excerptRunes(it.Title, 150), ProjectID: m.ProjectID, Room: m.Room, Lead: m.Lead, Kind: m.Phase}
		f.Detail = excerptRunes(cmp.Or(it.WaitReason, m.DecisionReason, m.Criteria), 400)
		hasBudgetReason := func(s string) bool {
			return strings.Contains(s, "limit reached") || strings.Contains(s, "budget reached") || strings.Contains(s, "unpriced turns")
		}
		switch {
		case m.Evidence != nil && m.Evidence.Failure != "":
			f.Kind, f.Detail = "blocked", excerptRunes(m.Evidence.Failure, 400)
		case m.BudgetReached() || hasBudgetReason(it.WaitReason) || hasBudgetReason(m.DecisionReason):
			f.Kind = "budget"
		case m.Phase == "stopped" || m.Phase == "queue-error":
			f.Kind = "blocked"
		case it.Status == protocol.BotItemNeedsYou:
			f.Kind = "decision"
			if m.Strategy != nil && m.Strategy.Action == "propose" && !m.OwnerReview {
				f.Kind = "proposal"
				f.Detail = m.Strategy.Brief
			}
		case m.Phase == "queued" && busy[it.BotID] != "" && busy[it.BotID] != it.ID:
			f.Kind = "conflict"
		case it.Status == protocol.BotItemInProgress:
			f.Kind = "working"
		}
		if f.Kind == "blocked" || f.Kind == "budget" || f.Kind == "conflict" || f.Kind == "proposal" || f.Kind == "decision" {
			op.Attention = append(op.Attention, f)
		}
		op.Minutes = append(op.Minutes, f)
	}
	order := func(a, b protocol.StudioFinding) int {
		if n := cmp.Compare(studioFindingPriority(a.Kind), studioFindingPriority(b.Kind)); n != 0 {
			return n
		}
		return cmp.Compare(a.ItemID, b.ItemID)
	}
	slices.SortStableFunc(op.Minutes, order)
	slices.SortStableFunc(op.Attention, order)
}

func studioFindingPriority(kind string) int {
	switch kind {
	case "budget":
		return 0
	case "blocked":
		return 1
	case "conflict":
		return 2
	case "decision":
		return 3
	case "action":
		return 4
	case "proposal":
		return 5
	case "staffing":
		return 6
	case "feedback":
		return 7
	case "working":
		return 8
	case "queued":
		return 9
	case "held":
		return 10
	default:
		return 0
	}
}
