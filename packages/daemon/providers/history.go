//go:build !js

package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// HistoryReader is an optional interface implemented by providers that persist
// full conversation transcripts on disk and can hydrate them into Kaji's timeline
// when importing or resuming a historical session.
type HistoryReader interface {
	ReadSessionHistory(ctx context.Context, providerSessionID, cwd string) ([]protocol.TimelineItem, error)
}

// ReadSessionHistory parses Claude Code's ~/.claude/projects/*/<sessionID>.jsonl transcript
// into normalized Kaji timeline items (user, reasoning, tool calls paired with results, assistant).
func (c *ClaudeProvider) ReadSessionHistory(ctx context.Context, providerSessionID, cwd string) ([]protocol.TimelineItem, error) {
	if strings.TrimSpace(providerSessionID) == "" {
		return nil, nil
	}
	dir, err := configDir("claude", ".claude", c.conf.Env)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(dir, "projects")
	targetPath := findFileByName(root, providerSessionID+".jsonl")
	if targetPath == "" {
		return nil, nil
	}
	return parseClaudeJSONLFile(targetPath)
}

func parseClaudeJSONLFile(path string) ([]protocol.TimelineItem, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var items []protocol.TimelineItem
	toolIndex := make(map[string]int)

	lines := stdiorpc.NewLineReader(f)
	for raw := range lines.Lines() {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		var row map[string]any
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		rowType := firstString(row, "type")
		msg, _ := row["message"].(map[string]any)
		if msg == nil || claudeAside(row) {
			continue
		}
		role := firstString(msg, "role")
		if role == "" {
			role = rowType
		}

		switch role {
		case "user":
			switch content := msg["content"].(type) {
			case string:
				if txt := strings.TrimSpace(content); txt != "" {
					items = append(items, protocol.TimelineItem{
						Type: protocol.TimelineUserMessage,
						Text: txt,
					})
				}
			case []any:
				var textParts []string
				for _, rawBlock := range content {
					bm, ok := rawBlock.(map[string]any)
					if !ok {
						continue
					}
					switch firstString(bm, "type") {
					case "text":
						if t := strings.TrimSpace(firstString(bm, "text")); t != "" {
							textParts = append(textParts, t)
						}
					case "tool_result":
						callID := firstString(bm, "tool_use_id")
						isErr, _ := bm["is_error"].(bool)
						outText := extractBlockText(bm["content"])
						if idx, ok := toolIndex[callID]; ok {
							if items[idx].Detail == nil {
								items[idx].Detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown}
							}
							items[idx].Detail.Output = outText
							if isErr {
								items[idx].ToolStatus = protocol.ToolCallFailed
							} else {
								items[idx].ToolStatus = protocol.ToolCallCompleted
							}
						}
					}
				}
				if len(textParts) > 0 {
					items = append(items, protocol.TimelineItem{
						Type: protocol.TimelineUserMessage,
						Text: strings.Join(textParts, "\n"),
					})
				}
			}

		case "assistant":
			switch content := msg["content"].(type) {
			case string:
				if txt := strings.TrimSpace(content); txt != "" {
					items = append(items, protocol.TimelineItem{
						Type: protocol.TimelineAssistantMessage,
						Text: txt,
					})
				}
			case []any:
				var textParts []string
				for _, rawBlock := range content {
					bm, ok := rawBlock.(map[string]any)
					if !ok {
						continue
					}
					switch firstString(bm, "type") {
					case "thinking":
						if th := strings.TrimSpace(firstString(bm, "thinking", "text")); th != "" {
							items = append(items, protocol.TimelineItem{
								Type: protocol.TimelineReasoning,
								Text: th,
							})
						}
					case "tool_use":
						callID := firstString(bm, "id")
						toolName := firstString(bm, "name")
						inputMap, _ := bm["input"].(map[string]any)
						detail := normalizeToolDetail(toolName, inputMap)
						toolIndex[callID] = len(items)
						items = append(items, protocol.TimelineItem{
							Type:       protocol.TimelineToolCall,
							CallID:     callID,
							ToolName:   toolName,
							ToolStatus: protocol.ToolCallCompleted,
							Detail:     detail,
						})
					case "text":
						if t := strings.TrimSpace(firstString(bm, "text")); t != "" {
							textParts = append(textParts, t)
						}
					}
				}
				if len(textParts) > 0 {
					items = append(items, protocol.TimelineItem{
						Type: protocol.TimelineAssistantMessage,
						Text: strings.Join(textParts, "\n"),
					})
				}
			}
		}
	}
	return items, lines.Err()
}

