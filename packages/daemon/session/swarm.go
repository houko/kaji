//go:build !js

package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A swarm is a queue of tasks and the workers on them, each in its own worktree and some on connected hosts, whose results arrive in one message like those of gathered sessions (gather.go). The mcp package decides when and where a queued task gets its worker. A worker here reports its end itself; one on another host is followed over the host link, across restarts of either daemon.

const (
	// remotePollInterval is the pause before a remote child that still has work, or whose host does not answer, is asked about again.
	remotePollInterval = 5 * time.Second
	// remoteWait is how long the host holds one question open; it bounds how late a permission request is noticed.
	remoteWait = 15 * time.Second
	// branchFetchTimeout bounds bringing one worker's commits back.
	branchFetchTimeout = 10 * time.Minute
	// swarmReleaseDelay leaves a worker's turn time to wind down before its session is released.
	swarmReleaseDelay = 3 * time.Second
)

// LabelSwarm marks a swarm worker with the session that started it. Workers are not offered the swarm tool, so a swarm does not start swarms.
const LabelSwarm = "kaji.swarm"

// BranchFetcher brings the commits of a finished remote worker into the caller's repository and describes, for the caller, where the work is.
type BranchFetcher func(ctx context.Context, child store.RemoteChild, branch string) (string, error)

// SetBranchFetcher registers how the work of remote swarm workers comes back.
func (m *Manager) SetBranchFetcher(fn BranchFetcher) {
	m.orch.mu.Lock()
	m.orch.fetchBranch = fn
	m.orch.mu.Unlock()
}

// SwarmWorker is where a queued task is about to run.
type SwarmWorker struct {
	Branch string
	// Remote is set for a worker on a connected host.
	Remote *store.RemoteChild
}

// ErrNoSwarm means the caller has no swarm that is still at work.
var ErrNoSwarm = errors.New("you have no swarm at work; start one with swarm")

// OpenSwarm queues the tasks of a new swarm and makes its caller hear about the end of all of them in one message. A task counts as at work while it is queued, so the message never comes early; it leaves with FailSwarmTask or CancelSwarmTasks, or gets a worker through PlaceSwarmTask and SwarmTaskStarted.
func (m *Manager) OpenSwarm(sw store.Swarm, tasks []store.SwarmTask) (store.Swarm, error) {
	sw.ID = "fg-" + uuid.NewString()[:8]
	if err := m.store.SaveSwarm(sw); err != nil {
		return sw, err
	}
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	m.orch.swarms[sw.ID] = sw
	if err := m.queueSwarmTasksLocked(sw, tasks); err != nil {
		delete(m.orch.swarms, sw.ID)
		_ = m.store.DeleteSwarm(sw.ID)
		return sw, err
	}
	return sw, nil
}

// AddSwarmTasks queues more tasks for a swarm that is still at work.
func (m *Manager) AddSwarmTasks(swarmID string, tasks []store.SwarmTask) error {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	sw, ok := m.orch.swarms[swarmID]
	if !ok || !m.swarmAtWorkLocked(swarmID) {
		return ErrNoSwarm
	}
	return m.queueSwarmTasksLocked(sw, tasks)
}

// queueSwarmTasksLocked saves all tasks or none. A task that is not saved would be lost with a restart, so that is an error.
func (m *Manager) queueSwarmTasksLocked(sw store.Swarm, tasks []store.SwarmTask) error {
	now := time.Now().UTC()
	var added []string
	for i, t := range tasks {
		sub := store.FinishSubscription{
			ID:              "fs-" + uuid.NewString()[:8],
			CallerSessionID: sw.CallerSessionID,
			ChildSessionID:  "se-" + uuid.NewString()[:8],
			GroupID:         sw.ID,
			Queued:          &t,
			CreatedAt:       now.Add(time.Duration(i)), // keeps the order of the tasks
		}
		if err := m.store.SaveFinishSubscription(sub); err != nil {
			for _, id := range added {
				m.orch.deleteSubLocked(id)
				_ = m.store.DeleteFinishSubscription(id)
			}
			return err
		}
		m.orch.putSubLocked(sub)
		added = append(added, sub.ID)
	}
	return nil
}

func (m *Manager) swarmAtWorkLocked(swarmID string) bool {
	for _, sub := range m.orch.subs {
		if sub.GroupID == swarmID && !sub.Done {
			return true
		}
	}
	return false
}

