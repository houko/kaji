//go:build !js

package providers

import (
	"context"
	"errors"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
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

// claudeContextTokens is what an assistant message's API request held in the context window: its input tokens, cached or not, plus the reply, all of which the next request carries.
func claudeContextTokens(ev map[string]any) int {
	msg, _ := ev["message"].(map[string]any)
	u, _ := msg["usage"].(map[string]any)
	total := 0
	for _, k := range []string{"input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens", "output_tokens"} {
		if v, ok := finiteNumber(u[k]); ok && v > 0 {
			total += int(v)
		}
	}
	return total
}

// claudeContextWindow is the context window a result's modelUsage reports for the model that carried the conversation, the one that read the most input; 0 when Claude Code does not report it.
func claudeContextWindow(ev map[string]any) int {
	models, _ := ev["modelUsage"].(map[string]any)
	window, most := 0, -1.0
	for _, m := range models {
		mu, _ := m.(map[string]any)
		w, ok := finiteNumber(mu["contextWindow"])
		if !ok || w <= 0 {
			continue
		}
		read := 0.0
		for _, k := range []string{"inputTokens", "cacheReadInputTokens", "cacheCreationInputTokens"} {
			if v, ok := finiteNumber(mu[k]); ok {
				read += v
			}
		}
		if read > most {
			window, most = int(w), read
		}
	}
	return window
}
