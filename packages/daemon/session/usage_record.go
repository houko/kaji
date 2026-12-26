//go:build !js

package session

import (
	"cmp"
	"log/slog"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// turnSpend is what the running turn or compaction reported so far.
type turnSpend struct {
	tokens protocol.SessionUsage
	cost   float64
}

// recordUsageLocked writes what turn turnID used to the usage history. A turn that was stopped or failed counts with what it last reported. It runs before a staged provider switch, so the turn counts for the provider that ran it. Caller holds la.mu.
func (m *Manager) recordUsageLocked(la *liveSession, turnID string, res *providers.TurnResult) {
	spend, model := la.usage.spend, ""
	la.usage.spend = turnSpend{}
	if res != nil {
		model = res.Model
		if res.Usage != nil {
			spend.tokens = *res.Usage
		}
	}
	if u := spend.tokens; u.InputTokens+u.CachedInputTokens+u.OutputTokens == 0 && spend.cost == 0 {
		return
	}
	err := m.store.SaveUsageRecord(store.UsageRecord{
		TurnID: turnID, SessionID: la.snap.ID, WorkspaceID: la.snap.WorkspaceID,
		Provider: la.snap.Provider, Model: cmp.Or(model, la.snap.Model),
		EndedAt: time.Now(), Usage: spend.tokens, CostUSD: spend.cost,
	})
	if err != nil {
		slog.Warn("recording the usage of a turn failed", "session", la.snap.ID, "err", err)
	}
}
