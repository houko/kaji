//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/joho/godotenv"
	"github.com/yldm-ai/kaji/packages/daemon/ports"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleOrcaSessionRPC implements Orca-inspired ADE backend RPCs:
// Kanban board status, per-workspace .env management, live TCP port scanning,
// parallel multi-session Git worktree Arena launch & winner adoption, and GitHub Issues.
func (d *Daemon) handleOrcaSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {

	// --- Kanban Board Status ---
	case protocol.MsgWorkspaceBoardStatusReq:
		var req protocol.WorkspaceBoardStatusRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceBoardStatusResp, sm.RequestID, nil, err)
			return true
		}
		switch req.Status {
		case protocol.BoardTodo, protocol.BoardInProgress, protocol.BoardInReview, protocol.BoardDone:
		default:
			req.Status = protocol.BoardInProgress
		}
		saved, err := d.changeWorkspace(req.WorkspaceID, func(ws *protocol.Workspace) { ws.BoardStatus = req.Status })
		d.sendSessionReply(client, protocol.MsgWorkspaceBoardStatusResp, sm.RequestID, saved, err)
		return true

	// --- Per-Workspace .env Manager ---
	case protocol.MsgWorkspaceEnvGetReq:
		var req protocol.WorkspaceEnvRequest
		_ = json.Unmarshal(sm.Data, &req)
		ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
		if err != nil || !ok {
			if err == nil {
				err = fmt.Errorf("workspace %q not found", req.WorkspaceID)
			}
			d.sendSessionReply(client, protocol.MsgWorkspaceEnvGetResp, sm.RequestID, nil, err)
			return true
		}
		merged, _, dotEnvPath, dotEnvErr := mergeWorkspaceEnvWith(&ws, ws.Cwd)
		dotEnvError := ""
		if dotEnvErr != nil {
			dotEnvError = dotEnvErr.Error()
		}
		d.sendSessionReply(client, protocol.MsgWorkspaceEnvGetResp, sm.RequestID, protocol.WorkspaceEnvResponse{
			WorkspaceID: ws.ID,
			Env:         merged,
			DotEnvPath:  dotEnvPath,
			DotEnvError: dotEnvError,
			Secrets:     d.effectiveSecretNames(client, ws.ID),
		}, nil)
		return true

	case protocol.MsgWorkspaceEnvSetReq:
		var req protocol.WorkspaceEnvRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceEnvSetResp, sm.RequestID, nil, err)
			return true
		}
		env, err := d.setWorkspaceEnv(req)
		if err == nil {
			env.Secrets = d.effectiveSecretNames(client, env.WorkspaceID)
		}
		d.sendSessionReply(client, protocol.MsgWorkspaceEnvSetResp, sm.RequestID, env, err)
		return true

	// --- Live Listening Ports Scanner ---
	case protocol.MsgPortsListReq:
		var req protocol.PortsListRequest
		_ = json.Unmarshal(sm.Data, &req)
		wss, _ := d.store.ListWorkspaces(false)
		hints := make([]ports.WorkspaceHint, 0, len(wss)+1)
		for _, w := range wss {
			hints = append(hints, ports.WorkspaceHint{ID: w.ID, Cwd: w.Cwd})
		}
		if req.Cwd != "" {
			hints = append(hints, ports.WorkspaceHint{ID: req.WorkspaceID, Cwd: req.Cwd})
		}
		found := ports.Scan(ctx, hints)
		if req.WorkspaceID != "" {
			// Prioritize matching workspace ports first while keeping all visible.
			sort.SliceStable(found, func(i, j int) bool {
				mi := found[i].WorkspaceID == req.WorkspaceID
				mj := found[j].WorkspaceID == req.WorkspaceID
				if mi != mj {
					return mi
				}
				return found[i].Port < found[j].Port
			})
		}
		d.sendSessionReply(client, protocol.MsgPortsListResp, sm.RequestID, found, nil)
		return true

	// --- Parallel Multi-Session Git Worktree Arena ---
	case protocol.MsgArenaLaunchReq:
		var req protocol.ArenaLaunchRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgArenaLaunchResp, sm.RequestID, nil, err)
			return true
		}
		check, err := normalizeArenaCheck(client, req.Check)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgArenaLaunchResp, sm.RequestID, nil, err)
			return true
		}
		req.Check = check
		resp, err := d.handleArenaLaunch(ctx, req)
		d.sendSessionReply(client, protocol.MsgArenaLaunchResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgArenaAdoptReq:
		var req protocol.ArenaAdoptRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgArenaAdoptResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.handleArenaAdopt(ctx, req)
		d.sendSessionReply(client, protocol.MsgArenaAdoptResp, sm.RequestID, resp, err)
		return true

	// --- Forge issues (GitHub, GitLab, Gitea family) ---
	case protocol.MsgForgeIssueListReq:
		var req protocol.ForgeIssueListRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgForgeIssueListResp, sm.RequestID, nil, err)
			return true
		}
		issues, err := d.git.ListForgeIssues(ctx, req.Cwd, req.State, req.Limit)
		d.sendSessionReply(client, protocol.MsgForgeIssueListResp, sm.RequestID, issues, err)
		return true

	case protocol.MsgLinearIssueListReq:
		var req struct {
			State string `json:"state"`
			Limit int    `json:"limit"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		issues, err := d.git.ListLinearIssues(ctx, req.State, req.Limit)
		d.sendSessionReply(client, protocol.MsgLinearIssueListResp, sm.RequestID, issues, err)
		return true

	case protocol.MsgJiraIssueListReq:
		var req struct {
			State string `json:"state"`
			Limit int    `json:"limit"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		issues, err := d.git.ListJiraIssues(ctx, req.State, req.Limit)
		d.sendSessionReply(client, protocol.MsgJiraIssueListResp, sm.RequestID, issues, err)
		return true
	}
	if d.handleProviderCatalogRPC(ctx, client, sm) {
		return true
	}
	if d.handleBackgroundWorkRPC(ctx, client, sm) {
		return true
	}
	if d.handleChangeRequestSessionRPC(ctx, client, sm) {
		return true
	}
	if d.handleLockSessionRPC(ctx, client, sm) {
		return true
	}
	if d.handleForgeSessionRPC(ctx, client, sm) {
		return true
	}
	if d.handleConnectedHostsRPC(ctx, client, sm) {
		return true
	}
	if d.handleTerminalSessionRPC(ctx, client, sm) {
		return true
	}
	if d.handlePluginRuntimeRPC(ctx, client, sm) {
		return true
	}
	return d.handleWorkspaceShellRPC(ctx, client, sm)
}

