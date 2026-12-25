//go:build !js

package mcp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var errOpsUnavailable = errors.New("daemon operations unavailable")

type listWorkspacesInput struct {
	IncludeArchived bool   `json:"include_archived,omitempty" jsonschema:"Include archived workspaces"`
	ServerID        string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId (from list_hosts); omit for this daemon"`
}

type createWorkspaceInput struct {
	Cwd            string `json:"cwd,omitempty" jsonschema:"Repository or directory path; defaults to your own directory when called from a session"`
	ProjectID      string `json:"projectId,omitempty" jsonschema:"Optional project ID"`
	Title          string `json:"title,omitempty" jsonschema:"Optional workspace title"`
	CreateWorktree bool   `json:"createWorktree,omitempty" jsonschema:"Isolate the workspace in a new git worktree"`
	BranchName     string `json:"branchName,omitempty" jsonschema:"Branch for the worktree (new or existing)"`
	BaseBranch     string `json:"baseBranch,omitempty" jsonschema:"Base branch for a new worktree branch"`
	// ParentWorkspaceID and TopLevel place the workspace in the sidebar tree; by default a workspace a session creates in its own project nests under the session's workspace.
	ParentWorkspaceID string `json:"parentWorkspaceId,omitempty" jsonschema:"Workspace to nest the new one under (same project); defaults to your own workspace when it is in the same project"`
	TopLevel          bool   `json:"topLevel,omitempty" jsonschema:"Create the workspace at the top level instead of under your own workspace"`
}

type currentWorkspaceInput struct {
	WorkspaceID string `json:"workspaceId,omitempty" jsonschema:"Workspace ID; defaults to your own workspace"`
}

type workspaceStatusInput struct {
	WorkspaceID string  `json:"workspaceId,omitempty" jsonschema:"Workspace ID; defaults to your own workspace"`
	Comment     *string `json:"comment,omitempty" jsonschema:"Short live status of the work, replacing the previous one (an empty string clears it), e.g. 'reproduced the auth failure; testing the credential-chain fix'"`
	BoardStatus string  `json:"boardStatus,omitempty" jsonschema:"Kanban column: todo, in_progress, in_review or done"`
}

// workspaceChild summarizes a nested workspace for get_current_workspace.
type workspaceChild struct {
	ID          string                        `json:"id"`
	Title       string                        `json:"title"`
	Branch      string                        `json:"branch,omitempty"`
	Comment     string                        `json:"comment,omitempty"`
	BoardStatus protocol.WorkspaceBoardStatus `json:"boardStatus,omitempty"`
}

// currentWorkspaceResult is the workspace a session works in with its parent and nested workspaces, so it can read the status comment before replacing it.
type currentWorkspaceResult struct {
	Workspace  protocol.Workspace           `json:"workspace"`
	Provenance protocol.WorkspaceProvenance `json:"provenance"`
	Parent     *workspaceChild              `json:"parent,omitempty"`
	Children   []workspaceChild             `json:"children,omitempty"`
}

type workspaceTitleInput struct {
	WorkspaceID string `json:"workspaceId,omitempty" jsonschema:"Workspace ID; defaults to your own workspace"`
	Title       string `json:"title" jsonschema:"New workspace name"`
}

type archiveWorkspaceInput struct {
	WorkspaceID    string `json:"workspaceId" jsonschema:"Workspace ID"`
	RemoveWorktree bool   `json:"removeWorktree,omitempty" jsonschema:"Also remove the git worktree directory; refused while it holds work that would be lost"`
}