// ReadSessionHistory parses the rollout file Codex keeps for a thread, ~/.codex/sessions/**/rollout-<time>-<thread>.jsonl, into Kaji's timeline items.
func (c *CodexProvider) ReadSessionHistory(ctx context.Context, providerSessionID, cwd string) ([]protocol.TimelineItem, error) {
	id := codexThreadID(strings.TrimSpace(providerSessionID))
	if id == "" {
		return nil, nil
	}
	root, err := codexSessionsDir(c.conf.Env)
	if err != nil {
		return nil, err
	}
	targetPath := findFile(root, func(name string) bool { return name == id+".jsonl" || strings.HasSuffix(name, "-"+id+".jsonl") })
	if targetPath == "" {
		return nil, nil
	}
	return parseCodexJSONLFile(targetPath)
}

// parseCodexJSONLFile reads a rollout file. Codex writes what the model was sent and answered (response_item) and, next to it, what the user sees (event_msg), so most messages are there twice, and the model's copy also has the project's instructions and the environment as user messages. Which kinds of events a file has depends on the version that wrote it: it shows the events, and from the model's copy only the kinds of messages without any event and the tool calls without one of their own.
func parseCodexJSONLFile(path string) ([]protocol.TimelineItem, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var items []protocol.TimelineItem
	var fromModel []bool
	hasEvents := make(map[protocol.TimelineItemType]bool)
	callEvents := make(map[string]bool)
	toolIndex := make(map[string]int)
	add := func(model bool, it protocol.TimelineItem) {
		if it.Type != protocol.TimelineToolCall && it.Text == "" {
			return
		}
		if !model && it.Type != protocol.TimelineToolCall {
			hasEvents[it.Type] = true
		} else if !model && it.CallID != "" { // messages have no id either
			callEvents[it.CallID] = true
		}
		items = append(items, it)
		fromModel = append(fromModel, model)
	}
	addTool := func(item map[string]any) {
		if name, status, detail, ok := codexToolItem(item); ok {
			add(false, protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: firstString(item, "id"), ToolName: name, ToolStatus: status, Detail: detail})
		}
	}

	lines := stdiorpc.NewLineReader(f)
	for raw := range lines.Lines() {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		var row map[string]any
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		payload, _ := row["payload"].(map[string]any)
		switch firstString(row, "type") {
		case "response_item":
			switch firstString(payload, "type") {
			case "message":
				txt := extractCodexMessageContent(payload["content"])
				switch firstString(payload, "role") {
				case "user":
					add(true, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: txt})
				case "assistant":
					add(true, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt})
				}
			case "reasoning":
				add(true, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: extractCodexMessageContent(payload["summary"])})
			case "function_call":
				callID := firstString(payload, "call_id", "id")
				name := firstString(payload, "name")
				var argsMap map[string]any
				if argStr, ok := payload["arguments"].(string); ok {
					_ = json.Unmarshal([]byte(argStr), &argsMap)
				}
				detail := normalizeToolDetail(name, argsMap)
				if detail.Type == protocol.ToolDetailShell && detail.Command == "" {
					// exec_command calls it cmd, and the older shell tool lists its arguments.
					command := argsMap["command"]
					if command == nil {
						command = argsMap["cmd"]
					}
					detail.Command = codexCommand(command)
				}
				toolIndex[callID] = len(items)
				add(true, protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					CallID:     callID,
					ToolName:   name,
					ToolStatus: protocol.ToolCallCompleted,
					Detail:     detail,
				})
			case "function_call_output":
				if idx, ok := toolIndex[firstString(payload, "call_id")]; ok {
					items[idx].Detail.Output = extractBlockText(payload["output"])
				}
			}

		case "event_msg":
			switch firstString(payload, "type") {
			case "user_message":
				add(false, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: strings.TrimSpace(firstString(payload, "message", "text"))})
			case "agent_message":
				add(false, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: strings.TrimSpace(firstString(payload, "message", "text"))})
			case "agent_reasoning":
				add(false, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: strings.TrimSpace(firstString(payload, "text"))})
			case "item_completed":
				item, _ := payload["item"].(map[string]any)
				switch firstString(item, "type") {
				case "UserMessage":
					add(false, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: extractCodexMessageContent(item["content"])})
				case "AgentMessage":
					add(false, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: extractCodexMessageContent(item["content"])})
				case "Reasoning":
					var parts []string
					if summary, ok := item["summary_text"].([]any); ok {
						for _, p := range summary {
							if s, _ := p.(string); s != "" {
								parts = append(parts, s)
							}
						}
					}
					add(false, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: strings.TrimSpace(strings.Join(parts, "\n"))})
				default:
					addTool(item)
				}
			}

		case "item.completed":
			item, _ := row["item"].(map[string]any)
			txt := strings.TrimSpace(firstString(item, "text"))
			switch firstString(item, "type") {
			case "user_message":
				add(false, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: txt})
			case "agent_message":
				add(false, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt})
			case "reasoning":
				add(false, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: txt})
			default:
				addTool(item)
			}
		}
	}
	shown := items[:0]
	for i, it := range items {
		if !fromModel[i] || !hasEvents[it.Type] && !callEvents[it.CallID] {
			shown = append(shown, it)
		}
	}
	return shown, lines.Err()
}

