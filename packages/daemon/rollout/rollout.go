//go:build !js && !ios && !android

// Package rollout follows a branch and rolls the daemon of every new commit out to all nodes: it waits until the merges pause, builds the CLI on this computer for the platforms of the nodes, uploads it when a Target is set, brings it to one node after the other and lets the load balancer there (package cluster) replace the daemon. It needs git and Go, but no CI. The build can become an official release on the way (see RolloutRelease in package protocol).
package rollout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Phases of a Rollout.
const (
	PhaseBuilding  = "building"
	PhaseUploading = "uploading"
	PhaseRolling   = "rolling"
	PhaseWaiting   = "waiting" // some nodes are busy or out of reach; they are tried again
	PhaseDone      = "done"
	PhaseFailed    = "failed" // the remaining nodes keep their version until the next commit
)

// State is what a watch knows. It is kept in state.json so that a restart goes on where the last one stopped.
type State struct {
	// Head is the newest commit seen on the branch.
	Head string `json:"head,omitempty"`
	// Pending is the commit that waits for the merges to pause.
	Pending *Pending `json:"pending,omitempty"`
	Rollout *Rollout `json:"rollout,omitempty"`
	// Live is the last commit that reached every node. What was merged since is what a rollout brings.
	Live string `json:"live,omitempty"`
	// Newest is the highest release version that was offered to a node. Its number is used up, whether or not the release was published.
	Newest string `json:"newest,omitempty"`
}

// Pending is a commit that is not rolled out yet.
type Pending struct {
	Commit string `json:"commit"`
	// Since is when the first commit after the last rollout was seen, and Changed when this one was.
	Since   time.Time `json:"since"`
	Changed time.Time `json:"changed"`
}

// due reports whether no commit came for quiet, or commits kept coming for limit.
func (p *Pending) due(now time.Time, quiet, limit time.Duration) bool {
	return now.Sub(p.Changed) >= quiet || now.Sub(p.Since) >= limit
}

// Rollout is the last commit that was built, and how far it got.
type Rollout struct {
	Commit     string      `json:"commit"`
	Version    string      `json:"version,omitempty"`
	Phase      string      `json:"phase"`
	Error      string      `json:"error,omitempty"`
	StartedAt  time.Time   `json:"startedAt"`
	FinishedAt *time.Time  `json:"finishedAt,omitempty"`
	Nodes      []NodeState `json:"nodes,omitempty"`
	// PullRequests and Commits are what was merged since the last commit that reached every node.
	PullRequests []protocol.RolloutPullRequest `json:"pullRequests,omitempty"`
	Commits      int                           `json:"commits,omitempty"`
	// Told is what was reported last about the rollout as a whole (see tellWaiting).
	Told string `json:"told,omitempty"`
}

// reached reports whether all nodes that take the build of a finished rollout have it. One that keeps a higher version need not have the commit, because a release can be built from an older one.
func (ro *Rollout) reached() bool {
	return !slices.ContainsFunc(ro.Nodes, func(n NodeState) bool { return n.Outcome == Current && n.Version != ro.Version })
}

// NodeState is the last result of a node.
type NodeState struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// ServerID identifies the daemon to a control center, if it is known.
	ServerID string `json:"serverId,omitempty"`
	// Hostname is set for this computer, which Name calls so.
	Hostname string    `json:"hostname,omitempty"`
	At       time.Time `json:"at"`
	Result
}

// Runner watches a branch. The functions are those of a Source and of Nodes.
type Runner struct {
	Dir   string
	Head  func(ctx context.Context) (string, error)
	Fetch func(ctx context.Context) error
	Build func(ctx context.Context, commit string) (Build, error)
	Nodes func(ctx context.Context) ([]Node, error)
	// Target gets each build before the first node does. A Promoter gets it after it worked on the nodes, beside the next rollouts. It is nil when builds only go to the nodes, over SSH.
	Target Target
	Log    func(format string, args ...any)
	// Changes lists what was merged between two commits (see Source.Changes), and Repository names the GitHub repository they are in. Tell reports an event (see package rolloutlog). All may be empty.
	Changes    func(ctx context.Context, from, to string) ([]protocol.RolloutPullRequest, int, error)
	Repository string
	Tell       func(eventType string, r protocol.HookRollout)
	// Poll is how often the branch is looked at. Quiet and Limit are the debounce (see Pending). Retry is how soon waiting nodes are tried again, and Check how often all nodes are checked after a rollout.
	Poll, Quiet, Limit, Retry, Check time.Duration

	state State
	// next is when the nodes are looked at again.
	next time.Time
	// uploadAt is when an upload that failed is tried again.
	uploadAt time.Time
	// publisher is nil unless Target is a Promoter, and offered is the version it got last.
	publisher *publisher
	// ahead are the nodes that the pass over all nodes did not get to yet.
	ahead   []Node
	offered string
}

