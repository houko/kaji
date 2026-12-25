//go:build !js

package providers

import (
	"context"
	"errors"
	"strings"
)

// demoOutagePrompt in a demo prompt makes the demo agent give up on its model service once, so the wait before the next try can be seen without a real outage.
const demoOutagePrompt = "during an outage"

// demoLostSessionPrompt in a demo prompt makes the demo agent forget the conversation once, so starting over with the chat history can be seen without deleting an agent's files.
const demoLostSessionPrompt = "after a long break"

func (m *MockProvider) runDemoOutage(ctx context.Context, req TurnRequest, sink EventSink) error {
	if !strings.Contains(strings.ToLower(req.Prompt), demoOutagePrompt) {
		return nil
	}
	sink.OnAssistantDelta("I'll look at the failing test first.")
	if err := m.sleep(ctx, m.StepDelay); err != nil {
		return err
	}
	return errors.New("API Error: 529 Overloaded")
}
