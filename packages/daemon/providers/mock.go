//go:build !js

package providers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MockProvider is a deterministic, zero-dependency coding agent built into Kaji
// for instant interactive exploration, offline demos, and E2E testing.
type MockProvider struct {
	StepDelay time.Duration

	bgMu sync.Mutex
	bg   map[string]*mockBackground

	// compacted marks sessions whose demo context was compacted since a prompt last overflowed it, and contextUsed is the context each session's last turn left (see mock_compact.go).
	compactMu   sync.Mutex
	compacted   map[string]bool
	contextUsed map[string]int
}

func NewMockProvider() *MockProvider {
	return &MockProvider{StepDelay: 45 * time.Millisecond}
}

func (m *MockProvider) ID() string { return "demo" }

func (m *MockProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsSessionListing:     true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
		SupportsRewindConversation: true,
		SupportsCompaction:         true,
	}
}

var defaultMockModels = []protocol.AgentModelDefinition{
	{
		Provider:               "demo",
		ID:                     "kaji-fast",
		Label:                  "Kaji Demo Fast",
		IsDefault:              true,
		IsSelectable:           true,
		ContextWindowMaxTokens: demoContextWindow,
		ThinkingOptions: []protocol.AgentSelectOption{
			{ID: "low", Label: "Low"},
			{ID: "medium", Label: "Medium", IsDefault: true},
			{ID: "high", Label: "High"},
		},
		DefaultThinkingOptionID: "medium",
	},
	{
		Provider:               "demo",
		ID:                     "kaji-careful",
		Label:                  "Kaji Demo Careful",
		IsSelectable:           true,
		ContextWindowMaxTokens: demoContextWindow,
	},
}

func (m *MockProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{
		Provider:       "demo",
		Label:          "Kaji Demo Agent",
		Description:    "Built-in local coding agent for instant workspace previews and tests",
		Source:         "builtin",
		Status:         protocol.ProviderStatusReady,
		Enabled:        true,
		FetchedAt:      nowISO(),
		DefaultModeID:  "default",
		Modes:          defaultModes(),
		ModelsComplete: true,
		Models:         defaultMockModels,
	}
}

