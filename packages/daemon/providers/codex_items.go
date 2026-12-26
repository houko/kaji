//go:build !js

package providers

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// codexSessionsDir is where Codex keeps its rollout files when it runs with env.
func codexSessionsDir(env map[string]string) (string, error) {
	dir, err := configDir("codex", ".codex", env)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sessions"), nil
}

// codexThreadID is the thread a stored session id means. Codex resumes a thread by its UUID and names the thread's file rollout-<time>-<UUID>; Kaji used to store that name for imported sessions.
func codexThreadID(id string) string {
	const uuidLen = 36
	if strings.HasPrefix(id, "rollout-") && len(id) > uuidLen {
		if tail := id[len(id)-uuidLen:]; uuid.Validate(tail) == nil {
			return tail
		}
	}
	return id
}

// codexNoteThreadBytes scans the top-level JSON object for an unescaped "threadId" string value
// without allocating. Returns ok=false if the object is malformed, nested too deeply, or has an
// escaped threadId value so the caller can fall back to encoding/json.
func codexNoteThreadBytes(raw []byte) (val []byte, ok bool) {
	i := skipJSONWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return nil, false
	}
	i = skipJSONWS(raw, i+1)
	if i >= len(raw) {
		return nil, false
	}
	if raw[i] == '}' {
		return nil, true
	}
	// Fast path: threadId is usually the first key in streamed Codex notifications.
	kStart, kEnd, next, kok := scanSimpleJSONString(raw, i)
	if !kok {
		return nil, false
	}
	next = skipJSONWS(raw, next)
	if next >= len(raw) || raw[next] != ':' {
		return nil, false
	}
	valPos := skipJSONWS(raw, next+1)
	if string(raw[kStart:kEnd]) == "threadId" {
		if vStart, vEnd, _, vok := scanSimpleJSONString(raw, valPos); vok {
			return raw[vStart:vEnd], true
		}
		return nil, false
	}
	return codexNoteThreadScanBytes(raw, valPos)
}

func codexNoteThreadScanBytes(raw []byte, valPos int) (val []byte, ok bool) {
	i, sok := skipJSONValue(raw, valPos, 0)
	if !sok {
		return nil, false
	}
	for {
		i = skipJSONWS(raw, i)
		if i >= len(raw) {
			return nil, false
		}
		if raw[i] == '}' {
			return nil, true
		}
		if raw[i] != ',' {
			return nil, false
		}
		i = skipJSONWS(raw, i+1)
		kStart, kEnd, next, kok := scanSimpleJSONString(raw, i)
		if !kok {
			return nil, false
		}
		i = skipJSONWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return nil, false
		}
		i = skipJSONWS(raw, i+1)
		if string(raw[kStart:kEnd]) == "threadId" {
			vStart, vEnd, _, vok := scanSimpleJSONString(raw, i)
			if !vok {
				return nil, false
			}
			return raw[vStart:vEnd], true
		}
		i, sok = skipJSONValue(raw, i, 0)
		if !sok {
			return nil, false
		}
	}
}

// codexNoteThread reads the thread a notification is about, "" when it names none.
func codexNoteThread(raw []byte) string {
	if tb, ok := codexNoteThreadBytes(raw); ok {
		if len(tb) == 0 {
			return ""
		}
		return string(tb)
	}
	var note struct {
		ThreadID string `json:"threadId"`
	}
	_ = json.Unmarshal(raw, &note)
	return note.ThreadID
}

// codexToolItem describes a thread item that is a tool call, from the app-server (camel case) or a rollout file (the names of Codex's own types). ok is false for every other item.
func codexToolItem(item map[string]any) (name string, status protocol.ToolCallStatus, detail *protocol.ToolCallDetail, ok bool) {
	switch strings.ToLower(firstString(item, "type")) {
	case "commandexecution", "command_execution":
		name = "shell"
		detail = &protocol.ToolCallDetail{
			Type:    protocol.ToolDetailShell,
			Command: codexCommand(item["command"]),
			Output:  firstString(item, "aggregatedOutput", "aggregated_output", "output"),
		}
		for _, key := range []string{"exitCode", "exit_code"} {
			if code, ok := item[key].(float64); ok {
				ec := int(code)
				detail.ExitCode = &ec
			}
		}
	case "filechange", "file_change":
		name = "edit"
		detail = &protocol.ToolCallDetail{
			Type:        protocol.ToolDetailEdit,
			Description: firstString(item, "description", "summary"),
		}
		// A row opens the one file it names, so further files are listed below it.
		if files := codexChangedFiles(item); len(files) > 0 {
			detail.FilePath = files[0]
			if len(files) > 1 {
				detail.Output = strings.Join(files, "\n")
			}
		}
	case "mcptoolcall", "mcp_tool_call":
		name = "mcp__" + firstString(item, "server") + "__" + firstString(item, "tool")
		input, _ := item["arguments"].(map[string]any)
		detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: input}
		if result, _ := item["result"].(map[string]any); result != nil {
			detail.Output = extractBlockText(result["content"])
		} else if failure, _ := item["error"].(map[string]any); failure != nil {
			detail.Output = firstString(failure, "message")
		}
	case "imageview", "image_view":
		name = "view_image"
		detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: firstString(item, "path")}
	case "imagegeneration", "image_generation":
		name = "image_generation"
		detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, Description: firstString(item, "revisedPrompt", "revised_prompt"), FilePath: firstString(item, "savedPath", "saved_path")}
	case "websearch", "web_search":
		name = "web_search"
		detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: firstString(item, "query")}
	default:
		return "", "", nil, false
	}
	status = protocol.ToolCallCompleted
	if st := firstString(item, "status"); st == "failed" || st == "declined" || detail.ExitCode != nil && *detail.ExitCode != 0 {
		status = protocol.ToolCallFailed
	}
	return name, status, detail, true
}

// codexCommand is a command as the user would type it: Codex runs it through a shell, and older versions list its arguments.
func codexCommand(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	list, _ := v.([]any)
	args := make([]string, 0, len(list))
	for _, a := range list {
		s, _ := a.(string)
		args = append(args, s)
	}
	if len(args) == 3 && (args[1] == "-lc" || args[1] == "-c") {
		return args[2]
	}
	return strings.Join(args, " ")
}

// codexChangedFiles lists the files of a file change, with the new places of those it moves. The app-server lists the changes, a rollout file maps them by path.
func codexChangedFiles(item map[string]any) []string {
	var files []string
	add := func(path string, kind any) {
		files = append(files, path)
		if m, _ := kind.(map[string]any); m != nil {
			if to := firstString(m, "move_path"); to != "" {
				files = append(files, to)
			}
		}
	}
	switch changes := item["changes"].(type) {
	case []any:
		for _, c := range changes {
			if m, _ := c.(map[string]any); m != nil {
				add(firstString(m, "path"), m["kind"])
			}
		}
	case map[string]any:
		for _, path := range sortedKeys(changes) {
			add(path, changes[path])
		}
	}
	return slices.DeleteFunc(files, func(f string) bool { return f == "" })
}
