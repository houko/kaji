//go:build !js

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A swarm has as many workers as its work and the hosts allow. Its scheduler starts queued tasks by priority while a host that matches them stays under the load cap, looks again when a worker ends and every swarmRecheck, and leaves running workers alone when a host gets busy: the swarm then shrinks as they finish. Only a task that may preempt has a worker of lower priority paused. One worker always runs, so work goes on at a host that is never idle.

const (
	// swarmRecheck is how often a swarm with queued tasks looks at the hosts again.
	swarmRecheck = 15 * time.Second
	// swarmWarmUp is how long a new worker is counted on top of its host's readings. Load averages rise slowly; without this a swarm would fill a host twice before the first workers show.
	swarmWarmUp = time.Minute
	// swarmHostPatience is how long a task waits for the host it names to come back, or for one that matches it.
	swarmHostPatience = 10 * time.Minute
	// swarmStarts is how many workers of one round start at the same time.
	swarmStarts = 8
)

// swarmScheduler runs the swarms of a daemon.
type swarmScheduler struct {
	mu   sync.Mutex
	runs map[string]*swarmFollower
	// recent holds the workers at work that were lately placed on a host, by serverId and session, over all swarms.
	recent map[string]map[string]recentWorker
	// recheck, warmUp and patience are the constants swarmRecheck, swarmWarmUp and swarmHostPatience, shorter in tests.
	recheck, warmUp, patience time.Duration
}

type swarmFollower struct {
	wake chan struct{}
	// failed holds the hosts that could not start a worker of this swarm and why; it gives them no more. lost is when a task's own host was first found missing.
	failed map[string]string
	lost   map[string]time.Time
	// kept is the place that was made for a task by pausing a worker.
	kept *keptPlace
}

type recentWorker struct {
	at   time.Time
	room room
}

// keptPlace holds the host of a paused worker for the task it was paused for. The load of a host falls slowly, and until it shows the room, a smaller task or the paused worker itself could take it.
type keptPlace struct {
	taskID, hostID string
	priority       int
	at             time.Time
}

func newSwarmScheduler() *swarmScheduler {
	return &swarmScheduler{runs: map[string]*swarmFollower{}, recent: map[string]map[string]recentWorker{}, recheck: swarmRecheck, warmUp: swarmWarmUp, patience: swarmHostPatience}
}

// follow schedules a swarm until its queue is empty, starting with the round r. The channel closes when that round is over; its failures are the caller's to report.
func (p *swarmScheduler) follow(s *Server, r *swarmRound) <-chan struct{} {
	first := make(chan struct{})
	p.start(s, r.sw.ID, r, first)
	return first
}

// wake looks at a swarm again now, and takes it up when its queue was empty.
func (p *swarmScheduler) wake(s *Server, swarmID string) { p.start(s, swarmID, nil, nil) }

func (p *swarmScheduler) start(s *Server, swarmID string, r *swarmRound, first chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if f := p.runs[swarmID]; f != nil {
		select {
		case f.wake <- struct{}{}:
		default:
		}
		return
	}
	f := &swarmFollower{wake: make(chan struct{}, 1), failed: map[string]string{}, lost: map[string]time.Time{}}
	p.runs[swarmID] = f
	go p.run(s, swarmID, f, r, first)
}

func (p *swarmScheduler) run(s *Server, swarmID string, f *swarmFollower, r *swarmRound, first chan struct{}) {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), swarmStartTimeout)
		p.round(ctx, s, swarmID, f, r, first != nil)
		cancel()
		if first != nil {
			close(first)
			r, first = nil, nil
		}
		p.mu.Lock()
		_, queued, _, _ := s.sessions.SwarmState(swarmID)
		if len(queued) == 0 {
			delete(p.runs, swarmID)
			p.mu.Unlock()
			return
		}
		wait := p.recheck
		p.mu.Unlock()
		for _, sub := range queued {
			// A task whose time has come was looked at with the others.
			if at := sub.Queued.NotBefore; at != nil && time.Until(*at) > 0 {
				wait = min(wait, time.Until(*at))
			}
		}
		select {
		case <-f.wake:
		case <-time.After(wait):
		case <-s.done:
			return
		}
	}
}

