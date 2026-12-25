//go:build !js

package session

import (
	"context"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// providerSwitchFromLabel holds the provider a running session was switched away from. The switch is applied when the turn ends, so a turn never changes provider midway, and the label lets a daemon restart apply it too.
	providerSwitchFromLabel = "provider_switch_from"
	// resumedHandoffPrefix marks a handoffPendingLabel value for a resumed parked session; the sequence after it is the last row the session saw.
	resumedHandoffPrefix = "delta:"

	contextWindowLookupTimeout = 2 * time.Second
)

// SetHandoffTokenBudget sets where the configured chat-history handoff budget (DaemonConfig.EffectiveHandoffTokenBudget) is read from.
func (m *Manager) SetHandoffTokenBudget(fn func() int) {
	m.handoffBudget.Store(&fn)
	// NewManager restored pending handoffs before the configured budget was known, so rebuild those of sessions not yet running a turn with it.
	m.mu.RLock()
	sessions := make([]*liveSession, 0, len(m.sessions))
	for _, la := range m.sessions {
		sessions = append(sessions, la)
	}
	m.mu.RUnlock()
	for _, la := range sessions {
		la.mu.Lock()
		if la.cancelTurn == nil && la.handoffInFlight == "" {
			m.restorePendingHandoff(la)
		}
		la.mu.Unlock()
	}
}

// handoffBudgetTokens returns the handoff budget for a session of providerID and model: the configured budget, lowered to a quarter of the model's context window when the provider's catalog reports one. It reads the provider catalog, which is cached in memory, so it may run under a session's lock.
func (m *Manager) handoffBudgetTokens(providerID, model string) int {
	budget := protocol.DefaultHandoffTokenBudget
	if fn := m.handoffBudget.Load(); fn != nil && *fn != nil {
		budget = (*fn)()
	}
	if window := m.contextWindowTokens(providerID, model); window > 0 {
		budget = min(budget, max(window/handoffContextShare, 1))
	}
	return budget
}

// contextWindowTokens returns the context window the provider's catalog reports for model (its default model when model is empty), or 0 when unknown.
func (m *Manager) contextWindowTokens(providerID, model string) int {
	prov, ok := m.getRegistry().Get(providerID)
	if !ok {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), contextWindowLookupTimeout)
	defer cancel()
	for _, md := range prov.Snapshot(ctx).Models {
		if model == "" && md.IsDefault || model != "" && (md.ID == model || slices.Contains(md.Aliases, model)) {
			return md.ContextWindowMaxTokens
		}
	}
	return 0
}

// chatHistoryHandoff builds the handoff of kind for sessionID from rows. A resumed session gets only the rows after sinceSeq.
func chatHistoryHandoff(sessionID string, budgetTokens int, rows []protocol.TimelineRow, kind chatHistoryKind, sinceSeq int64, sourceTitle, sourceCwd string) string {
	mode := HandoffFull
	if kind == chatHistoryResumed {
		mode = HandoffDelta
	}
	return BuildContextHandoff(rows, ContextHandoffOptions{
		SessionID:    sessionID,
		BudgetTokens: budgetTokens,
		Mode:         mode,
		SinceSeq:     sinceSeq,
		Header:       chatHistoryHeader(kind, sourceTitle, sourceCwd),
	})
}

// stageProviderSwitchLocked records that a running session moves off from once its turn ends. Switching back to from before then cancels the switch. The caller holds la.mu.
func stageProviderSwitchLocked(la *liveSession, from string) {
	labels := maps.Clone(la.snap.Labels)
	switch staged := labels[providerSwitchFromLabel]; {
	case staged == "":
		if labels == nil {
			labels = make(map[string]string)
		}
		labels[providerSwitchFromLabel] = from
	case staged == la.snap.Provider:
		delete(labels, providerSwitchFromLabel)
	}
	la.snap.Labels = labels
}

