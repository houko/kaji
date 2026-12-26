//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/rolloutlog"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// rolloutSettle is how long a host has to run another version before the center reports that itself. By then a rollout has reported it, with more to say, or the host went back.
	rolloutSettle = time.Minute
	// releasePoll is how often the center looks for a release that nobody reported, by a request that no hourly limit counts.
	releasePoll      = time.Minute
	rolloutAskHost   = 5 * time.Second
	rolloutAskAgain  = 2 * time.Minute
	rolloutKeepOnes  = 200
	rolloutQueueSize = 1024
)

var errNoComparison = errors.New("GitHub could not compare the versions a moment ago")

// controlRollouts follows versions of Kaji to the hosts of a control center. A host gets one from `kaji rollout`, by updating itself, with the desktop app or by hand, and only the first reports it. So the center also looks at the version each host runs, and asks GitHub what is in it: a higher number does not say that a version has all that a lower one had.
type controlRollouts struct {
	c    *controlCenter
	file string
	wake chan struct{}

	// compare and latest ask GitHub; latest is nil for a daemon that is no release. settle is rolloutSettle.
	compare func(ctx context.Context, repo, base, head string) (commitRange, error)
	latest  func(ctx context.Context) (string, error)
	settle  time.Duration

	mu    sync.Mutex
	queue []heardRollout
	// view is the current rollout for the status and the digest.
	view *protocol.HookRollout

	// The rest belongs to the goroutine of run.
	state rolloutState
	// changed holds, by server ID, the version that a host runs since a moment ago.
	changed   map[string]seenVersion
	release   seenVersion
	nextCheck time.Time
	ranges    map[string]commitRange
	// unknown holds until when a comparison that failed is not asked for again.
	unknown map[string]time.Time
}

// rolloutState is what the center remembers across restarts, which rollouts cause.
type rolloutState struct {
	// Heard is, by the server ID of the reporting daemon, the time of the last event taken from its log.
	Heard map[string]time.Time `json:"heard"`
	// Versions are the versions of the hosts as last reported, and Failed those reported as not working there.
	Versions map[string]string `json:"versions"`
	Failed   map[string]string `json:"failed"`
	// Commits says which commit a version was built from, as far as a rollout told.
	Commits map[string]string `json:"commits"`
	// Release is the newest release that was reported.
	Release string `json:"release,omitempty"`
	// Current is the version on its way to the hosts.
	Current *protocol.HookRollout `json:"current,omitempty"`
}

type heardRollout struct {
	from string
	ev   protocol.HookEvent
}

type seenVersion struct {
	version string
	since   time.Time
}

// commitRange is what head has and base has not.
type commitRange struct {
	pulls   []protocol.RolloutPullRequest
	commits int
	// behind says that base has commits that head has not.
	behind bool
}

// rolloutHostView is a host as the tracker needs it.
type rolloutHostView struct {
	serverID, name, version string
	online                  bool
	cli                     *client.Client
}

func newControlRollouts(c *controlCenter) *controlRollouts {
	t := &controlRollouts{
		c: c, file: filepath.Join(c.d.cfgMgr.HomeDir(), "control-rollouts.json"), wake: make(chan struct{}, 1), settle: rolloutSettle,
		changed: map[string]seenVersion{}, ranges: map[string]commitRange{}, unknown: map[string]time.Time{},
	}
	t.compare = t.compareCommits
	if BuildChannel() == ChannelRelease {
		t.latest = backendrelease.Latest
	}
	if data, err := os.ReadFile(t.file); err == nil {
		if err := json.Unmarshal(data, &t.state); err != nil {
			c.d.logger().Warn("read what is known of rollouts", "error", err)
		}
	}
	for _, m := range []*map[string]string{&t.state.Versions, &t.state.Failed, &t.state.Commits} {
		if *m == nil {
			*m = map[string]string{}
		}
	}
	if t.state.Heard == nil {
		t.state.Heard = map[string]time.Time{}
	}
	return t
}

