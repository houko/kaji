//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/placement"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	// placementWait is how long new work waits for a host with room.
	placementWait = 30 * time.Second
	// placementBusyWait takes its place while a host that can do the work only has a busy CPU, which passes by itself.
	placementBusyWait = 5 * time.Minute
	// placementCloudWait takes its place while a cloud node is on its way, which takes minutes to start.
	placementCloudWait = 30 * time.Minute
	// placementGrowAfter is how long work waits for the existing hosts before it asks for a cloud node.
	placementGrowAfter = 10 * time.Second
)

const (
	// placementRetry is how often it looks again meanwhile.
	placementRetry = 2 * time.Second
	// reserveTimeout bounds a host's answer to a reservation, which may fetch the base branch.
	reserveTimeout = 45 * time.Second
	// forwardTimeout bounds the creation on another host, whose worktree may be a large checkout.
	forwardTimeout = 10 * time.Minute
)

// startPlacement begins to follow the load of this host and of the connected ones.
func (d *Daemon) startPlacement() {
	ctx, cancel := context.WithCancel(context.Background())
	d.conn.placer, d.conn.stopPlacer = placement.NewPlacer(placementSource{d}), cancel
	go d.conn.placer.Run(ctx)
}

type placementSource struct{ d *Daemon }

func (s placementSource) Hosts() []placement.Host {
	name, _ := os.Hostname()
	self := s.d.cfgMgr.ServerID()
	out := []placement.Host{{ServerID: self, Name: name, Online: true}}
	hosts, err := s.d.listHosts()
	if err != nil {
		return out
	}
	seen, online := map[string]bool{self: true}, map[string]bool{}
	for _, h := range hosts {
		online[h.ServerID] = online[h.ServerID] || !h.Disabled && h.Status == "online"
	}
	for _, h := range hosts {
		// The same daemon may be saved under several addresses; the one that is connected counts.
		if !s.d.cloud.Placeable(h.ID) || h.Disabled || h.ServerID != "" && (seen[h.ServerID] || online[h.ServerID] && h.Status != "online") {
			continue
		}
		seen[h.ServerID] = true
		out = append(out, placement.Host{ID: h.ID, ServerID: h.ServerID, Name: cmp.Or(h.Name, h.ID), Online: h.Status == "online"})
	}
	return out
}

func (s placementSource) Load(ctx context.Context, id string) (load protocol.HostLoad, err error) {
	if id == "" {
		return s.d.hostLoad(ctx), nil
	}
	return load, s.d.conn.links.Call(ctx, id, protocol.MsgHostLoadReq, nil, &load)
}

func (d *Daemon) hostLoad(ctx context.Context) protocol.HostLoad {
	return d.gauge.Load(d.loadReading(ctx), d.cfgMgr.Config().Placement)
}

func (d *Daemon) loadReading(ctx context.Context) placement.Reading {
	var m protocol.MachineStatus
	if d.opts.MachineLoad != nil {
		m = d.opts.MachineLoad()
	} else {
		m = d.resources.Load(ctx)
	}
	r := placement.Reading{Cores: m.Cores, CPUPercent: m.CPUBusyPercent, Load1: m.Load1, Draining: d.restartHeld()}
	// The load average only stands in for an unknown CPU reading: it stays high for minutes after a burst, and on Linux it counts processes that wait for a disk, so it would close an idle host.
	if r.CPUPercent == nil && m.Load1 != nil && m.Cores > 0 {
		perCore := 100 * *m.Load1 / float64(m.Cores)
		r.CPUPercent = &perCore
	}
	if m.MemoryTotal != nil && m.MemoryAvailable != nil && *m.MemoryTotal > 0 {
		used := 100 * (1 - float64(*m.MemoryAvailable)/float64(*m.MemoryTotal))
		r.MemoryTotal, r.MemoryPercent = *m.MemoryTotal, &used
	}
	if disk, ok := m.LowestDiskFree(); ok {
		r.DiskFree = &disk.Free
	}
	for _, a := range d.sessions.List("", false) {
		if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
			r.Running++
		}
		r.Queued += len(a.QueuedMessages)
	}
	if d.schedules != nil {
		r.Queued += len(d.schedules.Runtime().Waiting)
	}
	if d.agentWorkers != nil {
		r.Workers = d.agentWorkers.Count()
	}
	_, err := exec.LookPath("git")
	r.NoGit, r.NoAgents = err != nil, !d.anyAgentReady(ctx)
	return r
}

