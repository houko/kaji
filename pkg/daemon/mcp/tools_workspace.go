//go:build !js

package mcp

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm/kaji/pkg/protocol"
)

var errOpsUnavailable = errors.New("daemon operations unavailable")

type listWorkspacesInput struct {
	IncludeArchived bool   `json:"include_archived,omitempty" jsonschema:"Include archived workspaces"`
	ServerID        string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId (from list_hosts); omit for this daemon"`
}

type createWorkspaceInput struct {
	Cwd            string `json:"cwd,omitempty" jsonschema:"Repository or directory path; defaults to your own directory when called from an agent"`
	ProjectID      string `json:"projectId,omitempty" jsonschema:"Optional project ID"`
	Title          string `json:"title,omitempty" jsonschema:"Optional workspace title"`
	CreateWorktree bool   `json:"createWorktree,omitempty" jsonschema:"Isolate the workspace in a new git worktree"`
	BranchName     string `json:"branchName,omitempty" jsonschema:"Branch for the worktree (new or existing)"`
	BaseBranch     string `json:"baseBranch,omitempty" jsonschema:"Base branch for a new worktree branch"`
}

type workspaceTitleInput struct {
	WorkspaceID string `json:"workspaceId,omitempty" jsonschema:"Workspace ID; defaults to your own workspace"`
	Title       string `json:"title" jsonschema:"New workspace name"`
}

type archiveWorkspaceInput struct {
	WorkspaceID    string `json:"workspaceId" jsonschema:"Workspace ID"`
	RemoveWorktree bool   `json:"removeWorktree,omitempty" jsonschema:"Also remove the git worktree directory"`
}

type workspaceSnoozeInput struct {
	WorkspaceID string `json:"workspaceId,omitempty" jsonschema:"Workspace ID; defaults to your own workspace"`
	Until       string `json:"until,omitempty" jsonschema:"Wake time as an RFC 3339 timestamp, within a year"`
	Indefinite  bool   `json:"indefinite,omitempty" jsonschema:"Snooze until something wakes the workspace: new input, a question, a permission prompt or an error"`
	Clear       bool   `json:"clear,omitempty" jsonschema:"Wake the workspace now"`
}

type workspaceIDInput struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"Workspace ID"`
}

type workspaceScriptInput struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"Workspace ID"`
	ScriptName  string `json:"scriptName" jsonschema:"Configured script ID or name"`
}

type listTerminalsInput struct {
	WorkspaceID string `json:"workspaceId,omitempty" jsonschema:"Optional workspace ID filter"`
}

type createTerminalInput struct {
	WorkspaceID string `json:"workspaceId,omitempty" jsonschema:"Workspace ID; defaults to your own workspace"`
	Cwd         string `json:"cwd,omitempty" jsonschema:"Working directory; defaults to the workspace directory"`
	Title       string `json:"title,omitempty" jsonschema:"Optional terminal title"`
}

type terminalIDInput struct {
	TerminalID string `json:"terminalId" jsonschema:"Terminal ID"`
}

type captureTerminalInput struct {
	TerminalID string `json:"terminalId" jsonschema:"Terminal ID"`
	Start      *int   `json:"start,omitempty" jsonschema:"First line (0-based, negative counts from the end)"`
	End        *int   `json:"end,omitempty" jsonschema:"Line after the last one (negative counts from the end)"`
	Scrollback bool   `json:"scrollback,omitempty" jsonschema:"Return the whole scrollback"`
	StripAnsi  *bool  `json:"stripAnsi,omitempty" jsonschema:"Remove ANSI escape sequences (default true)"`
}

type sendKeysInput struct {
	TerminalID string `json:"terminalId" jsonschema:"Terminal ID"`
	Keys       string `json:"keys" jsonschema:"Text or a key token: Enter, Tab, Escape, Space, BSpace, Up, Down, Left, Right, Home, End, Insert, Delete, PageUp, PageDown, F1-F12, with C- (Ctrl), M- (Alt) and S- (Shift) prefixes such as C-c or S-Tab"`
	Literal    bool   `json:"literal,omitempty" jsonschema:"Send keys unchanged instead of reading a key token"`
}

func (s *Server) callerSnapshot(c *catalog) (protocol.AgentSnapshot, bool) {
	if c.caller == "" {
		return protocol.AgentSnapshot{}, false
	}
	return s.agents.Get(c.caller)
}