// takeStagedSwitchLocked returns and clears the provider a staged switch moves off from, or "". The caller holds la.mu.
func takeStagedSwitchLocked(la *liveSession) string {
	from := la.snap.Labels[providerSwitchFromLabel]
	if from == "" {
		return ""
	}
	labels := maps.Clone(la.snap.Labels)
	delete(labels, providerSwitchFromLabel)
	la.snap.Labels = labels
	return from
}

// applyProviderSwitchLocked moves the session from provider from to la.snap.Provider. It parks from's native session, then resumes the target provider's parked session seeded with only what it missed, or starts a new session seeded with the whole conversation. It reports whether a parked session was resumed. The caller holds la.mu.
func (m *Manager) applyProviderSwitchLocked(la *liveSession, from string, budgetTokens int) bool {
	id := la.snap.ID
	rows, err := m.activeTimeline(id)
	if err != nil {
		log.Printf("session %s: read timeline for provider switch: %v", id, err)
	}
	if p := la.snap.Persistence; p != nil && from != la.snap.Provider {
		var seen int64
		if len(rows) > 0 {
			seen = rows[len(rows)-1].Sequence
		}
		// A session resumed but not yet run has still seen only what it saw when it was parked.
		if seq, ok := resumedHandoffSeq(la.snap.Labels); ok {
			seen = seq
		}
		if err := m.store.ParkSession(id, store.ParkedSession{Provider: from, Persistence: *p, ParkedSeq: seen}); err != nil {
			log.Printf("session %s: park %s session: %v", id, from, err)
		}
	}
	la.snap.Persistence = nil
	parked, ok, err := m.store.TakeParkedSession(id, la.snap.Provider)
	if err != nil {
		log.Printf("session %s: resume parked %s session: %v", id, la.snap.Provider, err)
	}
	if ok {
		handle := parked.Persistence
		la.snap.Persistence = &handle
		m.setResumedHandoffLocked(la, chatHistoryHandoff(id, budgetTokens, rows, chatHistoryResumed, parked.ParkedSeq, "", ""), parked.ParkedSeq)
		return true
	}
	m.setPendingHandoffLocked(la, chatHistoryHandoff(id, budgetTokens, rows, chatHistorySwitched, 0, "", ""))
	return false
}

// finishProviderSwitch closes the session of the provider the session left and records the switch in its timeline.
func (m *Manager) finishProviderSwitch(snap protocol.SessionSnapshot, from string, resumed bool) {
	m.releaseProviderSession(snap.ID, from)
	text := fmt.Sprintf("Switched provider from %s to %s (chat history handed off)", from, snap.Provider)
	if resumed {
		text = fmt.Sprintf("Switched provider from %s to %s (earlier %s session resumed)", from, snap.Provider, snap.Provider)
	}
	row, err := m.store.AppendTimelineRow(snap.ID, snap.Epoch, protocol.TimelineItem{
		Type:         protocol.TimelineProviderSwitch,
		FromProvider: from,
		ToProvider:   snap.Provider,
		Text:         text,
	})
	if err != nil {
		return
	}
	m.broadcastStream(protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: snap.ID,
		Row:       &row,
		Timestamp: row.Timestamp,
	})
}

// restoreStagedSwitch applies a provider switch staged before a daemon restart ended the turn it waited for.
func (m *Manager) restoreStagedSwitch(la *liveSession) {
	from := takeStagedSwitchLocked(la)
	if from == "" {
		return
	}
	resumed := false
	if from != la.snap.Provider {
		resumed = m.applyProviderSwitchLocked(la, from, m.handoffBudgetTokens(la.snap.Provider, la.snap.Model))
	}
	if saved, err := m.store.SaveSession(la.snap); err == nil {
		la.snap = saved
	}
	if from != la.snap.Provider {
		m.finishProviderSwitch(la.snap, from, resumed)
	}
}

// resumedHandoffSeq returns the last row a resumed parked session saw while its handoff is still pending.
func resumedHandoffSeq(labels map[string]string) (int64, bool) {
	v, ok := strings.CutPrefix(labels[handoffPendingLabel], resumedHandoffPrefix)
	if !ok {
		return 0, false
	}
	seq, err := strconv.ParseInt(v, 10, 64)
	return seq, err == nil
}
