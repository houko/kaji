//go:build !js

package providers

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrCompactionUnsupported reports a provider, or an installed provider version, that cannot compact its session context natively.
var ErrCompactionUnsupported = errors.New("this provider cannot compact natively")

// CompactRequest asks a provider to compact the agent's session context. The embedded TurnRequest carries the agent's settings exactly as for a turn: Resume is the session to compact and Prompt is empty.
type CompactRequest struct {
	TurnRequest
	// Instructions tell the provider what the summary must keep; empty leaves it to the provider.
	Instructions string
}

// Compactor is implemented by providers that can compact their own session context. The returned TurnResult carries the session handle to resume afterwards and, when the provider reports it, the context window usage after the compaction.
type Compactor interface {
	Compact(ctx context.Context, req CompactRequest, sink EventSink) (TurnResult, error)
}

// ContextWindowExceededError is a turn failure the provider identified as the conversation no longer fitting its model's context window (Codex contextWindowExceeded).
type ContextWindowExceededError struct {
	Message string
}

func (e *ContextWindowExceededError) Error() string { return e.Message }

// compactCommand is the /compact slash command with optional instructions, as harnesses that compact through a prompt read it.
func compactCommand(instructions string) string {
	if instructions = strings.TrimSpace(instructions); instructions != "" {
		return "/compact " + instructions
	}
	return "/compact"
}

// Compact forwards a compaction to the base provider with this profile's launch override and options, or reports that the base provider cannot compact.
func (p *profileProvider) Compact(ctx context.Context, req CompactRequest, sink EventSink) (TurnResult, error) {
	c, ok := p.turns.(Compactor)
	if !ok || !p.base.Capabilities().SupportsCompaction {
		return TurnResult{}, ErrCompactionUnsupported
	}
	if p.conf.Disabled {
		return TurnResult{}, fmt.Errorf("provider %q is disabled in settings", p.id)
	}
	req.Launch = p.launch
	req.Options = MergeProviderOptions(p.conf.Options, req.Options)
	res, err := c.Compact(ctx, req, sink)
	if res.Persistence != nil {
		res.Persistence.Provider = p.id
	}
	return res, err
}
