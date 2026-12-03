//go:build !js

package providers

import (
	"context"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

// Demo context window figures: a turn asked to "fill context" leaves the window nearly full, so auto-compact can be explored, and a compaction brings it back down.
const (
	demoContextWindow     = 128000
	demoFilledContext     = 118000
	demoCompactedContext  = 9000
	demoContextOverflowed = "prompt is too long: 131072 tokens > 128000 maximum"
)

// demoContextUsage is the context window usage the demo agent reports for a turn's prompt and reply.
func demoContextUsage(prompt string, used int) int {
	if strings.Contains(strings.ToLower(prompt), "fill context") {
		return demoFilledContext
	}
	return used
}

// demoOverflow reports whether a turn's prompt overflows the demo context window: a prompt asking to "overflow context" does until the agent's context is compacted, so compact-then-continue can be explored.
func (m *MockProvider) demoOverflow(agentID, prompt string) bool {
	if !strings.Contains(strings.ToLower(prompt), "overflow context") {
		return false
	}
	m.compactMu.Lock()
	defer m.compactMu.Unlock()
	if m.compacted[agentID] {
		delete(m.compacted, agentID)
		return false
	}
	return true
}

// Compact compacts the demo session: it takes one step and leaves the context window mostly empty.
func (m *MockProvider) Compact(ctx context.Context, req CompactRequest, sink EventSink) (TurnResult, error) {
	if err := m.sleep(ctx, 2*m.StepDelay); err != nil {
		return TurnResult{}, err
	}
	m.compactMu.Lock()
	if m.compacted == nil {
		m.compacted = make(map[string]bool)
	}
	m.compacted[req.AgentID] = true
	m.compactMu.Unlock()
	usage := protocol.AgentUsage{ContextWindowMaxTokens: demoContextWindow, ContextWindowUsed: demoCompactedContext}
	sink.OnUsage(usage)
	return TurnResult{
		Persistence: &protocol.AgentPersistenceHandle{Provider: "demo", SessionID: "demo-" + req.AgentID},
		Usage:       &usage,
	}, nil
}