// round starts workers for as many queued tasks as there is room for. r is the round with the hosts already asked, nil to ask them.
func (p *swarmScheduler) round(ctx context.Context, s *Server, swarmID string, f *swarmFollower, r *swarmRound, first bool) {
	sw, queued, running, _ := s.sessions.SwarmState(swarmID)
	if len(queued) == 0 {
		return
	}
	if caller, ok := s.sessions.Get(sw.CallerSessionID); !ok || caller.Archived || caller.Status == protocol.SessionStatusClosed {
		s.sessions.CancelSwarmTasks(queued)
		return
	}
	if s.sessions.CheckSwarmBudget(swarmID) {
		return
	}
	limit := s.swarmWorkers(sw)
	preempts := func(sub store.FinishSubscription) bool {
		// One paused worker must be enough, so a lowered limit never stops the workers it leaves running.
		return len(running) <= limit && !delayed(sub) && len(victims(sub, running)) > 0
	}
	if len(running) >= limit && !slices.ContainsFunc(queued, preempts) {
		for _, sub := range queued {
			s.sessions.SetSwarmTaskWaiting(sub.ID, waitReason(sub, atLimit(limit)))
		}
		return
	}
	if r == nil {
		var err error
		if r, err = s.newSwarmRound(ctx, sw); err != nil {
			s.git.Log.Warn("a swarm could not look for hosts", "err", err)
			return
		}
	}
	r.p, r.f = p, f
	for _, h := range r.hosts {
		if why := f.failed[h.id]; why != "" {
			h.skip = why
		}
	}

	type start struct {
		sub  store.FinishSubscription
		host *swarmHost
	}
	var starts []start
	// waits and fails say what becomes of the tasks that get no worker now.
	waits, fails := map[string]string{}, map[string]string{}
	var urgent []store.FinishSubscription
	if k := f.kept; k != nil && (time.Since(k.at) > p.patience || !slices.ContainsFunc(queued, func(sub store.FinishSubscription) bool { return sub.ID == k.taskID })) {
		f.kept = nil
	}
	p.mu.Lock()
	for _, h := range r.hosts {
		h.warming = p.warming(h.id)
		h.placed = h.warming
	}
	for _, sub := range queued {
		if delayed(sub) {
			waits[sub.ID] = waitReason(sub, "")
			continue
		}
		if len(running)+len(starts) >= limit {
			waits[sub.ID] = atLimit(limit)
			urgent = append(urgent, sub)
			continue
		}
		r.consider(sub)
		must := len(running)+len(starts) == 0
		host, why, missing := r.choose(sub, must)
		if missing {
			if at, ok := f.lost[sub.ID]; !ok {
				f.lost[sub.ID] = time.Now()
			} else if time.Since(at) > p.patience {
				fails[sub.ID] = why
				continue
			}
		} else {
			delete(f.lost, sub.ID)
		}
		if host == nil {
			waits[sub.ID] = why
			urgent = append(urgent, sub)
			continue // a later task may be smaller or go to another host
		}
		host.given++
		p.placed(host, sub.ChildSessionID)
		starts = append(starts, start{sub, host})
	}
	p.mu.Unlock()
	for _, sub := range queued {
		if why := fails[sub.ID]; why != "" {
			s.sessions.FailSwarmTask(sub, why)
		} else if why := waits[sub.ID]; why != "" {
			s.sessions.SetSwarmTaskWaiting(sub.ID, why)
		}
	}

	out := make([]swarmWorkerResult, len(starts))
	slots := make(chan struct{}, swarmStarts)
	var wg sync.WaitGroup
	for i, st := range starts {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			out[i] = r.start(ctx, st.sub, st.host)
			if out[i].Error == "" {
				return
			}
			p.ended(st.sub.ChildSessionID)
			if first {
				s.sessions.DropSwarmTask(st.sub, out[i].Error)
			} else {
				s.sessions.FailSwarmTask(st.sub, out[i].Error)
			}
		})
	}
	wg.Wait()
	for _, w := range out {
		if w.Title != "" {
			r.out = append(r.out, w)
		}
	}
	if len(running) <= limit {
		r.preempt(ctx, urgent, running)
	}
}

