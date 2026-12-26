//go:build !js

package bots

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func workerBusy(a protocol.SessionSnapshot) bool {
	return !a.Archived && (a.Status == protocol.SessionStatusInitializing || a.Status == protocol.SessionStatusRunning || a.ActiveTurnID != "" || len(a.QueuedMessages) != 0)
}

func canDelegate(item protocol.BotItem, botID string) bool {
	return item.BotID == botID && item.Studio == nil && item.AssigneeType == "bot" && item.SessionID == "" &&
		(item.Status == protocol.BotItemPlanned || item.Status == protocol.BotItemInProgress || item.Status == protocol.BotItemWaiting)
}

func (s *Service) workerText(workspaceID, text string) string {
	if s.deps.RedactOutput != nil {
		text = s.deps.RedactOutput(workspaceID, text)
	}
	text, _ = RedactSecretLines(text)
	return truncateExcerpt(text, 2000)
}

func workerNote(workerID, body string) protocol.BotItemComment {
	return protocol.BotItemComment{
		ID: "cmt-" + uuid.NewString()[:8], AuthorType: "system", AuthorName: "Kaji",
		Body: fmt.Sprintf("Worker %s: %s", workerID, body), CreatedAt: time.Now().UTC(),
	}
}

func (s *Service) linkWorker(bot protocol.Bot, req protocol.BotWorkerSpawnRequest, title, workspaceID, workerID string) (protocol.BotItem, error) {
	start := workerNote(workerID, "Started")
	if req.ItemID == "" {
		summary := s.workerText(workspaceID, req.Prompt)
		if strings.TrimSpace(req.Title) == "" && summary != "" {
			title = protocol.DeriveSessionTitle(summary)
		}
		return s.saveItem(protocol.BotItem{
			BotID: bot.ID, Title: s.workerText(workspaceID, title), Summary: summary,
			Status: protocol.BotItemInProgress, SessionID: workerID, WorkspaceID: workspaceID,
			Comments: []protocol.BotItemComment{start},
		})
	}
	saved, claimed, err := s.deps.Store.UpdateBotItem(req.ItemID, func(item *protocol.BotItem) bool {
		if !canDelegate(*item, bot.ID) {
			return false
		}
		item.SessionID, item.WorkspaceID = workerID, workspaceID
		item.Status, item.WaitReason, item.SuggestedReplies = protocol.BotItemInProgress, "", nil
		item.Comments = append(item.Comments, start)
		return true
	})
	if err != nil {
		return protocol.BotItem{}, err
	}
	if !claimed {
		return protocol.BotItem{}, errors.New("item is no longer available for delegation")
	}
	s.emitItem(saved)
	return saved, nil
}

func (s *Service) handleWorkerTurnSettled(ev session.TurnSettled) {
	a := ev.Session
	if ev.Continues || a.Labels["kaji.bot_role"] != "worker" || a.Labels["kaji.bot_item_id"] == "" {
		return
	}
	reason, detail := "Worker ended without a final reply", ""
	switch {
	case ev.Canceled:
		reason = "Worker canceled"
	case ev.Failed || ev.TurnID == "" && a.Status == protocol.SessionStatusError:
		// The status of a session may also tell of a compaction that failed after a turn that did not.
		reason, detail = "Worker failed", s.workerText(a.WorkspaceID, a.LastError)
	case a.Archived || a.Status == protocol.SessionStatusClosed:
		reason = "Worker closed"
	default:
		detail = s.workerReply(a, ev.TurnID)
		if detail != "" {
			reason = "Review the worker result"
		}
	}
	s.finishWorker(a.Labels["kaji.bot_item_id"], a.Labels["kaji.bot_id"], a.ID, reason, detail)
}

// Only take the last contiguous assistant reply from the settling turn. A previous turn's answer is not evidence for a retry.
func (s *Service) workerReply(a protocol.SessionSnapshot, turnID string) string {
	rows, _, err := s.deps.Store.FetchTimelineTail(a.ID, 64, false)
	if err != nil {
		return ""
	}
	for len(rows) > 0 && rows[len(rows)-1].Item.Type == protocol.TimelineCompaction {
		rows = rows[:len(rows)-1]
	}
	if len(rows) == 0 {
		return ""
	}
	if turnID == "" {
		turnID = rows[len(rows)-1].Item.TurnID
	}
	start := len(rows)
	for start > 0 {
		msg := rows[start-1].Item
		if msg.TurnID != turnID || msg.Type != protocol.TimelineAssistantMessage {
			break
		}
		start--
	}
	var reply strings.Builder
	for _, row := range rows[start:] {
		reply.WriteString(row.Item.Text)
	}
	return s.workerText(a.WorkspaceID, reply.String())
}

// Consume the active link once. Only a reviewer can declare the underlying goal complete.
func (s *Service) finishWorker(itemID, botID, workerID, reason, detail string) {
	saved, changed, err := s.deps.Store.UpdateBotItem(itemID, func(item *protocol.BotItem) bool {
		if item.Studio != nil || item.BotID != botID || item.SessionID != workerID || workerID == "" || item.AssigneeType != "bot" || item.Status == protocol.BotItemClosed {
			return false
		}
		item.SessionID = ""
		if item.Status == protocol.BotItemInProgress {
			item.Status, item.WaitReason = protocol.BotItemNeedsYou, reason
		}
		body := reason
		if detail != "" {
			body += "\n" + detail
		}
		item.Comments = append(item.Comments, workerNote(workerID, body))
		return true
	})
	if err != nil {
		slog.Error("saving worker result", "worker", workerID, "err", err)
	} else if changed {
		s.emitItem(saved)
	}
}

func (s *Service) workerDeleted(sessionID string) {
	items, err := s.deps.Store.ListBotItems(protocol.BotItemListRequest{Status: protocol.BotItemInProgress})
	if err != nil {
		slog.Error("checking deleted worker", "worker", sessionID, "err", err)
		return
	}
	for _, item := range items {
		if item.SessionID == sessionID && item.Studio == nil {
			s.finishWorker(item.ID, item.BotID, sessionID, "Worker deleted", "")
		}
	}
}

// Recover saved replies or surface an interrupted assignment. Never rerun delegated work on startup.
func (s *Service) recoverWorkers() {
	items, err := s.deps.Store.ListBotItems(protocol.BotItemListRequest{})
	if err != nil {
		slog.Error("loading delegated work", "err", err)
		return
	}
	for _, it := range items {
		if it.SessionID == "" || it.Studio != nil || it.AssigneeType != "bot" {
			continue
		}
		a, found, err := s.deps.Store.GetSession(it.SessionID)
		if err != nil {
			slog.Error("loading worker", "worker", it.SessionID, "err", err)
			continue
		}
		if !found {
			s.finishWorker(it.ID, it.BotID, it.SessionID, "Worker unavailable after restart", "")
			continue
		}
		if a.Labels["kaji.bot_item_id"] != it.ID || a.Labels["kaji.bot_id"] != it.BotID || workerBusy(a) {
			continue
		}
		s.handleWorkerTurnSettled(session.TurnSettled{Session: a})
	}
}
