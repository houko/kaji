//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// HistoryReader is an optional interface implemented by providers that persist
// full conversation transcripts on disk and can hydrate them into Kaji's timeline
// when importing or resuming a historical session.
type HistoryReader interface {
	ReadSessionHistory(ctx context.Context, sessionID, cwd string) ([]protocol.TimelineItem, error)
}

// ReadSessionHistory parses Claude Code's ~/.claude/projects/*/<sessionID>.jsonl transcript
// into normalized Kaji timeline items (user, reasoning, tool calls paired with results, assistant).
func (c *ClaudeProvider) ReadSessionHistory(ctx context.Context, sessionID, cwd string) ([]protocol.TimelineItem, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	root := filepath.Join(home, ".claude", "projects")
	targetPath := findFileByName(root, sessionID+".jsonl")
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

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var row map[string]any
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		rowType := firstString(row, "type")
		msg, _ := row["message"].(map[string]any)
		if msg == nil {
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
	return items, sc.Err()
}

// ReadSessionHistory parses Codex's ~/.codex/sessions/**/<sessionID>.jsonl transcript
// into normalized Kaji timeline items.
func (c *CodexProvider) ReadSessionHistory(ctx context.Context, sessionID, cwd string) ([]protocol.TimelineItem, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	root := filepath.Join(home, ".codex", "sessions")
	targetPath := findFileByName(root, sessionID+".jsonl")
	if targetPath == "" {
		return nil, nil
	}
	return parseCodexJSONLFile(targetPath)
}

func parseCodexJSONLFile(path string) ([]protocol.TimelineItem, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var items []protocol.TimelineItem
	toolIndex := make(map[string]int)

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var row map[string]any
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		rowType := firstString(row, "type")
		switch rowType {
		case "response_item":
			payload, _ := row["payload"].(map[string]any)
			if payload == nil {
				continue
			}
			ptype := firstString(payload, "type")
			switch ptype {
			case "message":
				role := firstString(payload, "role")
				txt := extractCodexMessageContent(payload["content"])
				if txt == "" {
					continue
				}
				if role == "user" {
					items = append(items, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: txt})
				} else if role == "assistant" {
					items = append(items, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt})
				}
			case "reasoning":
				if sum := extractCodexMessageContent(payload["summary"]); sum != "" {
					items = append(items, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: sum})
				}
			case "function_call":
				callID := firstString(payload, "call_id", "id")
				name := firstString(payload, "name")
				var argsMap map[string]any
				if argStr, ok := payload["arguments"].(string); ok {
					_ = json.Unmarshal([]byte(argStr), &argsMap)
				}
				toolIndex[callID] = len(items)
				items = append(items, protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					CallID:     callID,
					ToolName:   name,
					ToolStatus: protocol.ToolCallCompleted,
					Detail:     normalizeToolDetail(name, argsMap),
				})
			case "function_call_output":
				callID := firstString(payload, "call_id")
				outText := firstString(payload, "output")
				if idx, ok := toolIndex[callID]; ok {
					if items[idx].Detail == nil {
						items[idx].Detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown}
					}
					items[idx].Detail.Output = outText
				}
			}

		case "event_msg":
			payload, _ := row["payload"].(map[string]any)
			if payload == nil {
				continue
			}
			switch firstString(payload, "type") {
			case "user_message":
				if txt := strings.TrimSpace(firstString(payload, "message", "text")); txt != "" {
					items = append(items, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: txt})
				}
			case "agent_message":
				if txt := strings.TrimSpace(firstString(payload, "message", "text")); txt != "" {
					items = append(items, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt})
				}
			case "agent_reasoning":
				if txt := strings.TrimSpace(firstString(payload, "text")); txt != "" {
					items = append(items, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: txt})
				}
			}

		case "item.completed":
			item, _ := row["item"].(map[string]any)
			if item == nil {
				continue
			}
			switch firstString(item, "type") {
			case "user_message":
				if txt := strings.TrimSpace(firstString(item, "text")); txt != "" {
					items = append(items, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: txt})
				}
			case "agent_message":
				if txt := strings.TrimSpace(firstString(item, "text")); txt != "" {
					items = append(items, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt})
				}
			case "reasoning":
				if txt := strings.TrimSpace(firstString(item, "text")); txt != "" {
					items = append(items, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: txt})
				}
			case "command_execution":
				items = append(items, protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					CallID:     firstString(item, "id"),
					ToolName:   "shell",
					ToolStatus: protocol.ToolCallCompleted,
					Detail: &protocol.ToolCallDetail{
						Type:    protocol.ToolDetailShell,
						Command: firstString(item, "command"),
						Output:  firstString(item, "aggregated_output"),
					},
				})
			}
		}
	}
	return items, sc.Err()
}

