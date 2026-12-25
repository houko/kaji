//go:build !js

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	maxSwarmWorkers = 16
	// swarmHostTimeout bounds asking one host whether it can take workers.
	swarmHostTimeout = 15 * time.Second
	// swarmStartTimeout bounds starting all workers, which on a large repository is mostly checking out files.
	swarmStartTimeout = 15 * time.Minute
)

type swarmTask struct {
	Title  string `json:"title" jsonschema:"Short name of the part, shown as the worker's title and used in its branch name"`
	Prompt string `json:"prompt" jsonschema:"Complete, self-contained assignment: the worker knows nothing of your conversation. Say which files or area are its own"`
	Host   string `json:"host,omitempty" jsonschema:"Only when this part needs a certain host: its serverId or name from list_hosts, or local. Omitted: the least loaded host takes it"`
}

type swarmInput struct {
	Tasks            []swarmTask  `json:"tasks" jsonschema:"The parts of the work, one worker each (2 to 16); they must not depend on each other"`
	Provider         string       `json:"provider,omitempty" jsonschema:"Provider ID or provider/model of the workers; omitted: your own provider and model, or the ones the user chose for subagents"`
	Model            string       `json:"model,omitempty" jsonschema:"Optional model ID"`
	ModeID           string       `json:"modeId,omitempty" jsonschema:"Session mode of the workers, at most your own; omitted: your own"`
	ThinkingOptionID string       `json:"thinkingOptionId,omitempty" jsonschema:"Thinking option ID from list_models"`
	Budget           *budgetInput `json:"budget,omitempty" jsonschema:"What each worker may spend (turns, tokens, costUsd). Omitted: the daemon's default child budget"`
}