// SwarmOf returns the swarm callerID started last that is still at work.
func (m *Manager) SwarmOf(callerID string) (store.Swarm, bool) {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	var last store.Swarm
	var at time.Time
	for _, sub := range m.orch.subs {
		if sw, ok := m.orch.swarms[sub.GroupID]; ok && sw.CallerSessionID == callerID && !sub.Done && sub.CreatedAt.After(at) {
			last, at = sw, sub.CreatedAt
		}
	}
	return last, last.ID != ""
}

// Swarms returns the swarms that are still at work.
func (m *Manager) Swarms() []store.Swarm {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	if len(m.orch.swarms) == 0 {
		return nil
	}
	active := make(map[string]struct{}, len(m.orch.swarms))
	for _, sub := range m.orch.subs {
		if !sub.Done && sub.GroupID != "" {
			if _, ok := m.orch.swarms[sub.GroupID]; ok {
				active[sub.GroupID] = struct{}{}
			}
		}
	}
	if len(active) == 0 {
		return nil
	}
	out := make([]store.Swarm, 0, len(active))
	for id := range active {
		out = append(out, m.orch.swarms[id])
	}
	return out
}

// SwarmState returns the queued tasks of a swarm in order, its workers that are at work and how many are done.
func (m *Manager) SwarmState(swarmID string) (sw store.Swarm, queued, running []store.FinishSubscription, done int) {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	for _, sub := range m.orch.subs {
		switch {
		case sub.GroupID != swarmID:
		case sub.Done:
			done++
		case sub.Queued != nil:
			queued = append(queued, sub)
		default:
			running = append(running, sub)
		}
	}
	slices.SortFunc(queued, func(a, b store.FinishSubscription) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return m.orch.swarms[swarmID], queued, running, done
}

// SetSwarmMaxWorkers changes how many workers of a swarm run at once; running ones go on.
func (m *Manager) SetSwarmMaxWorkers(swarmID string, n int) error {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	sw, ok := m.orch.swarms[swarmID]
	if !ok {
		return ErrNoSwarm
	}
	sw.MaxWorkers = n
	m.orch.swarms[swarmID] = sw
	return m.store.SaveSwarm(sw)
}

// CancelSwarmTasks drops queued tasks and returns how many. A task whose worker is just starting is not queued any more.
func (m *Manager) CancelSwarmTasks(queued []store.FinishSubscription) int {
	n := 0
	for _, sub := range queued {
		// Without its task PlaceSwarmTask refuses it, so none is dropped and started at once.
		if m.editSwarmTask(sub.ID, func(s *store.FinishSubscription) bool {
			ok := s.Queued != nil && !s.Queued.Starting
			s.Queued = nil
			return ok
		}) {
			m.dropSubscription(sub.ID)
			n++
		}
	}
	return n
}

// DropSwarmTask forgets a task that got no worker, for a caller that learns of it some other way.
func (m *Manager) DropSwarmTask(subID string) { m.dropSubscription(subID) }

func (m *Manager) editSwarmTask(subID string, edit func(*store.FinishSubscription) bool) bool {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	sub, ok := m.orch.subs[subID]
	if !ok || sub.Done || !edit(&sub) {
		return false
	}
	m.orch.putSubLocked(sub)
	return m.store.SaveFinishSubscription(sub) == nil
}

// PlaceSwarmTask notes where the worker of a queued task is about to be created, so it is found again if the daemon stops right after. It returns false for a task that was canceled.
func (m *Manager) PlaceSwarmTask(subID string, w SwarmWorker) bool {
	return m.editSwarmTask(subID, func(sub *store.FinishSubscription) bool {
		if sub.Queued == nil {
			return false
		}
		t := *sub.Queued
		t.Starting = true
		sub.Queued = &t
		sub.Branch, sub.Remote = w.Branch, w.Remote
		if w.Remote != nil {
			sub.ChildSessionID = protocol.SessionRef(w.Remote.ServerID, w.Remote.SessionID)
		}
		return true
	})
}

// SwarmTaskStarted notes that a task has its worker, and follows one on another host.
func (m *Manager) SwarmTaskStarted(subID string) {
	m.editSwarmTask(subID, func(sub *store.FinishSubscription) bool { sub.Queued = nil; return true })
	m.orch.mu.Lock()
	sub, ok := m.orch.subs[subID]
	m.orch.mu.Unlock()
	if ok {
		m.followRemote(sub)
	}
}

// FailSwarmTask reports a queued task that cannot get a worker.
func (m *Manager) FailSwarmTask(sub store.FinishSubscription, reason string) {
	child := protocol.SessionSnapshot{ID: sub.ChildSessionID}
	if sub.Queued != nil {
		child.Title = sub.Queued.Title
	}
	// Its worktree is gone again, so the report names no branch.
	sub.Branch = ""
	m.endSubscription(sub, child, finishNotice{reason: "could not be started: " + reason, event: protocol.SessionNotificationErrored}, "")
}

// SetSwarmListener registers who is told that a worker of a swarm ended or a task left it.
func (m *Manager) SetSwarmListener(fn func(swarmID, childID string)) {
	m.orch.mu.Lock()
	m.orch.swarmChanged = fn
	m.orch.mu.Unlock()
}

// tellSwarm also tells of a group that is no swarm: of two workers that end together, the other may already have ended the swarm.
func (m *Manager) tellSwarm(groupID, childID string) {
	m.orch.mu.Lock()
	fn := m.orch.swarmChanged
	m.orch.mu.Unlock()
	if groupID != "" && fn != nil {
		fn(groupID, childID)
	}
}

func (m *Manager) forgetSwarm(id string) {
	m.orch.mu.Lock()
	_, ok := m.orch.swarms[id]
	delete(m.orch.swarms, id)
	m.orch.mu.Unlock()
	if ok {
		_ = m.store.DeleteSwarm(id)
	}
}

// loadSwarms restores the swarms that still have subscriptions. A task whose worker was just being created when the daemon stopped has it if the session is there; on another host, following it tells.
func (m *Manager) loadSwarms(groups map[string]bool) error {
	saved, err := m.store.ListSwarms()
	if err != nil {
		return err
	}
	for _, sw := range saved {
		if !groups[sw.ID] {
			_ = m.store.DeleteSwarm(sw.ID)
			continue
		}
		m.orch.mu.Lock()
		m.orch.swarms[sw.ID] = sw
		m.orch.mu.Unlock()
		_, queued, _, _ := m.SwarmState(sw.ID)
		for _, sub := range queued {
			if _, ok := m.Get(sub.ChildSessionID); ok || sub.Remote != nil {
				m.editSwarmTask(sub.ID, func(s *store.FinishSubscription) bool { s.Queued = nil; return true })
			} else if sub.Queued.Starting {
				m.editSwarmTask(sub.ID, func(s *store.FinishSubscription) bool {
					t := *s.Queued
					t.Starting = false
					s.Queued, s.Branch = &t, ""
					return true
				})
			}
		}
	}
	return nil
}

// ChildConfig settles the config of a child of callerID that is created on another host, as create does for one here: what it leaves out comes from the caller, and its mode never exceeds the caller's. Without a mode it runs in the caller's, since nobody watches the other host for permission prompts.
func (m *Manager) ChildConfig(callerID string, cfg protocol.SessionConfig) (protocol.SessionConfig, error) {
	caller, ok := m.Get(callerID)
	if !ok {
		return cfg, fmt.Errorf("caller session %q not found", callerID)
	}
	req := protocol.CreateSessionRequest{CallerSessionID: callerID, WorkspaceID: caller.WorkspaceID, Config: cfg}
	m.inheritFromCaller(&req)
	req.Config.Mode = caller.Mode
	if cfg.Mode != "" {
		req.Config.Mode = profileModeUnder(cfg.Mode, caller.Mode)
	}
	if req.Config.Provider == "" {
		return cfg, ErrNoProvider
	}
	return req.Config, nil
}

// releaseSwarmWorker ends the provider session of a swarm worker that is done, so a large swarm needs memory for the workers at work only. A later message starts the session again from its history.
func (m *Manager) releaseSwarmWorker(child protocol.SessionSnapshot) {
	if child.Labels[LabelSwarm] == "" {
		return
	}
	time.AfterFunc(swarmReleaseDelay, func() {
		now, ok := m.Get(child.ID)
		if !ok || protocol.SessionWorking(now) || len(now.QueuedMessages) > 0 || len(now.PendingPermissions) > 0 || len(now.BackgroundWork) > 0 {
			return
		}
		for _, s := range now.ProviderSubagents {
			if !s.Status.Finished() {
				return
			}
		}
		m.releaseProviderSession(now.ID, now.Provider)
	})
}

// followRemotes goes on following every remote child after a restart, once the host links are there.
func (m *Manager) followRemotes() {
	m.orch.mu.Lock()
	subs := make([]store.FinishSubscription, 0, len(m.orch.subs))
	for _, sub := range m.orch.subs {
		subs = append(subs, sub)
	}
	m.orch.mu.Unlock()
	for _, sub := range subs {
		m.followRemote(sub)
	}
}

func (m *Manager) followRemote(sub store.FinishSubscription) {
	// Without host links yet, SetRemoteSessions follows it.
	if sub.Remote == nil || sub.Done || sub.Queued != nil || m.remoteSessions() == nil {
		return
	}
	m.orch.mu.Lock()
	running := m.orch.following[sub.ID]
	m.orch.following[sub.ID] = true
	m.orch.mu.Unlock()
	if running {
		return
	}
	go func() {
		m.watchRemote(sub)
		m.orch.mu.Lock()
		delete(m.orch.following, sub.ID)
		m.orch.mu.Unlock()
	}()
}

// wants reports whether a subscription is still open.
func (m *Manager) wants(subID string) bool {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	sub, ok := m.orch.subs[subID]
	return ok && !sub.Done
}

// watchRemote asks the child's host about it until it is done, and reports a permission request on the way. A host that stays out of reach for the follow limit ends the wait.
func (m *Manager) watchRemote(sub store.FinishSubscription) {
	r := *sub.Remote
	child := protocol.SessionSnapshot{ID: sub.ChildSessionID, Title: r.Title}
	reached := time.Now()
	told := map[string]bool{}
	for m.wants(sub.ID) {
		var res protocol.WaitForFinishResponse
		ctx, cancel := context.WithTimeout(context.Background(), remoteWait+10*time.Second)
		err := m.remoteSessions().Call(ctx, r.ServerID, protocol.MsgWaitForFinishReq, protocol.WaitForFinishRequest{SessionID: r.SessionID, TimeoutMs: int(remoteWait / time.Millisecond)}, &res)
		cancel()
		if err != nil {
			switch {
			case strings.Contains(err.Error(), fmt.Sprintf("session %q not found", r.SessionID)):
				m.endSubscription(sub, child, finishNotice{reason: "was closed on " + r.HostName, event: protocol.SessionNotificationClosed}, "")
				return
			case time.Since(reached) > m.orch.followLimit:
				child.LastError = err.Error()
				m.endSubscription(sub, child, finishNotice{reason: "errored", event: protocol.SessionNotificationErrored, work: fmt.Sprintf("%s has been out of reach for too long. Its work, if any, is on branch %s there.", r.HostName, sub.Branch)}, "")
				return
			}
			time.Sleep(m.orch.remotePoll)
			continue
		}
		reached = time.Now()
		child = res.Session
		child.ID, child.Title = sub.ChildSessionID, cmp.Or(child.Title, r.Title)
		for _, p := range child.PendingPermissions {
			if !told[p.ID] && m.wants(sub.ID) {
				told[p.ID] = true
				m.deliverNotice(sub, child, finishNotice{reason: "needs permission", event: protocol.SessionNotificationPermissionRequired, permission: &p})
			}
		}
		var held *protocol.TurnLimit
		if child.Limits != nil && child.Limits.Stop.Holds() {
			held = child.Limits.Stop
		}
		if res.TimedOut {
			continue
		}
		if !child.Archived && (protocol.SessionWorking(child) || (len(child.QueuedMessages) > 0 && held == nil)) {
			time.Sleep(m.orch.remotePoll)
			continue
		}
		n := finishNotice{reason: "finished", event: protocol.SessionNotificationFinished, lastReply: res.LastMessage, held: held}
		if child.Status == protocol.SessionStatusError {
			n.reason, n.event = "errored", protocol.SessionNotificationErrored
		}
		n.work = m.bringBack(r, sub.Branch)
		m.endSubscription(sub, child, n, "")
		return
	}
}

// bringBack fetches a remote worker's commits and says where they are, also when that failed.
func (m *Manager) bringBack(r store.RemoteChild, branch string) string {
	m.orch.mu.Lock()
	fetch := m.orch.fetchBranch
	m.orch.mu.Unlock()
	there := fmt.Sprintf("Its work is on branch %s on %s only", branch, r.HostName)
	if fetch == nil {
		return there + "."
	}
	ctx, cancel := context.WithTimeout(context.Background(), branchFetchTimeout)
	defer cancel()
	work, err := fetch(ctx, r, branch)
	if err != nil {
		return fmt.Sprintf("%s: fetching it failed: %v.", there, err)
	}
	return work
}
