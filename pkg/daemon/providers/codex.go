//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

// CodexProvider wraps OpenAI's Codex CLI (`codex exec --json`) and scans ~/.codex/sessions.
type CodexProvider struct {
	conf protocol.ProviderUserConf
}

func NewCodexProvider(conf protocol.ProviderUserConf) *CodexProvider {
	return &CodexProvider{conf: conf}
}

func (c *CodexProvider) ID() string { return "codex" }

func (c *CodexProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsSessionListing:     true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
	}
}

func (c *CodexProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	bin, ok := lookupBinary(c.conf.BinaryPath, "codex")
	status := protocol.ProviderStatusUnavailable
	if ok {
		status = protocol.ProviderStatusReady
	}
	effort := []protocol.AgentSelectOption{
		{ID: "low", Label: "Low"},
		{ID: "medium", Label: "Medium", IsDefault: true},
		{ID: "high", Label: "High"},
	}
	return protocol.ProviderSnapshotEntry{
		Provider:      "codex",
		Label:         "Codex",
		Description:   "OpenAI Codex CLI coding agent",
		DocsURL:       "https://github.com/openai/codex",
		Source:        "builtin",
		Status:        status,
		Enabled:       true,
		BinaryPath:    bin,
		FetchedAt:     nowISO(),
		DefaultModeID: "default",
		Modes:         defaultModes(),
		Models: []protocol.AgentModelDefinition{
			{Provider: "codex", ID: "gpt-5.4", Label: "GPT-5.4", IsDefault: true, IsSelectable: true, ContextWindowMaxTokens: 256000, ThinkingOptions: effort, DefaultThinkingOptionID: "medium"},
			{Provider: "codex", ID: "gpt-5.3-codex", Label: "GPT-5.3 Codex", IsSelectable: true, ContextWindowMaxTokens: 256000, ThinkingOptions: effort, DefaultThinkingOptionID: "medium"},
		},
	}
}

func (c *CodexProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	bin, ok := lookupBinary(c.conf.BinaryPath, "codex")
	if !ok {
		return TurnResult{}, errors.New("codex CLI not found on PATH; install Codex or choose another provider")
	}
	args := []string{"exec", "--json"}
	if req.Model != "" {
		args = append(args, "-m", req.Model)
	}
	switch req.Mode {
	case "plan":
		args = append(args, "--sandbox", "read-only")
	case "full-access":
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	}
	args = append(args, req.Prompt)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = req.Cwd
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		return TurnResult{}, fmt.Errorf("start codex: %w", err)
	}

	var result TurnResult
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			sink.OnAssistantDelta(line + "\n")
			result.LastText += line + "\n"
			continue
		}
		if tid, _ := ev["thread_id"].(string); tid != "" {
			result.Persistence = &protocol.AgentPersistenceHandle{Provider: "codex", SessionID: tid}
		}
		typ, _ := ev["type"].(string)
		switch typ {
		case "item.completed", "item.updated":
			item, _ := ev["item"].(map[string]any)
			itype, _ := item["type"].(string)
			switch itype {
			case "reasoning":
				if txt, _ := item["text"].(string); txt != "" {
					sink.OnReasoningDelta(txt)
				}
			case "agent_message":
				if txt, _ := item["text"].(string); txt != "" {
					sink.OnAssistantDelta(txt)
					result.LastText = txt
				}
			case "command_execution":
				id, _ := item["id"].(string)
				cmdStr, _ := item["command"].(string)
				outStr, _ := item["aggregated_output"].(string)
				detail := &protocol.ToolCallDetail{
					Type:    protocol.ToolDetailShell,
					Command: cmdStr,
					Output:  outStr,
				}
				if typ == "item.updated" {
					sink.OnToolCallStart(id, "shell", detail)
				} else {
					sink.OnToolCallUpdate(id, protocol.ToolCallCompleted, detail)
				}
			}
		case "turn.completed":
			if u, ok := ev["usage"].(map[string]any); ok {
				usage := protocol.AgentUsage{}
				if v, ok := u["input_tokens"].(float64); ok {
					usage.InputTokens = int(v)
				}
				if v, ok := u["output_tokens"].(float64); ok {
					usage.OutputTokens = int(v)
				}
				result.Usage = &usage
				sink.OnUsage(usage)
			}
		}
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return result, fmt.Errorf("codex exited with error: %s", msg)
	}
	return result, nil
}

func (c *CodexProvider) ListSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	root := filepath.Join(home, ".codex", "sessions")
	var out []protocol.ProviderSessionSummary
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		sid := strings.TrimSuffix(d.Name(), ".jsonl")
		out = append(out, protocol.ProviderSessionSummary{
			Provider:  "codex",
			SessionID: sid,
			Title:     "Codex " + sid[:min(14, len(sid))],
			UpdatedAt: info.ModTime().UTC(),
		})
		if len(out) >= 30 {
			return filepath.SkipAll
		}
		return nil
	})
	return out, nil
}
