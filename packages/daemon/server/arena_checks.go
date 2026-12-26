//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	arenaCheckTimeout = 15 * time.Minute
	// arenaCheckOutput is how much of a check's output goes with the workspace to every client.
	arenaCheckOutput = 2 << 10
	// maxArenaCheckRuns bounds the checks at a time: the entries of an arena finish close together, and each check may use the whole computer.
	maxArenaCheckRuns = 2
)

// arenaChecks runs the checks of arena entries. Each turn of an entry's session outdates what was found before: a run that is going ends, and the outcome is cleared until the turn is over.
type arenaChecks struct {
	d     *Daemon
	slots chan struct{}
	unsub func()

	mu     sync.Mutex
	closed bool
	seq    uint64
	last   map[string]protocol.SessionStatus // session id -> status
	runs   map[string]arenaCheckRun          // workspace id -> its latest turn or run
}

type arenaCheckRun struct {
	seq    uint64
	cancel context.CancelFunc
}

func startArenaChecks(d *Daemon) *arenaChecks {
	c := &arenaChecks{d: d, slots: make(chan struct{}, maxArenaCheckRuns), last: map[string]protocol.SessionStatus{}, runs: map[string]arenaCheckRun{}}
	// A check that the end of the daemon cut short starts over.
	if list, err := d.store.ListWorkspaces(false); err == nil {
		for _, ws := range list {
			if ws.ArenaCheck != nil && ws.ArenaCheck.Status == protocol.ArenaCheckRunning {
				c.start(ws.ID)
			}
		}
	}
	c.unsub = d.sessions.Subscribe("arena-checks", session.Listener{
		OnSessionUpdate: c.sessionUpdated,
		OnDeleted: func(id string) {
			c.mu.Lock()
			delete(c.last, id)
			c.mu.Unlock()
		},
	})
	return c
}

func (c *arenaChecks) close() {
	c.unsub()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for _, r := range c.runs {
		r.cancel()
	}
}

// sessionUpdated follows the turns of the sessions that people and arenas start; those a session starts for itself work for its turn.
func (c *arenaChecks) sessionUpdated(snap protocol.SessionSnapshot) {
	if snap.WorkspaceID == "" || snap.ParentSessionID != "" {
		return
	}
	c.mu.Lock()
	prev, seen := c.last[snap.ID]
	c.last[snap.ID] = snap.Status
	c.mu.Unlock()
	switch {
	case snap.Status == protocol.SessionStatusRunning && prev != protocol.SessionStatusRunning:
		c.outdate(snap.WorkspaceID)
	case snap.Status == protocol.SessionStatusIdle && seen && prev == protocol.SessionStatusRunning:
		c.start(snap.WorkspaceID)
	}
}

// next ends the workspace's run and returns the context and number of what comes after it; the number is 0 once the daemon ends.
func (c *arenaChecks) next(workspaceID string) (context.Context, uint64) {
	ctx, cancel := context.WithCancel(context.Background())
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		cancel()
		return ctx, 0
	}
	if r, ok := c.runs[workspaceID]; ok {
		r.cancel()
	}
	c.seq++
	c.runs[workspaceID] = arenaCheckRun{seq: c.seq, cancel: cancel}
	return ctx, c.seq
}

// done forgets the run unless another one took its place.
func (c *arenaChecks) done(workspaceID string, seq uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r, ok := c.runs[workspaceID]; ok && r.seq == seq {
		r.cancel()
		delete(c.runs, workspaceID)
	}
}

// set writes the outcome of run seq to the workspace unless another one took its place.
func (c *arenaChecks) set(workspaceID string, seq uint64, change func(check *protocol.ArenaCheck)) {
	saved, ok, err := c.d.store.UpdateWorkspace(workspaceID, func(ws *protocol.Workspace) bool {
		c.mu.Lock()
		current := c.runs[workspaceID].seq == seq
		c.mu.Unlock()
		if !current || ws.ArenaCheck == nil {
			return false
		}
		check := *ws.ArenaCheck
		change(&check)
		if check.Equal(ws.ArenaCheck) {
			return false
		}
		ws.ArenaCheck = &check
		return true
	})
	if err != nil {
		c.d.logger().Warn("arena check not saved", "workspace", workspaceID, "err", err)
		return
	}
	if ok {
		c.d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	}
}

func (c *arenaChecks) outdate(workspaceID string) {
	_, seq := c.next(workspaceID)
	if seq == 0 {
		return
	}
	go func() {
		defer c.done(workspaceID, seq)
		c.set(workspaceID, seq, func(check *protocol.ArenaCheck) { *check = protocol.ArenaCheck{Command: check.Command} })
	}()
}