// envEdits serializes changes of variables, so two made at the same time both last, also in a .env file that two workspaces share.
var envEdits sync.Mutex

// setWorkspaceEnv gives a workspace the variables of req, or changes only req.Names, in Kaji or with SyncDotEnv in its .env file.
func (d *Daemon) setWorkspaceEnv(req protocol.WorkspaceEnvRequest) (protocol.WorkspaceEnvResponse, error) {
	envEdits.Lock()
	defer envEdits.Unlock()
	ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
	if err == nil && !ok {
		err = fmt.Errorf("workspace %q not found", req.WorkspaceID)
	}
	if err != nil {
		return protocol.WorkspaceEnvResponse{}, err
	}
	current, inFile, dotEnvPath, readErr := mergeWorkspaceEnvWith(&ws, ws.Cwd)
	wanted := req.Env
	if len(req.Names) > 0 {
		wanted = make(map[string]string, len(current)+len(req.Names))
		if req.SyncDotEnv {
			maps.Copy(wanted, current)
		} else {
			maps.Copy(wanted, ws.Env)
		}
		for _, name := range req.Names {
			if value, ok := req.Env[name]; ok {
				wanted[name] = value
			} else {
				delete(wanted, name)
			}
		}
	}
	clean := make(map[string]string, len(wanted))
	for k, v := range wanted {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		// A bad name that is there already must not block every other change.
		if _, known := current[k]; !known && !envNameRe.MatchString(k) {
			return protocol.WorkspaceEnvResponse{}, fmt.Errorf("%q is not a valid variable name: use letters, digits and _, and no digit first", k)
		}
		clean[k] = v
	}
	kept := clean
	var dotEnvErr error
	var finalEnv map[string]string
	if ws.Cwd != "" && req.SyncDotEnv {
		if dotEnvErr = readErr; dotEnvErr == nil {
			dotEnvErr = writeDotEnvFile(dotEnvPath, clean)
		}
		// A second copy here would win over later edits of the file.
		if dotEnvErr == nil {
			kept = nil
			finalEnv = clean
		} else {
			maps.DeleteFunc(kept, func(k, v string) bool { cur, ok := inFile[k]; return ok && cur == v })
		}
	}
	saved, err := d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) { ws.Env = kept })
	if err != nil {
		return protocol.WorkspaceEnvResponse{}, err
	}
	if dotEnvErr != nil {
		return protocol.WorkspaceEnvResponse{}, fmt.Errorf("the variables are saved, but .env is not: %w", dotEnvErr)
	}
	if finalEnv == nil {
		finalEnv = make(map[string]string, len(inFile)+len(saved.Env))
		maps.Copy(finalEnv, inFile)
		maps.Copy(finalEnv, saved.Env)
	}
	return protocol.WorkspaceEnvResponse{WorkspaceID: saved.ID, Env: finalEnv, DotEnvPath: dotEnvPath}, nil
}