// hear takes an event that the daemon from has in its log. It may come twice: at once, and with the log when the link is back.
func (t *controlRollouts) hear(from string, ev protocol.HookEvent) {
	if ev.Rollout == nil || from == "" {
		return
	}
	t.mu.Lock()
	if len(t.queue) < rolloutQueueSize {
		t.queue = append(t.queue, heardRollout{from, ev})
	}
	t.mu.Unlock()
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

// current is the rollout for the status and the digest, nil before the first.
func (t *controlRollouts) current() *protocol.HookRollout {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.view
}

func (t *controlRollouts) run(ctx context.Context) {
	// What this daemon recorded before it was replaced may not have got here.
	for _, ev := range t.c.d.rolloutEvents() {
		t.hear(t.c.local.serverID, ev)
	}
	tick := time.NewTicker(controlTick)
	defer tick.Stop()
	for {
		if t.c.config().Enabled {
			t.step(ctx, time.Now())
		} else {
			t.take()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.wake:
		case <-tick.C:
		}
	}
}

func (t *controlRollouts) take() []heardRollout {
	t.mu.Lock()
	defer t.mu.Unlock()
	heard := t.queue
	t.queue = nil
	return heard
}

// step reports what happened since the last one.
func (t *controlRollouts) step(ctx context.Context, now time.Time) {
	hosts := t.c.rolloutHosts()
	for _, h := range t.take() {
		last, known := t.state.Heard[h.from]
		if !known {
			last = now.Add(-rolloutNews)
		}
		if h.ev.Time.After(last) {
			t.state.Heard[h.from] = h.ev.Time
			t.heard(ctx, hosts, h)
		}
	}
	for _, h := range hosts {
		t.observe(ctx, hosts, h, now)
	}
	t.checkRelease(ctx, hosts, now)

	var view *protocol.HookRollout
	if cur := t.state.Current; cur != nil {
		r := *cur
		r.Hosts = t.place(ctx, r, hosts)
		r.Describe(protocol.HookRolloutWaiting)
		if r.LiveEverywhere {
			r.Describe(protocol.HookRolloutDone)
		}
		view = &r
	}
	t.mu.Lock()
	t.view = view
	t.mu.Unlock()
}

// heard passes on what a rollout or an updater reported, with what the center knows about the other hosts.
func (t *controlRollouts) heard(ctx context.Context, hosts []rolloutHostView, h heardRollout) {
	r := *h.ev.Rollout
	if r.Version != "" && r.Commit != "" {
		if len(t.state.Commits) >= rolloutKeepOnes {
			clear(t.state.Commits)
		}
		t.state.Commits[r.Version] = r.Commit
	}
	about := h.from
	switch h.ev.Type {
	case protocol.HookRolloutBuildStarted, protocol.HookRolloutBuildFailed:
		t.emit(h.from, h.ev, r)
		return
	case protocol.HookReleasePublished:
		if r.Version == t.state.Release {
			return
		}
		if t.state.Release == "" || backendrelease.Newer(r.Version, t.state.Release) {
			t.state.Release = r.Version
		}
	case protocol.HookRolloutHostRolled, protocol.HookRolloutHostFailed:
		if r.Host == nil {
			return
		}
		if id := r.Host.ServerID; id != "" {
			about = id
			told := t.state.Versions
			version := r.Host.Version
			if h.ev.Type == protocol.HookRolloutHostFailed {
				told, version = t.state.Failed, r.Version
			}
			if told[id] == version {
				return
			}
			told[id] = version
		}
	case protocol.HookRolloutFailed:
		if r.Host != nil && r.Host.ServerID != "" {
			t.state.Failed[r.Host.ServerID] = r.Version
		}
	case protocol.HookRolloutWaiting, protocol.HookRolloutDone:
		for _, n := range r.Hosts {
			if n.ServerID != "" && n.State == protocol.RolloutHostLive {
				t.state.Versions[n.ServerID] = n.Version
			}
		}
	default:
		return
	}
	if r.Commit != "" && h.ev.Type != protocol.HookReleasePublished {
		// A release is uploaded beside the next rollouts, so it may be that of an earlier one.
		cur := r
		cur.Host, cur.Error, cur.FinishedAt, cur.Nodes = nil, "", nil, nil
		t.state.Current = &cur
	}
	r.Hosts = t.place(ctx, r, hosts)
	t.emit(about, h.ev, r)
}

// observe reports that a host runs another version than the last one reported.
func (t *controlRollouts) observe(ctx context.Context, hosts []rolloutHostView, h rolloutHostView, now time.Time) {
	// While the link is down the version is the one from before.
	if !h.online || h.version == "" || h.serverID == "" {
		return
	}
	last := t.state.Versions[h.serverID]
	if last == h.version {
		delete(t.changed, h.serverID)
		return
	}
	if last == "" {
		t.state.Versions[h.serverID] = h.version
		t.save()
		return
	}
	seen := t.changed[h.serverID]
	if seen.version != h.version {
		seen = seenVersion{h.version, now}
		t.changed[h.serverID] = seen
	}
	if now.Sub(seen.since) < t.settle {
		return
	}
	delete(t.changed, h.serverID)
	t.state.Versions[h.serverID] = h.version

	ev := protocol.HookEvent{ID: uuid.NewString(), Type: protocol.HookRolloutHostRolled, Time: now.UTC()}
	host := protocol.RolloutHost{ServerID: h.serverID, Name: h.name, State: protocol.RolloutHostLive, Version: h.version, PreviousVersion: last}
	if backendrelease.Downgrade(last, h.version) {
		if t.state.Failed[h.serverID] == last {
			t.save()
			return
		}
		t.state.Failed[h.serverID] = last
		r := t.target(last)
		ev.Type = protocol.HookRolloutHostFailed
		host.State, host.PreviousVersion, host.RolledBack = protocol.RolloutHostFailed, "", true
		r.Host, r.Error = &host, t.why(ctx, h)
		if lost, err := t.between(ctx, r.Repository, t.ref(h.version), t.ref(last)); err == nil {
			r.PullRequests, r.Commits = lost.pulls, lost.commits
		}
		r.Hosts = t.place(ctx, r, hosts)
		t.emit(h.serverID, ev, r)
		return
	}
	r := t.target(h.version)
	r.Host = &host
	if err := t.changes(ctx, &r, last); err != nil {
		t.c.d.logger().Warn("list what a version brings", "from", last, "to", h.version, "error", err)
	}
	r.Hosts = t.place(ctx, r, hosts)
	t.emit(h.serverID, ev, r)
}

// target is what is known about version.
func (t *controlRollouts) target(version string) protocol.HookRollout {
	if cur := t.state.Current; cur != nil && cur.Version == version {
		return *cur
	}
	return protocol.HookRollout{Repository: backendrelease.Repository, Version: version, Commit: t.state.Commits[version]}
}

// changes fills in what r has and the version before had not, and the other way round.
func (t *controlRollouts) changes(ctx context.Context, r *protocol.HookRollout, before string) error {
	from, to := t.ref(before), t.ref(r.Version)
	gained, err := t.between(ctx, r.Repository, from, to)
	if err != nil {
		return err
	}
	r.PullRequests, r.Commits, r.LostPullRequests = gained.pulls, gained.commits, nil
	if gained.behind {
		lost, err := t.between(ctx, r.Repository, to, from)
		if err != nil {
			return err
		}
		r.LostPullRequests = lost.pulls
	}
	return nil
}

// why asks a host that went back for the reason.
func (t *controlRollouts) why(ctx context.Context, h rolloutHostView) string {
	var st protocol.ClusterStatus
	switch {
	case h.serverID == t.c.local.serverID:
		st = t.c.d.clusterStatus()
	case h.cli == nil:
		return ""
	default:
		ctx, cancel := context.WithTimeout(ctx, rolloutAskHost)
		defer cancel()
		var err error
		if st, err = h.cli.ClusterStatus(ctx); err != nil {
			return ""
		}
	}
	switch r := st.Rollout; {
	case r == nil:
	case r.Error != "":
		return r.Error
	case r.Action == protocol.ClusterRollBack:
		return "it was rolled back on request"
	}
	return ""
}

// checkRelease reports a release that did not come from a rollout, such as one of the release workflow. What comes from one is left to it for a while, as it says more.
func (t *controlRollouts) checkRelease(ctx context.Context, hosts []rolloutHostView, now time.Time) {
	if t.latest == nil || now.Before(t.nextCheck) {
		return
	}
	t.nextCheck = now.Add(releasePoll)
	lctx, cancel := context.WithTimeout(ctx, gitHubTimeout)
	version, err := t.latest(lctx)
	cancel()
	if err != nil {
		// The updater of this daemon shows it.
		return
	}
	last := t.state.Release
	if last == "" {
		t.state.Release = version
		t.save()
		return
	}
	if version == last || !backendrelease.Newer(version, last) {
		return
	}
	if t.release.version != version {
		t.release = seenVersion{version, now}
	}
	if now.Sub(t.release.since) < t.settle {
		return
	}
	t.state.Release = version
	r := t.target(version)
	r.Repository, r.URL = backendrelease.Repository, "https://github.com/"+backendrelease.Repository+"/releases/tag/v"+version
	if err := t.changes(ctx, &r, last); err != nil {
		t.c.d.logger().Warn("list what a release brings", "from", last, "to", version, "error", err)
	}
	if len(r.LostPullRequests) == 0 {
		cur := r
		t.state.Current = &cur
	}
	r.Hosts = t.place(ctx, r, hosts)
	t.emit(t.c.local.serverID, protocol.HookEvent{ID: uuid.NewString(), Type: protocol.HookReleasePublished, Time: now.UTC()}, r)
}

// place says for each host whether r is live there: those of the center, and those only the rollout knows.
func (t *controlRollouts) place(ctx context.Context, r protocol.HookRollout, hosts []rolloutHostView) []protocol.RolloutHost {
	reported := map[string]protocol.RolloutHost{}
	for _, n := range r.Hosts {
		if n.ServerID != "" {
			reported[n.ServerID] = n
		}
	}
	var out []protocol.RolloutHost
	for _, h := range hosts {
		n, known := reported[h.serverID]
		delete(reported, h.serverID)
		out = append(out, t.placeHost(ctx, r, h, n, known))
	}
	for _, n := range r.Hosts {
		if _, ok := reported[n.ServerID]; ok || n.ServerID == "" {
			out = append(out, n)
		}
	}
	return out
}

func (t *controlRollouts) placeHost(ctx context.Context, r protocol.HookRollout, h rolloutHostView, n protocol.RolloutHost, known bool) protocol.RolloutHost {
	version := cmp.Or(t.state.Versions[h.serverID], h.version)
	out := protocol.RolloutHost{ServerID: h.serverID, Name: h.name, Version: version, Offline: !h.online}
	has, sure := t.has(ctx, r, version)
	switch {
	case has:
		out.State = protocol.RolloutHostLive
	case known && (n.State == protocol.RolloutHostWaiting || n.State == protocol.RolloutHostSkipped || n.State == protocol.RolloutHostFailed):
		out.State, out.Reason, out.RolledBack = n.State, n.Reason, n.RolledBack
	case !sure:
		out.State, out.Reason = protocol.RolloutHostUnknown, "what its version includes could not be found out"
	case !h.online:
		out.State, out.Reason = protocol.RolloutHostWaiting, "it is offline"
	default:
		out.State = protocol.RolloutHostBehind
	}
	return out
}

// has reports whether version includes the commit of r, and whether that is known.
func (t *controlRollouts) has(ctx context.Context, r protocol.HookRollout, version string) (has, sure bool) {
	if version == "" {
		return false, false
	}
	if version == r.Version {
		return true, true
	}
	base := cmp.Or(r.Commit, t.ref(r.Version))
	diff, err := t.between(ctx, r.Repository, base, t.ref(version))
	return err == nil && !diff.behind, err == nil
}

// ref names the commit of version for GitHub, or is empty when nobody said what a development build was built from.
func (t *controlRollouts) ref(version string) string {
	if commit := t.state.Commits[version]; commit != "" {
		return commit
	}
	return backendrelease.Version("v" + version)
}

// between returns what head has and base has not. Commits do not change, so each answer is kept.
func (t *controlRollouts) between(ctx context.Context, repo, base, head string) (commitRange, error) {
	if repo == "" || base == "" || head == "" {
		return commitRange{}, errors.New("the commit of the version is not known")
	}
	if base == head {
		return commitRange{}, nil
	}
	key := repo + " " + base + "..." + head
	if r, ok := t.ranges[key]; ok {
		return r, nil
	}
	if time.Now().Before(t.unknown[key]) {
		return commitRange{}, errNoComparison
	}
	ctx, cancel := context.WithTimeout(ctx, gitHubTimeout)
	defer cancel()
	r, err := t.compare(ctx, repo, base, head)
	if err != nil {
		// The tag of a release that is still being uploaded comes later.
		t.unknown[key] = time.Now().Add(rolloutAskAgain)
		return r, err
	}
	delete(t.unknown, key)
	if len(t.ranges) >= rolloutKeepOnes {
		clear(t.ranges)
	}
	t.ranges[key] = r
	return r, nil
}

func (t *controlRollouts) compareCommits(ctx context.Context, repo, base, head string) (commitRange, error) {
	var out commitRange
	gh, err := t.c.d.pulls.gitHub(ctx)
	if err != nil {
		return out, err
	}
	owner, name, _ := strings.Cut(repo, "/")
	diff, _, err := gh.Repositories.CompareCommits(ctx, owner, name, base, head, &github.ListOptions{PerPage: 250})
	if err != nil {
		return out, err
	}
	out.commits, out.behind = diff.GetAheadBy(), diff.GetBehindBy() > 0
	for _, c := range slices.Backward(diff.Commits) {
		pr, ok := rolloutlog.Merged(repo, c.GetCommit().GetMessage())
		if ok && !slices.ContainsFunc(out.pulls, func(p protocol.RolloutPullRequest) bool { return p.Number == pr.Number }) {
			out.pulls = append(out.pulls, pr)
		}
	}
	return out, nil
}

func (t *controlRollouts) save() {
	if err := devrelease.WriteJSON(t.file, t.state); err != nil {
		t.c.d.logger().Warn("remember what is known of rollouts", "error", err)
	}
}

// emit sends an event about the daemon serverID. The state is saved first, so that a restart does not repeat it.
func (t *controlRollouts) emit(serverID string, ev protocol.HookEvent, r protocol.HookRollout) {
	t.save()
	c := t.c
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	h := c.hostOfLocked(serverID)
	if h == nil {
		h = &controlHost{serverID: serverID}
		if r.Host != nil {
			h.name = r.Host.Name
		}
	}
	if r.Host != nil && r.Host.ServerID == serverID {
		host := *r.Host
		host.Name = cmp.Or(h.name, host.Name)
		r.Host = &host
	}
	r.Describe(ev.Type)
	ev.Rollout = &r
	c.sendLocked(h, ev)
}

// rolloutHosts lists the hosts with the versions they run.
func (c *controlCenter) rolloutHosts() []rolloutHostView {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []rolloutHostView
	for _, h := range c.hostsLocked() {
		out = append(out, rolloutHostView{serverID: h.serverID, name: h.name, version: h.version, online: h.online, cli: h.cli})
	}
	return out
}
