//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/prompts"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// shipState serializes the restack bookkeeping: a restack is recorded before its prompt is sent and verified when its turn ends, which can happen on the session's goroutine before the request handler has finished.
type shipState struct {
	mu              sync.Mutex
	pendingLoaded   atomic.Bool
	pendingRestacks atomic.Int32
}

// handleShipRPC serves Ship and Restack (Amp's Ship button and Restack): shipping a workspace through its delivery policy's prompt, asking its session to restack the branch, and settling a restack whose final tree changed.
func (d *Daemon) handleShipRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgWorkspaceShipReq:
		var req protocol.WorkspaceShipRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceShipResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.shipWorkspace(ctx, req)
		d.sendSessionReply(client, protocol.MsgWorkspaceShipResp, sm.RequestID, resp, err)
	case protocol.MsgWorkspaceRestackReq:
		var req protocol.WorkspaceRestackRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceRestackResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.restackWorkspace(ctx, req)
		d.sendSessionReply(client, protocol.MsgWorkspaceRestackResp, sm.RequestID, resp, err)
	case protocol.MsgWorkspaceRestackResolveReq:
		var req protocol.WorkspaceRestackResolveRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceRestackResolveResp, sm.RequestID, nil, err)
			return true
		}
		r, err := d.resolveRestack(ctx, req)
		d.sendSessionReply(client, protocol.MsgWorkspaceRestackResolveResp, sm.RequestID, r, err)
	default:
		return false
	}
	return true
}

// shipWorkspace resolves the workspace's delivery policy and target and, unless req is a dry run, renders the policy's prompt and queues it on the workspace's session, marking the session with LabelShip until the turn the prompt starts ends.
func (d *Daemon) shipWorkspace(ctx context.Context, req protocol.WorkspaceShipRequest) (protocol.WorkspaceShipResponse, error) {
	ws, err := d.shipWorkspaceByID(req.WorkspaceID)
	if err != nil {
		return protocol.WorkspaceShipResponse{}, err
	}
	policy, err := d.shipPolicy(ws)
	if err != nil {
		return protocol.WorkspaceShipResponse{}, err
	}
	target, err := d.shipTarget(ctx, ws, policy)
	if err != nil {
		return protocol.WorkspaceShipResponse{}, err
	}
	ag, err := d.workspaceSession(ws.ID, req.SessionID)
	if err != nil {
		return protocol.WorkspaceShipResponse{}, err
	}
	resp := protocol.WorkspaceShipResponse{Target: target, Confirm: policy.Confirms(), Session: ag}
	if req.DryRun {
		return resp, nil
	}
	if ag != nil && len(ag.PendingPermissions) > 0 {
		return protocol.WorkspaceShipResponse{}, fmt.Errorf("session %s is waiting for a permission decision; answer it before shipping", ag.Title)
	}
	fields := make(map[string]string, len(req.Fields)+1)
	if policy.TestCommand != "" {
		fields[protocol.ShipTestCommandField] = policy.TestCommand
	}
	for k, v := range req.Fields {
		fields[k] = v
	}
	messageID := protocol.ShipMessagePrefix + uuid.NewString()[:8]
	run, err := d.prompts.Run(ctx, shipRunRequest(policy.Prompt, ws.ID, ag, fields), prompts.RunOptions{MessageID: messageID})
	if err != nil {
		return protocol.WorkspaceShipResponse{}, err
	}
	d.wakeOnUserInput(run.Session, nil, run.Text)
	snap := run.Session
	if updated, err := d.sessions.Update(protocol.UpdateSessionRequest{SessionID: snap.ID, Labels: map[string]string{protocol.LabelShip: messageID}}); err == nil {
		snap = updated
	}
	// A session that finished the ship turn before the label was set never reports that turn again.
	d.settleShipLabel(snap.ID)
	resp.Session, resp.Created, resp.Text = &snap, run.Created, run.Text
	return resp, nil
}

func shipRunRequest(name, workspaceID string, ag *protocol.SessionSnapshot, fields map[string]string) protocol.PromptRunRequest {
	req := protocol.PromptRunRequest{Name: name, Fields: fields, ActiveTurnBehavior: protocol.ActiveTurnQueue}
	if ag != nil {
		req.SessionID = ag.ID
	} else {
		req.WorkspaceID, req.NewSession = workspaceID, true
	}
	return req
}

