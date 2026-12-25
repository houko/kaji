//go:build !js

package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Continuing an idle agent on another connected host (T3 Code apps/server/src/peer/handoff/ThreadHandoff.ts and HandoffImport.ts, Cindy apps/desktop/src/main/task-migration/service.ts). The source daemon runs preflight, estimate and transfer: it packs the agent's code and conversation into a staging directory, streams the parts to the destination over the host link with the binary file transfer frames (SHA-256 checked on arrival), then asks the destination to import them. The destination imports idempotently by copy id into a new worktree of the project with the same remote, cloning it when asked, and creates the agent there without starting a turn.

const (
	// agentMoveTimeout bounds a whole move; agentImportTimeout bounds the destination's import, which may clone the repository.
	agentMoveTimeout   = 30 * time.Minute
	agentImportTimeout = 10 * time.Minute
	// agentMoveGitTimeout bounds packing the checkout.
	agentMoveGitTimeout = 5 * time.Minute
	// agentMoveStagingTTL is how long an incoming package that was never imported (a canceled or failed move) stays in the staging area.
	agentMoveStagingTTL = 24 * time.Hour
	// agentMoveProgressEvery throttles progress events while parts are sent.
	agentMoveProgressEvery = 150 * time.Millisecond
	agentMoveHistory       = 20
)

var moveIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{4,64}$`)

// agentMoves holds the moves this daemon is sending and serializes the imports it receives, since two imports racing for one branch or worktree path would each see it free (T3 Code HandoffGit.ts).
type agentMoves struct {
	mu       sync.Mutex
	jobs     map[string]*moveJob
	importMu sync.Mutex
}

type moveJob struct {
	snap   protocol.AgentMoveSnapshot
	cancel context.CancelFunc
}

func (d *Daemon) handleAgentMoveRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgAgentMoveEstimateReq:
		var req protocol.AgentMoveRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentMoveEstimateResp, sm.RequestID, nil, err)
			return true
		}
		est, err := d.estimateAgentMove(ctx, req)
		d.sendSessionReply(client, protocol.MsgAgentMoveEstimateResp, sm.RequestID, est, err)
	case protocol.MsgAgentMoveStartReq:
		var req protocol.AgentMoveRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentMoveStartResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.startAgentMove(req)
		d.sendSessionReply(client, protocol.MsgAgentMoveStartResp, sm.RequestID, snap, err)
	case protocol.MsgAgentMoveCancelReq:
		var req protocol.AgentMoveCancelRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentMoveCancelResp, sm.RequestID, nil, err)
			return true
		}
		var err error
		if req.MoveID != "" {
			err = d.cancelAgentMove(req.MoveID)
		} else {
			_, err = d.agents.DismissMoveProposal(req.AgentID)
		}
		d.sendSessionReply(client, protocol.MsgAgentMoveCancelResp, sm.RequestID, rawJSONCanceledTrue, err)
	case protocol.MsgAgentMoveListReq:
		list, err := d.listAgentMoves()
		d.sendSessionReply(client, protocol.MsgAgentMoveListResp, sm.RequestID, list, err)
	case protocol.MsgAgentImportPreflightReq:
		var req protocol.AgentImportPreflightRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentImportPreflightResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.importPreflight(ctx, req)
		d.sendSessionReply(client, protocol.MsgAgentImportPreflightResp, sm.RequestID, res, err)
	case protocol.MsgAgentImportReq:
		var req protocol.AgentImportRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAgentImportResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.importAgent(ctx, req)
		d.sendSessionReply(client, protocol.MsgAgentImportResp, sm.RequestID, res, err)
	default:
		return false
	}
	return true
}

// --- Source: preflight, estimate and transfer ---

// moveTarget is the connected host a move goes to.
type moveTarget struct {
	host   protocol.ConnectedHost
	online bool
}

func (d *Daemon) resolveMoveTarget(ref string) (moveTarget, error) {
	if d.conn.links.IsLocal(ref) {
		return moveTarget{}, errors.New("choose another host; the agent already runs on this one")
	}
	h, ok := d.conn.links.Resolve(ref)
	if !ok {
		return moveTarget{}, fmt.Errorf("connected host %q not found", ref)
	}
	_, _, err := d.conn.links.Client(h.ID)
	return moveTarget{host: h, online: err == nil}, nil
}

func (d *Daemon) agentMoveDir() string { return filepath.Join(d.cfgMgr.HomeDir(), "moves") }

// estimateAgentMove packs the agent's checkout into a scratch directory to measure it and asks the destination whether it can take it; nothing is sent.
func (d *Daemon) estimateAgentMove(ctx context.Context, req protocol.AgentMoveRequest) (protocol.AgentMoveEstimate, error) {
	est := protocol.AgentMoveEstimate{AgentID: req.AgentID, LimitBytes: protocol.MaxAgentMoveBytes, LimitFiles: protocol.MaxAgentMoveFiles}
	ag, blocker, err := d.agents.MoveBlocker(req.AgentID)
	if err != nil {
		return est, err
	}
	target, err := d.resolveMoveTarget(req.HostID)
	if err != nil {
		return est, err
	}
	est.HostID, est.HostName = target.host.ID, target.host.Name
	if blocker != nil {
		est.Blockers = append(est.Blockers, *blocker)
	}
	if !target.online {
		est.Blockers = append(est.Blockers, protocol.AgentMoveBlocker{Code: protocol.AgentMoveBlockHostOffline, Detail: target.host.Name})
	}

	if err := os.MkdirAll(d.agentMoveDir(), 0o700); err != nil {
		return est, err
	}
	dir, err := os.MkdirTemp(d.agentMoveDir(), "estimate-")
	if err != nil {
		return est, err
	}
	defer os.RemoveAll(dir)
	gctx, cancel := context.WithTimeout(ctx, agentMoveGitTimeout)
	defer cancel()
	snap, err := d.git.BuildMoveSnapshot(gctx, ag.Cwd, git.MoveSnapshotOptions{Dir: dir, MaxBytes: protocol.MaxAgentMoveBytes, MaxFiles: protocol.MaxAgentMoveFiles})
	if err != nil {
		return est, err
	}
	est.Files, est.Bytes, est.Commits, est.Branch, est.Skipped = snap.Files, snap.Bytes, snap.Commits, snap.Git.Branch, snap.Skipped
	est.Blockers = append(est.Blockers, snap.Blockers...)
	if !target.online || snap.Git.RemoteURL == "" {
		return est, nil
	}

	cli, _, err := d.conn.links.Client(target.host.ID)
	if err != nil {
		est.Blockers = append(est.Blockers, protocol.AgentMoveBlocker{Code: protocol.AgentMoveBlockHostOffline, Detail: target.host.Name})
		return est, nil
	}
	var pre protocol.AgentImportPreflightResponse
	if err := cli.Call(ctx, protocol.MsgAgentImportPreflightReq, protocol.AgentImportPreflightRequest{RemoteURL: snap.Git.RemoteURL, Branch: snap.Git.Branch, Provider: ag.Provider}, &pre); err != nil {
		return est, err
	}
	est.Project = pre.ProjectName
	est.Blockers = append(est.Blockers, pre.Blockers...)
	// The destination's branch may only move forward to this HEAD; a branch a checkout has there is left alone and the move continues on a new branch.
	if pre.BranchTip != "" && !pre.BranchCheckedOut && pre.BranchTip != snap.Git.HeadSHA && !d.git.IsAncestor(ctx, ag.Cwd, pre.BranchTip, snap.Git.HeadSHA) {
		est.Blockers = append(est.Blockers, protocol.AgentMoveBlocker{Code: protocol.AgentMoveBlockBranchDiverged, Detail: snap.Git.Branch})
	}
	return est, nil
}

// startAgentMove checks that the agent can move and runs the move in the background, reporting it through agent.move.progress.
func (d *Daemon) startAgentMove(req protocol.AgentMoveRequest) (protocol.AgentMoveSnapshot, error) {
	mode := req.Mode
	if mode == "" {
		mode = protocol.AgentMoveModeMove
	}
	if mode != protocol.AgentMoveModeMove && mode != protocol.AgentMoveModeCopy {
		return protocol.AgentMoveSnapshot{}, fmt.Errorf("unknown move mode %q (want move or copy)", mode)
	}
	if d.restartHeld() {
		return protocol.AgentMoveSnapshot{}, errRestartHold
	}
	ag, blocker, err := d.agents.MoveBlocker(req.AgentID)
	if err != nil {
		return protocol.AgentMoveSnapshot{}, err
	}
	if blocker != nil {
		return protocol.AgentMoveSnapshot{}, moveBlockerError(*blocker)
	}
	target, err := d.resolveMoveTarget(req.HostID)
	if err != nil {
		return protocol.AgentMoveSnapshot{}, err
	}
	if !target.online {
		return protocol.AgentMoveSnapshot{}, moveBlockerError(protocol.AgentMoveBlocker{Code: protocol.AgentMoveBlockHostOffline, Detail: target.host.Name})
	}
	now := time.Now().UTC()
	job := &moveJob{snap: protocol.AgentMoveSnapshot{
		ID:         "mv-" + uuid.NewString(),
		AgentID:    ag.ID,
		AgentTitle: ag.Title,
		HostID:     target.host.ID,
		HostName:   target.host.Name,
		Mode:       mode,
		Phase:      protocol.AgentMovePreparing,
		StartedAt:  now,
		UpdatedAt:  now,
	}}
	ctx, cancel := context.WithTimeout(context.Background(), agentMoveTimeout)
	job.cancel = cancel
	d.moves.mu.Lock()
	for _, j := range d.moves.jobs {
		if j.snap.AgentID == ag.ID && !j.snap.Finished() {
			d.moves.mu.Unlock()
			cancel()
			return protocol.AgentMoveSnapshot{}, errors.New("this agent is already being moved")
		}
	}
	if d.moves.jobs == nil {
		d.moves.jobs = make(map[string]*moveJob)
	}
	d.moves.jobs[job.snap.ID] = job
	snap := job.snap
	d.moves.mu.Unlock()
	// Starting a move answers the move the agent proposed.
	if ag.MoveProposal != nil {
		if _, err := d.agents.DismissMoveProposal(ag.ID); err != nil {
			d.logger().Warn("agent move: dismiss proposal", "agent", ag.ID, "err", err)
		}
	}
	d.publishAgentMove(snap, true)
	go d.runAgentMove(ctx, job, ag, req.AddProject)
	return snap, nil
}

func moveBlockerError(b protocol.AgentMoveBlocker) error {
	msg := strings.ReplaceAll(b.Code, "_", " ")
	if b.Detail != "" {
		msg += ": " + b.Detail
	}
	return errors.New("the agent cannot move (" + msg + ")")
}

// updateAgentMove changes a job under the lock and publishes the result; persist also saves it.
func (d *Daemon) updateAgentMove(job *moveJob, persist bool, fn func(*protocol.AgentMoveSnapshot)) protocol.AgentMoveSnapshot {
	d.moves.mu.Lock()
	fn(&job.snap)
	job.snap.UpdatedAt = time.Now().UTC()
	snap := job.snap
	d.moves.mu.Unlock()
	d.publishAgentMove(snap, persist)
	return snap
}

func (d *Daemon) publishAgentMove(snap protocol.AgentMoveSnapshot, persist bool) {
	if persist {
		if err := d.store.SaveAgentMove(snap); err != nil {
			d.logger().Warn("agent move: save", "move", snap.ID, "err", err)
		}
	}
	d.broadcastSessionEvent(protocol.MsgAgentMoveProgress, snap)
	d.busyChanged()
}

func (d *Daemon) runAgentMove(ctx context.Context, job *moveJob, ag protocol.AgentSnapshot, addProject bool) {
	defer job.cancel()
	// A finished move lives on in the store, which agent.move.list reads.
	defer func() {
		d.moves.mu.Lock()
		delete(d.moves.jobs, job.snap.ID)
		d.moves.mu.Unlock()
	}()
	fail := func(err error) {
		d.updateAgentMove(job, true, func(s *protocol.AgentMoveSnapshot) {
			if errors.Is(ctx.Err(), context.Canceled) && s.Cancelable() {
				s.Phase = protocol.AgentMoveCanceled
				return
			}
			s.Phase, s.Error = protocol.AgentMoveFailed, err.Error()
		})
	}
	dir := filepath.Join(d.agentMoveDir(), job.snap.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fail(err)
		return
	}
	defer os.RemoveAll(dir)

	gctx, cancel := context.WithTimeout(ctx, agentMoveGitTimeout)
	snap, err := d.git.BuildMoveSnapshot(gctx, ag.Cwd, git.MoveSnapshotOptions{Dir: dir, MaxBytes: protocol.MaxAgentMoveBytes, MaxFiles: protocol.MaxAgentMoveFiles})
	cancel()
	if err != nil {
		fail(err)
		return
	}
	if len(snap.Blockers) > 0 {
		fail(moveBlockerError(snap.Blockers[0]))
		return
	}
	if ws, ok, _ := d.store.GetWorkspace(ag.WorkspaceID); ok {
		snap.Git.BaseBranch = ws.BaseBranch
	}
	items, err := d.agents.MoveTimeline(ag.ID)
	if err != nil {
		fail(err)
		return
	}
	timeline, err := json.Marshal(items)
	if err != nil {
		fail(err)
		return
	}
	if int64(len(timeline)) > protocol.MaxAgentMoveTimelineBytes {
		fail(fmt.Errorf("the conversation is %d bytes, over the %d a move carries", len(timeline), protocol.MaxAgentMoveTimelineBytes))
		return
	}
	if err := os.WriteFile(filepath.Join(dir, protocol.AgentMovePartTimeline), timeline, 0o600); err != nil {
		fail(err)
		return
	}
	sum := sha256.Sum256(timeline)
	parts := append(slices.Clone(snap.Parts), protocol.AgentMovePart{Name: protocol.AgentMovePartTimeline, Size: int64(len(timeline)), SHA256: hex.EncodeToString(sum[:])})
	var total int64
	for _, p := range parts {
		total += p.Size
	}

	cli, _, err := d.conn.links.Client(job.snap.HostID)
	if err != nil {
		fail(err)
		return
	}
	sendStart := time.Now()
	d.updateAgentMove(job, true, func(s *protocol.AgentMoveSnapshot) {
		s.Phase, s.TotalBytes, s.Files = protocol.AgentMoveSending, total, snap.Files
	})
	var sent int64
	lastPublish := time.Time{}
	progress := func(n int64) {
		if time.Since(lastPublish) < agentMoveProgressEvery && sent+n < total {
			return
		}
		lastPublish = time.Now()
		elapsed := max(time.Since(sendStart).Seconds(), 0.001)
		d.updateAgentMove(job, false, func(s *protocol.AgentMoveSnapshot) {
			s.SentBytes = sent + n
			s.BytesPerSec = int64(float64(sent+n) / elapsed)
		})
	}
	for _, p := range parts {
		f, err := os.Open(filepath.Join(dir, p.Name))
		if err != nil {
			fail(err)
			return
		}
		err = cli.UploadMovePart(ctx, job.snap.ID, p, f, progress)
		f.Close()
		if err != nil {
			fail(err)
			return
		}
		sent += p.Size
	}
	if ctx.Err() != nil {
		fail(ctx.Err())
		return
	}

	// From here the move can no longer be canceled: the agent takes no prompts until the destination answers.
	if err := d.agents.BeginMove(ag.ID, ag.LastSequence); err != nil {
		fail(err)
		return
	}
	// The switch to importing and cancelAgentMove both run under the lock, so a cancel either lands before it or is refused.
	d.moves.mu.Lock()
	if ctx.Err() != nil {
		d.moves.mu.Unlock()
		if _, err := d.agents.EndMove(ag.ID, "", ""); err != nil {
			d.logger().Warn("agent move: release agent", "agent", ag.ID, "err", err)
		}
		fail(ctx.Err())
		return
	}
	job.snap.Phase, job.snap.SentBytes, job.snap.UpdatedAt = protocol.AgentMoveImporting, total, time.Now().UTC()
	importing := job.snap
	d.moves.mu.Unlock()
	d.publishAgentMove(importing, true)
	host, _ := os.Hostname()
	ictx, icancel := context.WithTimeout(context.Background(), agentImportTimeout)
	var res protocol.AgentImportResult
	err = cli.Call(ictx, protocol.MsgAgentImportReq, protocol.AgentImportRequest{
		CopyID:         job.snap.ID,
		Mode:           job.snap.Mode,
		SourceServerID: d.cfgMgr.ServerID(),
		SourceHostName: strings.TrimSuffix(host, ".local"),
		Agent:          ag,
		Git:            snap.Git,
		Parts:          parts,
		AddProject:     addProject,
	}, &res)
	icancel()
	movedTo := ""
	if err == nil && job.snap.Mode == protocol.AgentMoveModeMove {
		movedTo = protocol.AgentMoveLink(res.ServerID, res.AgentID)
	}
	if _, endErr := d.agents.EndMove(ag.ID, movedTo, job.snap.HostName); endErr != nil && err == nil {
		err = endErr
	}
	if err != nil {
		fail(err)
		return
	}
	d.updateAgentMove(job, true, func(s *protocol.AgentMoveSnapshot) {
		s.Phase, s.Result = protocol.AgentMoveDone, &res
	})
}

// cancelAgentMove stops a move that has not reached the destination's import yet.
func (d *Daemon) cancelAgentMove(moveID string) error {
	d.moves.mu.Lock()
	defer d.moves.mu.Unlock()
	job := d.moves.jobs[moveID]
	switch {
	case job == nil || job.snap.Finished():
		return fmt.Errorf("move %q is not running", moveID)
	case !job.snap.Cancelable():
		return errors.New("the destination is already importing; the move can no longer be canceled")
	}
	// Canceling under the lock keeps runAgentMove from switching to importing in between (see there).
	job.cancel()
	return nil
}

// listAgentMoves returns the running moves and the most recent finished ones, newest first. A move the store has as running was cut off by a restart and is reported failed.
func (d *Daemon) listAgentMoves() ([]protocol.AgentMoveSnapshot, error) {
	stored, err := d.store.ListAgentMoves(agentMoveHistory)
	if err != nil {
		return nil, err
	}
	d.moves.mu.Lock()
	defer d.moves.mu.Unlock()
	out := make([]protocol.AgentMoveSnapshot, 0, len(stored))
	for _, m := range stored {
		if j := d.moves.jobs[m.ID]; j != nil {
			m = j.snap
		} else if !m.Finished() {
			m.Phase, m.Error = protocol.AgentMoveFailed, "the daemon restarted during the move"
		}
		out = append(out, m)
	}
	return out, nil
}

// --- Destination: staging uploads, preflight and import ---

// moveUpload streams one incoming part of a move package into the staging area and checks its size and digest when it ends.
type moveUpload struct {
	file    *os.File
	hash    hash.Hash
	size    int64
	written int64
	sha     string
}

func (d *Daemon) moveStagingDir(moveID string) string {
	return filepath.Join(d.agentMoveDir(), "incoming", moveID)
}

// beginMoveUpload opens the staging file of one part; the part name, size and digest come from the begin frame.
func (d *Daemon) beginMoveUpload(meta protocol.FileBeginMeta) (*moveUpload, error) {
	if !moveIDPattern.MatchString(meta.MoveID) {
		return nil, errors.New("invalid move id")
	}
	if !slices.Contains(protocol.AgentMovePartNames, meta.Path) {
		return nil, fmt.Errorf("unknown move part %q", meta.Path)
	}
	limit := protocol.MaxAgentMoveBytes
	if meta.Path == protocol.AgentMovePartTimeline {
		limit = protocol.MaxAgentMoveTimelineBytes
	}
	if meta.Size < 0 || meta.Size > limit {
		return nil, fmt.Errorf("move part %s is %d bytes, over the %d limit", meta.Path, meta.Size, limit)
	}
	if meta.SHA256 == "" {
		return nil, errors.New("move part digest is required")
	}
	d.sweepMoveStaging()
	dir := d.moveStagingDir(meta.MoveID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, meta.Path), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &moveUpload{file: f, hash: sha256.New(), size: meta.Size, sha: meta.SHA256}, nil
}

func (u *moveUpload) write(p []byte) error {
	if u.written+int64(len(p)) > u.size {
		return errors.New("move part is larger than announced")
	}
	if _, err := u.file.Write(p); err != nil {
		return err
	}
	u.hash.Write(p)
	u.written += int64(len(p))
	return nil
}

// finish closes the part and keeps it only when its size and SHA-256 match the begin frame.
func (u *moveUpload) finish() error {
	if err := u.file.Close(); err != nil {
		return err
	}
	if u.written != u.size || hex.EncodeToString(u.hash.Sum(nil)) != u.sha {
		_ = os.Remove(u.file.Name())
		return errors.New("move part failed its integrity check")
	}
	return nil
}

func (u *moveUpload) abort() {
	_ = u.file.Close()
	_ = os.Remove(u.file.Name())
}

// sweepMoveStaging removes incoming packages that were never imported.
func (d *Daemon) sweepMoveStaging() {
	root := filepath.Join(d.agentMoveDir(), "incoming")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > agentMoveStagingTTL {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

// findMoveProject returns the git project whose remote is the same repository as remoteURL.
func (d *Daemon) findMoveProject(ctx context.Context, remoteURL string) (*protocol.Project, error) {
	projects, err := d.store.ListProjects()
	if err != nil {
		return nil, err
	}
	// Pass 1: match stored RemoteURLs in memory without spawning git subprocesses.
	var missing []int
	for i := range projects {
		p := &projects[i]
		if !p.IsGitRepo {
			continue
		}
		if p.RemoteURL != "" {
			if gitremote.Same(p.RemoteURL, remoteURL) {
				if _, err := os.Stat(p.Path); err == nil {
					cp := *p
					return &cp, nil
				}
			}
			continue
		}
		missing = append(missing, i)
	}
	if len(missing) == 0 {
		return nil, nil
	}
	// Pass 2: resolve missing RemoteURLs in parallel with bounded concurrency, preserving project order.
	matched := make([]bool, len(missing))
	workers := min(len(missing), 8)
	if workers == 1 {
		p := projects[missing[0]]
		if remote := d.git.RemoteURL(ctx, p.Path); gitremote.Same(remote, remoteURL) {
			if _, err := os.Stat(p.Path); err == nil {
				return &p, nil
			}
		}
		return nil, nil
	}
	ch := make(chan int, len(missing))
	for i := range missing {
		ch <- i
	}
	close(ch)
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for idx := range ch {
				p := projects[missing[idx]]
				if remote := d.git.RemoteURL(ctx, p.Path); gitremote.Same(remote, remoteURL) {
					if _, err := os.Stat(p.Path); err == nil {
						matched[idx] = true
					}
				}
			}
		}()
	}
	wg.Wait()
	for idx, ok := range matched {
		if ok {
			cp := projects[missing[idx]]
			return &cp, nil
		}
	}
	return nil, nil
}

func (d *Daemon) importPreflight(ctx context.Context, req protocol.AgentImportPreflightRequest) (protocol.AgentImportPreflightResponse, error) {
	var res protocol.AgentImportPreflightResponse
	if _, ok := d.providers.Get(req.Provider); !ok {
		res.Blockers = append(res.Blockers, protocol.AgentMoveBlocker{Code: protocol.AgentMoveBlockProviderMissing, Detail: req.Provider})
	}
	proj, err := d.findMoveProject(ctx, req.RemoteURL)
	if err != nil {
		return res, err
	}
	if proj == nil {
		res.Blockers = append(res.Blockers, protocol.AgentMoveBlocker{Code: protocol.AgentMoveBlockProjectMissing, Detail: req.RemoteURL})
		return res, nil
	}
	res.ProjectID, res.ProjectName = proj.ID, proj.Name
	res.BranchTip, res.BranchCheckedOut, err = d.git.MoveBranchState(ctx, proj.Path, req.Branch)
	return res, err
}

// importAgent imports a move package once per copy id; a repeated request returns the first result, and a failed one can be retried.
func (d *Daemon) importAgent(ctx context.Context, req protocol.AgentImportRequest) (protocol.AgentImportResult, error) {
	if !moveIDPattern.MatchString(req.CopyID) {
		return protocol.AgentImportResult{}, errors.New("invalid copy id")
	}
	d.moves.importMu.Lock()
	defer d.moves.importMu.Unlock()
	if rec, ok, err := d.store.GetAgentImport(req.CopyID); err != nil {
		return protocol.AgentImportResult{}, err
	} else if ok && rec.Status == store.AgentImportDone && rec.Result != nil {
		return *rec.Result, nil
	}
	if err := d.store.SaveAgentImport(store.AgentImportRecord{CopyID: req.CopyID, Status: store.AgentImportRunning}); err != nil {
		return protocol.AgentImportResult{}, err
	}
	ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentImportTimeout)
	defer cancel()
	res, err := d.runAgentImport(ictx, req)
	if err != nil {
		if serr := d.store.SaveAgentImport(store.AgentImportRecord{CopyID: req.CopyID, Status: store.AgentImportFailed, Error: err.Error()}); serr != nil {
			d.logger().Warn("agent import: save", "copy", req.CopyID, "err", serr)
		}
		return protocol.AgentImportResult{}, err
	}
	if err := d.store.SaveAgentImport(store.AgentImportRecord{CopyID: req.CopyID, Status: store.AgentImportDone, Result: &res}); err != nil {
		return protocol.AgentImportResult{}, err
	}
	_ = os.RemoveAll(d.moveStagingDir(req.CopyID))
	return res, nil
}

// copyIDSuffix derives stable short IDs from a copy id, so a retried import reuses the workspace and agent IDs of the first attempt.
func copyIDSuffix(copyID string) string {
	sum := sha256.Sum256([]byte(copyID))
	return hex.EncodeToString(sum[:])[:8]
}

func (d *Daemon) runAgentImport(ctx context.Context, req protocol.AgentImportRequest) (protocol.AgentImportResult, error) {
	dir := d.moveStagingDir(req.CopyID)
	files := map[string]string{}
	for _, p := range req.Parts {
		if !slices.Contains(protocol.AgentMovePartNames, p.Name) {
			return protocol.AgentImportResult{}, fmt.Errorf("unknown move part %q", p.Name)
		}
		file := filepath.Join(dir, p.Name)
		if err := checkMovePart(file, p); err != nil {
			return protocol.AgentImportResult{}, err
		}
		files[p.Name] = file
	}
	if files[protocol.AgentMovePartTimeline] == "" {
		return protocol.AgentImportResult{}, errors.New("the move package has no conversation")
	}
	raw, err := os.ReadFile(files[protocol.AgentMovePartTimeline])
	if err != nil {
		return protocol.AgentImportResult{}, err
	}
	var items []protocol.TimelineItem
	if err := json.Unmarshal(raw, &items); err != nil {
		return protocol.AgentImportResult{}, err
	}
	if _, ok := d.providers.Get(req.Agent.Provider); !ok {
		return protocol.AgentImportResult{}, fmt.Errorf("provider %q is not available on this host", req.Agent.Provider)
	}
	subdir := path.Clean("/" + req.Git.Subdir)[1:]

	proj, err := d.findMoveProject(ctx, req.Git.RemoteURL)
	if err != nil {
		return protocol.AgentImportResult{}, err
	}
	if proj == nil {
		if !req.AddProject {
			return protocol.AgentImportResult{}, errors.New("no project on this host has the repository " + req.Git.RemoteURL)
		}
		if proj, err = d.cloneMoveProject(ctx, req.Git); err != nil {
			return protocol.AgentImportResult{}, err
		}
	}

	suffix := copyIDSuffix(req.CopyID)
	branch, err := d.git.PrepareMoveBranch(ctx, proj.Path, req.Git, files[protocol.AgentMovePartBundle], git.AutoBranchName(req.Agent.Title))
	if err != nil {
		return protocol.AgentImportResult{}, err
	}
	base := req.Git.BaseBranch
	if base != "" && !d.git.RefExists(ctx, proj.Path, base) {
		base = ""
	}
	ws, err := d.provisionWorkspace(ctx, protocol.CreateWorkspaceRequest{
		ProjectID:      proj.ID,
		Cwd:            proj.Path,
		CreateWorktree: true,
		WorktreeAction: protocol.WorktreeActionCheckout,
		RefName:        branch,
		BaseBranch:     base,
	}, "ws-"+suffix)
	if err != nil {
		return protocol.AgentImportResult{}, err
	}
	rollback := func() {
		if _, err := d.archiveWorkspace(ws, true, true); err != nil {
			d.logger().Warn("agent import: roll back workspace", "workspace", ws.ID, "err", err)
		}
	}
	skipped, err := d.git.ApplyMoveChanges(ctx, ws.Cwd, files[protocol.AgentMovePartPatch], files[protocol.AgentMovePartUntracked])
	if err != nil {
		rollback()
		return protocol.AgentImportResult{}, err
	}
	cwd := ws.Cwd
	if subdir != "" {
		cwd = filepath.Join(ws.Cwd, filepath.FromSlash(subdir))
	}
	agentID := "ag-" + suffix
	snap, err := d.agents.ImportMoved(agent.MovedAgent{
		AgentID:        agentID,
		WorkspaceID:    ws.ID,
		Cwd:            cwd,
		Source:         req.Agent,
		SourceServerID: req.SourceServerID,
		SourceHostName: req.SourceHostName,
		Items:          items,
	})
	if err != nil {
		if _, ok := d.agents.Get(agentID); ok {
			if derr := d.agents.Delete(agentID); derr != nil {
				d.logger().Warn("agent import: roll back agent", "agent", agentID, "err", derr)
			}
		}
		rollback()
		return protocol.AgentImportResult{}, err
	}
	return protocol.AgentImportResult{
		CopyID:      req.CopyID,
		ServerID:    d.cfgMgr.ServerID(),
		AgentID:     snap.ID,
		WorkspaceID: ws.ID,
		ProjectID:   proj.ID,
		Cwd:         cwd,
		Branch:      branch,
		Skipped:     skipped,
	}, nil
}

// checkMovePart verifies a staged part against the manifest again before it is applied.
func checkMovePart(file string, p protocol.AgentMovePart) error {
	f, err := os.Open(file)
	if err != nil {
		return fmt.Errorf("move part %s was not received", p.Name)
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if n != p.Size || hex.EncodeToString(h.Sum(nil)) != p.SHA256 {
		return fmt.Errorf("move part %s failed its integrity check", p.Name)
	}
	return nil
}

// cloneMoveProject clones the moved repository into a folder mirroring the source checkout's path under this host's home ("name 2", "name 3" when taken) and adds it as a project (Cindy task migration, T3 Code "Add project and move").
func (d *Daemon) cloneMoveProject(ctx context.Context, g protocol.AgentMoveGit) (*protocol.Project, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	rel := path.Clean("/" + g.RepoPath)[1:]
	if rel == "" {
		rel = strings.TrimSuffix(path.Base(strings.TrimRight(g.RemoteURL, "/")), ".git")
	}
	target := filepath.Join(home, filepath.FromSlash(rel))
	for n := 2; ; n++ {
		if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
			break
		}
		target = filepath.Join(home, filepath.FromSlash(rel)+" "+strconv.Itoa(n))
	}
	if err := d.git.CloneMoveRemote(ctx, g.RemoteURL, target); err != nil {
		return nil, err
	}
	proj, err := d.createProject(ctx, protocol.CreateProjectRequest{Path: target})
	if err != nil {
		return nil, err
	}
	return &proj, nil
}
