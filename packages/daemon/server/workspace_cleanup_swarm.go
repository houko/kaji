//go:build !js

package server

import (
	"context"

	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// swarmWorkTaken reports whether only swarm workers that are done worked in ws and their leads have the work. It reads the sessions as they are now, since a run may take long enough for a worker to go back to work, and asks git only once they qualify.
func (d *Daemon) swarmWorkTaken(ctx context.Context, ws protocol.Workspace, st protocol.CheckoutStatus) bool {
	leads := d.finishedSwarmLeads(ws)
	if len(leads) == 0 || st.HeadSHA == "" || st.Branch == "" || st.Branch == "(detached)" {
		// The commits of a detached HEAD go with the worktree.
		return false
	}
	heads := []string{st.HeadSHA}
	// A worker that switched to another branch may have left commits on the one it was given.
	if ws.Branch != "" && ws.Branch != st.Branch {
		if given := d.git.BranchCommit(ctx, ws.Cwd, ws.Branch); given != "" && given != st.HeadSHA {
			heads = append(heads, given)
		}
	}
	for lead := range leads {
		for _, head := range heads {
			if !d.leadHasCommit(ctx, ws, lead, st.Branch, head) {
				return false
			}
		}
	}
	return true
}

// finishedSwarmLeads returns the leads of the swarm workers in ws, or nil when one of them may go on or somebody else worked there too.
func (d *Daemon) finishedSwarmLeads(ws protocol.Workspace) map[string]bool {
	sessions := d.sessions.List(ws.ID, true)
	if len(sessions) == 0 || d.sessions.HasUnreadable(ws.ID) {
		return nil
	}
	leads := map[string]bool{}
	for _, a := range sessions {
		lead := a.Labels[session.LabelSwarm]
		// Outside of a repository painters carry the label as well but work in their lead's own workspace.
		if lead == "" || (a.Labels[protocol.LabelCanvas] != "" && ws.CreatorSessionID != lead) {
			return nil
		}
		if protocol.SessionWorking(a) || protocol.SessionNeedsInput(a) || len(a.QueuedMessages) > 0 || len(a.LaterMessages) > 0 || len(a.BackgroundWork) > 0 {
			return nil
		}
		leads[lead] = true
	}
	// A worker that failed or was paused looks idle while its task waits in the queue, and it goes on in this worktree. One that leads a swarm of its own still gathers that work here.
	open := map[string]bool{}
	for _, sw := range d.sessions.Swarms() {
		open[sw.CallerSessionID] = true
		_, queued, running, _ := d.sessions.SwarmState(sw.ID)
		for _, sub := range queued {
			open[sub.ChildSessionID] = true
		}
		for _, sub := range running {
			open[sub.ChildSessionID] = true
		}
	}
	for _, a := range sessions {
		if open[a.ID] {
			return nil
		}
	}
	return leads
}

// leadHasCommit reports whether the lead session took over commit, the head of a worker's branch in ws. Without the lead's session or checkout only the default or base branch can tell.
func (d *Daemon) leadHasCommit(ctx context.Context, ws protocol.Workspace, lead, branch, commit string) bool {
	snap, known := d.sessions.Get(lead)
	if known {
		leadWS, ok, err := d.store.GetWorkspace(snap.WorkspaceID)
		if err != nil {
			return false
		}
		if ok && isDir(leadWS.Cwd) {
			// BaseBranch is the commit the swarm started from, so a head it contains means the worker committed nothing.
			if d.git.CheckoutContains(ctx, leadWS.Cwd, ws.Cwd, commit) || (ws.BaseBranch != branch && d.git.IsAncestor(ctx, ws.Cwd, commit, ws.BaseBranch)) {
				return true
			}
		}
	} else if ws.CreatorSessionID != lead && !d.git.HasOwnWork(ctx, ws.Cwd) {
		// The lead is on another computer, and only that one knows whether a worker without commits is done or paused.
		return false
	}
	for _, base := range []string{d.git.DefaultBranch(ctx, ws.Cwd), ws.BaseBranch} {
		// Without a main branch git's best guess is the current one, which proves nothing about itself.
		if base != "" && base != branch && base != ws.Branch && d.git.BranchContains(ctx, ws.Cwd, base, commit) {
			return true
		}
	}
	return false
}
