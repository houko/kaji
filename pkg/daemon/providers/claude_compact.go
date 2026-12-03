//go:build !js

package providers

import (
	"context"
	"errors"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

// Compact sends Claude Code's /compact slash command as the user message of a turn on the agent's session. Claude Code answers with a compact_boundary system message, which the session records as the compaction's success; a result without one means the command did not compact.
func (c *ClaudeProvider) Compact(ctx context.Context, req CompactRequest, sink EventSink) (TurnResult, error) {
	bin, prefix, ok := req.Launch.resolve(c.conf.BinaryPath, "claude")
	if !ok {
		return TurnResult{}, errors.New("claude CLI not found on PATH; install Claude Code or choose another provider")
	}
	turnReq := req.TurnRequest
	turnReq.Prompt = compactCommand(req.Instructions)
	turnReq.Attachments = nil
	// A session can exit or idle out between acquire and the turn starting; acquire a fresh one once in that case, as RunTurn does.
	for attempt := 0; ; attempt++ {
		sess, err := c.acquireSession(bin, prefix, turnReq)
		if err != nil {
			return TurnResult{}, err
		}
		res, err := sess.run(&claudeTurn{ctx: ctx, req: turnReq, sink: sink, done: make(chan struct{}), compacting: true})
		if errors.Is(err, errClaudeSessionGone) && attempt == 0 {
			continue
		}
		return res, err
	}
}

// readClaudeCompactBoundary reads the context window tokens before and after a compaction from a compact_boundary system message's compact_metadata (pre_tokens, and post_tokens where Claude Code reports it).
func readClaudeCompactBoundary(ev map[string]any) *protocol.CompactionDetail {
	meta, _ := ev["compact_metadata"].(map[string]any)
	if meta == nil {
		meta, _ = ev["compactMetadata"].(map[string]any)
	}
	out := &protocol.CompactionDetail{Trigger: protocol.CompactionManual}
	if v, ok := finiteNumber(firstPresent(meta, "pre_tokens", "preTokens")); ok && v > 0 {
		out.BeforeTokens = int(v)
	}
	if v, ok := finiteNumber(firstPresent(meta, "post_tokens", "postTokens")); ok && v > 0 {
		out.AfterTokens = int(v)
	}
	return out
}

// firstPresent returns the value of the first key m holds.
func firstPresent(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v
		}
	}
	return nil
}

// compactNotDone is the failure of a /compact turn whose result came without a compact boundary; the result text, such as "Not enough messages to compact", says why.
func compactNotDone(ev map[string]any) error {
	if msg, _ := ev["result"].(string); strings.TrimSpace(msg) != "" {
		return errors.New("Claude Code did not compact the conversation: " + strings.TrimSpace(msg))
	}
	return errors.New("Claude Code did not compact the conversation")
}