// delayed reports whether a task waits out the pause after an error.
func delayed(sub store.FinishSubscription) bool {
	return sub.Queued.NotBefore != nil && time.Until(*sub.Queued.NotBefore) > 0
}

func atLimit(limit int) string {
	return fmt.Sprintf("the swarm may run %d workers at once, and they are all taken", limit)
}

func waitReason(sub store.FinishSubscription, why string) string {
	if delayed(sub) {
		return "its worker failed and goes on after a pause"
	}
	return why
}

// victims lists the workers a task may have paused, the one to pause first at the front: the least urgent, and of those the one that did the least since it went on.
func victims(sub store.FinishSubscription, running []store.FinishSubscription) []store.FinishSubscription {
	if !sub.Queued.Preempt {
		return nil
	}
	var out []store.FinishSubscription
	for _, w := range running {
		if w.Task != nil && w.Task.Priority < sub.Queued.Priority {
			out = append(out, w)
		}
	}
	at := func(w store.FinishSubscription) time.Time {
		if w.StartedAt == nil {
			return w.CreatedAt
		}
		return *w.StartedAt
	}
	slices.SortFunc(out, func(a, b store.FinishSubscription) int {
		return cmp.Or(cmp.Compare(a.Task.Priority, b.Task.Priority), at(b).Compare(at(a)))
	})
	return out
}

func hostID(sub store.FinishSubscription) string {
	if sub.Remote != nil {
		return sub.Remote.ServerID
	}
	return ""
}

// preempt pauses one worker for the first of the waiting tasks that this gives a place. The next look comes when the worker has stopped.
func (r *swarmRound) preempt(ctx context.Context, urgent, running []store.FinishSubscription) {
	if slices.ContainsFunc(running, func(w store.FinishSubscription) bool { return w.Pausing != nil }) || (r.f.kept != nil && time.Since(r.f.kept.at) < r.p.warmTime()) {
		return
	}
	for _, sub := range urgent {
		for _, w := range victims(sub, running) {
			r.p.mu.Lock()
			r.consider(sub)
			h := r.host(hostID(w))
			fits := h != nil && h.usable() && (sub.Queued.Host == "" || r.isNamed(h, sub.Queued.Host)) && (!sub.Queued.Resume || h.id == hostID(sub))
			if fits {
				_, warm := r.p.recent[h.id][workerKey(w.ChildSessionID)]
				fits = h.without(workerRoom(w.Task.Requests, r.sw.Canvas), r.sw.Canvas, warm).room(r.maxLoad)
			}
			r.p.mu.Unlock()
			if !fits || !r.s.sessions.PauseSwarmTask(ctx, w) {
				continue
			}
			r.f.kept = &keptPlace{taskID: sub.ID, hostID: h.id, priority: sub.Queued.Priority, at: time.Now()}
			return
		}
	}
}

// consider sets what the hosts are measured against to a task: the room it asks for and whether they match it. The caller holds p.mu once workers are being started.
func (r *swarmRound) consider(sub store.FinishSubscription) {
	t := sub.Queued
	for _, h := range r.hosts {
		h.need, h.unfit = workerRoom(t.Requests, r.sw.Canvas), h.mismatch(*t)
		if r.f == nil || r.f.kept == nil {
			continue
		}
		if k := r.f.kept; h.unfit == "" && k.hostID == h.id && k.taskID != sub.ID && t.Priority < k.priority {
			h.unfit = keptUnfit
		}
	}
}

const keptUnfit = "its room is kept for a task of higher priority"

// mismatch says why a host may not take a task. One that names its host has agreed to its taints, and so has a worker that is there already.
func (h *swarmHost) mismatch(t store.SwarmTask) string {
	if t.Resume {
		return ""
	}
	rules := t.HostRules
	if t.Host != "" {
		rules.Tolerations = []string{protocol.TolerateAll}
	} else if h.closed != "" {
		return h.closed
	}
	switch reason, detail := rules.Mismatch(h.labels, h.taints); reason {
	case "":
		return ""
	case protocol.PlacementTaint:
		return "the task does not tolerate its taint " + detail
	default:
		return "it lacks the label " + detail
	}
}

