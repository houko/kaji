package protocol

import (
	"fmt"
	"strconv"
	"time"
)

// Native context compaction: /compact asks the agent's provider to shrink its own session context (Claude Code /compact, Codex thread/compact/start, OpenCode summarize, Pi compact, Muse session/compact) instead of adding a summary request to it, and auto-compact does the same once a finished turn filled the context window past a threshold (Alma and Amp context compaction).
const (
	MsgAgentCompactReq         = "agent.compact.request"
	MsgAgentCompactResp        = "agent.compact.response"
	MsgAgentAutoCompactSetReq  = "agent.auto_compact.set.request"
	MsgAgentAutoCompactSetResp = "agent.auto_compact.set.response"
)

// What started a compaction, recorded on its timeline row.
const (
	// CompactionManual is a /compact the user, the CLI or another agent asked for.
	CompactionManual = "manual"
	// CompactionAuto is the daemon compacting after a turn filled the context window past the auto-compact threshold.
	CompactionAuto = "auto"
	// CompactionOverflow is the daemon compacting after a turn failed because the context window was exceeded; the failed prompt is sent again afterwards.
	CompactionOverflow = "overflow"
	// CompactionHandoff is a provider without native compaction starting a fresh session seeded with the conversation's chat history.
	CompactionHandoff = "handoff"
)

// Auto-compact threshold bounds, in percent of the context window.
const (
	DefaultAutoCompactThreshold = 85
	MinAutoCompactThreshold     = 50
	MaxAutoCompactThreshold     = 95
)

// AutoCompactConfig is the daemon-wide auto-compact default (DaemonConfig.AutoCompact); each agent can override whether and when it compacts with AgentSnapshot.AutoCompact.
type AutoCompactConfig struct {
	// Enabled compacts agents whose provider can compact natively once a finished turn used ThresholdPercent of the context window; off by default.
	Enabled bool `json:"enabled" yaml:"enabled"`
	// ThresholdPercent is the context window share, 50 to 95, that triggers a compaction; 0 uses DefaultAutoCompactThreshold.
	ThresholdPercent int `json:"thresholdPercent,omitempty" yaml:"threshold_percent,omitempty"`
	// Instructions are passed to every automatic compaction, such as what the summary must keep.
	Instructions string `json:"instructions,omitempty" yaml:"instructions,omitempty"`
}

// AutoCompactSetting is one agent's auto-compact override of the daemon default.
type AutoCompactSetting struct {
	Enabled bool `json:"enabled"`
	// ThresholdPercent is the agent's threshold, 50 to 95; 0 follows the daemon's threshold.
	ThresholdPercent int `json:"thresholdPercent,omitempty"`
}

// ValidateAutoCompactThreshold rejects a threshold outside 50 to 95 percent; 0 means the default.
func ValidateAutoCompactThreshold(percent int) error {
	if percent != 0 && (percent < MinAutoCompactThreshold || percent > MaxAutoCompactThreshold) {
		return fmt.Errorf("auto-compact threshold must be between %d and %d percent", MinAutoCompactThreshold, MaxAutoCompactThreshold)
	}
	return nil
}

// Validate checks the daemon-wide auto-compact settings.
func (c AutoCompactConfig) Validate() error {
	return ValidateAutoCompactThreshold(c.ThresholdPercent)
}

// Threshold is the configured threshold in percent, DefaultAutoCompactThreshold when unset.
func (c AutoCompactConfig) Threshold() int {
	if c.ThresholdPercent == 0 {
		return DefaultAutoCompactThreshold
	}
	return c.ThresholdPercent
}

// ResolveAutoCompact returns whether an agent compacts automatically and at which threshold, from the daemon default and the agent's override.
func ResolveAutoCompact(def AutoCompactConfig, override *AutoCompactSetting) (bool, int) {
	if override == nil {
		return def.Enabled, def.Threshold()
	}
	if override.ThresholdPercent != 0 {
		return override.Enabled, override.ThresholdPercent
	}
	return override.Enabled, def.Threshold()
}

// ContextFraction is the share of the context window the usage reports as used, or -1 when the window is unknown.
func (u *AgentUsage) ContextFraction() float64 {
	if u == nil || u.ContextWindowMaxTokens <= 0 {
		return -1
	}
	return float64(u.ContextWindowUsed) / float64(u.ContextWindowMaxTokens)
}

// CompactionDetail details a TimelineCompaction row; the row streams while the compaction runs.
type CompactionDetail struct {
	// Trigger is CompactionManual, CompactionAuto, CompactionOverflow or CompactionHandoff.
	Trigger      string `json:"trigger"`
	Instructions string `json:"instructions,omitempty"`
	// BeforeTokens and AfterTokens are the context window tokens in use before and after, when the provider reports them.
	BeforeTokens int   `json:"beforeTokens,omitempty"`
	AfterTokens  int   `json:"afterTokens,omitempty"`
	DurationMs   int64 `json:"durationMs,omitempty"`
	// Error is why the compaction failed and Canceled that it was stopped; both are empty on success.
	Error    string `json:"error,omitempty"`
	Canceled bool   `json:"canceled,omitempty"`
}

// AgentCompactRequest compacts an agent's provider context with optional instructions. A running agent compacts once its turn ends. Handoff instead starts a fresh provider session seeded with the conversation's chat history, for providers that cannot compact natively.
type AgentCompactRequest struct {
	AgentID      string `json:"agentId"`
	Instructions string `json:"instructions,omitempty"`
	Handoff      bool   `json:"handoff,omitempty"`
}

// AgentCompactResponse returns the agent after the request. Unsupported reports a provider that cannot compact natively; nothing changed and the client may offer a handoff instead.
type AgentCompactResponse struct {
	Agent       AgentSnapshot `json:"agent"`
	Unsupported bool          `json:"unsupported,omitempty"`
}

// AgentAutoCompactSetRequest sets an agent's auto-compact override; a nil Setting follows the daemon default again.
type AgentAutoCompactSetRequest struct {
	AgentID string              `json:"agentId"`
	Setting *AutoCompactSetting `json:"setting,omitempty"`
}

// AgentAutoCompactSetResponse returns the agent after the change.
type AgentAutoCompactSetResponse struct {
	Agent AgentSnapshot `json:"agent"`
}

// Summary describes a compaction row in one line for text views such as the CLI log and agent activity, e.g. "Compacted · 182k → 31k tokens · 12s".
func (d CompactionDetail) Summary(streaming bool) string {
	switch {
	case d.Trigger == CompactionHandoff:
		return "Started a fresh session with the chat history"
	case streaming:
		return "Compacting context…"
	case d.Canceled:
		return "Compaction canceled"
	case d.Error != "":
		return "Compaction failed: " + d.Error
	}
	out := "Compacted"
	switch {
	case d.BeforeTokens > 0 && d.AfterTokens > 0:
		out += " · " + shortTokens(d.BeforeTokens) + " → " + shortTokens(d.AfterTokens) + " tokens"
	case d.AfterTokens > 0:
		out += " · " + shortTokens(d.AfterTokens) + " tokens left"
	}
	if d.DurationMs >= 1000 {
		out += " · " + (time.Duration(d.DurationMs) * time.Millisecond).Round(time.Second).String()
	}
	return out
}

// shortTokens renders a token count as 950, 9.5k or 182k.
func shortTokens(n int) string {
	switch {
	case n >= 10_000:
		return strconv.Itoa((n+500)/1000) + "k"
	case n >= 1_000:
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k"
	}
	return strconv.Itoa(n)
}