func (d *Daemon) shipWorkspaceByID(id string) (protocol.Workspace, error) {
	ws, ok, err := d.store.GetWorkspace(id)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if !ok {
		return protocol.Workspace{}, fmt.Errorf("workspace %q not found", id)
	}
	if ws.Archived {
		return protocol.Workspace{}, fmt.Errorf("workspace %q is archived", id)
	}
	return ws, nil
}

// shipPolicy is the repository's kaji.yaml ship section, or the project's settings when it declares none.
func (d *Daemon) shipPolicy(ws protocol.Workspace) (protocol.ShipPolicy, error) {
	repo, err := worktree.LoadShip(ws.Cwd)
	if err != nil {
		return protocol.ShipPolicy{}, err
	}
	var proj *protocol.Project
	if ws.ProjectID != "" {
		if p, ok, err := d.store.GetProject(ws.ProjectID); err == nil && ok {
			proj = &p
		}
	}
	return protocol.ResolveShipPolicy(repo, proj)
}

// shipTarget reads the branch, base branch, base remote and open pull request a ship delivers to. Opening a pull request needs a feature branch.
func (d *Daemon) shipTarget(ctx context.Context, ws protocol.Workspace, policy protocol.ShipPolicy) (protocol.ShipTarget, error) {
	st := d.git.LocalStatus(ctx, ws.Cwd, ws.BaseBranch)
	if !st.IsGitRepo {
		return protocol.ShipTarget{}, errors.New("the workspace is not a git repository")
	}
	t := protocol.ShipTarget{Mode: policy.Mode, Prompt: policy.Prompt, Branch: st.Branch, Base: st.BaseBranch, Remote: d.git.BranchRemote(ctx, ws.Cwd, st.BaseBranch)}
	if policy.Mode == protocol.ShipBranchPR {
		if st.Branch == "" || st.Branch == "(detached)" {
			return protocol.ShipTarget{}, errors.New("the worktree has no branch checked out to push")
		}
		if st.Branch == st.BaseBranch {
			return protocol.ShipTarget{}, fmt.Errorf("the worktree is on its base branch %s; a pull request needs a feature branch", st.BaseBranch)
		}
		if full := d.git.Status(ctx, ws.Cwd, ws.BaseBranch); full.PullRequest != nil && full.PullRequest.State == "open" {
			t.PullRequestURL = full.PullRequest.URL
		}
	}
	return t, nil
}

// workspaceSession picks the session Ship and Restack prompt: sessionID when given, which must belong to the workspace, else the workspace's running session, else its most recently active one; nil means a new session is started.
func (d *Daemon) workspaceSession(workspaceID, sessionID string) (*protocol.SessionSnapshot, error) {
	if sessionID != "" {
		ag, ok := d.sessions.Get(sessionID)
		if !ok {
			return nil, fmt.Errorf("session %q not found", sessionID)
		}
		if ag.WorkspaceID != workspaceID {
			return nil, fmt.Errorf("session %q belongs to another workspace", sessionID)
		}
		if ag.Archived || ag.Status == protocol.SessionStatusClosed {
			return nil, fmt.Errorf("session %q is archived", sessionID)
		}
		return &ag, nil
	}
	list := d.sessions.List(workspaceID, false)
	bestIdx := -1
	bestRunning := false
	for i := range list {
		a := &list[i]
		if a.Archived || a.Status == protocol.SessionStatusClosed || a.ParentSessionID != "" {
			continue
		}
		running := a.Status == protocol.SessionStatusRunning
		if bestIdx < 0 ||
			(running && !bestRunning) ||
			(running == bestRunning && a.UpdatedAt.After(list[bestIdx].UpdatedAt)) {
			bestIdx = i
			bestRunning = running
		}
	}
	if bestIdx < 0 {
		return nil, nil
	}
	best := list[bestIdx]
	return &best, nil
}

// workspaceBusySession returns a session of the workspace that is running a turn or has prompts queued, or nil when all are idle.
func (d *Daemon) workspaceBusySession(workspaceID string) *protocol.SessionSnapshot {
	for _, a := range d.sessions.List(workspaceID, false) {
		if a.Archived || a.Status == protocol.SessionStatusClosed {
			continue
		}
		if a.Status == protocol.SessionStatusRunning || len(a.QueuedMessages) > 0 {
			return &a
		}
	}
	return nil
}

