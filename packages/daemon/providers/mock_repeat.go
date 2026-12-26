//go:build !js

package providers

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoRepeatPrompt in a demo prompt makes the demo agent run one failing command over and over, as a stuck model does, until the daemon stops it.
const demoRepeatPrompt = "keep retrying the build"

func (m *MockProvider) runDemoRepeat(ctx context.Context, req TurnRequest, sink EventSink) error {
	if !strings.Contains(strings.ToLower(req.Prompt), demoRepeatPrompt) {
		return nil
	}
	const command = "go build ./..."
	for {
		callID, code := "call-"+uuid.NewString()[:8], 1
		sink.OnToolCallStart(callID, "Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command})
		if err := m.sleep(ctx, m.StepDelay/4); err != nil {
			return err
		}
		sink.OnToolCallUpdate(callID, protocol.ToolCallFailed, &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command, ExitCode: &code, Output: "main.go:7:2: undefined: startServer\n"})
	}
}