type swarmWorkerResult struct {
	Title       string `json:"title"`
	AgentID     string `json:"agentId,omitempty"`
	ServerID    string `json:"serverId,omitempty"`
	Host        string `json:"host,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Branch      string `json:"branch,omitempty"`
	Error       string `json:"error,omitempty"`
}

type swarmHostResult struct {
	Host string `json:"host"`
	// Load is the share of its cores in use before the swarm.
	Load    string `json:"load,omitempty"`
	Workers int    `json:"workers"`
	Skipped string `json:"skipped,omitempty"`
}

type swarmResult struct {
	BaseCommit string              `json:"baseCommit"`
	Workers    []swarmWorkerResult `json:"workers"`
	Hosts      []swarmHostResult   `json:"hosts"`
	Warning    string              `json:"warning,omitempty"`
	Guidance   string              `json:"guidance"`
}

// swarmRun is one call of the swarm tool.
type swarmRun struct {
	s      *Server
	caller protocol.AgentSnapshot
	ws     protocol.Workspace
	base   git.SwarmBase
	cfg    protocol.AgentConfig
	budget *protocol.ChildBudget

	mu    sync.Mutex // guards the hosts while workers are placed again
	hosts []*swarmHost
}

func (s *Server) registerSwarmTool(c *catalog) {
	snap, ok := s.callerSnapshot(c)
	if !ok || s.deps.Ops == nil || snap.Labels[agent.LabelSwarm] != "" {
		return
	}
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "swarm",
		Description: "Split work among several workers that run in parallel, each in its own git worktree and branch off your current commit. Kaji places every worker on the least loaded computer among this one and the connected hosts that have the repository. When all are done you get one message with every worker's last response and branch; branches of workers on other hosts are fetched into your repository. Commit first: workers do not see uncommitted changes. End your turn after calling it, then merge the branches when the message arrives.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in swarmInput) (*sdkmcp.CallToolResult, any, error) {
		// A client that stops waiting must not leave half a swarm behind; the results reach the caller by message anyway.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), swarmStartTimeout)
		defer cancel()
		res, err := s.startSwarm(ctx, c, in)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})
}

func (s *Server) startSwarm(ctx context.Context, c *catalog, in swarmInput) (swarmResult, error) {
	if n := len(in.Tasks); n < 2 || n > maxSwarmWorkers {
		return swarmResult{}, fmt.Errorf("a swarm has 2 to %d tasks, not %d; use create_agent for a single one", maxSwarmWorkers, n)
	}
	for i, t := range in.Tasks {
		if strings.TrimSpace(t.Title) == "" || strings.TrimSpace(t.Prompt) == "" {
			return swarmResult{}, fmt.Errorf("task %d needs a title and a prompt", i+1)
		}
	}
	r := &swarmRun{s: s, budget: in.Budget.budget()}
	var ok bool
	if r.caller, ok = s.callerSnapshot(c); !ok {
		return swarmResult{}, errCallerOnly
	}
	if r.ws, ok = s.callerWorkspace(c); !ok || r.ws.ProjectID == "" {
		return swarmResult{}, errors.New("a swarm needs an agent that works in a project's workspace")
	}
	if r.budget != nil {
		if err := r.budget.Validate(); err != nil {
			return swarmResult{}, err
		}
	} else if def := s.config().ChildAgentDefaultBudget; !def.IsZero() {
		// Another host does not know that a worker is somebody's child, so the default is spelled out.
		r.budget = &def
	}
	var err error
	if r.base, err = s.git.SwarmBase(ctx, r.caller.Cwd); err != nil {
		return swarmResult{}, err
	}
	provider, model := splitProviderModel(in.Provider, in.Model)
	r.cfg, err = s.agents.ChildConfig(c.caller, protocol.AgentConfig{Provider: provider, Model: model, Mode: in.ModeID, ThinkingOption: in.ThinkingOptionID})
	if err != nil {
		return swarmResult{}, err
	}
	if err := r.findHosts(ctx); err != nil {
		return swarmResult{}, err
	}
	loads := make([]string, len(r.hosts))
	for i, h := range r.hosts {
		if h.skip == "" {
			loads[i] = fmt.Sprintf("%.0f%% of %d cores", h.load()*100, h.status.Cores)
		}
	}

	// Pinned tasks are placed first, so the balancer counts them.
	placed := make([]*swarmHost, len(in.Tasks))
	for i, t := range in.Tasks {
		if t.Host != "" {
			if placed[i], err = r.pinned(t.Host); err != nil {
				return swarmResult{}, fmt.Errorf("task %q: %w", t.Title, err)
			}
			placed[i].placed++
		}
	}
	for i := range in.Tasks {
		if placed[i] == nil {
			if placed[i] = placeWorker(r.hosts); placed[i] == nil {
				return swarmResult{}, fmt.Errorf("no host can take workers: %s", r.skipped())
			}
		}
	}

	out := make([]swarmWorkerResult, len(in.Tasks))
	each := func(fn func(i int)) {
		var wg sync.WaitGroup
		for i := range in.Tasks {
			if out[i].Error == "" {
				wg.Go(func() { fn(i) })
			}
		}
		wg.Wait()
	}
	each(func(i int) { out[i] = r.makeWorkspace(ctx, in.Tasks[i], placed[i]) })

	var workers []agent.SwarmWorker
	refs := make([]string, len(out))
	for i := range out {
		if out[i].Error != "" {
			continue
		}
		out[i].AgentID = "ag-" + uuid.NewString()[:8]
		w := agent.SwarmWorker{AgentID: out[i].AgentID, Branch: out[i].Branch}
		if out[i].ServerID != "" {
			w.Remote = &store.RemoteChild{ServerID: out[i].ServerID, HostName: out[i].Host, AgentID: w.AgentID, WorkspaceID: out[i].WorkspaceID, Title: out[i].Title, RepoDir: r.caller.Cwd, BaseSHA: r.base.HeadSHA}
		}
		refs[i] = w.Ref()
		workers = append(workers, w)
	}
	// Everyone is expected before anyone starts, so a worker that is done at once still waits for the others.
	if err := s.agents.OpenSwarm(c.caller, workers); err != nil {
		each(func(i int) { r.dropWorkspace(ctx, out[i]) })
		return swarmResult{}, err
	}
	each(func(i int) {
		if err := r.startWorker(ctx, in.Tasks[i], out[i], len(workers)); err != nil {
			s.agents.UnsubscribeFinish(c.caller, refs[i])
			r.dropWorkspace(ctx, out[i])
			out[i] = swarmWorkerResult{Title: out[i].Title, Host: out[i].Host, Error: err.Error()}
		}
	})
	s.agents.FollowSwarm(c.caller)

	res := swarmResult{BaseCommit: r.base.HeadSHA, Workers: out, Guidance: "End your turn now; one message arrives when all workers are done. Do not poll. You hear at once when a worker errors or needs permission."}
	started := 0
	for _, w := range out {
		if w.Error == "" {
			started++
		}
	}
	if started == 0 {
		return swarmResult{}, fmt.Errorf("no worker could be started: %s", out[0].Error)
	}
	if started < len(out) {
		res.Guidance = "Some workers could not be started (see error); do their part yourself or call create_agent. " + res.Guidance
	}
	if r.base.Dirty {
		res.Warning = "Your checkout has uncommitted changes, which the workers do not see: they started from baseCommit."
	}
	for i, h := range r.hosts {
		res.Hosts = append(res.Hosts, swarmHostResult{Host: h.name, Load: loads[i], Workers: h.placed, Skipped: h.skip})
	}
	return res, nil
}

// findHosts lists this host and every connected one with its live load, noting why a host cannot take workers.
func (r *swarmRun) findHosts(ctx context.Context) error {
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
		case r.base.RemoteURL == "":
			host.skip = "your repository has no origin remote to share with it"
		case !r.base.Pushed:
			host.skip = "your current commit is not pushed to origin"
		default:
			wg.Go(func() { host.skip = r.askHost(ctx, h, host) })
		}
	}
	wg.Wait()
	return nil
}

// askHost reads a host's load and its project of the repository, and returns why it cannot take workers.
func (r *swarmRun) askHost(ctx context.Context, h RemoteHosts, host *swarmHost) string {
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
	var pre protocol.AgentImportPreflightResponse
	if err := h.Call(ctx, host.id, protocol.MsgAgentImportPreflightReq, protocol.AgentImportPreflightRequest{RemoteURL: r.base.RemoteURL, Provider: r.cfg.Provider}, &pre); err != nil {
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
		if p.Provider == r.cfg.Provider && p.Enabled && p.Status == protocol.ProviderStatusReady {
			return ""
		}
	}
	return r.cfg.Provider + " is not ready there"
}

// pinned finds the host a task names.
func (r *swarmRun) pinned(ref string) (*swarmHost, error) {
	ref = strings.TrimSpace(ref)
	for _, h := range r.hosts {
		if strings.EqualFold(h.name, ref) || (h.id != "" && h.id == ref) || (h.id == "" && r.s.remote.isLocal(ref)) {
			if h.skip != "" {
				return nil, fmt.Errorf("host %s cannot take workers: %s", h.name, h.skip)
			}
			return h, nil
		}
	}
	return nil, fmt.Errorf("connected host %q not found; call list_hosts to see the connected hosts", ref)
}

func (r *swarmRun) skipped() string {
	var why []string
	for _, h := range r.hosts {
		why = append(why, h.name+": "+h.skip)
	}
	return strings.Join(why, "; ")
}

// replace takes a host that failed out of the swarm and places its worker again; nil when no host is left.
func (r *swarmRun) replace(h *swarmHost, err error) *swarmHost {
	r.mu.Lock()
	defer r.mu.Unlock()
	h.placed--
	h.skip = err.Error()
	return placeWorker(r.hosts)
}

// makeWorkspace creates a task's worktree on host, or on the next best one when that fails, unless the task names its host.
func (r *swarmRun) makeWorkspace(ctx context.Context, t swarmTask, host *swarmHost) swarmWorkerResult {
	for {
		out := swarmWorkerResult{Title: strings.TrimSpace(t.Title), Host: host.name, ServerID: host.id}
		req := protocol.CreateWorkspaceRequest{
			ProjectID:      host.projectID,
			Title:          out.Title,
			CreateWorktree: true,
			BranchName:     git.AutoBranchName(out.Title),
			BaseBranch:     r.base.HeadSHA,
		}
		var resp protocol.CreateWorkspaceResponse
		var err error
		if host.id == "" {
			req.CallerAgentID, req.CreatedBy = r.caller.ID, protocol.ProvenanceMCPAgent
			if !r.ws.Archived {
				req.ParentWorkspaceID = r.ws.ID
			}
			resp, err = r.s.deps.Ops.CreateWorkspace(ctx, req)
		} else {
			err = r.s.remote.get().Call(ctx, host.id, protocol.MsgCreateWorkspaceReq, req, &resp)
		}
		if err == nil {
			out.WorkspaceID, out.Branch = resp.Workspace.ID, resp.Workspace.Branch
			return out
		}
		if t.Host == "" && ctx.Err() == nil {
			if next := r.replace(host, err); next != nil {
				host = next
				continue
			}
		}
		out.Error = "its worktree could not be created: " + err.Error()
		return out
	}
}

// startWorker creates the agent of a worker in its workspace and gives it its task.
func (r *swarmRun) startWorker(ctx context.Context, t swarmTask, w swarmWorkerResult, n int) error {
	cfg := r.cfg
	cfg.Title = w.Title
	cfg.Labels = map[string]string{agent.LabelSwarm: r.caller.ID}
	cfg.SystemPrompt = fmt.Sprintf("You are one of %d agents that work on this repository in parallel, each on its own part. You have a git worktree of your own on branch %s. Do only your part. Commit all of your work on that branch: only commits reach the agent that started you. Do not push, merge or switch branches. End with a short report of what you changed, how you checked it and what is left.", n, w.Branch)
	req := protocol.CreateAgentRequest{AgentID: w.AgentID, WorkspaceID: w.WorkspaceID, Config: cfg, Prompt: t.Prompt, Budget: r.budget}
	if w.ServerID == "" {
		req.CallerAgentID = r.caller.ID
		_, err := r.s.agents.Create(req)
		return err
	}
	return r.s.remote.get().Call(ctx, w.ServerID, protocol.MsgCreateAgentReq, req, nil)
}

// dropWorkspace archives the workspace of a worker that never started, with its untouched worktree.
func (r *swarmRun) dropWorkspace(ctx context.Context, w swarmWorkerResult) {
	if w.ServerID == "" {
		_, _ = r.s.deps.Ops.ArchiveWorkspace(ctx, w.WorkspaceID, true)
		return
	}
	_ = r.s.remote.get().Call(ctx, w.ServerID, protocol.MsgArchiveWorkspaceReq, map[string]any{"workspaceId": w.WorkspaceID, "removeWorktree": true}, nil)
}
