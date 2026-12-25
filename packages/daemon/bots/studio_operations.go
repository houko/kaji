//go:build !js

package bots

import (
	"cmp"
	"slices"
	"strings"
	"time"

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

// excerptJoinedRunes joins non-empty parts with spaces, trims whitespace, and excerpts to limit runes without allocating the full concatenation when truncated.
func excerptJoinedRunes(limit int, a, b, c string) string {
	// Fast path: if only one part is non-empty, avoid builder completely.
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
	// Preserve exact spacing semantics of strings.TrimSpace(a + " " + b + " " + c):
	// note when a is non-empty and b is empty and c is non-empty, original produced "a  c".
	var sb strings.Builder
	est := len(a) + len(b) + len(c) + 2
	if est > limit+16 {
		est = limit + 16
	}
	sb.Grow(est)
	// Trim leading whitespace from the virtual stream and trailing whitespace via trimmed end.
	parts := [5]string{a, " ", b, " ", c}
	// Trim trailing whitespace across the parts.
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
		return ""
	}
	// Trim leading whitespace across the parts.
	startPart := 0
	for startPart <= endPart {
		trimmed := strings.TrimLeft(parts[startPart], " \t\n\r\v\f")
		parts[startPart] = trimmed
		if trimmed != "" {
			break
		}
		startPart++
	}
	remaining := limit
	for p := startPart; p <= endPart; p++ {
		s := parts[p]
		for idx := range s {
			if remaining == 0 {
				sb.WriteString(s[:idx])
				sb.WriteString("…")
				return sb.String()
			}
			remaining--
		}
		sb.WriteString(s)
	}
	return sb.String()
}

// Materialize an agenda from actual assignments. Only the first unfinished handoff can represent a project.
func studioFindings(op *protocol.StudioOperations, all []protocol.BotItem) {
	active := make(map[string]int, min(len(all), 64))
	var busy map[string]string
	var feedback map[string]bool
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
				entry := makeEntry()
				entry.Kind = "accepted"
				entry.Detail = excerptJoinedRunes(600, it.Summary, m.Minutes, m.Feedback)
				if m.Stage == protocol.StudioReleaseStage && m.Cycle != "" && m.QualityApproved() && m.Evidence.Passed() && m.Evidence.Checkpoint != "" {
					entry.Kind = "release"
				}
				if entry.Detail != "" || entry.Kind == "release" {
					if op.Knowledge == nil {
						op.Knowledge = make([]protocol.StudioFinding, 0, min(len(all), 100))
					}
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
	if len(active) > 0 && cap(op.Minutes) < len(op.Minutes)+len(active) {
		grown := make([]protocol.StudioFinding, len(op.Minutes), len(op.Minutes)+len(active))
		copy(grown, op.Minutes)
		op.Minutes = grown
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
