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

// Materialize an agenda from actual assignments. Only the first unfinished handoff can represent a project.
func studioFindings(op *protocol.StudioOperations, all []protocol.BotItem) {
	active := map[string]protocol.BotItem{}
	busy := map[string]string{}
	feedback := map[string]bool{}
	for _, it := range all {
		m := it.Studio
		if m == nil {
			continue
		}
		entry := protocol.StudioFinding{ItemID: it.ID, Title: excerptRunes(it.Title, 150), ProjectID: m.ProjectID, Lead: m.Lead, Room: m.Room}
		// Proposed external actions wait for the owner even after the stage closed.
		var proposed []string
		for _, a := range m.Actions {
			if a.Status == actionProposed {
				proposed = append(proposed, a.Command)
			}
		}
		if len(proposed) > 0 && len(op.Attention) < 50 {
			action := entry
			action.Kind, action.Detail = "action", excerptRunes(strings.Join(proposed, "\n"), 400)
			op.Attention = append(op.Attention, action)
		}
		if it.Status == protocol.BotItemClosed {
			if m.Phase == "review" && len(op.Knowledge) < 100 {
				entry.Kind = "accepted"
				entry.Detail = excerptRunes(strings.TrimSpace(it.Summary+" "+m.Minutes+" "+m.Feedback), 600)
				if m.Stage == protocol.StudioReleaseStage && m.Cycle != "" && m.QualityApproved() && m.Evidence.Passed() && m.Evidence.Checkpoint != "" {
					entry.Kind = "release"
				}
				if entry.Detail != "" || entry.Kind == "release" {
					op.Knowledge = append(op.Knowledge, entry)
				}
			}
			continue
		} else {
			if it.Status == protocol.BotItemInProgress {
				busy[it.BotID] = it.ID
			}
			key := cmp.Or(m.Cycle, it.ID)
			if old, ok := active[key]; !ok || m.Stage < old.Studio.Stage {
				active[key] = it
			}
		}
		recordFeedback := func(body string) {
			body = strings.TrimSpace(body)
			key := m.ProjectID + "\n" + body
			if body == "" || feedback[key] || len(op.Attention) >= 50 {
				return
			}
			entry.Kind = "feedback"
			entry.Detail = excerptRunes(body, 500)
			op.Attention = append(op.Attention, entry)
			feedback[key] = true
		}
		if m.Fallback != "" && len(op.Attention) < 50 {
			// A covered stage still runs, but on the manager instead of the department head.
			staffing := entry
			staffing.Kind, staffing.Detail = "staffing", excerptRunes(m.Fallback, 300)
			op.Attention = append(op.Attention, staffing)
		}
		recordFeedback(m.Feedback)
		for _, note := range it.Comments {
			if note.AuthorType == "owner" || note.AuthorType == "user" {
				recordFeedback(note.Body)
			}
		}
	}
	for _, it := range active {
		m := it.Studio
		f := protocol.StudioFinding{ItemID: it.ID, Title: excerptRunes(it.Title, 150), ProjectID: m.ProjectID, Room: m.Room, Lead: m.Lead, Kind: m.Phase}
		f.Detail = excerptRunes(cmp.Or(it.WaitReason, m.DecisionReason, m.Criteria), 400)
		reason := it.WaitReason + " " + m.DecisionReason
		switch {
		case m.Evidence != nil && m.Evidence.Failure != "":
			f.Kind, f.Detail = "blocked", excerptRunes(m.Evidence.Failure, 400)
		case m.BudgetReached() || strings.Contains(reason, "limit reached") || strings.Contains(reason, "budget reached") || strings.Contains(reason, "unpriced turns"):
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
	priority := map[string]int{"budget": 0, "blocked": 1, "conflict": 2, "decision": 3, "action": 4, "proposal": 5, "staffing": 6, "feedback": 7, "working": 8, "queued": 9, "held": 10}
	order := func(a, b protocol.StudioFinding) int {
		if n := cmp.Compare(priority[a.Kind], priority[b.Kind]); n != 0 {
			return n
		}
		return cmp.Compare(a.ItemID, b.ItemID)
	}
	slices.SortStableFunc(op.Minutes, order)
	slices.SortStableFunc(op.Attention, order)
}
