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
	// Single-thread fast path avoids allocating maps when no sub-agent threads report usage.
	ownID     string
	ownBase   protocol.SessionUsage
	ownNow    protocol.SessionUsage
	hasOwn    bool
	base, now map[string]protocol.SessionUsage
	max, used int
}

// parseCodexTokenUsageFast parses thread/tokenUsage/updated directly without reflection.
func parseCodexTokenUsageFast(raw []byte) (codexTokenUsage, bool) {
	var n codexTokenUsage
	i := skipJSONWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return n, false
	}
	i = skipJSONWS(raw, i+1)
	for i < len(raw) && raw[i] != '}' {
		ks, ke, next, ok := scanSimpleJSONString(raw, i)
		if !ok {
			return n, false
		}
		i = skipJSONWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return n, false
		}
		i = skipJSONWS(raw, i+1)
		switch string(raw[ks:ke]) {
		case "threadId":
			if vs, ve, vn, vok := scanSimpleJSONString(raw, i); vok {
				n.ThreadID = string(raw[vs:ve])
				i = vn
			} else if i+4 <= len(raw) && string(raw[i:i+4]) == "null" {
				i += 4
			} else {
				return n, false
			}
		case "turnId":
			if vs, ve, vn, vok := scanSimpleJSONString(raw, i); vok {
				n.TurnID = string(raw[vs:ve])
				i = vn
			} else if i+4 <= len(raw) && string(raw[i:i+4]) == "null" {
				i += 4
			} else {
				return n, false
			}
		case "tokenUsage":
			if i >= len(raw) || raw[i] != '{' {
				return n, false
			}
			i = skipJSONWS(raw, i+1)
			for i < len(raw) && raw[i] != '}' {
				uks, uke, unext, uok := scanSimpleJSONString(raw, i)
				if !uok {
					return n, false
				}
				i = skipJSONWS(raw, unext)
				if i >= len(raw) || raw[i] != ':' {
					return n, false
				}
				i = skipJSONWS(raw, i+1)
				switch string(raw[uks:uke]) {
				case "last":
					var ok2 bool
					n.TokenUsage.Last, i, ok2 = parseCodexTokenCountFast(raw, i)
					if !ok2 {
						return n, false
					}
				case "total":
					if i+4 <= len(raw) && string(raw[i:i+4]) == "null" {
						i += 4
					} else {
						var tc codexTokenCount
						var ok2 bool
						tc, i, ok2 = parseCodexTokenCountFast(raw, i)
						if !ok2 {
							return n, false
						}
						n.TokenUsage.Total = &tc
					}
				case "modelContextWindow":
					if i+4 <= len(raw) && string(raw[i:i+4]) == "null" {
						i += 4
					} else {
						v, vn, vok := scanFastJSONNumber(raw, i)
						if !vok {
							return n, false
						}
						n.TokenUsage.ContextWindow = int(v)
						i = vn
					}
				default:
					var sok bool
					i, sok = skipJSONValue(raw, i, 0)
					if !sok {
						return n, false
					}
				}
				i = skipJSONWS(raw, i)
				if i < len(raw) && raw[i] == ',' {
					i = skipJSONWS(raw, i+1)
					if i >= len(raw) || raw[i] == '}' {
						return n, false
					}
				} else if i >= len(raw) || raw[i] != '}' {
					return n, false
				}
			}
			if i >= len(raw) || raw[i] != '}' {
				return n, false
			}
			i++
		default:
			var sok bool
			i, sok = skipJSONValue(raw, i, 0)
			if !sok {
				return n, false
			}
		}
		i = skipJSONWS(raw, i)
		if i < len(raw) && raw[i] == ',' {
			i = skipJSONWS(raw, i+1)
			if i >= len(raw) || raw[i] == '}' {
				return n, false
			}
		} else if i >= len(raw) || raw[i] != '}' {
			return n, false
		}
	}
	if i >= len(raw) || raw[i] != '}' || skipJSONWS(raw, i+1) != len(raw) {
		return n, false
	}
	return n, true
}

