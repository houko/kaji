//go:build !js

package providers

import (
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// tokensSince is what was used between two readings of a running total, base first. A total below its base was started over, and all of it is new. Cost and context stay those of total.
func tokensSince(base, total protocol.SessionUsage) protocol.SessionUsage {
	if total.InputTokens < base.InputTokens || total.CachedInputTokens < base.CachedInputTokens || total.OutputTokens < base.OutputTokens {
		return total
	}
	total.InputTokens -= base.InputTokens
	total.CachedInputTokens -= base.CachedInputTokens
	total.OutputTokens -= base.OutputTokens
	return total
}

// codexTokenCount is one breakdown of a thread/tokenUsage/updated notification, whose input counts include the cached ones.
type codexTokenCount struct {
	Input  int `json:"inputTokens"`
	Cached int `json:"cachedInputTokens"`
	Output int `json:"outputTokens"`
	Total  int `json:"totalTokens"`
}

func (c codexTokenCount) usage() protocol.SessionUsage {
	return protocol.SessionUsage{InputTokens: max(0, c.Input-c.Cached), CachedInputTokens: c.Cached, OutputTokens: c.Output}
}

// codexTokenUsage is the payload of thread/tokenUsage/updated: the last request, and the sum of the thread's requests since it began, in earlier turns too.
type codexTokenUsage struct {
	ThreadID   string `json:"threadId"`
	TurnID     string `json:"turnId"`
	TokenUsage struct {
		Last          codexTokenCount  `json:"last"`
		Total         *codexTokenCount `json:"total"`
		ContextWindow int              `json:"modelContextWindow"`
	} `json:"tokenUsage"`
}

// codexTurnTokens adds up a turn's requests over its thread and the threads of its sub-agents. Codex repeats a notification when only its rate limits changed, so it takes the difference of the running totals and never sums the last requests.
type codexTurnTokens struct {
	base, now map[string]protocol.SessionUsage
	max, used int
}

// observe takes in a notification and returns the turn's usage so far. threadID and turnID name the running turn; a resumed thread first repeats the totals of its previous turn, under that turn's id.
func (c *codexTurnTokens) observe(raw json.RawMessage, threadID, turnID string) (protocol.SessionUsage, bool) {
	var n codexTokenUsage
	if json.Unmarshal(raw, &n) != nil {
		return protocol.SessionUsage{}, false
	}
	last := n.TokenUsage.Last.usage()
	total := last
	if n.TokenUsage.Total != nil {
		total = n.TokenUsage.Total.usage()
	}
	if c.base == nil {
		c.base, c.now = map[string]protocol.SessionUsage{}, map[string]protocol.SessionUsage{}
	}
	own := n.ThreadID == "" || n.ThreadID == threadID
	switch _, seen := c.base[n.ThreadID]; {
	case own && n.TurnID != "" && n.TurnID != turnID:
		c.base[n.ThreadID] = total
	case !seen:
		c.base[n.ThreadID] = tokensSince(last, total)
	}
	c.now[n.ThreadID] = total
	if window := n.TokenUsage.ContextWindow; own && window > 0 {
		// The last request's total is what the thread holds in the model's context window.
		c.max, c.used = window, n.TokenUsage.Last.Total
	}
	u := protocol.SessionUsage{ContextWindowMaxTokens: c.max, ContextWindowUsed: c.used}
	for id, now := range c.now {
		d := tokensSince(c.base[id], now)
		u.InputTokens += d.InputTokens
		u.CachedInputTokens += d.CachedInputTokens
		u.OutputTokens += d.OutputTokens
	}
	return u, u != protocol.SessionUsage{}
}

// claudeResultUsage reads the token counts of a result event, which cover the requests of its turn. Claude names the tokens it wrote to the cache apart from the rest of the fresh input.
func claudeResultUsage(ev map[string]any, u *protocol.SessionUsage) {
	usage, _ := ev["usage"].(map[string]any)
	count := func(key string) int {
		v, _ := usage[key].(float64)
		return int(v)
	}
	u.InputTokens = count("input_tokens") + count("cache_creation_input_tokens")
	u.CachedInputTokens = count("cache_read_input_tokens")
	u.OutputTokens = count("output_tokens")
}
