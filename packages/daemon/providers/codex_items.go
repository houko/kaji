//go:build !js

package providers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// codexSessionsDir is where Codex keeps its rollout files.
func codexSessionsDir() (string, error) {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(user, ".codex")
	}
	return filepath.Join(home, "sessions"), nil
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

// codexNoteThread reads the thread a notification is about, "" when it names none.
func codexNoteThread(raw []byte) string {
	i := skipJSONWS(raw, 0)
	if i < len(raw) && raw[i] == '{' {
		// threadId comes first in what Codex sends, so a streamed delta is not parsed twice.
		if s, e, next, ok := scanSimpleJSONString(raw, skipJSONWS(raw, i+1)); ok && string(raw[s:e]) == "threadId" {
			if next = skipJSONWS(raw, next); next < len(raw) && raw[next] == ':' {
				if s, e, _, ok := scanSimpleJSONString(raw, skipJSONWS(raw, next+1)); ok {
					return string(raw[s:e])
				}
			}
		}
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