func statePath(dir string) string   { return filepath.Join(dir, "state.json") }
func requestPath(dir string) string { return filepath.Join(dir, "request") }

// LoadState reads the state in dir, which is empty before the first watch.
func LoadState(dir string) (State, error) {
	var st State
	data, err := os.ReadFile(statePath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("%s: %w", statePath(dir), err)
	}
	return st, nil
}

// Request asks the watch that runs in dir to roll out the newest commit without waiting, also when it failed before.
func Request(dir string) error { return os.WriteFile(requestPath(dir), nil, 0o600) }

// Lock keeps a second rollout out of dir. It fails with config.ErrDaemonRunning while one runs.
func Lock(dir string) (*config.InstanceLock, error) {
	mgr, err := config.Open(filepath.Join(dir, "lock"))
	if err != nil {
		return nil, err
	}
	return mgr.AcquireLock()
}

func (r *Runner) save() error { return devrelease.WriteJSON(statePath(r.Dir), r.state) }

// Watch rolls out what is merged from now on, until ctx ends. Merges since the last watch count too.
func (r *Runner) Watch(ctx context.Context) error {
	var err error
	if r.state, err = LoadState(r.Dir); err != nil {
		return err
	}
	if r.publisher, err = r.newPublisher(); err != nil {
		return err
	}
	if r.publisher != nil {
		var published sync.WaitGroup
		published.Go(func() { r.publisher.run(ctx) })
		defer published.Wait()
	}
	tick := time.NewTicker(r.Poll)
	defer tick.Stop()
	for {
		if err := r.step(ctx); err != nil && ctx.Err() == nil {
			r.Log("%v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// Now rolls out the newest commit once and returns how it went. It publishes the build before it returns, but a failure of that is only logged: the next watch tries it again.
func (r *Runner) Now(ctx context.Context) (Rollout, error) {
	var err error
	if r.state, err = LoadState(r.Dir); err != nil {
		return Rollout{}, err
	}
	if r.publisher, err = r.newPublisher(); err != nil {
		return Rollout{}, err
	}
	if r.state.Head, err = r.Head(ctx); err != nil {
		return Rollout{}, err
	}
	now := time.Now()
	r.state.Pending = &Pending{Commit: r.state.Head, Since: now, Changed: now}
	if err := r.start(ctx); err != nil {
		return Rollout{}, err
	}
	if r.publisher != nil {
		select {
		case b := <-r.publisher.queue:
			r.publisher.take(b)
		default:
		}
		r.publisher.publish(ctx)
	}
	return *r.state.Rollout, nil
}

// step looks at the branch once and does what is due.
func (r *Runner) step(ctx context.Context) error {
	head, err := r.Head(ctx)
	if err == nil {
		err = r.observe(head)
	}
	if err != nil {
		// The nodes do not depend on the remote.
		err = fmt.Errorf("look at the branch: %w", err)
	}
	if p := r.state.Pending; p != nil {
		if p.due(time.Now(), r.Quiet, r.Limit) && !time.Now().Before(r.uploadAt) {
			err = errors.Join(err, r.start(ctx))
		}
		// Nodes that still wait for the last build skip it.
		return err
	}
	if ro := r.state.Rollout; ro != nil && ro.Phase != PhaseFailed && !time.Now().Before(r.next) {
		return errors.Join(err, r.resume(ctx))
	}
	return err
}

// observe notes the newest commit of the branch and a request to roll it out now.
func (r *Runner) observe(head string) error {
	now := time.Now()
	requested := os.Remove(requestPath(r.Dir)) == nil
	switch {
	case requested:
		r.state.Pending = &Pending{Commit: head, Since: now.Add(-r.Limit), Changed: now}
		r.uploadAt = time.Time{}
	case r.state.Head == head:
		return nil
	case r.state.Head == "":
		r.Log("watching from %s on", short(head))
	case r.state.Rollout != nil && r.state.Rollout.Commit == head:
		// The branch was set back to what runs already.
		r.state.Pending = nil
	case r.state.Pending == nil:
		r.state.Pending = &Pending{Commit: head, Since: now, Changed: now}
		r.Log("%s was merged; waiting for more", short(head))
	default:
		r.state.Pending.Commit, r.state.Pending.Changed = head, now
		r.Log("%s was merged too; waiting for more", short(head))
	}
	r.state.Head = head
	return r.save()
}

// start builds the pending commit and rolls it out. The commit stays pending until it is built and uploaded, so that a restart does not lose it.
func (r *Runner) start(ctx context.Context) error {
	commit := r.state.Pending.Commit
	if err := r.Fetch(ctx); err != nil {
		return fmt.Errorf("fetch %s: %w", short(commit), err)
	}
	ro := &Rollout{Commit: commit, Phase: PhaseBuilding, StartedAt: time.Now()}
	last := r.state.Rollout
	if last != nil && last.Phase == PhaseDone && last.reached() {
		// The state may be from a version that did not keep it.
		r.state.Live = last.Commit
	}
	// An upload that is tried again and a watch that was stopped while it built go on with what was reported.
	again := last != nil && last.Commit == commit && (last.Phase == PhaseBuilding || last.Phase == PhaseUploading)
	if again {
		ro.StartedAt, ro.Told = last.StartedAt, last.Told
	}
	r.brings(ctx, ro)
	r.state.Rollout = ro
	if err := r.save(); err != nil {
		return err
	}
	if !again {
		r.tell(protocol.HookRolloutBuildStarted, ro, nil)
	}
	r.Log("building %s", short(commit))
	build, err := r.Build(ctx, commit)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		r.state.Pending = nil
		return r.fail(ro, "build: "+err.Error(), nil)
	}
	ro.Version = build.Version
	if _, last := r.Target.(Promoter); r.Target != nil && !last {
		if err := r.upload(ctx, build); err != nil {
			return err
		}
	}
	r.state.Pending = nil
	ro.Phase = PhaseRolling
	r.Log("rolling out %s (%s)", build.Version, short(commit))
	return r.roll(ctx, build)
}

// upload brings the build to the target. A failure says nothing about the build, so it is tried again.
func (r *Runner) upload(ctx context.Context, build Build) error {
	ro := r.state.Rollout
	ro.Phase = PhaseUploading
	if err := r.save(); err != nil {
		return err
	}
	r.Log("uploading %s to %s", build.Version, r.Target)
	uctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	if err := r.Target.Upload(uctx, build); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.uploadAt = time.Now().Add(r.Retry)
		ro.Error = fmt.Sprintf("upload to %s: %v", r.Target, err)
		r.tellWaiting(ro, fmt.Sprintf("the upload to %s failed and is tried again", r.Target))
		return errors.Join(errors.New(ro.Error), r.save())
	}
	if err := r.Target.Prune(uctx, build); err != nil && ctx.Err() == nil {
		r.Log("old builds could not be removed from %s: %v", r.Target, err)
	}
	return nil
}

// resume goes on with the last rollout: nodes that were busy or out of reach get it, and nodes that lost it, for example by a restart of the computer, get it again.
func (r *Runner) resume(ctx context.Context) error {
	build, err := r.Build(ctx, r.state.Rollout.Commit)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return r.fail(r.state.Rollout, "build: "+err.Error(), nil)
	}
	r.state.Rollout.Version = build.Version
	return r.roll(ctx, build)
}

// fail ends the rollout because of node, or because of the build when that is nil.
func (r *Runner) fail(ro *Rollout, why string, node *NodeState) error {
	now := time.Now()
	ro.Phase, ro.Error, ro.FinishedAt = PhaseFailed, why, &now
	r.Log("the rollout of %s failed and is not tried again before the next merge or `kaji rollout now`: %s", short(ro.Commit), why)
	event := protocol.HookRolloutBuildFailed
	if node != nil {
		event = protocol.HookRolloutFailed
	}
	r.tell(event, ro, func(ev *protocol.HookRollout) {
		ev.Error = strings.TrimPrefix(why, "build: ")
		if node != nil {
			h := node.host(ro.Version)
			ev.Host, ev.Error = &h, node.Detail
		}
	})
	return r.save()
}

// roll offers the build to one node after the other and stops at the first one it fails on, so a bad build reaches one node only.
func (r *Runner) roll(ctx context.Context, build Build) error {
	ro := r.state.Rollout
	if err := r.save(); err != nil {
		return err
	}
	nodes, err := r.Nodes(ctx)
	if err != nil {
		r.next = time.Now().Add(r.Retry)
		ro.Phase, ro.Error = PhaseWaiting, "list the nodes: "+err.Error()
		r.tellWaiting(ro, "the hosts could not be listed")
		return errors.Join(errors.New(ro.Error), r.save())
	}
	before := make(map[string]NodeState, len(ro.Nodes))
	for _, n := range ro.Nodes {
		before[n.ID] = n
	}
	ro.Error, ro.Nodes = "", nil
	if len(nodes) > 0 && newerRelease(build.Version, r.state.Newest) {
		r.state.Newest = build.Version
		if err := r.save(); err != nil {
			return err
		}
	}
	waiting := false
	defer func() { r.ahead = nil }()
	for i, n := range nodes {
		r.ahead = nodes[i+1:]
		// A rollout offers its build to each node once, whatever happened there before. After that the node's own verdict counts, because the answer may have got lost.
		old, asked := before[n.ID()]
		res := n.Roll(ctx, build, !asked)
		if ctx.Err() != nil {
			// Nobody knows how far the node got. The next start asks it. The old results stay for it and the rest.
			for _, rest := range nodes[i:] {
				if old, ok := before[rest.ID()]; ok {
					ro.Nodes = append(ro.Nodes, old)
				}
			}
			return errors.Join(ctx.Err(), r.save())
		}
		now := NodeState{ID: n.ID(), Name: n.Name(), ServerID: serverIDOf(n), Hostname: hostnameOf(n), At: time.Now(), Result: res}
		if res.Outcome == Current && old.Outcome == Rolled {
			// It still has what this rollout gave it.
			now.Result, now.At = old.Result, old.At
		}
		if now.Result != old.Result {
			r.Log("%s: %s", now.Name, Describe(now.Result))
		}
		ro.Nodes = append(ro.Nodes, now)
		if res.Outcome == Rolled || old.Outcome == Waiting && res.Outcome == Current && res.Version == build.Version {
			// A node whose answer got lost says at the next try that it has the build.
			r.tellNode(ro, now)
		}
		if res.Outcome == Failed {
			return r.fail(ro, now.Name+": "+res.Detail, &now)
		}
		waiting = waiting || res.Outcome == Waiting
		if err := r.save(); err != nil {
			return err
		}
	}
	r.promote(build)
	if waiting {
		r.next = time.Now().Add(r.Retry)
		ro.Phase = PhaseWaiting
		r.tellWaiting(ro, "")
		return r.save()
	}
	r.next = time.Now().Add(r.Check)
	if ro.Phase != PhaseDone {
		now := time.Now()
		ro.Phase, ro.FinishedAt = PhaseDone, &now
		r.Log("the rollout of %s is done", build.Version)
	}
	if ro.reached() {
		r.state.Live = ro.Commit
	}
	if ro.Told != toldDone {
		ro.Told = toldDone
		r.tell(protocol.HookRolloutDone, ro, nil)
	}
	return r.save()
}

// promote hands the build over to become an official release once it works on a node and failed on none. Nodes that are busy or out of reach do not hold it back: their daemons update themselves to it.
func (r *Runner) promote(build Build) {
	works := slices.ContainsFunc(r.state.Rollout.Nodes, func(n NodeState) bool {
		return (n.Outcome == Rolled || n.Outcome == Current) && n.Version == build.Version
	})
	if r.publisher == nil || !works || r.offered == build.Version {
		return
	}
	r.offered = build.Version
	r.publisher.offer(build)
}

// Describe says in a few words what happened to a node.
func Describe(r Result) string {
	text := string(r.Outcome)
	switch {
	case r.Outcome == Rolled:
		text += " from " + r.From + " to " + r.Version
	case r.Version != "":
		text += ", runs " + r.Version
	}
	if r.Detail != "" {
		text += " (" + r.Detail + ")"
	}
	return text
}

func short(commit string) string { return commit[:min(len(commit), 8)] }
