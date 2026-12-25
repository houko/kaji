//go:build !js

package providers

import (
	"context"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Demo context window figures: a turn asked to "fill context" leaves the window nearly full, so auto-compact can be explored, and a compaction keeps a tenth of what the context held.
const (
	demoContextWindow     = 128000
	demoFilledContext     = 118000
	demoCompactedShare    = 10
	demoContextOverflowed = "prompt is too long: 131072 tokens > 128000 maximum"
)

// demoContextUsage is the context window usage the demo agent reports for a turn's prompt and reply, which it remembers for the agent's next compaction.
func (m *MockProvider) demoContextUsage(sessionID, prompt string, used int) int {
	if strings.Contains(strings.ToLower(prompt), "fill context") {
		used = demoFilledContext
	}
	m.compactMu.Lock()
	defer m.compactMu.Unlock()
	if m.contextUsed == nil {
		m.contextUsed = make(map[string]int)
	}
	m.contextUsed[sessionID] = used
	return used
}

// demoOverflow reports whether a turn's prompt overflows the demo context window: a prompt asking to "overflow context" does until the agent's context is compacted, so compact-then-continue can be explored.
func (m *MockProvider) demoOverflow(sessionID, prompt string) bool {
	if !strings.Contains(strings.ToLower(prompt), "overflow context") {
		return false
	}
	m.compactMu.Lock()
	defer m.compactMu.Unlock()
	if m.compacted[sessionID] {
		delete(m.compacted, sessionID)
		return false
	}
	return true
}

// Compact compacts the demo session: it takes two steps and keeps a tenth of the context.
func (m *MockProvider) Compact(ctx context.Context, req CompactRequest, sink EventSink) (TurnResult, error) {
	if err := m.sleep(ctx, 2*m.StepDelay); err != nil {
		return TurnResult{}, err
	}
	m.compactMu.Lock()
	if m.compacted == nil {
		m.compacted = make(map[string]bool)
	}
	m.compacted[req.SessionID] = true
	after := m.contextUsed[req.SessionID] / demoCompactedShare
	if m.contextUsed != nil {
		m.contextUsed[req.SessionID] = after
	}
	m.compactMu.Unlock()
	usage := protocol.SessionUsage{ContextWindowMaxTokens: demoContextWindow, ContextWindowUsed: after}
	sink.OnUsage(usage)
	return TurnResult{
		Persistence: &protocol.SessionPersistenceHandle{Provider: "demo", ProviderSessionID: "demo-" + req.SessionID},
		Usage:       &usage,
	}, nil
}