// restackWorkspace records the branch's head, tree and merge base, saves the head under refs/kaji/restack/<unix-ts> and queues the built-in restack prompt on the workspace's session; the turn it starts is verified when it ends (settleRestacks).
func (d *Daemon) restackWorkspace(ctx context.Context, req protocol.WorkspaceRestackRequest) (protocol.WorkspaceRestackResponse, error) {
	ws, err := d.shipWorkspaceByID(req.WorkspaceID)
	if err != nil {
		return protocol.WorkspaceRestackResponse{}, err
	}
	ag, err := d.workspaceSession(ws.ID, req.SessionID)
	if err != nil {
		return protocol.WorkspaceRestackResponse{}, err
	}
	// The old head and tree are recorded now, so a session still working in the checkout would change them before the restack turn starts: the verification would report its work as a mismatch, and a reset would throw it away.
	if busy := d.workspaceBusySession(ws.ID); busy != nil {
		return protocol.WorkspaceRestackResponse{}, fmt.Errorf("session %s is still working in this workspace; restack once its turn ends", busy.Title)
	}
	r, err := d.git.PrepareRestack(ctx, ws.Cwd, ws.BaseBranch, time.Now())
	if err != nil {
		return protocol.WorkspaceRestackResponse{}, err
	}
	r.ID = "rs-" + uuid.NewString()[:8]
	r.WorkspaceID = ws.ID
	r.MessageID = protocol.RestackMessagePrefix + r.ID
	r.Status = protocol.RestackPending
	if ag != nil {
		r.SessionID = ag.ID
	}
	d.ship.mu.Lock()
	r, err = d.store.SaveRestack(r)
	if err == nil {
		d.ship.pendingRestacks.Add(1)
	}
	d.ship.mu.Unlock()
	if err != nil {
		d.git.DeleteRestackRef(ctx, r)
		return protocol.WorkspaceRestackResponse{}, err
	}
	run, err := d.prompts.Run(ctx, shipRunRequest(protocol.RestackPrompt, ws.ID, ag, nil), prompts.RunOptions{MessageID: r.MessageID})
	if err != nil {
		d.ship.mu.Lock()
		_ = d.store.DeleteRestack(r.ID)
		if d.ship.pendingRestacks.Add(-1) < 0 {
			d.ship.pendingRestacks.Store(0)
		}
		d.ship.mu.Unlock()
		d.git.DeleteRestackRef(ctx, r)
		return protocol.WorkspaceRestackResponse{}, err
	}
	d.wakeOnUserInput(run.Session, nil, run.Text)
	if r.SessionID == "" {
		d.ship.mu.Lock()
		r.SessionID = run.Session.ID
		r, err = d.store.SaveRestack(r)
		d.ship.mu.Unlock()
		if err != nil {
			return protocol.WorkspaceRestackResponse{}, err
		}
	}
	// A turn that ended before the restack knew its session is verified now.
	d.settleRestacks(run.Session.ID)
	if saved, ok, err := d.store.GetRestack(r.ID); err == nil && ok {
		r = saved
	}
	return protocol.WorkspaceRestackResponse{Restack: r, Session: run.Session, Created: run.Created}, nil
}

// resolveRestack settles a restack whose final tree changed: reset hard-resets the branch to the saved old head, keep accepts the rewrite. Both update the restack card.
func (d *Daemon) resolveRestack(ctx context.Context, req protocol.WorkspaceRestackResolveRequest) (protocol.Restack, error) {
	d.ship.mu.Lock()
	defer d.ship.mu.Unlock()
	r, ok, err := d.store.GetRestack(req.RestackID)
	if err != nil {
		return protocol.Restack{}, err
	}
	if !ok {
		return protocol.Restack{}, fmt.Errorf("restack %q not found", req.RestackID)
	}
	if r.Status != protocol.RestackMismatch {
		return protocol.Restack{}, fmt.Errorf("restack %s is %s; only a restack whose tree changed can be reset or kept", r.ID, r.Status)
	}
	switch req.Action {
	case protocol.RestackActionReset:
		if err := d.git.ResetRestack(ctx, r); err != nil {
			return protocol.Restack{}, err
		}
		r.Status = protocol.RestackReset
	case protocol.RestackActionKeep:
		r.Status = protocol.RestackKept
	default:
		return protocol.Restack{}, fmt.Errorf("unknown restack action %q (want reset or keep)", req.Action)
	}
	r, err = d.store.SaveRestack(r)
	if err != nil {
		return protocol.Restack{}, err
	}
	if err := d.sessions.UpdateRestackTimeline(r); err != nil {
		log.Printf("restack %s card: %v", r.ID, err)
	}
	return r, nil
}

