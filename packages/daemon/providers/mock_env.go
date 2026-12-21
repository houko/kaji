//go:build !js

package providers

import (
	"context"
	"regexp"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoEchoPrompt is "echo $NAME" anywhere in a demo prompt.
var demoEchoPrompt = regexp.MustCompile(`(?i)\becho \$([A-Z_][A-Z0-9_]*)`)

// runDemoEcho prints an environment variable of the turn as a real agent running `echo $NAME` would, in a shell call's output and in its reply streamed in three pieces, so secret injection and redaction can be explored offline. It does nothing without an echo in the prompt.
func (m *MockProvider) runDemoEcho(ctx context.Context, req TurnRequest, sink EventSink) error {
	match := demoEchoPrompt.FindStringSubmatch(req.Prompt)
	if match == nil {
		return nil
	}
	name := match[1]
	value := req.Env[name]
	callID := "call-" + uuid.NewString()[:8]
	sink.OnToolCallStart(callID, "Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "echo $" + name})
	if err := m.sleep(ctx, m.StepDelay); err != nil {
		return err
	}
	code := 0
	sink.OnToolCallUpdate(callID, protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "echo $" + name, ExitCode: &code, Output: value + "\n"})
	third := len(value) / 3
	for _, piece := range []string{"`" + name + "` is " + value[:third], value[third : 2*third], value[2*third:] + ".\n\n"} {
		sink.OnAssistantDelta(piece)
		if err := m.sleep(ctx, m.StepDelay/2); err != nil {
			return err
		}
	}
	return nil
}
