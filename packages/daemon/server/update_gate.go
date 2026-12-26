//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/scripts"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/workflows"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Idle-gated restarts (Alma's auto-update-idle-restart). The daemon reports the work a restart would cut short (daemon.busy) and, on daemon.prepare_restart, holds new turns, schedule runs, workflow steps and session moves until the work in flight settles, so the desktop app can replace it with its own version without stopping a session mid-turn. A turn in a worker process does not have to settle: it goes on while the daemon is replaced, and the next daemon takes it up again.

const (
	// restartHoldGrace releases a hold that reported ready when no restart follows, so a client that went away cannot leave the daemon refusing work.
	restartHoldGrace = 2 * time.Minute
	// restartHoldPoll rechecks the busy state while a prepare waits, in case a change was not signalled.
	restartHoldPoll = 2 * time.Second
)

// errRestartHold refuses new work while the daemon settles for a restart.
var errRestartHold = errors.New("the daemon is preparing to restart; try again once it is back")

// updateGate tracks the work that blocks a restart and the prepare_restart hold.
type updateGate struct {
	// pushMu spans reading the state and sending it, so that of two changes at once the older state is never sent last.
	pushMu sync.Mutex
	mu     sync.Mutex
	// turns holds the sessions working on a turn or left with subagents that outlived one, by ID.
	turns map[string]busySession
	// workflows holds the running workflow runs, by run ID.
	workflows map[string]busyWorkflow
	// pushed is the last state sent as daemon.busy.changed.
	pushed busyKey
	// changed is closed and replaced on every change, waking the prepares that wait for the daemon to settle.
	changed chan struct{}
	holding bool
	// released is closed when the current hold ends.
	released  chan struct{}
	stopGrace func() bool
	unsub     func()
}

type busySession struct {
	title       string
	turnID      string
	permissions int
	// subagentsOnly marks a session whose turn ended while its provider's subagents go on.
	subagentsOnly bool
}

type busyWorkflow struct {
	name string
	// sessionID is the session whose turn the run waits for, and takes up again after a restart.
	sessionID string
}

// busyKey is the part of a DaemonBusy whose change is pushed to clients; the terminal count is not.
type busyKey struct {
	busy                                                                                                  bool
	turns, permissions, schedules, workflows, moves, kilnJobs, oauthFlows, gitCommands, deploys, detached int
	preparing                                                                                             bool
}

func keyOf(b protocol.DaemonBusy) busyKey {
	return busyKey{b.Busy, b.RunningTurns, b.PendingPermissions, b.RunningSchedules, b.RunningWorkflows, b.ActiveMoves, b.KilnJobs, b.OAuthFlows, b.GitCommands, b.Deploys, b.DetachedTurns, b.PreparingRestart}
}

// wireUpdateGate feeds the gate the sessions that work on a turn or left subagents running; schedule runs, workflow runs and moves report through their own callbacks (see wireKeepAwake, trackWorkflowRun and publishSessionMove).
func (d *Daemon) wireUpdateGate() {
	g := &d.gate
	g.mu.Lock()
	g.turns = make(map[string]busySession)
	g.workflows = make(map[string]busyWorkflow)
	g.changed = make(chan struct{})
	g.mu.Unlock()
	setSession := func(changed protocol.SessionSnapshot) {
		id := changed.ID
		g.mu.Lock()
		// The end of a turn and that of a subagent are reported by two goroutines, so an older snapshot can arrive last. The session's current one decides.
		snap, _ := d.sessions.Get(id)
		working := protocol.SessionHasOwnWork(snap)
		prev, had := g.turns[id]
		next := busySession{title: snap.Title, turnID: snap.ActiveTurnID, permissions: len(snap.PendingPermissions)}
		next.subagentsOnly = snap.Status != protocol.SessionStatusRunning && snap.Status != protocol.SessionStatusInitializing
		if working {
			g.turns[id] = next
		} else {
			delete(g.turns, id)
		}
		moved := had != working || (working && prev != next)
		g.mu.Unlock()
		if moved {
			d.busyChanged()
		}
	}
	g.unsub = d.sessions.Subscribe("update-gate", session.Listener{
		OnSessionUpdate: setSession,
		OnDeleted: func(sessionID string) {
			g.mu.Lock()
			_, had := g.turns[sessionID]
			delete(g.turns, sessionID)
			g.mu.Unlock()
			if had {
				d.busyChanged()
			}
		},
	})
	for _, snap := range d.sessions.List("", false) {
		setSession(snap)
	}
	if d.agentWorkers != nil {
		d.agentWorkers.OnTurnHeld(d.busyChanged)
	}
	d.workflows.OnParked(d.busyChanged)
}