// workspaceOrCaller resolves an explicit workspace ID, falling back to the calling agent's workspace.
func (s *Server) workspaceOrCaller(c *catalog, id string) (protocol.Workspace, error) {
	if id == "" {
		if snap, ok := s.callerSnapshot(c); ok {
			id = snap.WorkspaceID
		}
	}
	if id == "" {
		return protocol.Workspace{}, errors.New("workspaceId is required")
	}
	ws, ok, err := s.st.GetWorkspace(id)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if !ok {
		return protocol.Workspace{}, fmt.Errorf("workspace %q not found", id)
	}
	return ws, nil
}

func (s *Server) registerWorkspaceTools(c *catalog) {
	const g = protocol.KajiToolGroupOrchestration
	ops := s.deps.Ops

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_workspaces",
		Description: "List workspaces managed by the Kaji daemon with their directories and isolation",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in listWorkspacesInput) (*sdkmcp.CallToolResult, any, error) {
		if res, ok, err := s.remote.forward(ctx, in.ServerID, protocol.MsgFetchWorkspacesReq, map[string]any{"includeArchived": in.IncludeArchived}); ok {
			return res, nil, err
		}
		list, err := s.st.ListWorkspaces(in.IncludeArchived)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(list), nil, nil
	})

	if ops == nil {
		return
	}

	addTool(c, g, &sdkmcp.Tool{
		Name:        "create_workspace",
		Description: "Create a local or worktree-isolated workspace. Create one when you need worktree isolation or a specific branch",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createWorkspaceInput) (*sdkmcp.CallToolResult, any, error) {
		cwd := strings.TrimSpace(in.Cwd)
		if cwd == "" {
			if snap, ok := s.callerSnapshot(c); ok {
				cwd = snap.Cwd
			}
		}
		if cwd == "" && in.ProjectID == "" {
			return nil, nil, errors.New("cwd or projectId is required")
		}
		resp, err := ops.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
			ProjectID:      in.ProjectID,
			Cwd:            cwd,
			Title:          in.Title,
			CreateWorktree: in.CreateWorktree || in.BranchName != "",
			BranchName:     in.BranchName,
			BaseBranch:     in.BaseBranch,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(resp.Workspace), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "rename_workspace",
		Description: "Change the user-visible name of the current or specified workspace",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in workspaceTitleInput) (*sdkmcp.CallToolResult, any, error) {
		ws, err := s.workspaceOrCaller(c, in.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(in.Title) == "" {
			return nil, nil, errors.New("title is required")
		}
		saved, err := ops.RenameWorkspace(ws.ID, in.Title)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "archive_workspace",
		Description: "Archive a workspace, optionally removing its git worktree",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in archiveWorkspaceInput) (*sdkmcp.CallToolResult, any, error) {
		if in.WorkspaceID == "" {
			return nil, nil, errors.New("workspaceId is required")
		}
		if snap, ok := s.callerSnapshot(c); ok && snap.WorkspaceID == in.WorkspaceID {
			return nil, nil, errors.New("an agent cannot archive its own workspace")
		}
		saved, err := ops.ArchiveWorkspace(ctx, in.WorkspaceID, in.RemoveWorktree)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "set_workspace_snooze",
		Description: "Snooze a workspace out of the user's inbox until a time or until woken, or wake it. New input, questions, permission prompts and errors wake it early",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in workspaceSnoozeInput) (*sdkmcp.CallToolResult, any, error) {
		ws, err := s.workspaceOrCaller(c, in.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
		sr := protocol.WorkspaceSnoozeRequest{WorkspaceID: ws.ID, Indefinite: in.Indefinite, Clear: in.Clear}
		if until := strings.TrimSpace(in.Until); until != "" {
			t, err := time.Parse(time.RFC3339, until)
			if err != nil {
				return nil, nil, fmt.Errorf("until must be an RFC 3339 timestamp: %w", err)
			}
			sr.Until = &t
		}
		saved, err := ops.SetWorkspaceSnooze(sr)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_workspace_scripts",
		Description: "List a workspace's configured scripts with their running state, port and health",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in workspaceIDInput) (*sdkmcp.CallToolResult, any, error) {
		ws, err := s.workspaceOrCaller(c, in.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(ops.ListScripts(ws.ID, ws.Cwd)), nil, nil
	})

	resolveScript := func(ws protocol.Workspace, name string) (string, error) {
		for _, sc := range ops.ListScripts(ws.ID, ws.Cwd) {
			if sc.ScriptID == name || sc.Name == name {
				return sc.ScriptID, nil
			}
		}
		return "", fmt.Errorf("script %q is not configured in workspace %s", name, ws.ID)
	}

	addTool(c, g, &sdkmcp.Tool{
		Name:        "start_workspace_script",
		Description: "Start a configured workspace script through Kaji's supervised launcher",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in workspaceScriptInput) (*sdkmcp.CallToolResult, any, error) {
		ws, err := s.workspaceOrCaller(c, in.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
		id, err := resolveScript(ws, in.ScriptName)
		if err != nil {
			return nil, nil, err
		}
		st, err := ops.StartScript(ws.ID, ws.Cwd, id)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(st), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "stop_workspace_script",
		Description: "Stop a running workspace script",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in workspaceScriptInput) (*sdkmcp.CallToolResult, any, error) {
		ws, err := s.workspaceOrCaller(c, in.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
		id, err := resolveScript(ws, in.ScriptName)
		if err != nil {
			return nil, nil, err
		}
		if err := ops.StopScript(ws.ID, id); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"stopped": true, "scriptId": id}), nil, nil
	})
}

func (s *Server) registerTerminalTools(c *catalog) {
	const g = protocol.KajiToolGroupOrchestration
	ops := s.deps.Ops
	if ops == nil {
		return
	}

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_terminals",
		Description: "List terminal sessions for one workspace or all workspaces",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in listTerminalsInput) (*sdkmcp.CallToolResult, any, error) {
		return jsonTextResult(ops.ListTerminals(in.WorkspaceID)), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "create_terminal",
		Description: "Create a terminal session in a workspace",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createTerminalInput) (*sdkmcp.CallToolResult, any, error) {
		creq := protocol.CreateTerminalRequest{WorkspaceID: in.WorkspaceID, Cwd: in.Cwd, Title: in.Title}
		if creq.WorkspaceID == "" {
			if snap, ok := s.callerSnapshot(c); ok {
				creq.WorkspaceID = snap.WorkspaceID
				if creq.Cwd == "" {
					creq.Cwd = snap.Cwd
				}
			}
		}
		if creq.Cwd == "" && creq.WorkspaceID == "" {
			return nil, nil, errors.New("workspaceId or cwd is required")
		}
		info, err := ops.CreateTerminal(creq)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(info), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "kill_terminal",
		Description: "Kill a terminal session",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in terminalIDInput) (*sdkmcp.CallToolResult, any, error) {
		if err := ops.KillTerminal(in.TerminalID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"success": true}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "capture_terminal",
		Description: "Capture plain-text output lines from a terminal session (the last 200 lines unless start, end or scrollback is set)",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in captureTerminalInput) (*sdkmcp.CallToolResult, any, error) {
		raw, err := ops.CaptureTerminal(in.TerminalID)
		if err != nil {
			return nil, nil, err
		}
		lines, total := captureLines(raw, in.Start, in.End, in.Scrollback, boolOr(in.StripAnsi, true))
		return jsonTextResult(map[string]any{"terminalId": in.TerminalID, "lines": lines, "totalLines": total}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "send_terminal_keys",
		Description: "Send text or a key token to a terminal session: Enter, Tab, Escape, Space, BSpace, Up, Down, Left, Right, Home, End, Insert, Delete, PageUp, PageDown, or F1-F12. Combine C- (Ctrl), M- (Alt) and S- (Shift) prefixes, e.g. C-r, S-Tab or C-M-Left. Set literal=true to send the text unchanged",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in sendKeysInput) (*sdkmcp.CallToolResult, any, error) {
		data := in.Keys
		if !in.Literal {
			data = encodeKeyToken(in.Keys)
		}
		if err := ops.WriteTerminal(in.TerminalID, []byte(data)); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"success": true}), nil, nil
	})
}

var ansiPattern = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\-_])`)

const defaultCaptureLines = 200

// captureLines slices terminal scrollback into lines. Without a range it returns the last defaultCaptureLines lines.
func captureLines(raw string, start, end *int, scrollback, stripAnsi bool) ([]string, int) {
	if stripAnsi {
		raw = ansiPattern.ReplaceAllString(raw, "")
	}
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	total := len(lines)
	from, to := 0, total
	switch {
	case scrollback:
	case start == nil && end == nil:
		if total > defaultCaptureLines {
			from = total - defaultCaptureLines
		}
	default:
		if start != nil {
			from = clampIndex(*start, total)
		}
		if end != nil {
			to = clampIndex(*end, total)
		}
	}
	if from > to {
		from = to
	}
	return lines[from:to], total
}

func clampIndex(i, n int) int {
	if i < 0 {
		i += n
	}
	if i < 0 {
		return 0
	}
	if i > n {
		return n
	}
	return i
}