// mergeWorkspaceEnvWith merges a workspace's .env file and saved Env overrides in a single disk read and without re-fetching ws from the store.
func mergeWorkspaceEnvWith(ws *protocol.Workspace, cwd string) (merged, dotEnv map[string]string, dotEnvPath string, dotEnvErr error) {
	if cwd == "" && ws != nil {
		cwd = ws.Cwd
	}
	if cwd != "" {
		dotEnvPath = filepath.Join(cwd, ".env")
		dotEnv, dotEnvErr = readDotEnvFile(dotEnvPath)
	}
	var wsEnv map[string]string
	if ws != nil {
		wsEnv = ws.Env
	}
	merged = make(map[string]string, len(dotEnv)+len(wsEnv))
	maps.Copy(merged, dotEnv)
	maps.Copy(merged, wsEnv)
	return merged, dotEnv, dotEnvPath, dotEnvErr
}

// changeWorkspace changes the latest saved record of a workspace and announces it, so that changes of different fields made at the same time all last. change runs under the store lock and must not call the store.
func (d *Daemon) changeWorkspace(id string, change func(ws *protocol.Workspace)) (protocol.Workspace, error) {
	saved, ok, err := d.store.UpdateWorkspace(id, func(ws *protocol.Workspace) bool {
		change(ws)
		return true
	})
	if err != nil {
		return saved, err
	}
	if !ok {
		return saved, fmt.Errorf("workspace %q not found", id)
	}
	d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	return saved, nil
}

func (d *Daemon) mergedWorkspaceEnv(workspaceID, cwd string) map[string]string {
	var ws *protocol.Workspace
	if workspaceID != "" {
		if found, ok, _ := d.store.GetWorkspace(workspaceID); ok {
			ws = &found
		}
	}
	merged, _, _, _ := mergeWorkspaceEnvWith(ws, cwd)
	return merged
}

var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// parseDotEnvFile reads a workspace .env file with dotenv rules: `export` prefixes, inline `# comments`, single and double quotes, `\n` escapes and multi-line values in double quotes. A missing or malformed file contributes no variables.
func parseDotEnvFile(path string) map[string]string {
	env, _ := readDotEnvFile(path)
	return env
}