// trackWorkflowRun counts a workflow run while it executes; a run waiting at a gate is kept across a restart, so it does not block one.
func (d *Daemon) trackWorkflowRun(run protocol.WorkflowRun) {
	g := &d.gate
	g.mu.Lock()
	if g.workflows == nil {
		g.mu.Unlock()
		return
	}
	prev, had := g.workflows[run.ID]
	running := run.Status == "running"
	next := busyWorkflow{name: run.Name, sessionID: workflows.WaitingSession(run)}
	if running {
		g.workflows[run.ID] = next
	} else {
		delete(g.workflows, run.ID)
	}
	g.mu.Unlock()
	if had != running || (running && prev != next) {
		d.busyChanged()
	}
}

// daemonBusy computes the work a restart would cut short.
func (d *Daemon) daemonBusy() protocol.DaemonBusy {
	var b protocol.DaemonBusy
	g := &d.gate
	g.mu.Lock()
	// detached reports whether the session's turn goes on in its worker while the daemon restarts.
	detached := make(map[string]bool)
	for id, a := range g.turns {
		if d.agentWorkers != nil && a.subagentsOnly {
			// A session in a worker keeps its subagents. The session is not detached, though: a workflow or schedule run that waits for it has no turn to take up again.
			if _, ok := d.agentWorkers.LiveTurns(id); ok {
				b.DetachedTurns++
				continue
			}
		}
		if d.agentWorkers != nil && a.turnID != "" && d.agentWorkers.HoldsTurn(id, a.turnID) {
			detached[id] = true
			b.DetachedTurns++
			continue
		}
		b.RunningTurns++
		b.PendingPermissions += a.permissions
		b.Work = append(b.Work, protocol.DaemonBusyWork{Kind: protocol.BusyWorkTurn, ID: id, Title: a.title})
	}
	for id, run := range g.workflows {
		if detached[run.sessionID] || d.workflows.Parked(id) {
			continue
		}
		b.RunningWorkflows++
		b.Work = append(b.Work, protocol.DaemonBusyWork{Kind: protocol.BusyWorkWorkflow, ID: id, Title: run.name})
	}
	b.PreparingRestart = g.holding
	g.mu.Unlock()
	if d.schedules != nil {
		for _, run := range d.schedules.Runtime().InFlight {
			if detached[run.SessionID] {
				continue
			}
			b.RunningSchedules++
			title := run.ScheduleID
			if sc, err := d.schedules.Get(run.ScheduleID); err == nil && sc.Name != "" {
				title = sc.Name
			}
			b.Work = append(b.Work, protocol.DaemonBusyWork{Kind: protocol.BusyWorkSchedule, ID: run.RunID, Title: title})
		}
	}
	d.moves.mu.Lock()
	for _, j := range d.moves.jobs {
		if !j.snap.Finished() {
			b.ActiveMoves++
			b.Work = append(b.Work, protocol.DaemonBusyWork{Kind: protocol.BusyWorkMove, ID: j.snap.ID, Title: j.snap.SessionTitle})
		}
	}
	d.moves.mu.Unlock()
	for _, w := range d.kiln.activeWork() {
		b.KilnJobs++
		b.Work = append(b.Work, w)
	}
	for _, w := range d.googlework.activeWork() {
		b.OAuthFlows++
		b.Work = append(b.Work, w)
	}
	if d.imports.github.Pending() {
		b.OAuthFlows++
		b.Work = append(b.Work, protocol.DaemonBusyWork{Kind: protocol.BusyWorkOAuth, ID: "github", Title: "GitHub sign-in"})
	}
	for _, w := range append(d.gitHost.ActiveWork(), d.imports.activeWork()...) {
		b.GitCommands++
		b.Work = append(b.Work, w)
	}
	for _, w := range d.deploys.ActiveWork() {
		b.Deploys++
		b.Work = append(b.Work, w)
	}
	if d.terminals != nil {
		b.Terminals = len(d.terminals.List(""))
	}
	b.Busy = b.RunningTurns+b.RunningSchedules+b.RunningWorkflows+b.ActiveMoves+b.KilnJobs+b.OAuthFlows+b.GitCommands+b.Deploys > 0
	b.Reasons = busyReasons(b)
	sort.Slice(b.Work, func(i, j int) bool {
		if ri, rj := busyWorkRank[b.Work[i].Kind], busyWorkRank[b.Work[j].Kind]; ri != rj {
			return ri < rj
		}
		return b.Work[i].ID < b.Work[j].ID
	})
	return b
}