// settleShipTurn hears every turn end: it clears the session's ship label once the ship turn ended and verifies the session's restacks whose turn ended.
func (d *Daemon) settleShipTurn(ev session.TurnSettled) {
	d.settleShipLabel(ev.Session.ID)
	d.settleRestacks(ev.Session.ID)
}

// shipPromptDone reports whether the prompt with user row messageID started a turn of sessionID that is no longer running. A prompt still in the queue has no row yet.
func (d *Daemon) shipPromptDone(sessionID, messageID string) (turnID string, done bool) {
	row, ok, err := d.store.FindTimelineRowByItemID(sessionID, messageID)
	if err != nil || !ok {
		return "", false
	}
	snap, ok := d.sessions.Get(sessionID)
	if !ok {
		return row.Item.TurnID, true
	}
	return row.Item.TurnID, snap.ActiveTurnID != row.Item.TurnID
}

// settleShipLabel removes the session's ship label once the turn its ship prompt started has ended.
func (d *Daemon) settleShipLabel(sessionID string) {
	snap, ok := d.sessions.Get(sessionID)
	if !ok {
		return
	}
	messageID := snap.Labels[protocol.LabelShip]
	if messageID == "" {
		return
	}
	if _, done := d.shipPromptDone(sessionID, messageID); !done {
		return
	}
	if _, err := d.sessions.Update(protocol.UpdateSessionRequest{SessionID: sessionID, Labels: map[string]string{protocol.LabelShip: ""}}); err != nil {
		log.Printf("ship label of %s: %v", sessionID, err)
	}
}

// settleRestacks verifies the pending restacks of sessionID (all sessions when empty) whose restack turn has ended: an unchanged head drops the restack, an unchanged tree records the "Restacked" card, a changed one the mismatch card with the reset and keep actions.
func (d *Daemon) settleRestacks(sessionID string) {
	if d.ship.pendingLoaded.Load() && d.ship.pendingRestacks.Load() == 0 {
		return
	}
	d.ship.mu.Lock()
	defer d.ship.mu.Unlock()
	pending, err := d.store.ListPendingRestacks()
	if err != nil {
		log.Printf("pending restacks: %v", err)
		return
	}
	remaining := int32(len(pending))
	for _, r := range pending {
		if r.SessionID == "" || (sessionID != "" && r.SessionID != sessionID) {
			continue
		}
		turnID, done := d.shipPromptDone(r.SessionID, r.MessageID)
		if !done {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		verified, err := d.git.VerifyRestack(ctx, r)
		cancel()
		if err != nil {
			// The checkout is gone or no longer a repository, so the rewrite cannot be checked; the backup ref keeps the old head.
			log.Printf("verify restack %s: %v", r.ID, err)
			_ = d.store.DeleteRestack(r.ID)
			remaining--
			continue
		}
		if verified.NewHead == r.OldHead {
			// The turn failed or left the branch alone, so there is no rewrite to report.
			log.Printf("restack %s rewrote nothing", r.ID)
			_ = d.store.DeleteRestack(r.ID)
			d.git.DeleteRestackRef(context.Background(), r)
			remaining--
			continue
		}
		verified.TurnID = turnID
		if row, err := d.sessions.AppendRestackTimeline(verified); err == nil {
			verified.RowSequence = row.Sequence
		} else {
			log.Printf("restack %s card: %v", r.ID, err)
		}
		if _, err := d.store.SaveRestack(verified); err != nil {
			log.Printf("save restack %s: %v", r.ID, err)
		} else if verified.Status != protocol.RestackPending {
			remaining--
		}
	}
	if remaining < 0 {
		remaining = 0
	}
	d.ship.pendingRestacks.Store(remaining)
	d.ship.pendingLoaded.Store(true)
}

// recoverShipState settles what a restart cut short: ship labels and restacks whose turn ended while the daemon was down. Every session is idle after a restart, so a prompt with a row has finished its turn.
func (d *Daemon) recoverShipState() {
	for _, a := range d.sessions.List("", false) {
		if a.Labels[protocol.LabelShip] != "" {
			d.settleShipLabel(a.ID)
		}
	}
	d.settleRestacks("")
}
