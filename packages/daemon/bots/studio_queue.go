package bots

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var errQueueBusy = errors.New("studio queue waiting for a resource")

func (s *Service) wakeQueue() {
	select {
	case s.queueWake <- struct{}{}:
	default:
	}
}

func (s *Service) editQueue(it protocol.BotItem, action string) (protocol.BotItem, error) {
	m := it.Studio
	if it.Status == protocol.BotItemClosed {
		return protocol.BotItem{}, errors.New("queue entry closed")
	}
	switch action {
	case "hold":
		m.Phase, it.Status = "held", protocol.BotItemPlanned
	case "unhold":
		m.Phase, it.Status, it.WaitReason = "queued", protocol.BotItemPlanned, ""
	case "expedite":
		m.Priority = 2
	case "defer":
		m.Priority = 0
	case "cancel-queued":
		m.Phase, it.Status, it.WaitReason = "cancelled", protocol.BotItemClosed, ""
		if m.Cycle != "" {
			all, err := s.ListItems(protocol.BotItemListRequest{})
			if err != nil {
				return protocol.BotItem{}, err
			}
			updates := []protocol.BotItem{it}
			for _, next := range all {
				n := next.Studio
				if n == nil || n.Cycle != m.Cycle || n.Stage <= m.Stage || n.StartedAt != nil {
					continue
				}
				next.Status, n.Phase, next.WaitReason = protocol.BotItemClosed, "cancelled", ""
				updates = append(updates, next)
			}
			if err := s.deps.Store.SaveStudioCycle(updates); err != nil {
				return protocol.BotItem{}, err
			}
			if s.deps.OnItemChanged != nil {
				for _, updated := range updates {
					s.deps.OnItemChanged(updated)
				}
			}
			return updates[0], nil
		}
	default:
		return protocol.BotItem{}, errors.New("invalid queue action")
	}
	return s.saveItem(it)
}

func queuedOrder(it protocol.BotItem) protocol.StudioOrder {
	m := it.Studio
	return protocol.StudioOrder{BotID: it.BotID, Brief: it.Title, Priority: m.Priority, AutoResume: m.AutoResume, Room: m.Room, ProjectID: m.ProjectID, ContinueFrom: m.Previous, Level: m.Level, Upper: m.Upper, Criteria: m.Criteria, Check: m.Check, Seats: m.Seats, Swarm: m.Swarm, NativeSwarm: m.NativeSwarm, Delivery: m.Delivery, Parallelism: m.Parallelism, Quotas: m.Quotas, BudgetUSD: m.BudgetUSD, MaxTurns: m.MaxTurns, Repairs: m.Repairs, AutoRelease: m.AutoRelease, Signals: m.Signals, TurnMinutes: m.TurnMinutes, CheckMinutes: m.CheckMinutes, Kickoff: m.Kickoff}
}

// Save the original ticket ID when work starts so that dependent orders survive daemon restarts.
func (s *Service) dispatchQueue() {
	if !s.botsEnabled() || s.deps.Sessions == nil {
		return
	}
	list, err := s.ListItems(protocol.BotItemListRequest{Status: protocol.BotItemPlanned})
	if err != nil {
		return
	}
	list = slices.DeleteFunc(list, func(it protocol.BotItem) bool { return it.Studio == nil || it.Studio.Phase != "queued" })
	sortQueue(list)
	for _, it := range list {
		select {
		case <-s.stopCh:
			return
		default:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		_, err = s.studioOrder(ctx, queuedOrder(it), &it)
		cancel()
		if err == nil || errors.Is(err, errQueueBusy) {
			continue
		}
		s.studioMu.Lock()
		if cur, ok, e := s.deps.Store.GetBotItem(it.ID); e == nil && ok && cur.UpdatedAt.Equal(it.UpdatedAt) {
			cur.Status, cur.Studio.Phase, cur.WaitReason = protocol.BotItemNeedsYou, "queue-error", err.Error()
			_, _ = s.saveItem(cur)
		}
		s.studioMu.Unlock()
	}
}

func sortQueue(list []protocol.BotItem) {
	slices.SortStableFunc(list, func(a, b protocol.BotItem) int {
		if a.Studio.Priority != b.Studio.Priority {
			return b.Studio.Priority - a.Studio.Priority
		}
		return a.CreatedAt.Compare(b.CreatedAt)
	})
}