// busyWorkRank orders DaemonBusy.Work: turns, then schedule runs, workflow runs, moves, Kiln jobs, OAuth flows, Git commands and deploys.
var busyWorkRank = map[string]int{
	protocol.BusyWorkTurn:     0,
	protocol.BusyWorkSchedule: 1,
	protocol.BusyWorkWorkflow: 2,
	protocol.BusyWorkMove:     3,
	protocol.BusyWorkKiln:     4,
	protocol.BusyWorkOAuth:    5,
	protocol.BusyWorkGit:      6,
	protocol.BusyWorkDeploy:   7,
}

// busyReasons summarizes the blocking work in English.
func busyReasons(b protocol.DaemonBusy) []string {
	var out []string
	add := func(n int, one, many string) {
		switch {
		case n == 1:
			out = append(out, "1 "+one)
		case n > 1:
			out = append(out, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(b.RunningTurns, "running session turn", "running session turns")
	add(b.RunningSchedules, "schedule run", "schedule runs")
	add(b.RunningWorkflows, "workflow run", "workflow runs")
	add(b.ActiveMoves, "session move", "session moves")
	add(b.KilnJobs, "kiln job", "kiln jobs")
	add(b.OAuthFlows, "OAuth flow", "OAuth flows")
	add(b.GitCommands, "Git command", "Git commands")
	add(b.Deploys, "deploy", "deploys")
	return out
}

// busyChanged wakes waiting prepares and pushes daemon.busy.changed when the blocking work changed.
func (d *Daemon) busyChanged() {
	g := &d.gate
	g.pushMu.Lock()
	defer g.pushMu.Unlock()
	b := d.daemonBusy()
	g.mu.Lock()
	if g.changed == nil {
		// The gate is not wired yet (startup) or the daemon is closing.
		g.mu.Unlock()
		return
	}
	close(g.changed)
	g.changed = make(chan struct{})
	key := keyOf(b)
	push := key != g.pushed
	g.pushed = key
	g.mu.Unlock()
	if push {
		d.broadcastSessionEvent(protocol.MsgDaemonBusyChanged, b)
	}
}

// restartHeld reports whether a prepare_restart hold is in effect.
func (d *Daemon) restartHeld() bool {
	d.gate.mu.Lock()
	defer d.gate.mu.Unlock()
	return d.gate.holding
}

// holdForRestart starts the hold (or joins the one in effect) and returns the channel closed when it ends.
func (d *Daemon) holdForRestart() <-chan struct{} {
	g := &d.gate
	g.mu.Lock()
	if g.stopGrace != nil {
		g.stopGrace()
		g.stopGrace = nil
	}
	if g.holding {
		ch := g.released
		g.mu.Unlock()
		return ch
	}
	g.holding = true
	g.released = make(chan struct{})
	ch := g.released
	g.mu.Unlock()
	d.sessions.HoldTurns(true)
	d.schedules.SetRestartHold(true)
	d.workflows.SetRestartHold(true)
	d.logger().Info("restart hold started")
	d.busyChanged()
	return ch
}

// releaseRestartHold ends the hold: held prompts start and schedule runs are admitted again.
func (d *Daemon) releaseRestartHold(reason string) {
	g := &d.gate
	g.mu.Lock()
	if !g.holding {
		g.mu.Unlock()
		return
	}
	g.holding = false
	close(g.released)
	if g.stopGrace != nil {
		g.stopGrace()
		g.stopGrace = nil
	}
	g.mu.Unlock()
	d.schedules.SetRestartHold(false)
	d.workflows.SetRestartHold(false)
	d.sessions.HoldTurns(false)
	d.logger().Info("restart hold released", "reason", reason)
	d.busyChanged()
}

// prepareRestart holds new work and waits up to wait for the work in flight to settle. Ready keeps the hold until the daemon restarts or restartHoldGrace passes; otherwise the hold is released before it returns.
func (d *Daemon) prepareRestart(wait time.Duration) protocol.DaemonPrepareRestartResponse {
	released := d.holdForRestart()
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	poll := time.NewTicker(restartHoldPoll)
	defer poll.Stop()
	for {
		d.gate.mu.Lock()
		changed := d.gate.changed
		d.gate.mu.Unlock()
		b := d.daemonBusy()
		if !b.Busy {
			d.armRestartHoldGrace()
			d.logger().Info("restart hold ready", "terminals", b.Terminals)
			return protocol.DaemonPrepareRestartResponse{Ready: true, Busy: b}
		}
		select {
		case <-changed:
		case <-poll.C:
		case <-released:
			return protocol.DaemonPrepareRestartResponse{Busy: d.daemonBusy()}
		case <-deadline.C:
			d.releaseRestartHold("deadline")
			return protocol.DaemonPrepareRestartResponse{Busy: d.daemonBusy()}
		}
	}
}

// Drain closes the daemon for its successor once nothing runs that this would cut short, and keeps the scripts it started running, which the successor adopts (see scripts.Manager.Adopt). Turns and terminals go on in their worker processes. A daemon that stays busy for wait goes on as before, and Ready is false.
func (d *Daemon) Drain(wait time.Duration) protocol.DaemonPrepareRestartResponse {
	resp := d.prepareRestart(wait)
	if !resp.Ready {
		return resp
	}
	d.scripts.HandOver()
	d.mu.Lock()
	d.draining = true
	d.mu.Unlock()
	d.Close()
	return resp
}

// OwnScripts returns the scripts this daemon started, for the daemon that took over from it.
func (d *Daemon) OwnScripts() []scripts.Snapshot { return d.scripts.Own() }

// StopScripts ends the scripts a drained daemon kept.
func (d *Daemon) StopScripts() { d.scripts.StopOwn() }

func (d *Daemon) armRestartHoldGrace() {
	g := &d.gate
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.holding || g.stopGrace != nil {
		return
	}
	g.stopGrace = time.AfterFunc(restartHoldGrace, func() { d.releaseRestartHold("no restart followed") }).Stop
}

// closeUpdateGate stops the gate's listener and timer as the daemon closes; held prompts stay recorded for the next daemon.
func (d *Daemon) closeUpdateGate() {
	g := &d.gate
	g.mu.Lock()
	unsub := g.unsub
	g.unsub = nil
	g.changed = nil
	if g.stopGrace != nil {
		g.stopGrace()
		g.stopGrace = nil
	}
	g.mu.Unlock()
	if unsub != nil {
		unsub()
	}
}

// prepareRestartWait turns a requested deadline into a wait between zero and protocol.MaxPrepareRestartWait.
func prepareRestartWait(deadline time.Time, now time.Time) time.Duration {
	if deadline.IsZero() {
		return protocol.DefaultPrepareRestartWait
	}
	return min(max(deadline.Sub(now), 0), protocol.MaxPrepareRestartWait)
}

// handleUpdateGateRPC serves daemon.busy and daemon.prepare_restart.
func (d *Daemon) handleUpdateGateRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgDaemonBusyReq:
		d.sendSessionReply(client, protocol.MsgDaemonBusyResp, sm.RequestID, d.daemonBusy(), nil)
		return true
	case protocol.MsgDaemonPrepareRestartReq:
		var req protocol.DaemonPrepareRestartRequest
		_ = json.Unmarshal(sm.Data, &req)
		wait := prepareRestartWait(req.Deadline, time.Now())
		// The wait may be long, so it runs off the client's read loop.
		go func() {
			d.sendSessionReply(client, protocol.MsgDaemonPrepareRestartResp, sm.RequestID, d.prepareRestart(wait), nil)
		}()
		return true
	case protocol.MsgDaemonPrepareRestartCancelReq:
		d.releaseRestartHold("canceled")
		d.sendSessionReply(client, protocol.MsgDaemonPrepareRestartCancelResp, sm.RequestID, d.daemonBusy(), nil)
		return true
	}
	return false
}

// daemonExecutable is the binary this daemon process runs, recorded in its PID record.
func daemonExecutable() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return exe
}
