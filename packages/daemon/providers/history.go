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

var (
	claudeMessageKeyBytes = []byte(`"message"`)
	unicodeEscapeBytes    = []byte(`\u`)
)

type claudeHistoryBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     map[string]any  `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

type claudeHistoryMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type claudeHistoryRow struct {
	Type             string                `json:"type"`
	IsMeta           bool                  `json:"isMeta"`
	IsSidechain      bool                  `json:"isSidechain"`
	IsCompactSummary bool                  `json:"isCompactSummary"`
	Message          *claudeHistoryMessage `json:"message"`
}

func extractBlockTextRaw(raw json.RawMessage) string {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 {
		return ""
	}
	switch b[0] {
	case '"':
		var s string
		if json.Unmarshal(b, &s) == nil {
			return s
		}
	case '[':
		var blocks []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(b, &blocks) == nil {
			var sb strings.Builder
			for i := range blocks {
				if blocks[i].Text != "" {
					if sb.Len() > 0 {
						sb.WriteByte('\n')
					}
					sb.WriteString(blocks[i].Text)
				}
			}
			return sb.String()
		}
	}
	return ""
}

func extractCodexMessageContentRaw(raw json.RawMessage) string {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 {
		return ""
	}
	switch b[0] {
	case '"':
		var s string
		if json.Unmarshal(b, &s) == nil {
			return strings.TrimSpace(s)
		}
	case '[':
		var blocks []struct {
			Text       string `json:"text"`
			InputText  string `json:"input_text"`
			OutputText string `json:"output_text"`
		}
		if json.Unmarshal(b, &blocks) == nil {
			var sb strings.Builder
			for i := range blocks {
				t := blocks[i].Text
				if t == "" {
					t = blocks[i].InputText
				}
				if t == "" {
					t = blocks[i].OutputText
				}
				if t = strings.TrimSpace(t); t != "" {
					if sb.Len() > 0 {
						sb.WriteByte('\n')
					}
					sb.WriteString(t)
				}
			}
			return strings.TrimSpace(sb.String())
		}
	}
	return ""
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
		if !bytes.Contains(line, claudeMessageKeyBytes) && !bytes.Contains(line, unicodeEscapeBytes) {
			continue
		}
		var row claudeHistoryRow
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		if row.Message == nil || row.IsMeta || row.IsSidechain || row.IsCompactSummary {
			continue
		}
		role := row.Message.Role
		if role == "" {
			role = row.Type
		}
		contentRaw := bytes.TrimSpace(row.Message.Content)
		if len(contentRaw) == 0 {
			continue
		}

		switch role {
		case "user":
			switch contentRaw[0] {
			case '"':
				var content string
				if json.Unmarshal(contentRaw, &content) == nil {
					if txt := strings.TrimSpace(content); txt != "" {
						items = append(items, protocol.TimelineItem{
							Type: protocol.TimelineUserMessage,
							Text: txt,
						})
					}
				}
			case '[':
				var blocks []claudeHistoryBlock
				if json.Unmarshal(contentRaw, &blocks) != nil {
					continue
				}
				var textParts []string
				for i := range blocks {
					bm := &blocks[i]
					switch bm.Type {
					case "text":
						if t := strings.TrimSpace(bm.Text); t != "" {
							textParts = append(textParts, t)
						}
					case "tool_result":
						outText := extractBlockTextRaw(bm.Content)
						if idx, ok := toolIndex[bm.ToolUseID]; ok {
							if items[idx].Detail == nil {
								items[idx].Detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown}
							}
							items[idx].Detail.Output = outText
							if bm.IsError {
								items[idx].ToolStatus = protocol.ToolCallFailed
							} else {
								items[idx].ToolStatus = protocol.ToolCallCompleted
							}
						}
					}
				}
				if len(textParts) > 0 {
					text := textParts[0]
					if len(textParts) > 1 {
						text = strings.Join(textParts, "\n")
					}
					items = append(items, protocol.TimelineItem{
						Type: protocol.TimelineUserMessage,
						Text: text,
					})
				}
			}

		case "assistant":
			switch contentRaw[0] {
			case '"':
				var content string
				if json.Unmarshal(contentRaw, &content) == nil {
					if txt := strings.TrimSpace(content); txt != "" {
						items = append(items, protocol.TimelineItem{
							Type: protocol.TimelineAssistantMessage,
							Text: txt,
						})
					}
				}
			case '[':
				var blocks []claudeHistoryBlock
				if json.Unmarshal(contentRaw, &blocks) != nil {
					continue
				}
				var textParts []string
				for i := range blocks {
					bm := &blocks[i]
					switch bm.Type {
					case "thinking":
						th := bm.Thinking
						if th == "" {
							th = bm.Text
						}
						if th = strings.TrimSpace(th); th != "" {
							items = append(items, protocol.TimelineItem{
								Type: protocol.TimelineReasoning,
								Text: th,
							})
						}
					case "tool_use":
						detail := normalizeToolDetail(bm.Name, bm.Input)
						toolIndex[bm.ID] = len(items)
						items = append(items, protocol.TimelineItem{
							Type:       protocol.TimelineToolCall,
							CallID:     bm.ID,
							ToolName:   bm.Name,
							ToolStatus: protocol.ToolCallCompleted,
							Detail:     detail,
						})
					case "text":
						if t := strings.TrimSpace(bm.Text); t != "" {
							textParts = append(textParts, t)
						}
					}
				}
				if len(textParts) > 0 {
					text := textParts[0]
					if len(textParts) > 1 {
						text = strings.Join(textParts, "\n")
					}
					items = append(items, protocol.TimelineItem{
						Type: protocol.TimelineAssistantMessage,
						Text: text,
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

var (
	codexResponseItemBytes  = []byte(`"response_item"`)
	codexEventMsgBytes      = []byte(`"event_msg"`)
	codexItemCompletedBytes = []byte(`"item.completed"`)
)

type codexHistoryRow struct {
	Type    string               `json:"type"`
	Payload *codexHistoryPayload `json:"payload"`
	Item    json.RawMessage      `json:"item"`
}

type codexHistoryPayload struct {
	Type      string          `json:"type"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	Summary   json.RawMessage `json:"summary"`
	CallID    string          `json:"call_id"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	Output    json.RawMessage `json:"output"`
	Message   string          `json:"message"`
	Text      string          `json:"text"`
	Item      json.RawMessage `json:"item"`
}

type codexHistoryItem struct {
	Type        string          `json:"type"`
	Text        string          `json:"text"`
	Content     json.RawMessage `json:"content"`
	SummaryText []string        `json:"summary_text"`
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
	addToolRaw := func(rawItem json.RawMessage) {
		var item map[string]any
		if json.Unmarshal(rawItem, &item) != nil || item == nil {
			return
		}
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
		if !bytes.Contains(line, codexResponseItemBytes) &&
			!bytes.Contains(line, codexEventMsgBytes) &&
			!bytes.Contains(line, codexItemCompletedBytes) &&
			!bytes.Contains(line, unicodeEscapeBytes) {
			continue
		}
		var row codexHistoryRow
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		switch row.Type {
		case "response_item":
			payload := row.Payload
			if payload == nil {
				continue
			}
			switch payload.Type {
			case "message":
				txt := extractCodexMessageContentRaw(payload.Content)
				switch payload.Role {
				case "user":
					add(true, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: txt})
				case "assistant":
					add(true, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt})
				}
			case "reasoning":
				add(true, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: extractCodexMessageContentRaw(payload.Summary)})
			case "function_call":
				callID := payload.CallID
				if callID == "" {
					callID = payload.ID
				}
				var argsMap map[string]any
				if payload.Arguments != "" {
					_ = json.Unmarshal([]byte(payload.Arguments), &argsMap)
				}
				detail := normalizeToolDetail(payload.Name, argsMap)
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
					ToolName:   payload.Name,
					ToolStatus: protocol.ToolCallCompleted,
					Detail:     detail,
				})
			case "function_call_output":
				if idx, ok := toolIndex[payload.CallID]; ok {
					items[idx].Detail.Output = extractBlockTextRaw(payload.Output)
				}
			}

		case "event_msg":
			payload := row.Payload
			if payload == nil {
				continue
			}
			switch payload.Type {
			case "user_message":
				msg := payload.Message
				if msg == "" {
					msg = payload.Text
				}
				add(false, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: strings.TrimSpace(msg)})
			case "agent_message":
				msg := payload.Message
				if msg == "" {
					msg = payload.Text
				}
				add(false, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: strings.TrimSpace(msg)})
			case "agent_reasoning":
				add(false, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: strings.TrimSpace(payload.Text)})
			case "item_completed":
				if len(payload.Item) == 0 {
					continue
				}
				var it codexHistoryItem
				if json.Unmarshal(payload.Item, &it) != nil {
					continue
				}
				switch it.Type {
				case "UserMessage":
					add(false, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: extractCodexMessageContentRaw(it.Content)})
				case "AgentMessage":
					add(false, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: extractCodexMessageContentRaw(it.Content)})
				case "Reasoning":
					var sb strings.Builder
					for _, s := range it.SummaryText {
						if s != "" {
							if sb.Len() > 0 {
								sb.WriteByte('\n')
							}
							sb.WriteString(s)
						}
					}
					add(false, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: strings.TrimSpace(sb.String())})
				default:
					addToolRaw(payload.Item)
				}
			}

		case "item.completed":
			if len(row.Item) == 0 {
				continue
			}
			var it codexHistoryItem
			if json.Unmarshal(row.Item, &it) != nil {
				continue
			}
			txt := strings.TrimSpace(it.Text)
			switch it.Type {
			case "user_message":
				add(false, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: txt})
			case "agent_message":
				add(false, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt})
			case "reasoning":
				add(false, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: txt})
			default:
				addToolRaw(row.Item)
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