// choose finds the host for the task the hosts were last measured against. Without one it says why, and whether that is because no host can take the task at all rather than for want of room. must places the task without room too. The caller holds p.mu.
func (r *swarmRound) choose(sub store.FinishSubscription, must bool) (host *swarmHost, why string, missing bool) {
	t := sub.Queued
	if t.Resume || t.Host != "" {
		var h *swarmHost
		switch {
		case t.Resume:
			if h = r.host(hostID(sub)); h == nil || h.offline {
				// The one who follows the worker decides when its host is lost.
				return nil, "its worker is on " + sub.Remote.HostName + ", which is not connected", false
			}
			if h.down != "" {
				return nil, "its worker is on " + h.name + ", which cannot take workers: " + h.down, true
			}
		default:
			var err error
			if h, err = r.pinned(t.Host); err != nil {
				return nil, "it needs host " + t.Host + ", which is not connected", true
			}
			if why := cmp.Or(h.skip, h.unfit); why != "" {
				return nil, "it needs host " + h.name + ", which cannot take workers: " + why, h.unfit != keptUnfit
			}
		}
		c := *h
		if t.Resume {
			c.skip = ""
		}
		if h.unfit != "" || (!must && !c.room(r.maxLoad)) {
			return nil, "host " + h.name + " has no room for it: " + cmp.Or(h.unfit, h.crowded()), false
		}
		h.take()
		return h, "", false
	}
	if h := placeWithRoom(r.hosts, r.maxLoad); h != nil {
		return h, "", false
	}
	if must {
		if h := placeWorker(r.hosts); h != nil {
			return h, "", false
		}
	}
	if slices.ContainsFunc(r.hosts, func(h *swarmHost) bool { return h.usable() || (h.skip == "" && h.unfit == keptUnfit) }) {
		return nil, "no host that can take it has room", false
	}
	return nil, r.nobody(), true
}

// nobody says why no host can take the task they were last measured against.
func (r *swarmRound) nobody() string {
	var all []string
	for _, h := range r.hosts {
		all = append(all, h.name+": "+cmp.Or(h.skip, h.unfit))
	}
	return "no host can take it (" + strings.Join(all, "; ") + ")"
}

// crowded says in words that stay the same from one look to the next what the host is short of, since the swarm log notes every new reason.
func (h *swarmHost) crowded() string {
	switch {
	case h.lowMemory():
		return "it is low on memory"
	case h.isFull():
		return "its disk is nearly full"
	}
	return "it is busy"
}

func (r *swarmRound) host(id string) *swarmHost {
	for _, h := range r.hosts {
		if h.id == id {
			return h
		}
	}
	return nil
}

// placed notes that a host got the worker of the task it was last measured against. The caller holds p.mu.
func (p *swarmScheduler) placed(h *swarmHost, child string) {
	if p.recent[h.id] == nil {
		p.recent[h.id] = map[string]recentWorker{}
	}
	p.recent[h.id][workerKey(child)] = recentWorker{time.Now(), h.wants()}
}

// workerKey is the ID of a worker's session on its own host: a queued task has only that, and its host becomes part of the reference when it starts.
func workerKey(child string) string {
	if _, id, ok := protocol.ParseSessionRef(child); ok {
		return id
	}
	return child
}

// ended stops counting a worker that is done, so short tasks do not fill a host with workers that have left.
func (p *swarmScheduler) ended(child string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, on := range p.recent {
		delete(on, workerKey(child))
	}
}

// warming adds up the workers placed on a host too recently to show in its load. The caller holds p.mu.
func (p *swarmScheduler) warming(hostID string) (sum room) {
	maps.DeleteFunc(p.recent[hostID], func(_ string, w recentWorker) bool { return time.Since(w.at) >= p.warmUp })
	for _, w := range p.recent[hostID] {
		sum = sum.plus(w.room)
	}
	return sum
}

