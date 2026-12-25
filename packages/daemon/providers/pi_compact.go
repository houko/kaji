//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Compact compacts the agent's Pi or OMP session with the RPC compact command ({"type":"compact","customInstructions":...}), which Pi answers once the compaction is saved, with the tokens the context held before. The context window usage afterwards comes from get_session_stats.
func (p *PiRPCProvider) Compact(ctx context.Context, req CompactRequest, sink EventSink) (TurnResult, error) {
	if req.Resume == nil || req.Resume.ProviderSessionID == "" {
		return TurnResult{}, errors.New("this session has no " + p.spec.Label + " session to compact yet")
	}
	return p.run(ctx, req.TurnRequest, sink, &req)
}

// piCompactFields are the compact command's fields; Pi takes optional custom instructions for the summary.
func piCompactFields(instructions string) map[string]any {
	if instructions = strings.TrimSpace(instructions); instructions != "" {
		return map[string]any{"customInstructions": instructions}
	}
	return nil
}

// piCompactError maps a Pi build that does not know the compact command to ErrCompactionUnsupported.
func piCompactError(err error) error {
	if strings.Contains(strings.ToLower(err.Error()), "unknown command") {
		return ErrCompactionUnsupported
	}
	return err
}

// readPiCompactResult reads the compact command's result (CompactionResult{summary, firstKeptEntryId, tokensBefore}).
func readPiCompactResult(data json.RawMessage) *protocol.CompactionDetail {
	var res struct {
		TokensBefore float64 `json:"tokensBefore"`
	}
	out := &protocol.CompactionDetail{Trigger: protocol.CompactionManual}
	if json.Unmarshal(data, &res) == nil && res.TokensBefore > 0 {
		out.BeforeTokens = int(res.TokensBefore)
	}
	return out
}

// piContextUsage is get_session_stats' contextUsage block: the tokens the session holds and its model's context window.
type piContextUsage struct {
	ContextWindow *float64 `json:"contextWindow"`
	Tokens        *float64 `json:"tokens"`
}

// apply copies the context window figures into u; a nil block leaves u alone.
func (c *piContextUsage) apply(u *protocol.SessionUsage) {
	if c == nil {
		return
	}
	if c.ContextWindow != nil {
		u.ContextWindowMaxTokens = int(*c.ContextWindow)
	}
	if c.Tokens != nil {
		u.ContextWindowUsed = int(*c.Tokens)
	}
}
