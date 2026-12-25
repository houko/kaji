//go:build !js

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A swarm has as many workers as its work and the hosts allow. Its scheduler starts queued tasks while a host stays under the load cap, looks again when a worker ends and every swarmRecheck, and leaves running workers alone when a host gets busy: the swarm then shrinks as they finish. One worker always runs, so work goes on at a host that is never idle.

const (
	// swarmRecheck is how often a swarm with queued tasks looks at the hosts again.
	swarmRecheck = 15 * time.Second
	// swarmWarmUp is how long a new worker is counted on top of its host's readings. Load averages rise slowly; without this a swarm would fill a host twice before the first workers show.
	swarmWarmUp = time.Minute
	// swarmHostPatience is how long a task waits for the host it names to come back.
	swarmHostPatience = 10 * time.Minute
	// swarmStarts is how many workers of one round start at the same time.
	swarmStarts = 8
)

// swarmScheduler runs the swarms of a daemon.
type swarmScheduler struct {
	mu   sync.Mutex
	runs map[string]*swarmFollower
	// recent holds when the workers at work were lately placed on a host, by serverId and session, over all swarms.
	recent map[string]map[string]time.Time
	// recheck and warmUp are the constants swarmRecheck and swarmWarmUp, shorter in tests.
	recheck, warmUp time.Duration
}

type swarmFollower struct {
	wake chan struct{}
	// failed holds the hosts that could not start a worker of this swarm and why; it gives them no more. lost is when a task's own host was first found missing.
	failed map[string]string
	lost   map[string]time.Time
}

func newSwarmScheduler() *swarmScheduler {
	return &swarmScheduler{runs: map[string]*swarmFollower{}, recent: map[string]map[string]time.Time{}, recheck: swarmRecheck, warmUp: swarmWarmUp}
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
		if _, queued, _, _ := s.sessions.SwarmState(swarmID); len(queued) == 0 {
			delete(p.runs, swarmID)
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()
		select {
		case <-f.wake:
		case <-time.After(p.recheck):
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
	limit := maxSwarmWorkers
	if sw.MaxWorkers > 0 {
		limit = sw.MaxWorkers
	}
	if len(running) >= limit {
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
	p.mu.Lock()
	for _, h := range r.hosts {
		h.warming = p.warming(h.id)
		h.placed = h.warming
	}
	for _, sub := range queued {
		if len(running)+len(starts) >= limit {
			break
		}
		must := len(running)+len(starts) == 0
		var host *swarmHost
		if ref := sub.Queued.Host; ref != "" {
			h, err := r.pinned(ref)
			switch {
			case err != nil || h.skip != "":
				why := "it needs host " + ref + ", which is not connected"
				if err == nil {
					why = "it needs host " + h.name + ", which cannot take workers: " + h.skip
				}
				if at, ok := f.lost[sub.ID]; !ok {
					f.lost[sub.ID] = time.Now()
				} else if time.Since(at) > swarmHostPatience {
					p.mu.Unlock()
					s.sessions.FailSwarmTask(sub, why)
					p.mu.Lock()
				}
				continue
			case !must && !h.room(r.maxLoad):
				continue
			}
			delete(f.lost, sub.ID)
			h.placed++
			host = h
		} else if host = placeWithRoom(r.hosts, r.maxLoad); host == nil && must {
			host = placeWorker(r.hosts)
		}
		if host == nil {
			continue // a later task may name a host with room
		}
		host.given++
		p.placed(host.id, sub.ChildSessionID)
		starts = append(starts, start{sub, host})
	}
	p.mu.Unlock()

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
				s.sessions.DropSwarmTask(st.sub.ID)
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
}

// placed notes that a host got a worker. The caller holds p.mu.
func (p *swarmScheduler) placed(hostID, child string) {
	if p.recent[hostID] == nil {
		p.recent[hostID] = map[string]time.Time{}
	}
	p.recent[hostID][child] = time.Now()
}

// ended stops counting a worker that is done, so short tasks do not fill a host with workers that have left.
func (p *swarmScheduler) ended(child string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, on := range p.recent {
		delete(on, child)
	}
}

// warming counts the workers placed on a host too recently to show in its load. The caller holds p.mu.
func (p *swarmScheduler) warming(hostID string) int {
	maps.DeleteFunc(p.recent[hostID], func(_ string, at time.Time) bool { return time.Since(at) >= p.warmUp })
	return len(p.recent[hostID])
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
	r.loads = make([]string, len(r.hosts))
	for i, h := range r.hosts {
		if h.skip == "" {
			r.loads[i] = fmt.Sprintf("%.0f%% of %d cores", h.load()*100, h.status.Cores)
		}
	}
	return r, nil
}

// canvasHost offers this computer only, since the canvas is here. A painter waits for its model and its pointer most of the time, so it counts as a quarter of a core.
func (r *swarmRound) canvasHost(ctx context.Context) {
	h := &swarmHost{name: "local", memory: swarmPainterMemory, cost: .25}
	if r.s.deps.MachineStatus != nil {
		h.status = r.s.deps.MachineStatus(ctx)
	}
	for _, a := range r.s.sessions.List("", false) {
		if lead := a.Labels[protocol.LabelCanvas]; lead != "" && lead != a.ID && protocol.SessionWorking(a) {
			h.painters++
		}
	}
	r.hosts = []*swarmHost{h}
}

func (r *swarmRound) hostResults() []swarmHostResult {
	var out []swarmHostResult
	for i, h := range r.hosts {
		out = append(out, swarmHostResult{Host: h.name, Load: r.loads[i], Workers: h.given, Skipped: h.skip})
	}
	return out
}

// findHosts lists this host and every connected one with its live load, noting why a host cannot take workers.
func (r *swarmRound) findHosts(ctx context.Context) error {
	local := &swarmHost{name: "local", projectID: r.ws.ProjectID}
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
			host.skip = "not connected"
		case r.sw.RemoteURL == "":
			host.skip = "your repository has no origin remote to share with it"
		case !r.sw.Pushed:
			host.skip = "your current commit is not pushed to origin"
		default:
			wg.Go(func() { host.skip = r.askHost(ctx, h, host) })
		}
	}
	wg.Wait()
	return nil
}

// askHost reads a host's load and its project of the repository, and returns why it cannot take workers.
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
	var pre protocol.SessionImportPreflightResponse
	if err := h.Call(ctx, host.id, protocol.MsgSessionImportPreflightReq, protocol.SessionImportPreflightRequest{RemoteURL: r.sw.RemoteURL, Provider: r.sw.Config.Provider}, &pre); err != nil {
		return err.Error()
	}
	if pre.ProjectID == "" {
		return "it has no project of this repository"
	}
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
		if strings.EqualFold(h.name, ref) || (h.id != "" && h.id == ref) || (h.id == "" && r.s.remote.isLocal(ref)) {
			return h, nil
		}
	}
	return nil, fmt.Errorf("connected host %q not found; call list_hosts to see the connected hosts", ref)
}