func (p *swarmScheduler) warmTime() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.warmUp
}

// swarmRound is one look at the hosts and the workers started after it.
type swarmRound struct {
	s       *Server
	p       *swarmScheduler
	f       *swarmFollower
	sw      store.Swarm
	caller  protocol.SessionSnapshot
	ws      protocol.Workspace
	maxLoad float64

	hosts []*swarmHost // p.mu guards them while workers are started
	loads []string
	out   []swarmWorkerResult
}

func (s *Server) newSwarmRound(ctx context.Context, sw store.Swarm) (*swarmRound, error) {
	r := &swarmRound{s: s, sw: sw, maxLoad: float64(cmp.Or(s.config().SwarmMaxLoad, protocol.DefaultSwarmMaxLoad)) / 100}
	var ok bool
	if r.caller, ok = s.sessions.Get(sw.CallerSessionID); !ok {
		return nil, errCallerOnly
	}
	var err error
	if r.ws, ok, err = s.st.GetWorkspace(r.caller.WorkspaceID); err != nil || !ok {
		return nil, fmt.Errorf("the workspace of the swarm's lead cannot be read: %w", cmp.Or(err, errors.New("not found")))
	}
	if sw.Canvas {
		r.canvasHost(ctx)
	} else if err := r.findHosts(ctx); err != nil {
		return nil, err
	}
	r.countRequests()
	r.loads = make([]string, len(r.hosts))
	for i, h := range r.hosts {
		if h.skip == "" {
			r.loads[i] = fmt.Sprintf("%.0f%% of %d cores", h.load()*100, h.status.Cores)
		}
	}
	return r, nil
}

// countRequests adds what the workers of all swarms asked for to the sessions that run on their hosts.
func (r *swarmRound) countRequests() {
	canvas := map[string]bool{}
	for _, sw := range r.s.sessions.Swarms() {
		canvas[sw.ID] = sw.Canvas
	}
	for _, w := range r.s.sessions.SwarmWorkers() {
		h := r.host(hostID(w))
		if h == nil || w.Task == nil || w.Queued != nil {
			continue
		}
		if snap, ok := r.s.sessions.Get(w.ChildSessionID); w.Remote == nil && (!ok || snap.Status != protocol.SessionStatusRunning) {
			continue
		}
		h.extra += workerRoom(w.Task.Requests, canvas[w.GroupID]).cpu - workerRoom(protocol.WorkRequests{}, canvas[w.GroupID]).cpu
	}
}

// localLabels reads this computer's labels and taints. Whether it takes work that others place does not matter for its own sessions.
func (r *swarmRound) localLabels(ctx context.Context, h *swarmHost) {
	if r.s.deps.HostLoad != nil {
		caps := r.s.deps.HostLoad(ctx).Caps
		h.labels, h.taints = caps.Labels, caps.Taints
	}
}

// worktrees reports whether the workers get worktrees. Only painters go without: those of a lead outside of a repository, and of a swarm that a version before worktrees for painters queued.
func (r *swarmRound) worktrees() bool { return !r.sw.Canvas || r.sw.BaseSHA != "" }

// canvasHost offers this computer only, since the canvas is here.
func (r *swarmRound) canvasHost(ctx context.Context) {
	h := &swarmHost{name: "local", projectID: r.ws.ProjectID}
	r.localLabels(ctx, h)
	// Painters have nowhere else to go, so they need not tolerate anything.
	h.taints = nil
	if r.s.deps.MachineStatus != nil {
		h.status = r.s.deps.MachineStatus(ctx)
	}
	for _, a := range r.s.sessions.List("", false) {
		if a.Labels[protocol.LabelPainter] != "" && protocol.SessionWorking(a) {
			h.painters++
		}
	}
	r.hosts = []*swarmHost{h}
}

func (r *swarmRound) hostResults() []swarmHostResult {
	var out []swarmHostResult
	for i, h := range r.hosts {
		out = append(out, swarmHostResult{Host: h.name, Load: r.loads[i], Workers: h.given, Skipped: cmp.Or(h.skip, h.closed)})
	}
	return out
}