// ReadSessionHistory reads a Pi / OMP JSONL session file into Kaji timeline items.
func (p *PiRPCProvider) ReadSessionHistory(ctx context.Context, providerSessionID, cwd string) ([]protocol.TimelineItem, error) {
	if strings.TrimSpace(providerSessionID) == "" {
		return nil, nil
	}
	path := providerSessionID
	if _, err := os.Stat(path); err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return nil, nil
		}
		dirName := p.spec.SessionDirName
		if dirName == "" {
			dirName = ".pi"
		}
		path = findFileByName(filepath.Join(home, dirName), providerSessionID+".jsonl")
		if path == "" {
			return nil, nil
		}
	}
	return parsePiJSONLFile(path)
}

func parsePiJSONLFile(path string) ([]protocol.TimelineItem, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var items []protocol.TimelineItem
	lines := stdiorpc.NewLineReader(f)
	for line := range lines.Lines() {
		var row map[string]any
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		if firstString(row, "type") != "message" {
			continue
		}
		msg, _ := row["message"].(map[string]any)
		if msg == nil {
			continue
		}
		role := firstString(msg, "role")
		txt := extractCodexMessageContent(msg["content"])
		if txt == "" {
			continue
		}
		switch role {
		case "user":
			items = append(items, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: txt})
		case "assistant":
			items = append(items, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt})
		}
	}
	return items, lines.Err()
}

func findFileByName(root, target string) string {
	return findFile(root, func(name string) bool { return name == target })
}

func findFile(root string, match func(name string) bool) string {
	var found string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || found != "" {
			return nil
		}
		if match(d.Name()) {
			found = p
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

func extractBlockText(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, elem := range c {
			if m, ok := elem.(map[string]any); ok {
				if t := firstString(m, "text"); t != "" {
					parts = append(parts, t)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func extractCodexMessageContent(v any) string {
	switch c := v.(type) {
	case string:
		return strings.TrimSpace(c)
	case []any:
		var parts []string
		for _, elem := range c {
			if m, ok := elem.(map[string]any); ok {
				if t := strings.TrimSpace(firstString(m, "text", "input_text", "output_text")); t != "" {
					parts = append(parts, t)
				}
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return ""
}