// anyAgentReady reports whether a session could start with some provider. One that is still being looked at counts, so that a daemon that just started does not turn work away.
func (d *Daemon) anyAgentReady(ctx context.Context) bool {
	return slices.ContainsFunc(d.providers.Snapshots(ctx), func(p protocol.ProviderSnapshotEntry) bool {
		return p.Enabled && (p.Status == protocol.ProviderStatusReady || p.Status == protocol.ProviderStatusLoading)
	})
}

// placementFromClient reads the placement config out of a daemon config that a client sent. A client that predates it, or its labels, taints and session estimates, leaves those out, which must not change them, while a cap the client leaves out is at its default.
func placementFromClient(data json.RawMessage, current protocol.PlacementConfig) (protocol.PlacementConfig, error) {
	var sent struct {
		Placement json.RawMessage `json:"placement"`
	}
	if err := json.Unmarshal(data, &sent); err != nil || len(sent.Placement) == 0 {
		return current, err
	}
	// The current config shares its memory with everyone who reads it, so nothing is decoded into it.
	next := protocol.PlacementConfig{Labels: maps.Clone(current.Labels), Taints: slices.Clone(current.Taints), SessionCores: current.SessionCores, SessionMemoryGB: current.SessionMemoryGB, SessionDiskGB: current.SessionDiskGB}
	var lists struct {
		Labels json.RawMessage `json:"labels"`
		Taints json.RawMessage `json:"taints"`
	}
	if err := json.Unmarshal(sent.Placement, &lists); err != nil {
		return current, err
	}
	if lists.Labels != nil {
		next.Labels = nil
	}
	if lists.Taints != nil {
		next.Taints = nil
	}
	return next, json.Unmarshal(sent.Placement, &next)
}

// handlePlacementRPC serves host.load.* and placement.*.
func (d *Daemon) handlePlacementRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgHostLoadReq:
		d.sendSessionReply(client, protocol.MsgHostLoadResp, sm.RequestID, d.hostLoad(ctx), nil)
	case protocol.MsgPlacementStatusReq:
		d.sendSessionReply(client, protocol.MsgPlacementStatusResp, sm.RequestID, d.placementStatus(ctx), nil)
	case protocol.MsgHostReserveReq:
		var req protocol.HostReserveRequest
		var res protocol.HostReserveResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil && req.RemoteURL == "" {
			err = errors.New("remoteUrl is required")
		}
		if err == nil {
			err = req.HostRules.Validate()
		}
		if err == nil {
			res, err = d.reserve(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgHostReserveResp, sm.RequestID, res, err)
	default:
		return false
	}
	return true
}

// reserve keeps room for a workspace on this host, unless the host cannot do the work or has reached a cap. Without a RemoteURL the project is known to be here.
func (d *Daemon) reserve(ctx context.Context, req protocol.HostReserveRequest) (res protocol.HostReserveResponse, err error) {
	refuse := func(reason string) (protocol.HostReserveResponse, error) {
		return protocol.HostReserveResponse{Reason: reason, Load: d.hostLoad(ctx)}, nil
	}
	// A host that may not take the work, or is full, answers before it looks at repositories. The asking daemon knows the labels and taints from its last reading only.
	load := d.hostLoad(ctx)
	if reason, _ := req.HostRules.Mismatch(load.Caps.Labels, load.Caps.Taints); reason != "" {
		return protocol.HostReserveResponse{Reason: reason, Load: load}, nil
	}
	if !load.Accepting {
		return protocol.HostReserveResponse{Reason: load.Reason, Load: load}, nil
	}
	if req.Provider != "" {
		p, ok := d.providers.Get(req.Provider)
		if !ok {
			return refuse(protocol.PlacementNoProvider)
		}
		if snap := p.Snapshot(ctx); !snap.Enabled || snap.Status != protocol.ProviderStatusReady {
			return refuse(protocol.PlacementNoProvider)
		}
	}
	if req.RemoteURL != "" {
		proj, err := d.findMoveProject(ctx, req.RemoteURL)
		if err != nil {
			return res, err
		}
		if proj == nil {
			return refuse(protocol.PlacementNoProject)
		}
		if req.BaseCommit == "" || d.git.WorktreeStartCommit(ctx, proj.Path, req.BaseBranch) != req.BaseCommit {
			return refuse(protocol.PlacementOtherBase)
		}
		res.ProjectID = proj.ID
	}
	res.ID, res.Load = d.gauge.Reserve(d.loadReading(ctx), d.cfgMgr.Config().Placement)
	res.Reason = res.Load.Reason
	if res.ID != "" {
		res.Reason = ""
	}
	return res, nil
}

