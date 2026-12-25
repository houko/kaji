//go:build !js

package providers

import (
	"context"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoMovePrompt matches a prompt that tells the agent to continue on a connected host ("wrap up and continue on Build Server").
var demoMovePrompt = regexp.MustCompile(`(?i)continue on (.+?)[.!?]*$`)

// demoMoveHost returns the host a prompt asks the demo agent to continue on.
func demoMoveHost(prompt string) (string, bool) {
	m := demoMovePrompt.FindStringSubmatch(strings.TrimSpace(prompt))
	if m == nil || strings.TrimSpace(m[1]) == "" {
		return "", false
	}
	return strings.TrimSpace(m[1]), true
}

// runDemoMove asks to continue the conversation on host through the daemon's request_session_move tool, as a real agent would, which raises the move confirmation card. It does nothing when the Kaji tools are not injected.
func (m *MockProvider) runDemoMove(ctx context.Context, req TurnRequest, sink EventSink, host string) error {
	cfg, ok := req.McpServers["kaji"]
	if !ok || cfg.URL == "" {
		return nil
	}
	args := map[string]any{"host": host, "reason": "The full test suite runs faster there."}
	callID := "call-" + uuid.NewString()[:8]
	sink.OnToolCallStart(callID, "mcp__kaji__request_session_move", &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: map[string]any{"host": host}})
	output, err := callDemoTool(ctx, req.Cwd, cfg, "request_session_move", args)
	status := protocol.ToolCallCompleted
	if err != nil {
		status, output = protocol.ToolCallFailed, err.Error()
	}
	sink.OnToolCallUpdate(callID, status, &protocol.ToolCallDetail{Type: protocol.ToolDetailPlainText, Output: output})
	return ctx.Err()
}
