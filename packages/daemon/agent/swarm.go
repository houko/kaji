//go:build !js

package agent

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A swarm is a group of workers an agent starts at once, each in its own worktree and some on connected hosts, whose results arrive in one message like those of gathered agents (gather.go). A worker here reports its end itself; one on another host is followed over the host link, across restarts of either daemon.

const (
	// remotePollInterval is the pause before a remote child that still has work, or whose host does not answer, is asked about again.
	remotePollInterval = 5 * time.Second
	// remoteWait is how long the host holds one question open; it bounds how late a permission request is noticed.
	remoteWait = 15 * time.Second
	// branchFetchTimeout bounds bringing one worker's commits back.
	branchFetchTimeout = 10 * time.Minute
)

// LabelSwarm marks a swarm worker with the agent that started it. Workers are not offered the swarm tool, so a swarm does not start swarms.
const LabelSwarm = "kaji.swarm"

// BranchFetcher brings the commits of a finished remote worker into the caller's repository and describes, for the caller, where the work is.
type BranchFetcher func(ctx context.Context, child store.RemoteChild, branch string) (string, error)

// SetBranchFetcher registers how the work of remote swarm workers comes back.
func (m *Manager) SetBranchFetcher(fn BranchFetcher) {
	m.orch.mu.Lock()
	m.orch.fetchBranch = fn
	m.orch.mu.Unlock()
}

// SwarmWorker is a worker about to be created under AgentID.
type SwarmWorker struct {
	AgentID string
	Branch  string
	// Remote is set for a worker on a connected host.
	Remote *store.RemoteChild
}

// Ref is how the caller addresses the worker.
func (w SwarmWorker) Ref() string {
	if w.Remote != nil {
		return protocol.AgentRef(w.Remote.ServerID, w.AgentID)
	}
	return w.AgentID
}

// OpenSwarm makes callerID hear about the end of all workers in one message. It runs before the workers are created, so one that ends at once still waits for the others; a worker that could not be created leaves with UnsubscribeFinish. FollowSwarm starts asking about the remote ones.
func (m *Manager) OpenSwarm(callerID string, workers []SwarmWorker) error {
	groupID := "fg-" + uuid.NewString()[:8]
	for _, w := range workers {
		sub := store.FinishSubscription{
			ID:            "fs-" + uuid.NewString()[:8],
			CallerAgentID: callerID,
			ChildAgentID:  w.Ref(),
			GroupID:       groupID,
			Branch:        w.Branch,
			Remote:        w.Remote,
			CreatedAt:     time.Now().UTC(),
		}
		// Remote work must be found again after a restart, so an unsaved subscription is an error.
		if err := m.store.SaveFinishSubscription(sub); err != nil {
			for _, prev := range workers {
				m.UnsubscribeFinish(callerID, prev.Ref())
			}
			return err
		}
		m.orch.mu.Lock()
		m.orch.subs[sub.ID] = sub
		m.orch.mu.Unlock()
	}
	return nil
}

// ChildConfig settles the config of a child of callerID that is created on another host, as create does for one here: what it leaves out comes from the caller, and its mode never exceeds the caller's. Without a mode it runs in the caller's, since nobody watches the other host for permission prompts.
func (m *Manager) ChildConfig(callerID string, cfg protocol.AgentConfig) (protocol.AgentConfig, error) {
	caller, ok := m.Get(callerID)
	if !ok {
		return cfg, fmt.Errorf("caller agent %q not found", callerID)
	}
	req := protocol.CreateAgentRequest{CallerAgentID: callerID, WorkspaceID: caller.WorkspaceID, Config: cfg}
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

// FollowSwarm starts following callerID's remote workers once they exist.
func (m *Manager) FollowSwarm(callerID string) {
	for _, sub := range m.FinishSubscriptions(callerID) {
		m.followRemote(sub)
	}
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
	if sub.Remote == nil || sub.Done {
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
	child := protocol.AgentSnapshot{ID: sub.ChildAgentID, Title: r.Title}
	reached := time.Now()
	told := map[string]bool{}
	for m.wants(sub.ID) {
		var res protocol.WaitForFinishResponse
		ctx, cancel := context.WithTimeout(context.Background(), remoteWait+10*time.Second)
		err := m.remoteAgents().Call(ctx, r.ServerID, protocol.MsgWaitForFinishReq, protocol.WaitForFinishRequest{AgentID: r.AgentID, TimeoutMs: int(remoteWait / time.Millisecond)}, &res)
		cancel()
		if err != nil {
			switch {
			case strings.Contains(err.Error(), fmt.Sprintf("agent %q not found", r.AgentID)):
				m.endSubscription(sub, child, finishNotice{reason: "was closed on " + r.HostName, event: protocol.AgentNotificationClosed}, "")
				return
			case time.Since(reached) > m.orch.followLimit:
				child.LastError = err.Error()
				m.endSubscription(sub, child, finishNotice{reason: "errored", event: protocol.AgentNotificationErrored, work: fmt.Sprintf("%s has been out of reach for too long. Its work, if any, is on branch %s there.", r.HostName, sub.Branch)}, "")
				return
			}
			time.Sleep(m.orch.remotePoll)
			continue
		}
		reached = time.Now()
		child = res.Agent
		child.ID, child.Title = sub.ChildAgentID, cmp.Or(child.Title, r.Title)
		for _, p := range child.PendingPermissions {
			if !told[p.ID] && m.wants(sub.ID) {
				told[p.ID] = true
				m.deliverNotice(sub, child, finishNotice{reason: "needs permission", event: protocol.AgentNotificationPermissionRequired, permission: &p})
			}
		}
		var held *protocol.TurnLimit
		if child.Limits != nil && child.Limits.Stop.Holds() {
			held = child.Limits.Stop
		}
		if res.TimedOut {
			continue
		}
		if !child.Archived && (protocol.AgentWorking(child) || (len(child.QueuedMessages) > 0 && held == nil)) {
			time.Sleep(m.orch.remotePoll)
			continue
		}
		n := finishNotice{reason: "finished", event: protocol.AgentNotificationFinished, lastReply: res.LastMessage, held: held}
		if child.Status == protocol.AgentStatusError {
			n.reason, n.event = "errored", protocol.AgentNotificationErrored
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