// replace takes a host that failed out of the swarm and places its worker again; nil when no other host has room now.
func (r *swarmRound) replace(child string, h *swarmHost, err error) *swarmHost {
	r.p.mu.Lock()
	defer r.p.mu.Unlock()
	h.placed--
	h.given--
	h.skip = err.Error()
	r.f.failed[h.id] = h.skip
	delete(r.p.recent[h.id], child)
	next := placeWithRoom(r.hosts, r.maxLoad)
	if next != nil {
		next.given++
		r.p.placed(next.id, child)
	}
	return next
}

// start gives a queued task its worktree and worker on host, or on another one when that fails there. The result is empty when the task stays in the queue or was canceled.
func (r *swarmRound) start(ctx context.Context, sub store.FinishSubscription, host *swarmHost) swarmWorkerResult {
	t := *sub.Queued
	out := swarmWorkerResult{Title: t.Title, Host: host.name}
	for !r.sw.Canvas {
		w, err := r.makeWorkspace(ctx, t, host)
		if err == nil {
			out = w
			break
		}
		if ctx.Err() == nil && t.Host == "" {
			if next := r.replace(sub.ChildSessionID, host, err); next != nil {
				host = next
				continue
			}
			if r.anyHost() {
				return swarmWorkerResult{}
			}
		}
		out.Error = "its worktree could not be created: " + err.Error()
		return out
	}
	if r.sw.Canvas {
		out.WorkspaceID = r.caller.WorkspaceID
	}
	out.SessionID = sub.ChildSessionID
	w := session.SwarmWorker{Branch: out.Branch}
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
	return out
}

func (r *swarmRound) anyHost() bool {
	r.p.mu.Lock()
	defer r.p.mu.Unlock()
	for _, h := range r.hosts {
		if h.skip == "" {
			return true
		}
	}
	return false
}

// makeWorkspace creates a task's worktree on host.
func (r *swarmRound) makeWorkspace(ctx context.Context, t store.SwarmTask, host *swarmHost) (swarmWorkerResult, error) {
	out := swarmWorkerResult{Title: t.Title, Host: host.name, ServerID: host.id}
	req := protocol.CreateWorkspaceRequest{
		ProjectID:      host.projectID,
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
		cfg.Labels[protocol.LabelCanvas] = r.caller.ID
		cfg.SystemPrompt = painterPrompt
	}
	req := protocol.CreateSessionRequest{SessionID: w.SessionID, WorkspaceID: w.WorkspaceID, Config: cfg, Prompt: t.Prompt, Budget: r.sw.Budget}
	if w.ServerID == "" {
		req.CallerSessionID = r.caller.ID
		_, err := r.s.sessions.Create(req)
		return err
	}
	return r.s.remote.get().Call(ctx, w.ServerID, protocol.MsgCreateSessionReq, req, nil)
}

// dropWorkspace archives the workspace of a worker that never started, with its untouched worktree.
func (r *swarmRound) dropWorkspace(ctx context.Context, w swarmWorkerResult) {
	if r.sw.Canvas {
		return
	}
	if w.ServerID == "" {
		_, _ = r.s.deps.Ops.ArchiveWorkspace(ctx, w.WorkspaceID, true)
		return
	}
	_ = r.s.remote.get().Call(ctx, w.ServerID, protocol.MsgArchiveWorkspaceReq, map[string]any{"workspaceId": w.WorkspaceID, "removeWorktree": true}, nil)
}
