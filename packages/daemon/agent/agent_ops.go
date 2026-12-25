//go:build !js

package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// reloadSettleTimeout bounds how long Reload waits for a canceled turn to unwind.
const reloadSettleTimeout = 10 * time.Second

// Reload restarts an agent's provider session: it interrupts any running turn (stopping the provider process), unarchives the agent, clears stale approvals and pending prompts, and settles it to idle so the next prompt starts a fresh provider process that resumes from the persistence handle. When the agent has no stored timeline yet, the provider's on-disk history for the persisted session is imported, mirroring `kaji agent import`.
func (m *Manager) Reload(ctx context.Context, agentID string) (protocol.AgentSnapshot, int, error) {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, 0, fmt.Errorf("agent %q not found", agentID)
	}

	if err := m.interruptAndSettle(ctx, la); err != nil {
		return protocol.AgentSnapshot{}, 0, err
	}

	la.mu.Lock()
	la.snap.Archived = false
	la.snap.PendingPermissions = nil
	la.snap.PendingQuestions = nil
	la.snap.AttentionRequired = false
	la.snap.AttentionReason = ""
	if la.snap.Status == protocol.AgentStatusError || la.snap.Status == protocol.AgentStatusClosed {
		la.snap.Status = protocol.AgentStatusIdle
	}
	la.snap.LastError = ""
	// Reloading settles the failed turn, so a usage-limit continuation armed for it would later act on an agent that no longer shows the limit.
	la.snap.UsageLimit = nil
	la.usage.settle(false)
	la.alwaysAllow = make(map[string]bool)
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, 0, err
	}

	size, err := m.activeTimelineSize(agentID)
	if err != nil {
		return protocol.AgentSnapshot{}, 0, err
	}
	if size == 0 && saved.Persistence != nil && saved.Persistence.SessionID != "" {
		if imported := m.importProviderHistory(ctx, la, saved); imported > 0 {
			size = imported
		}
		saved, _ = m.Get(agentID)
	}

	m.broadcastUpdate(saved)
	return saved, size, nil
}

// interruptAndSettle cancels the active turn, if any, and waits for it to finish.
func (m *Manager) interruptAndSettle(ctx context.Context, la *liveAgent) error {
	la.mu.Lock()
	running := la.snap.Status == protocol.AgentStatusRunning || la.snap.Status == protocol.AgentStatusInitializing
	cancel := la.cancelTurn
	var done chan struct{}
	if running {
		done = make(chan struct{})
		la.finishChans = append(la.finishChans, done)
	}
	la.mu.Unlock()
	if !running {
		return nil
	}
	if cancel != nil {
		cancel()
	}
	wctx, stop := context.WithTimeout(ctx, reloadSettleTimeout)
	defer stop()
	select {
	case <-done:
		return nil
	case <-wctx.Done():
		return errors.New("timed out waiting for the running turn to stop")
	}
}

func (m *Manager) activeTimelineSize(agentID string) (int, error) {
	var after int64
	total := 0
	for {
		rows, hasMore, _, err := m.store.FetchTimeline(agentID, after, 1000, false)
		if err != nil {
			return 0, err
		}
		total += len(rows)
		if !hasMore || len(rows) == 0 {
			return total, nil
		}
		after = rows[len(rows)-1].Sequence
	}
}

// historyReadTimeout bounds reading a provider session's transcript. OpenCode starts a process and replays the session, which can take ten seconds on a busy machine; clients give up on a request after 60 seconds.
const historyReadTimeout = 30 * time.Second

// importProviderHistory hydrates the provider's persisted transcript into an empty timeline and returns the number of rows added.
func (m *Manager) importProviderHistory(ctx context.Context, la *liveAgent, snap protocol.AgentSnapshot) int {
	prov, ok := m.getRegistry().Get(snap.Provider)
	if !ok {
		return 0
	}
	hr, ok := prov.(providers.HistoryReader)
	if !ok {
		return 0
	}
	hctx, cancel := context.WithTimeout(ctx, historyReadTimeout)
	items, err := hr.ReadSessionHistory(hctx, snap.Persistence.SessionID, snap.Cwd)
	cancel()
	if err != nil {
		log.Printf("agent %s: read history of %s session %s: %v", snap.ID, snap.Provider, snap.Persistence.SessionID, err)
	}
	if err != nil || len(items) == 0 {
		return 0
	}
	added := 0
	var lastSeq int64
	if rows, err := m.store.AppendTimelineRows(snap.ID, snap.Epoch, items); err == nil {
		added = len(rows)
		if added > 0 {
			lastSeq = rows[added-1].Sequence
		}
	} else {
		for _, item := range items {
			row, aerr := m.store.AppendTimelineRow(snap.ID, snap.Epoch, item)
			if aerr != nil {
				continue
			}
			lastSeq = row.Sequence
			added++
		}
	}
	if added > 0 {
		la.mu.Lock()
		if lastSeq > la.snap.LastSequence {
			la.snap.LastSequence = lastSeq
		}
		if updated, err := m.store.SaveAgent(la.snap); err == nil {
			la.snap = updated
		}
		la.mu.Unlock()
	}
	return added
}

// mergeLabels applies label updates onto existing labels; an empty value deletes the key.
func mergeLabels(existing, updates map[string]string) map[string]string {
	out := make(map[string]string, len(existing)+len(updates))
	for k, v := range existing {
		out[k] = v
	}
	for k, v := range updates {
		if v == "" {
			delete(out, k)
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func copyStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