// findHosts lists this host and every connected one with its live load, noting why a host cannot take workers.
func (r *swarmRound) findHosts(ctx context.Context) error {
	local := &swarmHost{name: "local", projectID: r.ws.ProjectID}
	r.localLabels(ctx, local)
	if r.s.deps.MachineStatus != nil {
		local.status = r.s.deps.MachineStatus(ctx)
	}
	r.hosts = []*swarmHost{local}
	h := r.s.remote.get()
	if h == nil {
		return nil
	}
	saved, err := h.ListHosts()
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	for _, x := range saved {
		host := &swarmHost{id: x.ServerID, name: cmp.Or(x.Name, x.ServerID)}
		r.hosts = append(r.hosts, host)
		switch {
		case x.Status != "online" || x.ServerID == "":
			host.skip, host.offline = "not connected", true
		case r.sw.RemoteURL == "":
			host.skip = "your repository has no origin remote to share with it"
		case !r.sw.Pushed:
			host.skip = "your current commit is not pushed to origin"
		default:
			wg.Go(func() { host.skip = r.askHost(ctx, h, host) })
		}
	}
	wg.Wait()
	for _, host := range r.hosts {
		host.down = host.skip
	}
	return nil
}

// askHost reads a host's load, its labels and its project of the repository, if it has one, and returns why it cannot take workers.
func (r *swarmRound) askHost(ctx context.Context, h RemoteHosts, host *swarmHost) string {
	ctx, cancel := context.WithTimeout(ctx, swarmHostTimeout)
	defer cancel()
	var raw json.RawMessage
	err := h.Call(ctx, host.id, protocol.MsgMachineStatusReq, nil, &raw)
	if err == nil {
		host.status, err = protocol.ParseMachineStatus(raw)
	}
	if err != nil {
		return "its load is unknown: " + err.Error()
	}
	var load protocol.HostLoad
	switch err := h.Call(ctx, host.id, protocol.MsgHostLoadReq, nil, &load); {
	case protocol.IsUnsupportedRPCError(err):
		// An older daemon has no labels and no taints, so it serves every task without a selector.
	case err != nil:
		return "its labels are unknown: " + err.Error()
	default:
		host.labels, host.taints = load.Caps.Labels, load.Caps.Taints
		switch load.Reason {
		case protocol.PlacementOff:
			host.closed = "it takes no placed work"
		case protocol.PlacementDraining:
			host.closed = "it is about to restart and takes no new work"
		}
	}
	var pre protocol.SessionImportPreflightResponse
	if err := h.Call(ctx, host.id, protocol.MsgSessionImportPreflightReq, protocol.SessionImportPreflightRequest{RemoteURL: r.sw.RemoteURL, Provider: r.sw.Config.Provider}, &pre); err != nil {
		return err.Error()
	}
	// Without one, makeWorkspace has the host clone the repository.
	host.projectID = pre.ProjectID
	var installed []protocol.ProviderSnapshotEntry
	if err := h.Call(ctx, host.id, protocol.MsgProvidersListReq, nil, &installed); err != nil {
		return err.Error()
	}
	for _, p := range installed {
		if p.Provider == r.sw.Config.Provider && p.Enabled && p.Status == protocol.ProviderStatusReady {
			return ""
		}
	}
	return r.sw.Config.Provider + " is not ready there"
}

// pinned finds the host a task names.
func (r *swarmRound) pinned(ref string) (*swarmHost, error) {
	for _, h := range r.hosts {
		if r.isNamed(h, ref) {
			return h, nil
		}
	}
	return nil, fmt.Errorf("connected host %q not found; call list_hosts to see the connected hosts", ref)
}

func (r *swarmRound) isNamed(h *swarmHost, ref string) bool {
	return strings.EqualFold(h.name, ref) || (h.id != "" && h.id == ref) || (h.id == "" && r.s.remote.isLocal(ref))
}