// readDotEnvFile is parseDotEnvFile for callers that must know whether the file was understood. A missing file is no error.
func readDotEnvFile(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	env, err := godotenv.UnmarshalBytes(b)
	// godotenv reads a last line that has neither a separator nor a newline as a variable without a name.
	if _, nameless := env[""]; err != nil || nameless {
		// godotenv's error quotes the rest of the file, secrets included.
		return nil, errors.New(".env has a line that is not NAME=value or has an unclosed quote")
	}
	return env, nil
}

func (d *Daemon) handleArenaLaunch(ctx context.Context, req protocol.ArenaLaunchRequest) (protocol.ArenaLaunchResponse, error) {
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return protocol.ArenaLaunchResponse{}, errors.New("arena prompt is required")
	}
	if len(req.Slots) == 0 {
		return protocol.ArenaLaunchResponse{}, errors.New("at least one session slot is required")
	}

	baseCwd := strings.TrimSpace(req.Cwd)
	baseBranch := strings.TrimSpace(req.BaseBranch)
	projectID := ""
	baseTitle := strings.TrimSpace(req.Title)

	if req.BaseWorkspaceID != "" {
		if baseWS, ok, _ := d.store.GetWorkspace(req.BaseWorkspaceID); ok {
			if baseCwd == "" {
				if baseWS.OriginalWorkDir != "" {
					baseCwd = baseWS.OriginalWorkDir
				} else {
					baseCwd = baseWS.Cwd
				}
			}
			if baseBranch == "" {
				baseBranch = baseWS.BaseBranch
			}
			projectID = baseWS.ProjectID
			if baseTitle == "" {
				baseTitle = baseWS.Title
			}
		}
	}
	if baseCwd == "" {
		return protocol.ArenaLaunchResponse{}, errors.New("base workspace or cwd is required")
	}
	if baseTitle == "" {
		baseTitle = filepath.Base(baseCwd)
	}
	// The lanes branch off the project's checkout, or off baseCwd, which becomes a project of its own.
	repo := baseCwd
	if proj, ok, _ := d.store.GetProject(projectID); ok {
		repo = proj.Path
	}
	if !d.git.IsGitRepo(ctx, repo) {
		return protocol.ArenaLaunchResponse{}, fmt.Errorf("%s is not a Git repository, and an arena gives each session its own worktree", repo)
	}
	if baseBranch == "" {
		baseBranch = d.git.DefaultBranch(ctx, baseCwd)
	}
	// Checked before any lane exists: a lane without a session could not be started with a corrected provider under the same key.
	for i, slot := range req.Slots {
		slot.Provider = nonEmptyStr(strings.TrimSpace(slot.Provider), "demo")
		if _, ok := d.providers.Get(slot.Provider); !ok {
			return protocol.ArenaLaunchResponse{}, fmt.Errorf("arena lane %d: unknown provider %q", i+1, slot.Provider)
		}
	}

	key := strings.TrimSpace(req.IdempotencyKey)
	keyed := key != ""
	if keyed {
		if _, err := protocol.NormalizeIdempotencyKey(key); err != nil {
			return protocol.ArenaLaunchResponse{}, err
		}
	} else {
		key = uuid.NewString()
	}
	groupID := "arena-" + digestJSON(key)[:16]
	var failures []protocol.ArenaLaneFailure
	lanes := make([]protocol.ArenaLane, 0, len(req.Slots))

	for i, slot := range req.Slots {
		prov := strings.TrimSpace(slot.Provider)
		if prov == "" {
			prov = "demo"
		}
		label := strings.TrimSpace(slot.Label)
		if label == "" {
			if slot.Model != "" {
				label = fmt.Sprintf("%s (%s)", prov, slot.Model)
			} else {
				label = fmt.Sprintf("%s #%d", prov, i+1)
			}
		}
		branch := fmt.Sprintf("arena/%s-%d", groupID[len("arena-"):], i+1)

		lane := protocol.CreateWorkspaceRequest{
			IdempotencyKey: fmt.Sprintf("%s-%d", groupID, i+1),
			ProjectID:      projectID,
			Cwd:            baseCwd,
			Title:          fmt.Sprintf("%s · %s", baseTitle, label),
			CreateWorktree: true,
			BranchName:     branch,
			BaseBranch:     baseBranch,
			InitialSession: &protocol.SessionConfig{
				Rules:          req.Rules,
				Provider:       prov,
				Model:          slot.Model,
				Mode:           slot.Mode,
				ThinkingOption: slot.ThinkingOption,
				Title:          label,
			},
			InitialPrompt: prompt, InitialAttachments: req.Attachments,
		}
		// What the base workspace adds may change before a rerun: it can be renamed, or opened only after a launch from its folder.
		asked := lane
		asked.ProjectID, asked.Title, asked.BaseBranch = "", strings.TrimSpace(req.Title), strings.TrimSpace(req.BaseBranch)
		laneResp, err := d.createGroupedWorkspace(ctx, nil, lane, asked, groupID)
		if conflict := (creationKeyConflictError{}); errors.As(err, &conflict) {
			return protocol.ArenaLaunchResponse{}, fmt.Errorf("the idempotency key %s belongs to an arena that was launched with another prompt, folder or set of sessions: use another key", key)
		}
		if err != nil {
			if !keyed {
				return protocol.ArenaLaunchResponse{}, fmt.Errorf("arena lane %d (%s): %w", i+1, label, err)
			}
			final := laneResp.Creation != nil && laneResp.Creation.OutcomeUnknown
			failures = append(failures, protocol.ArenaLaneFailure{Index: i, Label: label, Error: err.Error(), Final: final})
			continue
		}
		// Replays must not roll back a rename, an archive or the session's live state.
		ws, ok, lookupErr := d.store.GetWorkspace(laneResp.Workspace.ID)
		if lookupErr != nil {
			return protocol.ArenaLaunchResponse{}, lookupErr
		}
		if !ok {
			failures = append(failures, protocol.ArenaLaneFailure{Index: i, Label: label, Error: "created workspace is no longer available", Final: true})
			continue
		}
		if laneResp.Session != nil {
			if live, ok := d.sessions.Get(laneResp.Session.ID); ok {
				laneResp.Session = &live
			}
		}
		if ws, err = d.setArenaCheck(ws, req.Check, laneResp.Session); err != nil {
			return protocol.ArenaLaunchResponse{}, err
		}
		lanes = append(lanes, protocol.ArenaLane{
			Workspace: ws,
			Session:   laneResp.Session,
		})
	}

	return protocol.ArenaLaunchResponse{
		GroupID: groupID,
		Prompt:  prompt,
		Lanes:   lanes, Failures: failures,
	}, nil
}