// createWorkspaceHere creates a workspace on this host and uses up its reservation.
func (d *Daemon) createWorkspaceHere(ctx context.Context, client *wsClient, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	if req.Reservation != "" {
		defer d.gauge.Release(req.Reservation)
	}
	if strings.TrimSpace(req.IdempotencyKey) != "" {
		return d.createWorkspaceKeyed(ctx, client, req)
	}
	return d.createWorkspace(ctx, req)
}

// createWorkspaceTask is createWorkspaceHere with a record of the task that req is labeled with, also when no session comes of it.
func (d *Daemon) createWorkspaceTask(ctx context.Context, client *wsClient, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	id := d.tasks.dispatch(req)
	resp, err := d.createWorkspaceHere(ctx, client, req)
	d.tasks.settle(id, resp, err)
	return resp, err
}

// placeWorkspace creates a workspace on the least loaded host that can do the work. The response, the log and placement.get_status say why it was that one.
func (d *Daemon) placeWorkspace(ctx context.Context, client *wsClient, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	key, err := protocol.NormalizeIdempotencyKey(req.IdempotencyKey)
	if err != nil {
		return protocol.CreateWorkspaceResponse{}, err
	}
	rules := req.Placement.HostRules
	if err := rules.Validate(); err != nil {
		return protocol.CreateWorkspaceResponse{}, err
	}
	// A client that may not manage this daemon may not use its links either. The tools of this daemon have no client.
	links := client == nil || client.permissions().has(protocol.PermDaemonManage)
	if key == "" {
		return d.placeKeyed(ctx, client, req, "", links)
	}
	// Two requests with one key must not choose two hosts.
	type placed struct {
		resp  protocol.CreateWorkspaceResponse
		rules protocol.HostRules
	}
	place := func() (any, error, bool) {
		return d.placing.Do(key, func() (any, error) {
			resp, err := d.placeKeyed(ctx, client, req, key, links)
			return placed{resp, rules}, err
		})
	}
	v, err, _ := place()
	// The first request ends with its connection, but this one, sent again over a new connection, goes on.
	for errors.Is(err, context.Canceled) && ctx.Err() == nil && !d.stopping() {
		v, err, _ = place()
	}
	p := v.(placed)
	if !sameRules(p.rules, rules) {
		return protocol.CreateWorkspaceResponse{}, creationKeyConflictError{protocol.CreationKindWorkspace}
	}
	return p.resp, err
}

func sameRules(a, b protocol.HostRules) bool {
	return maps.Equal(a.NodeSelector, b.NodeSelector) && slices.Equal(a.Tolerations, b.Tolerations)
}