type archiveWorkspaceResult struct {
	protocol.Workspace
	Note string `json:"note,omitempty"`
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

func (s *Server) callerSnapshot(c *catalog) (protocol.SessionSnapshot, bool) {
	if c.caller == "" {
		return protocol.SessionSnapshot{}, false
	}
	return s.sessions.Get(c.caller)
}

// workspaceOrCaller resolves an explicit workspace ID, falling back to the calling session's workspace.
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

// callerWorkspace is the calling Kaji session's workspace, if any.
func (s *Server) callerWorkspace(c *catalog) (protocol.Workspace, bool) {
	snap, ok := s.callerSnapshot(c)
	if !ok || snap.WorkspaceID == "" {
		return protocol.Workspace{}, false
	}
	ws, ok, err := s.st.GetWorkspace(snap.WorkspaceID)
	return ws, ok && err == nil
}

// targetProjectID is the registered project a new workspace for projectID or cwd lands in, "" when cwd is not a registered project root.
func (s *Server) targetProjectID(projectID, cwd string) string {
	if projectID != "" {
		return projectID
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return ""
	}
	if p, ok, _ := s.st.FindProjectByPath(abs); ok {
		return p.ID
	}
	return ""
}

func (s *Server) registerWorkspaceTools(c *catalog) {
	const g = protocol.KajiToolGroupWorkspace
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

	addTool(c, g, &sdkmcp.Tool{
		Name:        "get_current_workspace",
		Description: "Read your own (or the specified) workspace: its status comment, board status, provenance, parent and nested workspaces. Read it before set_workspace_status so you do not overwrite a status the user wrote",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in currentWorkspaceInput) (*sdkmcp.CallToolResult, any, error) {
		ws, err := s.workspaceOrCaller(c, in.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
		all, err := s.st.ListWorkspaces(false)
		if err != nil {
			return nil, nil, err
		}
		res := currentWorkspaceResult{Workspace: ws, Provenance: ws.Provenance(s.sessions.List(ws.ID, true))}
		for _, w := range all {
			summary := workspaceChild{ID: w.ID, Title: w.Title, Branch: w.Branch, Comment: w.Comment, BoardStatus: w.BoardStatus}
			switch {
			case w.ID == ws.ParentWorkspaceID:
				res.Parent = &summary
			case w.ParentWorkspaceID == ws.ID:
				res.Children = append(res.Children, summary)
			}
		}
		return jsonTextResult(res), nil, nil
	})

	if ops == nil {
		return
	}

	addTool(c, g, &sdkmcp.Tool{
		Name:        "set_workspace_status",
		Description: "Checkpoint your workspace's status for the user: a short comment shown under the workspace in the sidebar and Fleet, and optionally its Kanban column. Update it when you finish a slice, confirm a hypothesis, hit a blocker or change phase",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in workspaceStatusInput) (*sdkmcp.CallToolResult, any, error) {
		ws, err := s.workspaceOrCaller(c, in.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
		sr := protocol.WorkspaceStatusRequest{WorkspaceID: ws.ID, Comment: in.Comment}
		if st := strings.TrimSpace(in.BoardStatus); st != "" {
			board := protocol.WorkspaceBoardStatus(st)
			sr.BoardStatus = &board
		}
		saved, err := ops.SetWorkspaceStatus(sr)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "create_workspace",
		Description: "Create a local or worktree-isolated workspace. Create one when you need worktree isolation or a specific branch",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createWorkspaceInput) (*sdkmcp.CallToolResult, any, error) {
		cwd := strings.TrimSpace(in.Cwd)
		projectID := in.ProjectID
		callerWS, hasCallerWS := s.callerWorkspace(c)
		if cwd == "" && projectID == "" {
			// From inside a worktree the caller's own directory is not the project root, so its project is the default.
			if hasCallerWS && callerWS.ProjectID != "" {
				projectID = callerWS.ProjectID
			} else if snap, ok := s.callerSnapshot(c); ok {
				cwd = snap.Cwd
			}
		}
		if cwd == "" && projectID == "" {
			return nil, nil, errors.New("cwd or projectId is required")
		}
		parentID := strings.TrimSpace(in.ParentWorkspaceID)
		if parentID == "" && !in.TopLevel && hasCallerWS && !callerWS.Archived && callerWS.ProjectID != "" && s.targetProjectID(projectID, cwd) == callerWS.ProjectID {
			parentID = callerWS.ID
		}
		resp, err := ops.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
			ProjectID:         projectID,
			Cwd:               cwd,
			Title:             in.Title,
			CreateWorktree:    in.CreateWorktree || in.BranchName != "",
			BranchName:        in.BranchName,
			BaseBranch:        in.BaseBranch,
			ParentWorkspaceID: parentID,
			CallerSessionID:   c.caller,
			CreatedBy:         protocol.ProvenanceMCPSession,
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
		Description: "Archive a workspace, which stops its sessions, terminals and scripts, optionally removing its git worktree. The branch stays, and the user can undo it",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in archiveWorkspaceInput) (*sdkmcp.CallToolResult, any, error) {
		if in.WorkspaceID == "" {
			return nil, nil, errors.New("workspaceId is required")
		}
		if snap, ok := s.callerSnapshot(c); ok && snap.WorkspaceID == in.WorkspaceID {
			return nil, nil, errors.New("a session cannot archive its own workspace")
		}
		saved, err := ops.ArchiveWorkspace(ctx, in.WorkspaceID, in.RemoveWorktree)
		if err != nil {
			return nil, nil, err
		}
		res := archiveWorkspaceResult{Workspace: saved}
		if in.RemoveWorktree && saved.Kind == protocol.WorkspaceKindWorktree {
			res.Note = "The worktree is deleted in the background once its teardown commands ran, unless another workspace uses it. If that fails the workspace says why in worktreeRemovalError."
		}
		return jsonTextResult(res), nil, nil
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
		Description: "List a workspace's configured scripts with their running state, port and health. A kaji.yaml that cannot be used comes back as an error that says why",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in workspaceIDInput) (*sdkmcp.CallToolResult, any, error) {
		ws, err := s.workspaceOrCaller(c, in.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
		list, err := ops.ListScripts(ws.ID, ws.Cwd)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(list), nil, nil
	})

	resolveScript := func(ws protocol.Workspace, name string) (string, error) {
		// A running script is listed even when kaji.yaml is broken, so it can be stopped then too.
		list, err := ops.ListScripts(ws.ID, ws.Cwd)
		for _, sc := range list {
			if sc.ScriptID == name || sc.Name == name {
				return sc.ScriptID, nil
			}
		}
		if err != nil {
			return "", err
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
		if err := ops.StopScript(ws.ID, ws.Cwd, id); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"stopped": true, "scriptId": id}), nil, nil
	})
}

func (s *Server) registerTerminalTools(c *catalog) {
	const g = protocol.KajiToolGroupWorkspace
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

const defaultCaptureLines = 200

// captureLines slices terminal scrollback into lines. Without a range it returns the last defaultCaptureLines lines.
func captureLines(raw string, start, end *int, scrollback, stripAnsi bool) ([]string, int) {
	if stripAnsi {
		raw = ansi.Strip(raw)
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
