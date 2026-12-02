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
	"sort"
	"strings"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// OpenCodeProvider invokes the local `opencode` CLI in JSON streaming mode and
// discovers historical sessions from ~/.local/share/opencode.
type OpenCodeProvider struct {
	conf protocol.ProviderUserConf
}

func NewOpenCodeProvider(conf protocol.ProviderUserConf) *OpenCodeProvider {
	return &OpenCodeProvider{conf: conf}
}

func (o *OpenCodeProvider) ID() string { return "opencode" }

func (o *OpenCodeProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsSessionListing:     true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
		SupportsRewindConversation: true,
		SupportsRewindBoth:         true,
	}
}

func (o *OpenCodeProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	bin, ok := lookupBinary(o.conf.BinaryPath, "opencode")
	status := protocol.ProviderStatusUnavailable
	if ok {
		status = protocol.ProviderStatusReady
	}
	return protocol.ProviderSnapshotEntry{
		Provider:       "opencode",
		Label:          "OpenCode",
		Description:    "OpenCode open-source coding agent",
		DocsURL:        "https://opencode.ai",
		InstallCommand: "curl -fsSL https://opencode.ai/install | bash",
		Source:         "builtin",
		Status:         status,
		Enabled:        true,
		BinaryPath:     bin,
		Version:        probeBinaryVersion(ctx, bin),
		FetchedAt:      nowISO(),
		DefaultModeID:  "build",
		Modes: []protocol.AgentMode{
			{ID: "build", Label: "Build", Description: "Full coding and editing access"},
			{ID: "plan", Label: "Plan", Description: "Read-only exploration and planning"},
		},
		Models: []protocol.AgentModelDefinition{
			{Provider: "opencode", ID: "default", Label: "Configured Default", IsDefault: true, IsSelectable: true},
			{Provider: "opencode", ID: "anthropic/claude-sonnet-4-6", Label: "Claude Sonnet 4.6", IsSelectable: true},
			{Provider: "opencode", ID: "openai/gpt-5", Label: "GPT-5", IsSelectable: true},
		},
	}
}

func (o *OpenCodeProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	bin, ok := lookupBinary(o.conf.BinaryPath, "opencode")
	if !ok {
		return TurnResult{}, errors.New("opencode CLI not found on PATH; install OpenCode or choose another provider")
	}

	args := []string{"run", "--format", "json"}
	if req.Model != "" && req.Model != "default" {
		args = append(args, "--model", req.Model)
	}
	if req.Resume != nil && req.Resume.SessionID != "" {
		args = append(args, "--session", req.Resume.SessionID)
	}
	if req.Mode == "plan" {
		args = append(args, "--agent", "plan")
	}
	prompt := appendAttachmentsToPrompt(req.Prompt, req.Attachments)
	if req.SystemPrompt != "" {
		prompt = "<system-instructions>\n" + req.SystemPrompt + "\n</system-instructions>\n\n" + prompt
	}
	args = append(args, prompt)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = req.Cwd
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return TurnResult{}, fmt.Errorf("start opencode: %w", err)
	}

	var result TurnResult
	seenTools := make(map[string]bool)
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
		if sid, _ := ev["sessionID"].(string); sid != "" {
			result.Persistence = &protocol.AgentPersistenceHandle{Provider: "opencode", SessionID: sid}
		} else if sid, _ := ev["session_id"].(string); sid != "" {
			result.Persistence = &protocol.AgentPersistenceHandle{Provider: "opencode", SessionID: sid}
		}
		evType, _ := ev["type"].(string)
		part, _ := ev["part"].(map[string]any)
		switch evType {
		case "text":
			if part != nil {
				if txt, _ := part["text"].(string); txt != "" {
					sink.OnAssistantDelta(txt)
					result.LastText += txt
				}
			} else if txt, _ := ev["text"].(string); txt != "" {
				sink.OnAssistantDelta(txt)
				result.LastText += txt
			}
		case "reasoning":
			if part != nil {
				if txt, _ := part["text"].(string); txt != "" {
					sink.OnReasoningDelta(txt)
				}
			}
		case "tool_use", "tool":
			if part != nil {
				callID, _ := part["callID"].(string)
				toolName, _ := part["tool"].(string)
				if callID == "" {
					callID = toolName
				}
				state, _ := part["state"].(map[string]any)
				var rawInput map[string]any
				var outText, stStr string
				if state != nil {
					rawInput, _ = state["input"].(map[string]any)
					outText, _ = state["output"].(string)
					stStr, _ = state["status"].(string)
				}
				detail := normalizeToolDetail(toolName, rawInput)
				if outText != "" {
					detail.Output = outText
				}
				if !seenTools[callID] {
					seenTools[callID] = true
					sink.OnToolCallStart(callID, toolName, detail)
				}
				switch stStr {
				case "completed":
					sink.OnToolCallUpdate(callID, protocol.ToolCallCompleted, detail)
				case "error", "failed":
					sink.OnToolCallUpdate(callID, protocol.ToolCallFailed, detail)
				}
			}
		case "step_finish":
			if part != nil {
				if tokens, ok := part["tokens"].(map[string]any); ok {
					u := protocol.AgentUsage{}
					if v, ok := tokens["input"].(float64); ok {
						u.InputTokens = int(v)
					}
					if v, ok := tokens["output"].(float64); ok {
						u.OutputTokens = int(v)
					}
					if cost, ok := part["cost"].(float64); ok {
						u.TotalCostUSD = cost
					}
					result.Usage = &u
					sink.OnUsage(u)
				}
			}
		}
	}

	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return result, fmt.Errorf("opencode: %s", msg)
	}
	return result, nil
}

func (o *OpenCodeProvider) ListSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil
	}
	root := filepath.Join(home, ".local", "share", "opencode", "storage", "session")
	var out []protocol.ProviderSessionSummary
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var meta struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			Directory string `json:"directory"`
			Time      struct {
				Updated int64 `json:"updated"`
			} `json:"time"`
		}
		if json.Unmarshal(b, &meta) != nil || meta.ID == "" {
			return nil
		}
		if cwd != "" && meta.Directory != "" && filepath.Clean(meta.Directory) != filepath.Clean(cwd) {
			return nil
		}
		title := strings.TrimSpace(meta.Title)
		if title == "" {
			title = "OpenCode session " + meta.ID[:min(8, len(meta.ID))]
		}
		ts := time.Now().UTC()
		if meta.Time.Updated > 0 {
			ts = time.UnixMilli(meta.Time.Updated).UTC()
		}
		out = append(out, protocol.ProviderSessionSummary{
			Provider:  "opencode",
			SessionID: meta.ID,
			Cwd:       meta.Directory,
			Title:     title,
			UpdatedAt: ts,
		})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	if len(out) > 25 {
		out = out[:25]
	}
	return out, nil
}