// ReadSessionHistory reads OpenCode's ~/.local/share/opencode/storage/{message,part}
// files for sessionID and reconstructs chronological timeline items.
func (o *OpenCodeProvider) ReadSessionHistory(ctx context.Context, sessionID, cwd string) ([]protocol.TimelineItem, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	storageRoot := filepath.Join(home, ".local", "share", "opencode", "storage")
	return parseOpenCodeStorage(storageRoot, sessionID)
}

func parseOpenCodeStorage(storageRoot, sessionID string) ([]protocol.TimelineItem, error) {
	msgDir := filepath.Join(storageRoot, "message", sessionID)
	entries, err := os.ReadDir(msgDir)
	if err != nil {
		return nil, nil
	}
	type ocMsg struct {
		ID      string
		Role    string
		Created int64
	}
	var msgs []ocMsg
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(msgDir, e.Name()))
		if err != nil {
			continue
		}
		var m struct {
			ID   string `json:"id"`
			Role string `json:"role"`
			Time struct {
				Created int64 `json:"created"`
			} `json:"time"`
		}
		if json.Unmarshal(b, &m) == nil && m.ID != "" {
			msgs = append(msgs, ocMsg{ID: m.ID, Role: m.Role, Created: m.Time.Created})
		}
	}
	sort.Slice(msgs, func(i, j int) bool {
		if msgs[i].Created != msgs[j].Created {
			return msgs[i].Created < msgs[j].Created
		}
		return msgs[i].ID < msgs[j].ID
	})

	var items []protocol.TimelineItem
	for _, m := range msgs {
		partDir := filepath.Join(storageRoot, "part", m.ID)
		pEntries, err := os.ReadDir(partDir)
		if err != nil {
			continue
		}
		sort.Slice(pEntries, func(i, j int) bool { return pEntries[i].Name() < pEntries[j].Name() })
		var textParts []string
		for _, pe := range pEntries {
			if pe.IsDir() || !strings.HasSuffix(pe.Name(), ".json") {
				continue
			}
			pb, err := os.ReadFile(filepath.Join(partDir, pe.Name()))
			if err != nil {
				continue
			}
			var part map[string]any
			if json.Unmarshal(pb, &part) != nil {
				continue
			}
			switch firstString(part, "type") {
			case "text":
				if txt := strings.TrimSpace(firstString(part, "text")); txt != "" {
					textParts = append(textParts, txt)
				}
			case "reasoning":
				if txt := strings.TrimSpace(firstString(part, "text")); txt != "" {
					items = append(items, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: txt})
				}
			case "tool":
				callID := firstString(part, "callID", "id")
				toolName := firstString(part, "tool")
				state, _ := part["state"].(map[string]any)
				var rawInput map[string]any
				var outText string
				st := protocol.ToolCallCompleted
				if state != nil {
					rawInput, _ = state["input"].(map[string]any)
					outText = firstString(state, "output")
					if s := firstString(state, "status"); s == "error" || s == "failed" {
						st = protocol.ToolCallFailed
					}
				}
				detail := normalizeToolDetail(toolName, rawInput)
				if outText != "" {
					detail.Output = outText
				}
				items = append(items, protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					CallID:     callID,
					ToolName:   toolName,
					ToolStatus: st,
					Detail:     detail,
				})
			}
		}
		if len(textParts) > 0 {
			itType := protocol.TimelineAssistantMessage
			if m.Role == "user" {
				itType = protocol.TimelineUserMessage
			}
			items = append(items, protocol.TimelineItem{
				Type: itType,
				Text: strings.Join(textParts, "\n"),
			})
		}
	}
	return items, nil
}

// ReadSessionHistory reads a Pi / OMP JSONL session file into Kaji timeline items.
func (p *PiRPCProvider) ReadSessionHistory(ctx context.Context, sessionID, cwd string) ([]protocol.TimelineItem, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	path := sessionID
	if _, err := os.Stat(path); err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return nil, nil
		}
		dirName := p.spec.SessionDirName
		if dirName == "" {
			dirName = ".pi"
		}
		path = findFileByName(filepath.Join(home, dirName), sessionID+".jsonl")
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
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var row map[string]any
		if json.Unmarshal(sc.Bytes(), &row) != nil {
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
	return items, sc.Err()
}

func findFileByName(root, target string) string {
	var found string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || found != "" {
			return nil
		}
		if d.Name() == target {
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