// replace takes a host that failed out of the swarm and places its worker again; nil when no other host has room now.
func (r *swarmRound) replace(sub store.FinishSubscription, h *swarmHost, err error) *swarmHost {
	r.p.mu.Lock()
	defer r.p.mu.Unlock()
	r.consider(sub)
	h.placed = h.placed.minus(h.wants())
	h.given--
	h.skip = err.Error()
	r.f.failed[h.id] = h.skip
	delete(r.p.recent[h.id], workerKey(sub.ChildSessionID))
	next := placeWithRoom(r.hosts, r.maxLoad)
	if next != nil {
		next.given++
		r.p.placed(next, sub.ChildSessionID)
	}
	return next
}

// start gives a queued task its worktree and worker on host, or on another one when that fails there. The result is empty when the task stays in the queue or was canceled.
func (r *swarmRound) start(ctx context.Context, sub store.FinishSubscription, host *swarmHost) swarmWorkerResult {
	t := *sub.Queued
	if t.Resume {
		r.resume(ctx, sub)
		return swarmWorkerResult{}
	}
	out := swarmWorkerResult{Title: t.Title, Host: host.name}
	for r.worktrees() {
		w, err := r.makeWorkspace(ctx, t, host)
		if err == nil {
			out = w
			break
		}
		if ctx.Err() == nil && t.Host == "" {
			if next := r.replace(sub, host, err); next != nil {
				host = next
				continue
			}
			if r.anyHost(sub) {
				return swarmWorkerResult{}
			}
		}
		out.Error = "its worktree could not be created: " + err.Error()
		return out
	}
	if !r.worktrees() {
		out.WorkspaceID = r.caller.WorkspaceID
	}
	out.SessionID = sub.ChildSessionID
	w := session.SwarmWorker{Branch: out.Branch}
	if r.sw.Canvas {
		// The lead would be told to look for a painter's work there, but it is on the canvas.
		w.Branch = ""
	}
	if out.ServerID != "" {
		w.Remote = &store.RemoteChild{ServerID: out.ServerID, HostName: out.Host, SessionID: out.SessionID, WorkspaceID: out.WorkspaceID, Title: out.Title, RepoDir: r.sw.RepoDir, BaseSHA: r.sw.BaseSHA}
	}
	if !r.s.sessions.PlaceSwarmTask(sub.ID, w) {
		r.dropWorkspace(ctx, out)
		return swarmWorkerResult{}
	}
	if err := r.startWorker(ctx, t, out); err != nil {
		r.dropWorkspace(ctx, out)
		return swarmWorkerResult{Title: out.Title, Host: out.Host, Error: err.Error()}
	}
	r.s.sessions.SwarmTaskStarted(sub.ID)
	if w.Remote != nil {
		r.s.followPointer(protocol.SessionRef(out.ServerID, out.SessionID))
	}
	return out
}

// anyHost reports whether a host is left that may take the task once it has room.
func (r *swarmRound) anyHost(sub store.FinishSubscription) bool {
	r.p.mu.Lock()
	defer r.p.mu.Unlock()
	r.consider(sub)
	return slices.ContainsFunc(r.hosts, (*swarmHost).usable)
}

// resume lets a worker that exists go on. It stays in the queue when that fails, until that has failed for swarmHostPatience.
func (r *swarmRound) resume(ctx context.Context, sub store.FinishSubscription) {
	ctx, cancel := context.WithTimeout(ctx, swarmHostTimeout)
	defer cancel()
	err := r.s.sessions.ResumeSwarmTask(ctx, sub)
	key := "resume " + sub.ID
	r.p.mu.Lock()
	since, failing := r.f.lost[key]
	switch {
	case err == nil:
		delete(r.f.lost, key)
	case !failing:
		since = time.Now()
		r.f.lost[key] = since
	}
	r.p.mu.Unlock()
	if err == nil {
		if sub.Remote != nil {
			r.s.followPointer(sub.ChildSessionID)
		}
		return
	}
	r.p.ended(sub.ChildSessionID)
	if time.Since(since) > r.p.patience {
		r.s.sessions.FailSwarmTask(sub, err.Error())
		return
	}
	r.s.sessions.SetSwarmTaskWaiting(sub.ID, "its worker could not be reached: "+err.Error())
}