func (d *Daemon) handleArenaAdopt(ctx context.Context, req protocol.ArenaAdoptRequest) (protocol.ArenaAdoptResponse, error) {
	winner, ok, err := d.store.GetWorkspace(req.WinnerWorkspaceID)
	if err != nil || !ok {
		if err == nil {
			err = fmt.Errorf("winner workspace %q not found", req.WinnerWorkspaceID)
		}
		return protocol.ArenaAdoptResponse{}, err
	}

	targetCwd := winner.OriginalWorkDir
	if targetCwd == "" && winner.ProjectID != "" {
		if proj, ok, _ := d.store.GetProject(winner.ProjectID); ok {
			targetCwd = proj.Path
		}
	}
	resp := protocol.ArenaAdoptResponse{
		WinnerWorkspaceID: winner.ID,
		MergedBranch:      winner.Branch,
		TargetCwd:         targetCwd,
	}

	// If this is a real git worktree with an original repository root, merge the winning branch back.
	if winner.Kind == protocol.WorkspaceKindWorktree && targetCwd != "" && winner.Branch != "" {
		if !isDir(winner.Cwd) {
			return protocol.ArenaAdoptResponse{}, fmt.Errorf("%s has no folder any more, %s is gone: recreate it with kaji workspace restore %s first", winner.Title, winner.Cwd, winner.ID)
		}
		// Merging takes commits only, and archiving the other lanes leaves nothing to compare with.
		dirty, err := d.git.WorktreeDirty(ctx, winner.Cwd, targetCwd)
		if err != nil {
			return protocol.ArenaAdoptResponse{}, err
		}
		if dirty {
			return protocol.ArenaAdoptResponse{}, fmt.Errorf("%s has uncommitted changes, which would not be merged: commit them first", winner.Title)
		}
		// The session may have switched to a branch of its own or renamed the lane's, so the branch to merge is the one checked out.
		branch := d.git.CurrentBranch(ctx, winner.Cwd)
		if branch == "" {
			return protocol.ArenaAdoptResponse{}, fmt.Errorf("%s has no branch checked out in %s: check out the one to merge first", winner.Title, winner.Cwd)
		}
		if branch != winner.Branch && d.git.LocalBranchExists(ctx, targetCwd, winner.Branch) && !d.git.IsAncestor(ctx, targetCwd, "refs/heads/"+winner.Branch, "refs/heads/"+branch) {
			return protocol.ArenaAdoptResponse{}, fmt.Errorf("%s has %s checked out, which lacks commits of its branch %s: merge one into the other first", winner.Title, branch, winner.Branch)
		}
		if d.git.IsAncestor(ctx, targetCwd, "refs/heads/"+branch, "HEAD") {
			// A lane that only took over newer commits of the target has left its start as well.
			if winner.ArenaStart == "" || d.git.BranchCommit(ctx, targetCwd, branch) == winner.ArenaStart || !d.git.HasOwnWork(ctx, winner.Cwd) {
				return protocol.ArenaAdoptResponse{}, fmt.Errorf("%s has nothing to merge: %s has no commit that %s lacks", winner.Title, branch, targetCwd)
			}
			if d.git.CurrentBranch(ctx, targetCwd) == "" {
				return protocol.ArenaAdoptResponse{}, fmt.Errorf("%s has %s merged into a commit, but no branch checked out that would keep it: check out the one to merge into first", targetCwd, branch)
			}
			// Merged before, by an adoption that kept the other lanes or by hand: the rest of the adoption is still to do.
			resp.Message = fmt.Sprintf("%s was already merged into %s", branch, filepath.Base(targetCwd))
		} else {
			if _, err := d.git.MergeBranch(ctx, targetCwd, branch); err != nil {
				return protocol.ArenaAdoptResponse{}, fmt.Errorf("merge winning branch %q into %s: %w", branch, targetCwd, err)
			}
			resp.Message = fmt.Sprintf("Merged %s into %s", branch, filepath.Base(targetCwd))
		}
		resp.MergedBranch = branch
	} else {
		resp.Message = fmt.Sprintf("Adopted %s as winner", winner.Title)
	}

	_, statusErr := d.changeWorkspace(winner.ID, func(ws *protocol.Workspace) { ws.BoardStatus = protocol.BoardDone })
	if err := d.recordArena(winner); err != nil {
		d.logger().Warn("arena result not recorded", "arena", winner.ArenaGroupID, "err", err)
	}

	// Optionally archive competing workspaces in the same Arena group.
	if req.ArchiveLosers && winner.ArenaGroupID != "" {
		all, _ := d.store.ListWorkspaces(false)
		for _, other := range all {
			if other.ID != winner.ID && other.ArenaGroupID == winner.ArenaGroupID && !other.Archived {
				if saved, err := d.archiveWorkspace(other, false, false); err == nil {
					resp.ArchivedIDs = append(resp.ArchivedIDs, saved.ID)
				}
			}
		}
	}

	if statusErr != nil {
		return resp, fmt.Errorf("%s, but it could not be marked as done: %w", resp.Message, statusErr)
	}
	return resp, nil
}
