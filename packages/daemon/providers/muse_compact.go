//go:build !js

package providers

import (
	"context"
	"errors"

	"github.com/yldm-ai/kaji/packages/daemon/msp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Compact compacts the agent's Muse session with session/compact. Muse's acknowledgement only admits the command, so Compact waits for the compaction item it produces to settle; Muse takes no summary instructions.
func (p *MuseProvider) Compact(ctx context.Context, req CompactRequest, sink EventSink) (TurnResult, error) {
	if req.Resume == nil || req.Resume.ProviderSessionID == "" {
		return TurnResult{}, errors.New("this session has no Muse session to compact yet")
	}
	return p.run(ctx, req.TurnRequest, sink, true)
}

// museCompactAck is the session/compact acknowledgement: accepted, or noop with the reason, such as no_compactable_history.
type museCompactAck struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// compact requests the session's compaction and waits for its item to settle.
func (t *museTurn) compact() error {
	commandID := msp.CommandID()
	t.mu.Lock()
	t.compactCommand = commandID
	t.mu.Unlock()
	var ack museCompactAck
	if err := t.conn.Command(t.ctx, "session/compact", map[string]any{"sessionId": t.nativeID, "commandId": commandID}, &ack); err != nil {
		return museActionableError(err)
	}
	if ack.Status == "noop" {
		return museCompactNoop(ack.Reason)
	}
	for {
		select {
		case it := <-t.compactions:
			if it.CommandID != "" && it.CommandID != commandID {
				continue
			}
			t.mu.Lock()
			t.compaction = museCompactionDetail(it)
			t.mu.Unlock()
			return museCompactionErr(it)
		case <-t.conn.Exited():
			if err := t.conn.Err(); err != nil && !msp.IsKind(err, "cleanExit") {
				return museActionableError(err)
			}
			return errors.New("Muse host exited before the compaction completed")
		case <-t.ctx.Done():
			return t.ctx.Err()
		}
	}
}

// compactRequested reports whether this run asked for a compaction, whose own timeline row replaces Muse's "compacting" notice.
func (t *museTurn) compactRequested() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.compactCommand != ""
}

// museCompactionSettled reports whether a compaction item reached its terminal view.
func museCompactionSettled(it msp.Item) bool {
	switch it.Status {
	case "completed", "failed", "cancelled":
		return true
	}
	return it.Outcome != ""
}

// museCompactionDetail reads the context tokens before and after from a settled compaction item.
func museCompactionDetail(it msp.Item) *protocol.CompactionDetail {
	out := &protocol.CompactionDetail{Trigger: protocol.CompactionManual}
	if it.TokensBefore != nil {
		out.BeforeTokens = int(*it.TokensBefore)
	}
	if it.TokensAfter != nil {
		out.AfterTokens = int(*it.TokensAfter)
	}
	return out
}

// museCompactionErr is the failure a settled compaction item reports, nil when it compacted.
func museCompactionErr(it msp.Item) error {
	switch {
	case it.Outcome == "noop":
		return museCompactNoop(it.FailureReason)
	case it.Outcome == "cancelled" || it.Status == "cancelled":
		return context.Canceled
	case it.Outcome == "failed" || it.Status == "failed":
		if it.FailureReason != "" {
			return errors.New("Muse could not compact the conversation: " + it.FailureReason)
		}
		return errors.New("Muse could not compact the conversation")
	}
	return nil
}

// museCompactNoop is a compaction Muse declined because there was nothing to compact.
func museCompactNoop(reason string) error {
	if reason != "" {
		return errors.New("Muse had nothing to compact (" + reason + ")")
	}
	return errors.New("Muse had nothing to compact")
}
