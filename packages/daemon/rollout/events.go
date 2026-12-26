//go:build !js && !ios && !android

package rollout

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/rolloutlog"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// toldDone is Rollout.Told once the rollout reached every node.
const toldDone = "done"

// tell reports an event of ro.
func (r *Runner) tell(eventType string, ro *Rollout, change func(*protocol.HookRollout)) {
	if r.Tell == nil {
		return
	}
	started := ro.StartedAt.UTC()
	ev := protocol.HookRollout{Repository: r.Repository, Commit: ro.Commit, Version: ro.Version, PullRequests: ro.PullRequests, Commits: ro.Commits, StartedAt: &started}
	for _, n := range ro.Nodes {
		if n.Detail != turnedOff {
			ev.Hosts = append(ev.Hosts, n.host(ro.Version))
		}
	}
	for _, n := range r.ahead {
		if h, ok := n.(sshNode); !ok || !h.host.Disabled {
			ev.Hosts = append(ev.Hosts, protocol.RolloutHost{ServerID: serverIDOf(n), Name: cmp.Or(hostnameOf(n), n.Name()), State: protocol.RolloutHostWaiting, Reason: "its turn has not come"})
		}
	}
	if eventType == protocol.HookRolloutDone || eventType == protocol.HookRolloutFailed {
		ev.FinishedAt = new(time.Now().UTC())
		for _, n := range ro.Nodes {
			ev.Nodes = append(ev.Nodes, protocol.HookRolloutNode{Name: n.Name, Outcome: string(n.Outcome), Version: n.Version, Detail: n.Detail})
		}
	}
	if change != nil {
		change(&ev)
	}
	r.Tell(eventType, ev)
}

// brings notes what ro has that did not reach every node yet.
func (r *Runner) brings(ctx context.Context, ro *Rollout) {
	if r.Changes == nil {
		return
	}
	pulls, commits, err := r.Changes(ctx, r.state.Live, ro.Commit)
	if err != nil {
		r.Log("the pull requests of %s could not be listed: %v", short(ro.Commit), err)
		return
	}
	ro.PullRequests, ro.Commits = pulls, commits
}

// serverIDOf returns the ID of the daemon of n, if it is known.
func serverIDOf(n Node) string {
	switch n := n.(type) {
	case localNode:
		return n.opts.ServerID
	case sshNode:
		return n.host.ServerID
	}
	return ""
}

func hostnameOf(n Node) string {
	if l, ok := n.(localNode); ok {
		return l.opts.Hostname
	}
	return ""
}

// host is n for an event about version.
func (n NodeState) host(version string) protocol.RolloutHost {
	h := protocol.RolloutHost{ServerID: n.ServerID, Name: cmp.Or(n.Hostname, n.Name), Version: n.Version, PreviousVersion: n.From, Reason: n.Detail}
	switch n.Outcome {
	case Rolled, Current:
		h.State = protocol.RolloutHostLive
		if n.Version != version {
			// A higher number does not say that the build has these commits.
			h.State = protocol.RolloutHostUnknown
		}
	case Waiting:
		h.State = protocol.RolloutHostWaiting
	case Skipped:
		h.State = protocol.RolloutHostSkipped
	case Failed:
		h.State, h.RolledBack = protocol.RolloutHostFailed, n.From != "" && n.From == n.Version
		h.PreviousVersion = ""
	}
	return h
}

// tellNode reports that a node took the build.
func (r *Runner) tellNode(ro *Rollout, n NodeState) {
	r.tell(protocol.HookRolloutHostRolled, ro, func(ev *protocol.HookRollout) {
		h := n.host(ro.Version)
		ev.Host = &h
	})
}

// tellWaiting reports once that nodes are still to come, and again when it is others. A node that had the build already and is away for a while is no news.
func (r *Runner) tellWaiting(ro *Rollout, reason string) {
	key := reason
	for _, n := range ro.Nodes {
		if n.Outcome == Waiting {
			key += "\n" + n.ID
		}
	}
	if ro.Told == toldDone || ro.Told == key {
		return
	}
	ro.Told = key
	r.tell(protocol.HookRolloutWaiting, ro, func(ev *protocol.HookRollout) { ev.Error = reason })
}

// Changes lists the pull requests that were merged after from up to to, the newest first, and counts the commits. Without from it looks at the last commit only. The commits have to be fetched.
func (s Source) Changes(ctx context.Context, from, to string) ([]protocol.RolloutPullRequest, int, error) {
	args := []string{"log", "--first-parent", "--format=%B%x00", "--max-count=500"}
	if from != "" {
		args = append(args, from+".."+to)
	} else {
		args = append(args, "--max-count=1", to)
	}
	out, err := git(ctx, s.repo(), args...)
	if err != nil {
		return nil, 0, err
	}
	var pulls []protocol.RolloutPullRequest
	commits := 0
	for message := range strings.SplitSeq(out, "\x00") {
		if strings.TrimSpace(message) == "" {
			continue
		}
		commits++
		pr, ok := rolloutlog.Merged(s.Repository(), message)
		if ok && !slices.ContainsFunc(pulls, func(p protocol.RolloutPullRequest) bool { return p.Number == pr.Number }) {
			pulls = append(pulls, pr)
		}
	}
	return pulls, commits, nil
}

// tellPublished reports that p became an official release. It runs beside the rollouts, so it leaves their state alone.
func (r *Runner) tellPublished(ctx context.Context, p Publication) {
	if r.Tell == nil {
		return
	}
	ev := protocol.HookRollout{Repository: r.Repository, Commit: p.Build.Commit, Version: p.Build.Version, URL: "https://github.com/" + backendrelease.Repository + "/releases/tag/" + p.Build.releaseTag()}
	if r.Changes != nil {
		var err error
		if ev.PullRequests, ev.Commits, err = r.Changes(ctx, p.Since, p.Build.Commit); err != nil {
			r.Log("the pull requests of %s could not be listed: %v", p.Build.Version, err)
		}
	}
	r.Tell(protocol.HookReleasePublished, ev)
}