// makeWorkspace creates a task's worktree on host, which first clones the repository when it does not have it.
func (r *swarmRound) makeWorkspace(ctx context.Context, t store.SwarmTask, host *swarmHost) (swarmWorkerResult, error) {
	out := swarmWorkerResult{Title: t.Title, Host: host.name, ServerID: host.id}
	projectID := host.projectID
	if projectID == "" && host.id != "" {
		// Workers that start on the host at the same time all ask, and it clones once.
		var err error
		if projectID, err = r.s.remote.get().ImportProject(ctx, host.id, r.sw.RemoteURL); err != nil {
			return out, fmt.Errorf("%s could not clone the repository: %w", host.name, err)
		}
	}
	req := protocol.CreateWorkspaceRequest{
		ProjectID:      projectID,
		Title:          out.Title,
		CreateWorktree: true,
		BranchName:     git.AutoBranchName(out.Title),
		BaseBranch:     r.sw.BaseSHA,
	}
	var resp protocol.CreateWorkspaceResponse
	var err error
	if host.id == "" {
		req.CallerSessionID, req.CreatedBy = r.caller.ID, protocol.ProvenanceMCPSession
		if !r.ws.Archived {
			req.ParentWorkspaceID = r.ws.ID
		}
		resp, err = r.s.deps.Ops.CreateWorkspace(ctx, req)
	} else {
		err = r.s.remote.get().Call(ctx, host.id, protocol.MsgCreateWorkspaceReq, req, &resp)
	}
	out.WorkspaceID, out.Branch = resp.Workspace.ID, resp.Workspace.Branch
	return out, err
}

// startWorker creates the session of a worker in its workspace and gives it its task.
func (r *swarmRound) startWorker(ctx context.Context, t store.SwarmTask, w swarmWorkerResult) error {
	cfg := r.sw.Config
	cfg.Title = w.Title
	cfg.Labels = map[string]string{session.LabelSwarm: r.caller.ID}
	cfg.SystemPrompt = fmt.Sprintf("You are one of several sessions that work on this repository in parallel, each on its own part. You have a git worktree of your own on branch %s. Do only your part. Commit all of your work on that branch: only commits reach the session that started you. Do not push, merge or switch branches. End with a short report of what you changed, how you checked it and what is left.", w.Branch)
	if r.sw.Canvas {
		cfg.Labels[protocol.LabelPainter] = "true"
		cfg.SystemPrompt = painterPrompt
	}
	if w.ServerID == "" && r.hasCanvas() {
		// From the first turn on the pointer of a session with this label is on the canvas while it works. Another host has no such canvas.
		cfg.Labels[protocol.LabelCanvas] = r.caller.ID
	}
	req := protocol.CreateSessionRequest{SessionID: w.SessionID, WorkspaceID: w.WorkspaceID, Config: cfg, Prompt: t.Prompt, Budget: r.sw.Budget}
	if w.ServerID == "" {
		req.CallerSessionID = r.caller.ID
		_, err := r.s.sessions.Create(req)
		return err
	}
	req.Config.Labels = withDispatcher(cfg.Labels, r.caller.ID)
	return r.s.remote.get().Call(ctx, w.ServerID, protocol.MsgCreateSessionReq, req, nil)
}

// hasCanvas reports whether the lead has the canvas for the pointers. A swarm queued by a version that gave one only to painters may lack it.
func (r *swarmRound) hasCanvas() bool {
	if r.s.deps.Canvases == nil {
		return false
	}
	_, err := r.s.deps.Canvases.Get(r.caller.ID)
	return err == nil
}

// dropWorkspace archives the workspace of a worker that never started, with its untouched worktree.
func (r *swarmRound) dropWorkspace(ctx context.Context, w swarmWorkerResult) {
	if !r.worktrees() {
		return // it is the lead's own
	}
	if w.ServerID == "" {
		_, _ = r.s.deps.Ops.ArchiveWorkspace(ctx, w.WorkspaceID, true)
		return
	}
	_ = r.s.remote.get().Call(ctx, w.ServerID, protocol.MsgArchiveWorkspaceReq, map[string]any{"workspaceId": w.WorkspaceID, "removeWorktree": true}, nil)
}