func (d *Daemon) placeKeyed(ctx context.Context, client *wsClient, req protocol.CreateWorkspaceRequest, key string, links bool) (resp protocol.CreateWorkspaceResponse, err error) {
	want := protocol.HostReserveRequest{Provider: req.Placement.Provider, HostRules: req.Placement.HostRules}
	if req.InitialSession != nil {
		want.Provider = cmp.Or(want.Provider, req.InitialSession.Provider)
	}
	req.Placement, req.Reservation = nil, ""
	var task string
	defer func() { d.tasks.settle(task, resp, err) }()
	if key != "" {
		r, ok, err := d.store.GetPlacementReceipt(key)
		if err != nil {
			return resp, err
		}
		if ok {
			// The same labels as the first time, as a creation under a key has to stay the same.
			labelTask(&req, r.TaskLabels)
			task = d.tasks.dispatch(req)
		}
		if ok && !sameRules(r.HostRules, want.HostRules) {
			return resp, creationKeyConflictError{protocol.CreationKindWorkspace}
		}
		if ok && r.HostID == "" {
			resp, err := d.createWorkspaceHere(ctx, client, req)
			resp.PlacedBecause = r.Why
			return resp, err
		}
		if ok && !links {
			return resp, errors.New("this work was placed on another host, which this client may not reach")
		}
		if ok {
			return d.forwardWorkspace(ctx, req, r, "")
		}
	}
	said := ""
	say := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		if msg == said {
			return
		}
		said = msg
		d.logger().Info("placing new work", "status", msg)
		if client != nil && req.Subscribe {
			d.sendClientEvent(client, protocol.MsgPlacementUpdate, protocol.PlacementUpdate{IdempotencyKey: key, Message: msg})
		}
	}
	var labels map[string]string
	if s := req.InitialSession; s != nil && s.Labels[protocol.LabelTaskID] == "" {
		labels = d.tasks.taskLabels(req)
		labelTask(&req, labels)
	}
	task = d.tasks.dispatch(req)
	work := d.hostEvents.place(req, want.Provider)
	defer func() { work.done(resp, err, ctx.Err() != nil) }()
	movable := links && d.describeMove(ctx, &req, &want)
	refused := map[string]string{}
	// noClone holds why a host could not clone the project.
	noClone := map[string]error{}
	dir := d.workspaceRequestDir(req)
	start := time.Now()
	asked := false
	// cloned is the host that cloned the project for this work. While it only has no room for the moment, no other host makes a clone too.
	cloned := ""
	hasClone := false
	var skipped []string
	waitKey := cmp.Or(key, uuid.NewString())
	for {
		for _, id := range skipped {
			delete(refused, id)
		}
		skipped = nil
		// What passes is asked again, so that the reason given is not one from the start of a long wait.
		maps.DeleteFunc(refused, func(_, r string) bool { return !lasting(r) })
		order := d.conn.placer.Order(ctx, want.HostRules)
		for _, c := range order {
			h := c.Host
			if h.ID != "" && !movable || lasting(refused[h.ID]) {
				continue
			}
			if h.ID != "" {
				began := time.Now()
				if err := d.cloud.Prepare(ctx, h.ID, want.RemoteURL, func(text string) { say("%s: %s", h.Name, text) }); err != nil {
					if ctx.Err() != nil {
						return resp, ctx.Err()
					}
					refused[h.ID], noClone[h.ID] = protocol.PlacementNoProject, err
					d.logger().Warn("cloud node could not be prepared for new work", "host", h.Name, "err", err)
					continue
				}
				start = start.Add(time.Since(began))
			}
			res, err := d.reserveOn(ctx, h, want)
			if err != nil {
				refused[h.ID] = protocol.PlacementNoAnswer
				d.logger().Warn("host did not answer a reservation", "host", h.Name, "err", err)
				continue
			}
			d.conn.placer.Note(h.ID, res.Load)
			if res.Reason == protocol.PlacementNoProject && !d.git.IsPushed(ctx, dir, want.BaseCommit) {
				// A clone would lack the commit too.
				res.Reason = protocol.PlacementOtherBase
			}
			if res.Reason == protocol.PlacementNoProject && hasClone && h.ID != cloned {
				refused[h.ID] = protocol.PlacementNoProject
				skipped = append(skipped, h.ID)
				continue
			}
			if res.Reason == protocol.PlacementNoProject {
				began := time.Now()
				say("%s is cloning the project", h.Name)
				if _, err := d.importProjectOn(ctx, h.ID, want.RemoteURL); err != nil {
					if ctx.Err() != nil {
						return resp, ctx.Err()
					}
					refused[h.ID], noClone[h.ID] = protocol.PlacementNoProject, err
					d.logger().Warn("host could not clone the project for new work", "host", h.Name, "err", err)
					continue
				}
				cloned, hasClone = h.ID, true
				// The wait is for hosts without room, so the time a clone took does not count.
				start = start.Add(time.Since(began))
				if res, err = d.reserveOn(ctx, h, want); err != nil {
					refused[h.ID] = protocol.PlacementNoAnswer
					d.logger().Warn("host did not answer a reservation", "host", h.Name, "err", err)
					continue
				}
				d.conn.placer.Note(h.ID, res.Load)
			}
			if res.ID == "" {
				refused[h.ID] = res.Reason
				continue
			}
			receipt := store.PlacementReceipt{HostID: h.ID, HostName: h.Name, ProjectID: res.ProjectID, BaseBranch: want.BaseBranch, Why: "the work can only run on this host", TaskLabels: labels, HostRules: want.HostRules}
			if movable {
				st := d.conn.placer.StatusFor(want.HostRules)
				receipt.Why = whyPlaced(c, order, st, passedOver(st, refused, noClone, want.HostRules), want.HostRules)
			}
			if key != "" {
				if err := d.store.SavePlacementReceipt(key, receipt); err != nil {
					return resp, err
				}
			}
			say("Starting on %s", h.Name)
			work.chosen(h.Name, receipt.Why)
			d.conn.lastPlaced.Store(&protocol.PlacementDecision{At: time.Now().UTC(), Host: h.Name, Why: receipt.Why})
			d.logger().Info("placed new work", "host", h.Name, "why", receipt.Why)
			if h.ID == "" {
				req.Reservation = res.ID
				resp, err := d.createWorkspaceHere(ctx, client, req)
				resp.PlacedBecause = receipt.Why
				return resp, err
			}
			return d.forwardWorkspace(ctx, req, receipt, res.ID)
		}
		st := d.conn.placer.StatusFor(want.HostRules)
		waits, barred, busy := false, false, false
		for _, h := range st.Hosts {
			if h.ID == "" || movable {
				r := hostReason(h, refused)
				barred = barred || r == protocol.PlacementLabels || r == protocol.PlacementTaint
				waits = waits || !lasting(r) && r != protocol.PlacementOff && r != protocol.PlacementOutdated
				busy = busy || r == protocol.PlacementCPU
				if h.ID == cloned && (lasting(r) || r == protocol.PlacementOff || r == protocol.PlacementOffline || r == protocol.PlacementNoAnswer) {
					hasClone = false
				}
			}
		}
		// Labels and taints may have been changed since the last reading, so the hosts are asked again before the work is given up at once.
		if !waits && barred && !asked {
			asked = true
			maps.DeleteFunc(refused, func(_, r string) bool { return r == protocol.PlacementLabels || r == protocol.PlacementTaint })
			d.conn.placer.Refresh(ctx)
			continue
		}
		limit := placementWait
		if busy {
			limit = max(limit, placementBusyWait)
		}
		coming, noNode := false, ""
		if movable && (!waits || time.Since(start) > placementGrowAfter) {
			coming, noNode = d.growCloud(waitKey, want, st, refused)
		}
		if coming {
			limit = max(limit, placementCloudWait)
		}
		if !coming && !waits || time.Since(start) > limit {
			err := noHostError(st, refused, noClone, movable, want.HostRules)
			if noNode != "" {
				err = fmt.Errorf("%w; no cloud node was created either: %s", err, noNode)
			}
			return resp, err
		}
		if coming {
			node := cmp.Or(d.cloud.Coming(), "asking for its price")
			say("Queued until a new cloud node is ready (%s)", node)
			work.queued([]string{"a new cloud node is on its way (" + node + ")"})
		} else {
			reasons := hostReasons(st, refused, noClone, movable, want.HostRules)
			say("Queued for up to %s, until a host has room (%s)", limit, strings.Join(reasons, "; "))
			work.queued(reasons)
		}
		select {
		case <-ctx.Done():
			return resp, ctx.Err()
		case <-time.After(placementRetry):
		}
	}
}

