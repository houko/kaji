//go:build !js

package providers

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type mockBackground struct {
	reporter BackgroundReporter
	items    []BackgroundWorkInput
}

// runDemoBackgroundWork delegates a survey to a demo subagent and leaves a stoppable background shell running after the turn, so the background work and subagent tracks can be explored offline.
func (m *MockProvider) runDemoBackgroundWork(ctx context.Context, req TurnRequest, sink EventSink, entries []string) error {
	reporter := req.Background
	if reporter == nil {
		return nil
	}
	subID := "demo-sub-" + uuid.NewString()[:6]
	const task = "Survey workspace layout"
	sink.OnToolCallStart(subID, "Task", &protocol.ToolCallDetail{Type: protocol.ToolDetailSubAgent, SubAgentID: subID, Description: task})
	reporter.OnSubagent(SubagentEvent{Type: SubagentUpsert, ID: subID, Title: "Explore", Description: task, Status: protocol.ProviderSubagentRunning, ToolCallID: subID, Cwd: req.Cwd, Subtitle: "kaji-fast"})
	reporter.OnSubagent(SubagentEvent{Type: SubagentTimeline, ID: subID, Item: &protocol.TimelineItem{Type: protocol.TimelineReasoning, ID: subID + "-r1", Text: "Listing top-level files before reading any of them."}})
	scanID := subID + "-scan"
	scan := &protocol.TimelineItem{Type: protocol.TimelineToolCall, ID: scanID, CallID: scanID, ToolName: "Glob", ToolStatus: protocol.ToolCallRunning, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: "*", FilePath: req.Cwd}}
	reporter.OnSubagent(SubagentEvent{Type: SubagentTimeline, ID: subID, Item: scan})
	if err := m.sleep(ctx, m.StepDelay); err != nil {
		reporter.OnSubagent(SubagentEvent{Type: SubagentUpsert, ID: subID, Status: protocol.ProviderSubagentCanceled})
		return err
	}
	done := *scan
	done.ToolStatus = protocol.ToolCallCompleted
	done.Detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: "*", FilePath: req.Cwd, Output: fmt.Sprintf("%d entries", len(entries))}
	reporter.OnSubagent(SubagentEvent{Type: SubagentTimeline, ID: subID, Item: &done})
	report := fmt.Sprintf("Found %d top-level entries; main.go holds the greeting helper.", len(entries))
	reporter.OnSubagent(SubagentEvent{Type: SubagentTimeline, ID: subID, Item: &protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: subID + "-report", Text: report}})
	reporter.OnSubagent(SubagentEvent{Type: SubagentUpsert, ID: subID, Status: protocol.ProviderSubagentCompleted})
	sink.OnToolCallUpdate(subID, protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailPlainText, Output: report})

	m.bgMu.Lock()
	if m.bg == nil {
		m.bg = make(map[string]*mockBackground)
	}
	state := m.bg[req.SessionID]
	if state == nil {
		state = &mockBackground{}
		m.bg[req.SessionID] = state
	}
	state.reporter = reporter
	state.items = []BackgroundWorkInput{{
		ID:          "demo-watch",
		Kind:        protocol.BackgroundWorkKindShell,
		Description: "Watch test suite",
		Command:     "go test ./... -run Watch -count=1",
		CanStop:     true,
	}}
	items := append([]BackgroundWorkInput(nil), state.items...)
	m.bgMu.Unlock()
	reporter.OnBackgroundWork(items)
	return nil
}

// StopBackgroundWork stops a demo background item.
func (m *MockProvider) StopBackgroundWork(_ context.Context, sessionID, itemID string) error {
	m.bgMu.Lock()
	state := m.bg[sessionID]
	if state == nil {
		m.bgMu.Unlock()
		return errors.New("background work is no longer available")
	}
	next := state.items[:0]
	found := false
	for _, it := range state.items {
		if it.ID == itemID {
			found = true
			continue
		}
		next = append(next, it)
	}
	state.items = next
	items := append([]BackgroundWorkInput(nil), next...)
	reporter := state.reporter
	m.bgMu.Unlock()
	if !found {
		return errors.New("background work is no longer available")
	}
	reporter.OnBackgroundWork(items)
	return nil
}

// CloseSession ends every demo background item of a session.
func (m *MockProvider) CloseSession(sessionID string) {
	m.bgMu.Lock()
	state := m.bg[sessionID]
	delete(m.bg, sessionID)
	m.bgMu.Unlock()
	if state != nil && len(state.items) > 0 {
		state.reporter.OnBackgroundWork(nil)
	}
}
