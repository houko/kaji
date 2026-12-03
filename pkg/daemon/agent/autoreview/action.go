//go:build !js

// Package autoreview decides tool permission requests for the auto permission mode. Each harness's request is normalized into an Action; a deterministic classifier approves actions with clear safety evidence (read-only tools, edits inside the workspace, allow-listed shell commands), refuses to decide credential, system path and privilege escalation actions, and hands everything else to a small model reviewer that answers allow, block or ask. It ports Cindy's harness-independent auto review core (maker-core agents/shared/auto-review.ts and auto-review-decision.ts) and its Claude Code read-only tool policy.
package autoreview

import (
	"path/filepath"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

// Kind classifies what a tool request does.
type Kind string

const (
	KindRead    Kind = "read"
	KindEdit    Kind = "edit"
	KindShell   Kind = "shell"
	KindNetwork Kind = "network"
	KindOther   Kind = "other"
)

// Action is a harness-independent view of one tool permission request.
type Action struct {
	Kind Kind
	Tool string
	// Paths are the files the tool reads or writes, as the harness reported them (relative paths resolve against Cwd).
	Paths []string
	// Command is the shell source of a KindShell action.
	Command string
	// Cwd is where the action runs: the harness's own cwd when it reports an absolute one, otherwise the agent's.
	Cwd string
}

// readOnlyTools are tools that only read files or touch the session's own state (todos, background shell output, subagents whose own tools are reviewed in turn), across harnesses (Claude Code, Codex, OpenCode, ACP agents and Pi). Names are compared lowercased with separators removed.
var readOnlyTools = map[string]bool{
	"read": true, "readfile": true, "view": true, "glob": true, "grep": true, "ls": true, "list": true, "listdir": true, "listdirectory": true,
	"notebookread": true, "search": true, "find": true, "codebasesearch": true, "filesearch": true,
	"todowrite": true, "todoread": true, "task": true, "bashoutput": true, "killshell": true, "killbash": true,
}

// editTools write the files named by their path arguments.
var editTools = map[string]bool{
	"edit": true, "write": true, "multiedit": true, "notebookedit": true, "writefile": true, "editfile": true, "create": true,
	"patch": true, "applypatch": true, "strreplace": true, "strreplaceeditor": true, "codexfilechange": true,
}

// shellTools run their command argument in a shell.
var shellTools = map[string]bool{
	"bash": true, "shell": true, "codexbash": true, "exec": true, "execute": true, "runterminalcmd": true, "terminal": true, "runcommand": true, "command": true,
}

// networkTools send a URL or query off the machine.
var networkTools = map[string]bool{
	"webfetch": true, "websearch": true, "fetch": true, "searchweb": true,
}

// pathKeys are the input fields harnesses use for a tool's file path.
var pathKeys = []string{"file_path", "filePath", "filepath", "path", "notebook_path", "abs_path", "target_file", "grantRoot"}

// FromRequest normalizes a provider's permission request; cwd is the agent's working directory.
func FromRequest(req protocol.AgentPermissionRequest, cwd string) Action {
	a := Action{Tool: req.ToolName, Cwd: cwd}
	input := req.Input
	meta, _ := input["metadata"].(map[string]any)
	if c := firstString(input, "cwd"); c != "" && filepath.IsAbs(c) {
		a.Cwd = c
	}
	command := strings.TrimSpace(req.Command)
	if command == "" {
		command = strings.TrimSpace(firstString(input, "command", "cmd"))
	}
	if command == "" {
		command = strings.TrimSpace(firstString(meta, "command"))
	}
	if command == "" {
		// Codex and some ACP agents send the command as an argv array.
		if argv, ok := input["command"].([]any); ok {
			command = joinArgv(argv)
		}
	}
	a.Paths = collectPaths(req, input, meta)

	name := normalizeTool(req.ToolName)
	switch {
	case readOnlyTools[name]:
		a.Kind = KindRead
	case editTools[name]:
		a.Kind = KindEdit
	case shellTools[name]:
		a.Kind = KindShell
		if command == "" {
			// OpenCode puts a bash request's command in its patterns.
			command = strings.TrimSpace(firstString(input, "pattern"))
			if command == "" {
				if pats, ok := input["patterns"].([]any); ok && len(pats) == 1 {
					command, _ = pats[0].(string)
				}
			}
		}
	case networkTools[name]:
		a.Kind = KindNetwork
	case command != "" && !strings.Contains(name, "__"):
		// Harnesses that title their tools freely (ACP) still send a plain shell command; an MCP tool's (mcp__server__tool) command argument means whatever its server makes of it, possibly on another machine, so it is never classified as a local shell command.
		a.Kind = KindShell
	default:
		a.Kind = KindOther
	}
	if a.Kind == KindShell {
		a.Command = command
	}
	return a
}

// Target is the command or first path an action names, on one line and shortened for display.
func (a Action) Target() string {
	if a.Kind == KindShell {
		return displayTarget(a.Command)
	}
	if len(a.Paths) > 0 {
		return displayTarget(a.Paths[0])
	}
	return ""
}

func collectPaths(req protocol.AgentPermissionRequest, input, meta map[string]any) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	add(req.FilePath)
	for _, k := range pathKeys {
		add(firstString(input, k))
		add(firstString(meta, k))
	}
	// Codex file change approvals and MultiEdit-style inputs list one entry per file.
	for _, key := range []string{"changes", "files", "edits"} {
		switch v := input[key].(type) {
		case map[string]any:
			for p := range v {
				add(p)
			}
		case []any:
			for _, item := range v {
				if m, ok := item.(map[string]any); ok {
					for _, k := range pathKeys {
						add(firstString(m, k))
					}
				}
			}
		}
	}
	return out
}

func normalizeTool(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	// MCP tools (mcp__server__tool) and namespaced tools are never mistaken for built-in ones.
	if strings.Contains(name, "__") || strings.Contains(name, "/") || strings.Contains(name, ".") {
		return name
	}
	return strings.NewReplacer("_", "", "-", "", " ", "").Replace(name)
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func joinArgv(argv []any) string {
	parts := make([]string, 0, len(argv))
	for _, v := range argv {
		s, ok := v.(string)
		if !ok {
			return ""
		}
		parts = append(parts, s)
	}
	// A ["bash", "-lc", "<script>"] wrapper reviews the script itself.
	if len(parts) == 3 && (parts[1] == "-lc" || parts[1] == "-c") && (filepath.Base(parts[0]) == "bash" || filepath.Base(parts[0]) == "sh" || filepath.Base(parts[0]) == "zsh") {
		return parts[2]
	}
	quoted := make([]string, len(parts))
	for i, p := range parts {
		quoted[i] = shellQuote(p)
	}
	return strings.Join(quoted, " ")
}

func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r == '/' || r == '.' || r == '-' || r == '_' || r == '=' || r == ':' || r == ',' || r == '+' || r == '@' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
