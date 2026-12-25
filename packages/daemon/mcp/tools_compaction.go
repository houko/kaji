//go:build !js

package mcp

import (
	"context"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type compactSessionInput struct {
	SessionID    string `json:"sessionId,omitempty" jsonschema:"Session whose context to compact; from a session, omission means yourself"`
	Instructions string `json:"instructions,omitempty" jsonschema:"Optional focus for the summary, such as what it must keep (Claude Code, Pi and OMP use it)"`
}

// registerCompactionTools adds compact_session, which compacts a session's provider context so a long-running child keeps working within its context window.
func (s *Server) registerCompactionTools(c *catalog) {
	am := s.sessions
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "compact_session",
		Description: "Compact a session's context: its provider summarizes the conversation natively (Claude Code, Codex, OpenCode, Pi, OMP, Muse) so the session can keep working within its context window. A running session compacts as soon as its current turn ends. Reports unsupported for providers that cannot compact",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in compactSessionInput) (*sdkmcp.CallToolResult, any, error) {
		sessionID := strings.TrimSpace(in.SessionID)
		if sessionID == "" {
			if c.caller == "" {
				return nil, nil, fmt.Errorf("sessionId is required: %w", errCallerOnly)
			}
			sessionID = c.caller
		}
		resp, err := am.Compact(protocol.SessionCompactRequest{SessionID: sessionID, Instructions: in.Instructions})
		if err != nil {
			return nil, nil, err
		}
		if resp.Unsupported {
			return jsonTextResult(map[string]any{"sessionId": sessionID, "unsupported": true, "message": "The session's provider cannot compact natively."}), nil, nil
		}
		// A busy session holds the compaction at the head of its queue until the running turn ends.
		q := resp.Session.QueuedMessages
		queued := len(q) > 0 && q[0].Source != nil && q[0].Source.Kind == protocol.SessionMessageKindCompaction
		return jsonTextResult(map[string]any{"session": summarize(resp.Session), "queued": queued}), nil, nil
	})
}