func (m *MockProvider) sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (m *MockProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	// The demo agent keeps no memory between turns, so chat history handed to a forked, rewound or switched session only gets in the way of its prompt keywords.
	req.Prompt = stripChatHistoryHandoff(req.Prompt)
	words, _, spoken := strings.Cut(req.Prompt, "\n\n"+VoiceCallTag)
	req.Prompt = words
	if reply := studioDemo(req.Prompt); reply != "" {
		if err := m.sleep(ctx, 8*m.StepDelay); err != nil {
			return TurnResult{}, err
		}
		sink.OnAssistantDelta(reply)
		return TurnResult{LastText: reply}, nil
	}
	// A goal turn is answered for its objective, and the verdict closes the reply.
	goal, isGoal := parseDemoGoal(req.Prompt)
	if isGoal {
		req.Prompt = goal.objective
	}

	// The demo account hits its usage limit on request, so the reset banner and automatic continuation can be explored without a subscription.
	if strings.Contains(strings.ToLower(req.Prompt), "usage limit") {
		reset := time.Now().Add(2 * time.Hour).Truncate(time.Minute)
		return TurnResult{}, &UsageLimitError{Message: "You've hit your limit · resets " + reset.Local().Format("3:04pm"), ResetAt: reset}
	}
	if m.demoOverflow(req.SessionID, req.Prompt) {
		return TurnResult{}, errors.New(demoContextOverflowed)
	}
	if req.Resume != nil && strings.Contains(strings.ToLower(req.Prompt), demoLostSessionPrompt) {
		return TurnResult{}, &SessionLostError{Message: "The demo agent no longer has this conversation."}
	}
	if err := m.runDemoOutage(ctx, req, sink); err != nil {
		// A turn that already said something is only continued in a conversation the agent can resume.
		return TurnResult{Persistence: &protocol.SessionPersistenceHandle{Provider: "demo", ProviderSessionID: "demo-" + req.SessionID}}, err
	}

	if text, err := m.runDemoCanvas(ctx, req, sink); err != nil {
		return TurnResult{}, err
	} else if text != "" {
		sink.OnAssistantDelta(text)
		return TurnResult{LastText: text}, nil
	}

	if err := m.runDemoRepeat(ctx, req, sink); err != nil {
		return TurnResult{}, err
	}
	if err := m.runDemoFiles(ctx, req, sink); err != nil {
		return TurnResult{}, err
	}

	// 1. Stream reasoning.
	sink.OnReasoningDelta("Inspecting workspace files in " + filepath.Base(req.Cwd) + " and planning minimal changes.")
	if err := m.sleep(ctx, m.StepDelay); err != nil {
		return TurnResult{}, err
	}

	// 2. Emit todo list.
	sink.OnTodos([]protocol.TodoItem{
		{ID: "t1", Content: "Inspect workspace structure", Status: "in_progress"},
		{ID: "t2", Content: "Draft solution and verify checks", Status: "pending"},
	})

	// 3. Emit a real workspace read/scan tool call.
	callID := "call-" + uuid.NewString()[:8]
	entries, _ := os.ReadDir(req.Cwd)
	var names []string
	for i, e := range entries {
		if i >= 12 {
			break
		}
		n := e.Name()
		if e.IsDir() {
			n += "/"
		}
		names = append(names, n)
	}
	sink.OnToolCallStart(callID, "Search", &protocol.ToolCallDetail{
		Type:     protocol.ToolDetailSearch,
		FilePath: req.Cwd,
		Query:    "*",
	})
	if err := m.sleep(ctx, m.StepDelay); err != nil {
		return TurnResult{}, err
	}
	sink.OnToolCallUpdate(callID, protocol.ToolCallCompleted, &protocol.ToolCallDetail{
		Type:     protocol.ToolDetailSearch,
		FilePath: req.Cwd,
		Query:    "*",
		Output:   strings.Join(names, "\n"),
	})

	// 4. Optional structured question or plan approval or tool permission prompt.
	lowPrompt := strings.ToLower(req.Prompt)
	if strings.Contains(lowPrompt, "hang forever") {
		// A command that never returns nor reports demonstrates the turn stall watchdog.
		sink.OnToolCallStart("call-"+uuid.NewString()[:8], "Bash", &protocol.ToolCallDetail{
			Type:    protocol.ToolDetailShell,
			Command: "tail -f build.log",
		})
		<-ctx.Done()
		return TurnResult{}, ctx.Err()
	}
	if strings.Contains(lowPrompt, "background") {
		if err := m.runDemoBackgroundWork(ctx, req, sink, names); err != nil {
			return TurnResult{}, err
		}
	}
	extraNotes := ""
	if req.AskQuestion != nil && strings.Contains(lowPrompt, "question") {
		ans, err := req.AskQuestion(ctx, protocol.SessionQuestionRequest{
			ID:        "qst-" + uuid.NewString()[:8],
			SessionID: req.SessionID,
			Kind:      "question",
			Title:     "Clarify architecture preference",
			Questions: []protocol.SessionQuestionItem{
				{
					Header:   "Storage",
					Question: "Which persistence backend should we target?",
					Options: []protocol.SessionQuestionOption{
						{Label: "SQLite WAL", Description: "Zero-config embedded local database"},
						{Label: "PostgreSQL", Description: "External multi-node relational store"},
					},
				},
			},
			CreatedAt: time.Now().UTC(),
		})
		if err != nil {
			return TurnResult{}, err
		}
		for k, v := range ans.Answers {
			extraNotes += fmt.Sprintf("\n- Selected **%s**: `%s`", k, v)
		}
	}
	if req.AskQuestion != nil && strings.Contains(lowPrompt, "plan") {
		ans, err := req.AskQuestion(ctx, protocol.SessionQuestionRequest{
			ID:        "plan-" + uuid.NewString()[:8],
			SessionID: req.SessionID,
			Kind:      "plan",
			Title:     "Implementation Plan",
			PlanText:  "1. Inspect workspace modules and add unit tests\n2. Refactor handler with clean error wrapping\n3. Run full test suite and verify diff",
			CreatedAt: time.Now().UTC(),
		})
		if err != nil {
			return TurnResult{}, err
		}
		if !ans.Approved {
			reply := "Plan paused for revision. Feedback noted: " + ans.Feedback
			sink.OnAssistantDelta(reply)
			return TurnResult{LastText: reply}, nil
		}
		extraNotes += "\n- Plan approved and executed"
	}

	// Emit a rich Edit tool call with real OldString/NewString diff for inspectable tool cards.
	editID := "call-" + uuid.NewString()[:8]
	sink.OnToolCallStart(editID, "Edit", &protocol.ToolCallDetail{
		Type:      protocol.ToolDetailEdit,
		FilePath:  "main.go",
		OldString: "func greet(name string) string {\n\treturn \"Hello\"\n}",
		NewString: "func greet(name string) string {\n\tif name == \"\" {\n\t\tname = \"Kaji\"\n\t}\n\treturn fmt.Sprintf(\"Hello, %s!\", name)\n}",
	})
	sink.OnToolCallUpdate(editID, protocol.ToolCallCompleted, &protocol.ToolCallDetail{
		Type:      protocol.ToolDetailEdit,
		FilePath:  "main.go",
		OldString: "func greet(name string) string {\n\treturn \"Hello\"\n}",
		NewString: "func greet(name string) string {\n\tif name == \"\" {\n\t\tname = \"Kaji\"\n\t}\n\treturn fmt.Sprintf(\"Hello, %s!\", name)\n}",
		Output:    "Updated main.go (+3 -1 lines)",
	})

	if (req.AskPermission != nil || req.AskPermissionResponse != nil) && req.Mode != "full-access" &&
		(strings.Contains(lowPrompt, "permission") || strings.Contains(lowPrompt, "deploy") || strings.Contains(lowPrompt, "run shell") || strings.Contains(lowPrompt, "publish")) {
		permReq := protocol.SessionPermissionRequest{
			ID:          "perm-" + uuid.NewString()[:8],
			SessionID:   req.SessionID,
			ToolName:    "Bash",
			Title:       "Run verification command",
			Description: "Execute verification script inside workspace",
			Command:     "git status --short",
			CreatedAt:   time.Now().UTC(),
		}
		if strings.Contains(lowPrompt, "publish") {
			// A release step no static policy approves, for exercising auto review.
			permReq.Title, permReq.Description, permReq.Command = "Publish package", "Publish the package to the registry", "npm publish --access public"
		}
		resp, err := req.AskPermissionDetailed(ctx, permReq)
		if err != nil {
			return TurnResult{}, err
		}
		if cmd, ok := resp.UpdatedInput["command"].(string); ok && strings.TrimSpace(cmd) != "" {
			permReq.Command = cmd
		}
		shellID := "call-" + uuid.NewString()[:8]
		if resp.Decision == protocol.PermissionDeny {
			denied := "Denied by user"
			if msg := strings.TrimSpace(resp.Message); msg != "" {
				denied = "Denied by user: " + msg
			}
			sink.OnToolCallStart(shellID, "Bash", &protocol.ToolCallDetail{
				Type:    protocol.ToolDetailShell,
				Command: permReq.Command,
			})
			sink.OnToolCallUpdate(shellID, protocol.ToolCallCanceled, &protocol.ToolCallDetail{
				Type:    protocol.ToolDetailShell,
				Command: permReq.Command,
				Output:  denied,
			})
			reply := "Permission was denied for `" + permReq.Command + "`. Let me know if you want a read-only alternative."
			sink.OnAssistantDelta(reply)
			return TurnResult{LastText: reply}, nil
		}
		code := 0
		sink.OnToolCallStart(shellID, "Bash", &protocol.ToolCallDetail{
			Type:    protocol.ToolDetailShell,
			Command: permReq.Command,
		})
		sink.OnToolCallUpdate(shellID, protocol.ToolCallCompleted, &protocol.ToolCallDetail{
			Type:     protocol.ToolDetailShell,
			Command:  permReq.Command,
			ExitCode: &code,
			Output:   "On branch main — verified cleanly.",
		})
	}

	if strings.Contains(lowPrompt, "chart") {
		if err := m.runDemoVisual(ctx, req, sink); err != nil {
			return TurnResult{}, err
		}
	}
	if err := m.runDemoEcho(ctx, req, sink); err != nil {
		return TurnResult{}, err
	}
	if base, ok := demoRestackBase(req.Prompt); ok {
		if err := m.runDemoRestack(ctx, req, sink, base); err != nil {
			return TurnResult{}, err
		}
	}
	if host, ok := demoMoveHost(req.Prompt); ok {
		if err := m.runDemoMove(ctx, req, sink, host); err != nil {
			return TurnResult{}, err
		}
	}

	// 5. Update todos to completed.
	sink.OnTodos([]protocol.TodoItem{
		{ID: "t1", Content: "Inspect workspace structure", Status: "completed"},
		{ID: "t2", Content: "Draft solution and verify checks", Status: "completed"},
	})

	// 6. Stream final Markdown response.
	summary := fmt.Sprintf(
		"### Analysis for `%s`\n\nReceived prompt: **%s**\n\n- Workspace root: `%s` (%d top-level entries inspected)\n- Mode: `%s` · Model: `%s`%s\n\n```go\n// Ready for follow-up edits, terminal checks, or diff review.\n```\n",
		filepath.Base(req.Cwd),
		strings.TrimSpace(req.Prompt),
		req.Cwd,
		len(entries),
		nonEmpty(req.Mode, "default"),
		nonEmpty(req.Model, "kaji-fast"),
		extraNotes,
	)
	if isGoal {
		summary += goal.verdict()
	}
	chunks := strings.SplitAfter(summary, "\n")
	if spoken {
		summary = fmt.Sprintf("I heard: %s I looked through %d files and folders in this workspace. What should I do next?", strings.TrimSpace(req.Prompt), len(entries))
		chunks = strings.SplitAfter(summary, " ")
	}
	for _, ch := range chunks {
		sink.OnAssistantDelta(ch)
		if err := m.sleep(ctx, m.StepDelay/2); err != nil {
			return TurnResult{}, err
		}
	}
	usage := protocol.SessionUsage{
		InputTokens:            420,
		OutputTokens:           len(summary) / 4,
		ContextWindowMaxTokens: demoContextWindow,
		ContextWindowUsed:      m.demoContextUsage(req.SessionID, req.Prompt, 420+len(summary)/4),
	}
	sink.OnUsage(usage)
	return TurnResult{
		Persistence: &protocol.SessionPersistenceHandle{
			Provider:          "demo",
			ProviderSessionID: "demo-" + req.SessionID,
		},
		Usage:    &usage,
		LastText: summary,
	}, nil
}

// RewindConversation keeps the demo session: the demo agent remembers nothing between turns, so there is nothing to remove.
func (m *MockProvider) RewindConversation(ctx context.Context, req RewindRequest) (*protocol.SessionPersistenceHandle, error) {
	if req.ProviderSession == nil {
		return nil, ErrRewindUnsupported
	}
	return req.ProviderSession, nil
}

func (m *MockProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}