func parseCodexTokenCountFast(raw []byte, i int) (codexTokenCount, int, bool) {
	var tc codexTokenCount
	if i >= len(raw) || raw[i] != '{' {
		return tc, i, false
	}
	i = skipJSONWS(raw, i+1)
	for i < len(raw) && raw[i] != '}' {
		ks, ke, next, ok := scanSimpleJSONString(raw, i)
		if !ok {
			return tc, i, false
		}
		i = skipJSONWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return tc, i, false
		}
		i = skipJSONWS(raw, i+1)
		switch string(raw[ks:ke]) {
		case "inputTokens":
			v, vn, vok := scanFastJSONNumber(raw, i)
			if !vok {
				return tc, i, false
			}
			tc.Input = int(v)
			i = vn
		case "cachedInputTokens":
			v, vn, vok := scanFastJSONNumber(raw, i)
			if !vok {
				return tc, i, false
			}
			tc.Cached = int(v)
			i = vn
		case "outputTokens":
			v, vn, vok := scanFastJSONNumber(raw, i)
			if !vok {
				return tc, i, false
			}
			tc.Output = int(v)
			i = vn
		case "totalTokens":
			v, vn, vok := scanFastJSONNumber(raw, i)
			if !vok {
				return tc, i, false
			}
			tc.Total = int(v)
			i = vn
		default:
			var sok bool
			i, sok = skipJSONValue(raw, i, 0)
			if !sok {
				return tc, i, false
			}
		}
		i = skipJSONWS(raw, i)
		if i < len(raw) && raw[i] == ',' {
			i = skipJSONWS(raw, i+1)
			if i >= len(raw) || raw[i] == '}' {
				return tc, i, false
			}
		} else if i >= len(raw) || raw[i] != '}' {
			return tc, i, false
		}
	}
	if i >= len(raw) || raw[i] != '}' {
		return tc, i, false
	}
	return tc, i + 1, true
}

// observe takes in a notification and returns the turn's usage so far. threadID and turnID name the running turn; a resumed thread first repeats the totals of its previous turn, under that turn's id.
func (c *codexTurnTokens) observe(raw json.RawMessage, threadID, turnID string) (protocol.SessionUsage, bool) {
	n, ok := parseCodexTokenUsageFast(raw)
	if !ok {
		if json.Unmarshal(raw, &n) != nil {
			return protocol.SessionUsage{}, false
		}
	}
	last := n.TokenUsage.Last.usage()
	total := last
	if n.TokenUsage.Total != nil {
		total = n.TokenUsage.Total.usage()
	}
	own := n.ThreadID == "" || n.ThreadID == threadID
	if window := n.TokenUsage.ContextWindow; own && window > 0 {
		// The last request's total is what the thread holds in the model's context window.
		c.max, c.used = window, n.TokenUsage.Last.Total
	}
	// Fast single-thread path when no sub-agent map has been allocated yet.
	if c.base == nil && (!c.hasOwn || n.ThreadID == c.ownID) {
		switch {
		case own && n.TurnID != "" && n.TurnID != turnID:
			c.ownBase = total
		case !c.hasOwn:
			c.ownBase = tokensSince(last, total)
		}
		c.ownID = n.ThreadID
		c.ownNow = total
		c.hasOwn = true
		d := tokensSince(c.ownBase, c.ownNow)
		u := protocol.SessionUsage{
			InputTokens:            d.InputTokens,
			CachedInputTokens:      d.CachedInputTokens,
			OutputTokens:           d.OutputTokens,
			ContextWindowMaxTokens: c.max,
			ContextWindowUsed:      c.used,
		}
		return u, u != protocol.SessionUsage{}
	}
	if c.base == nil {
		c.base = make(map[string]protocol.SessionUsage, 4)
		c.now = make(map[string]protocol.SessionUsage, 4)
		if c.hasOwn {
			c.base[c.ownID] = c.ownBase
			c.now[c.ownID] = c.ownNow
		}
	}
	switch _, seen := c.base[n.ThreadID]; {
	case own && n.TurnID != "" && n.TurnID != turnID:
		c.base[n.ThreadID] = total
	case !seen:
		c.base[n.ThreadID] = tokensSince(last, total)
	}
	c.now[n.ThreadID] = total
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