// growCloud asks the pool for a node, if a new one could take the work.
func (d *Daemon) growCloud(key string, want protocol.HostReserveRequest, st protocol.PlacementStatus, refused map[string]string) (coming bool, why string) {
	if reason, _ := want.HostRules.Mismatch(map[string]string{protocol.HostLabelOS: "linux", protocol.HostLabelArch: "amd64"}, nil); reason != "" {
		return false, ""
	}
	for _, h := range st.Hosts {
		if r := hostReason(h, refused); d.cloud.OwnsHost(h.ID) && lasting(r) {
			return false, h.Name + " could not take it, and another node would be the same"
		}
	}
	return d.cloud.Grow(cloud.Want{Key: key, Repo: want.RemoteURL, Provider: want.Provider})
}

// describeMove fills in what another host needs to start the same work, and reports whether another host can: the work has to begin in a new worktree of a project with an origin and to need nothing else from this host.
func (d *Daemon) describeMove(ctx context.Context, req *protocol.CreateWorkspaceRequest, want *protocol.HostReserveRequest) bool {
	if !req.CreateWorktree || req.RefName != "" || req.CheckoutSource != nil || req.PRNumber > 0 || req.ParentWorkspaceID != "" || req.WorktreeAction != "" && req.WorktreeAction != protocol.WorktreeActionBranchOff {
		return false
	}
	// Profiles, environment references and uploaded files are this host's.
	if a := req.InitialSession; a != nil && (a.ProfileID != "" || len(a.Env) > 0) {
		return false
	}
	for _, a := range req.InitialAttachments {
		if a.Path != "" {
			return false
		}
	}
	dir := d.workspaceRequestDir(*req)
	remote := d.git.RemoteURL(ctx, dir)
	if remote == "" || req.BranchName != "" && d.git.LocalBranchExists(ctx, dir, req.BranchName) {
		return false
	}
	want.RemoteURL = remote
	want.BaseBranch = cmp.Or(req.BaseBranch, d.git.DefaultBranch(ctx, dir))
	want.BaseCommit = d.git.WorktreeStartCommit(ctx, dir, want.BaseBranch)
	return want.BaseCommit != ""
}