func (c *arenaChecks) start(workspaceID string) {
	ctx, seq := c.next(workspaceID)
	if seq == 0 {
		return
	}
	go func() {
		defer c.done(workspaceID, seq)
		ws, ok, err := c.d.store.GetWorkspace(workspaceID)
		if err != nil || !ok || ws.ArenaCheck == nil || ws.Archived {
			return
		}
		c.set(workspaceID, seq, func(check *protocol.ArenaCheck) {
			*check = protocol.ArenaCheck{Command: check.Command, Status: protocol.ArenaCheckRunning}
		})
		select {
		case c.slots <- struct{}{}:
			defer func() { <-c.slots }()
		case <-ctx.Done():
			return
		}
		started := time.Now()
		code, output := schedule.RunCheck(ctx, ws.ArenaCheck.Command, ws.Cwd, c.d.workspaceProcessEnv(ws.ID, ws.Cwd), arenaCheckTimeout, arenaCheckOutput)
		if ctx.Err() != nil {
			return
		}
		now := time.Now().UTC()
		c.set(workspaceID, seq, func(check *protocol.ArenaCheck) {
			*check = protocol.ArenaCheck{Command: ws.ArenaCheck.Command, Status: protocol.ArenaCheckPassed, ExitCode: code, Output: strings.TrimSpace(output), DurationMs: now.Sub(started).Milliseconds(), FinishedAt: &now}
			if code != 0 {
				check.Status = protocol.ArenaCheckFailed
			}
		})
	}()
}

// normalizeArenaCheck validates an arena's check command. A command runs on the computer as a terminal's does, so it needs the same permission.
func normalizeArenaCheck(client *wsClient, command string) (string, error) {
	command = strings.TrimSpace(command)
	switch {
	case command == "":
		return "", nil
	case !client.permissions().has(protocol.PermWorkspaceWrite):
		return "", fmt.Errorf("permission denied: an arena's check runs a command, which requires %s", protocol.PermWorkspaceWrite)
	case len(command) > protocol.MaxArenaCheckCommand || strings.ContainsRune(command, 0):
		return "", fmt.Errorf("the check command must be at most %d bytes", protocol.MaxArenaCheckCommand)
	}
	return command, nil
}

// setArenaCheck gives an entry its check. A rerun of the launch leaves the outcome of the same command alone.
func (d *Daemon) setArenaCheck(ws protocol.Workspace, command string, sess *protocol.SessionSnapshot) (protocol.Workspace, error) {
	if command == "" || ws.ArenaCheck != nil && ws.ArenaCheck.Command == command {
		return ws, nil
	}
	ws, err := d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) { ws.ArenaCheck = &protocol.ArenaCheck{Command: command} })
	// The session of a quick agent may have finished before its entry had the check.
	if err == nil && sess != nil && sess.Status == protocol.SessionStatusIdle {
		d.arenaChecks.start(ws.ID)
	}
	return ws, err
}

// recordArena notes who took part in the winner's arena and that its work was kept. Another entry that was kept before stays noted.
func (d *Daemon) recordArena(winner protocol.Workspace) error {
	if winner.ArenaGroupID == "" {
		return nil
	}
	lanes, err := d.store.ListWorkspaces(true)
	if err != nil {
		return err
	}
	results, err := d.store.ArenaResults("")
	if err != nil {
		return err
	}
	kept := map[string]bool{winner.ID: true}
	for _, r := range results {
		if r.GroupID == winner.ArenaGroupID {
			for _, e := range r.Entries {
				kept[e.WorkspaceID] = kept[e.WorkspaceID] || e.Kept
			}
		}
	}
	out := protocol.ArenaResult{GroupID: winner.ArenaGroupID, ProjectID: winner.ProjectID, DecidedAt: time.Now().UTC()}
	for _, ws := range lanes {
		if ws.ArenaGroupID != winner.ArenaGroupID {
			continue
		}
		sessions, err := d.store.ListSessions(ws.ID, true)
		if err != nil {
			return err
		}
		var first *protocol.SessionSnapshot
		for i, s := range sessions {
			if s.ParentSessionID == "" && (first == nil || s.CreatedAt.Before(first.CreatedAt)) {
				first = &sessions[i]
			}
		}
		if first == nil {
			continue
		}
		entry := protocol.ArenaEntry{WorkspaceID: ws.ID, Provider: first.Provider, Model: first.Model, Kept: kept[ws.ID]}
		if ws.ArenaCheck != nil {
			entry.Check = ws.ArenaCheck.Status
		}
		out.Entries = append(out.Entries, entry)
	}
	return d.store.SaveArenaResult(out)
}

// handleArenaCheckRPC runs an entry's check again and tells how the agents did in the decided arenas.
func (d *Daemon) handleArenaCheckRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgArenaCheckReq:
		var req protocol.ArenaCheckRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			ws, ok, lookupErr := d.store.GetWorkspace(req.WorkspaceID)
			switch {
			case lookupErr != nil:
				err = lookupErr
			case !ok || ws.Archived:
				err = fmt.Errorf("workspace %q not found", req.WorkspaceID)
			case ws.ArenaCheck == nil:
				err = errors.New("this workspace has no arena check")
			default:
				d.arenaChecks.start(ws.ID)
			}
		}
		d.sendSessionReply(client, protocol.MsgArenaCheckResp, sm.RequestID, map[string]bool{"started": err == nil}, err)
		return true

	case protocol.MsgArenaStandingsReq:
		var req protocol.ArenaStandingsRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgArenaStandingsResp, sm.RequestID, nil, err)
			return true
		}
		results, err := d.store.ArenaResults(req.ProjectID)
		d.sendSessionReply(client, protocol.MsgArenaStandingsResp, sm.RequestID, protocol.ArenaStandings(results), err)
		return true
	}
	return false
}
