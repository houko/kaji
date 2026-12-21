//go:build !js

package providers

import (
	"github.com/yldm-ai/kaji/packages/protocol"
)

// openCodeChildTracker follows child sessions OpenCode's task tool spawns under the turn's session (session.info.parentID) and reports them as provider subagents with their own timelines.
type openCodeChildTracker struct {
	rootSessionID string
	cwd           string
	reporter      BackgroundReporter
	// children maps a child session id to its parent session id (the root or another child).
	children map[string]string
	status   map[string]protocol.ProviderSubagentStatus
}

func newOpenCodeChildTracker(rootSessionID, cwd string, reporter BackgroundReporter) *openCodeChildTracker {
	return &openCodeChildTracker{
		rootSessionID: rootSessionID,
		cwd:           cwd,
		reporter:      reporter,
		children:      make(map[string]string),
		status:        make(map[string]protocol.ProviderSubagentStatus),
	}
}

func (t *openCodeChildTracker) isChild(sessionID string) bool {
	_, ok := t.children[sessionID]
	return ok
}

// handle consumes events that belong to child sessions and reports whether it did.
func (t *openCodeChildTracker) handle(evType string, props map[string]any) bool {
	if t.reporter == nil {
		return false
	}
	switch evType {
	case "session.created", "session.updated":
		info, _ := props["info"].(map[string]any)
		id := firstString(info, "id")
		parent := firstString(info, "parentID", "parentId")
		if id == "" || parent == "" || (parent != t.rootSessionID && !t.isChild(parent)) {
			return false
		}
		t.children[id] = parent
		ev := SubagentEvent{Type: SubagentUpsert, ID: id, Title: firstString(info, "title"), Cwd: t.cwd}
		if parent != t.rootSessionID {
			ev.ParentSubagentID = parent
		}
		if _, seen := t.status[id]; !seen {
			t.status[id] = protocol.ProviderSubagentRunning
			ev.Status = protocol.ProviderSubagentRunning
		}
		if ev.Title == "" {
			ev.Title = "OpenCode subagent"
		}
		t.reporter.OnSubagent(ev)
		return true
	}

	sid := firstString(props, "sessionID", "sessionId")
	part, _ := props["part"].(map[string]any)
	if sid == "" && part != nil {
		sid = firstString(part, "sessionID")
	}
	if !t.isChild(sid) {
		return false
	}
	switch evType {
	case "message.part.updated":
		if item := openCodeChildItem(part); item != nil {
			t.reporter.OnSubagent(SubagentEvent{Type: SubagentTimeline, ID: sid, Item: item})
		}
	case "session.idle":
		t.settle(sid, protocol.ProviderSubagentCompleted)
	case "session.status":
		if st, ok := props["status"].(map[string]any); ok {
			switch firstString(st, "type") {
			case "idle":
				t.settle(sid, protocol.ProviderSubagentCompleted)
			case "busy":
				t.settle(sid, protocol.ProviderSubagentRunning)
			}
		}
	case "session.error":
		t.settle(sid, protocol.ProviderSubagentFailed)
	}
	return true
}

func (t *openCodeChildTracker) settle(id string, status protocol.ProviderSubagentStatus) {
	if t.status[id] == status {
		return
	}
	t.status[id] = status
	t.reporter.OnSubagent(SubagentEvent{Type: SubagentUpsert, ID: id, Status: status})
}

// cancelRunning marks children still running when the parent turn is aborted as canceled.
func (t *openCodeChildTracker) cancelRunning() {
	t.settleRunning(protocol.ProviderSubagentCanceled)
}

// settleRunning gives every child still marked running a terminal status. OpenCode's task tool waits for its child, so once the parent turn ends no child can still be working; without this a missed idle event would leave a subagent running forever.
func (t *openCodeChildTracker) settleRunning(status protocol.ProviderSubagentStatus) {
	if t.reporter == nil {
		return
	}
	for id, st := range t.status {
		if st == protocol.ProviderSubagentRunning {
			t.settle(id, status)
		}
	}
}

// linkTaskTool ties the parent's task tool call to the child session it spawned (state.metadata.sessionId).
func (t *openCodeChildTracker) linkTaskTool(callID string, state map[string]any, detail *protocol.ToolCallDetail) {
	meta, _ := state["metadata"].(map[string]any)
	childID := firstString(meta, "sessionId", "sessionID")
	if childID == "" {
		return
	}
	detail.SubAgentID = childID
	if t.reporter != nil && t.isChild(childID) {
		t.reporter.OnSubagent(SubagentEvent{Type: SubagentUpsert, ID: childID, ToolCallID: callID, Description: detail.Description})
	}
}

// openCodeChildItem maps a child session's message part onto a timeline entry keyed by the part id, so later updates of the same part replace it.
func openCodeChildItem(part map[string]any) *protocol.TimelineItem {
	if part == nil {
		return nil
	}
	partID := firstString(part, "id")
	if partID == "" {
		return nil
	}
	switch firstString(part, "type") {
	case "text":
		text := firstString(part, "text")
		if text == "" {
			return nil
		}
		return &protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: partID, Text: text}
	case "reasoning":
		text := firstString(part, "text")
		if text == "" {
			return nil
		}
		return &protocol.TimelineItem{Type: protocol.TimelineReasoning, ID: partID, Text: text}
	case "tool":
		callID := firstString(part, "callID", "id")
		name := firstString(part, "tool")
		state, _ := part["state"].(map[string]any)
		input, _ := state["input"].(map[string]any)
		detail := normalizeToolDetail(name, input)
		if out, _ := state["output"].(string); out != "" {
			detail.Output = out
		}
		status := protocol.ToolCallRunning
		switch firstString(state, "status") {
		case "completed":
			status = protocol.ToolCallCompleted
		case "error", "failed":
			status = protocol.ToolCallFailed
		}
		return &protocol.TimelineItem{Type: protocol.TimelineToolCall, ID: partID, CallID: callID, ToolName: name, ToolStatus: status, Detail: detail}
	}
	return nil
}