func (d *Daemon) reserveOn(ctx context.Context, h placement.Host, want protocol.HostReserveRequest) (res protocol.HostReserveResponse, err error) {
	ctx, cancel := context.WithTimeout(ctx, reserveTimeout)
	defer cancel()
	if h.ID == "" {
		return d.reserve(ctx, protocol.HostReserveRequest{Provider: want.Provider, HostRules: want.HostRules})
	}
	return res, d.conn.links.Call(ctx, h.ID, protocol.MsgHostReserveReq, want, &res)
}

// forwardWorkspace creates the workspace on a connected host.
func (d *Daemon) forwardWorkspace(ctx context.Context, req protocol.CreateWorkspaceRequest, r store.PlacementReceipt, reservation string) (resp protocol.CreateWorkspaceResponse, err error) {
	if req.IdempotencyKey == "" {
		req.IdempotencyKey = "placed-" + uuid.NewString()
	}
	req.ProjectID, req.Cwd, req.BaseBranch, req.Reservation = r.ProjectID, "", r.BaseBranch, reservation
	req.Subscribe, req.CallerSessionID, req.Issue = false, "", nil
	ctx, cancel := context.WithTimeout(ctx, forwardTimeout)
	defer cancel()
	if err := d.callAcrossRelink(ctx, r.HostID, protocol.MsgCreateWorkspaceReq, req, &resp); err != nil {
		return resp, fmt.Errorf("the work was sent to %s: %w", cmp.Or(r.HostName, r.HostID), err)
	}
	h, _ := d.conn.links.Resolve(r.HostID)
	resp.PlacedBecause = r.Why
	resp.Host = &protocol.PlacedHost{ID: r.HostID, ServerID: h.ServerID, Name: cmp.Or(h.Name, r.HostName)}
	return resp, nil
}

// lasting reports whether a refusal is about the work itself, which waiting does not change.
func lasting(reason string) bool {
	switch reason {
	case protocol.PlacementNoProject, protocol.PlacementNoProvider, protocol.PlacementNoAgents, protocol.PlacementNoGit, protocol.PlacementOtherBase, protocol.PlacementLabels, protocol.PlacementTaint:
		return true
	}
	return false
}

// hostReason is why a host did not get the work. What the host itself answered counts more than its last reading, unless that says that the host may never take the work.
func hostReason(h protocol.PlacementHost, refused map[string]string) string {
	if lasting(h.Reason) {
		return h.Reason
	}
	return cmp.Or(refused[h.ID], h.Reason)
}

// hostReasons says of each host why it does not get the work.
func hostReasons(st protocol.PlacementStatus, refused map[string]string, noClone map[string]error, movable bool, rules protocol.HostRules) []string {
	var why []string
	for _, h := range st.Hosts {
		words := "the work can only run on this host"
		if h.ID == "" || movable {
			reason := hostReason(h, refused)
			words = placementReason(reason, h.Load, rules)
			if err := noClone[h.ID]; err != nil && reason == protocol.PlacementNoProject {
				words = "could not clone the project: " + err.Error()
			}
		}
		why = append(why, h.Name+": "+words)
	}
	return why
}

func noHostError(st protocol.PlacementStatus, refused map[string]string, noClone map[string]error, movable bool, rules protocol.HostRules) error {
	why := hostReasons(st, refused, noClone, movable, rules)
	if !slices.ContainsFunc(st.Hosts, func(h protocol.PlacementHost) bool {
		r := hostReason(h, refused)
		return (h.ID == "" || movable) && r != protocol.PlacementLabels && r != protocol.PlacementTaint
	}) {
		return fmt.Errorf("no host matches the labels and taints of new work (%s); change the node selector, the tolerations or the host's labels and taints, or choose a host yourself to start it anyway", strings.Join(why, "; "))
	}
	return fmt.Errorf("no host has room for new work (%s); choose a host yourself to start it anyway", strings.Join(why, "; "))
}

func placementReason(reason string, load *protocol.HostLoad, rules protocol.HostRules) string {
	return protocol.PlacementReasonText(reason, load, rules)
}
