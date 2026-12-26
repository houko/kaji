//go:build !js

package mcp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// swarmHostTimeout bounds asking one host whether it can take workers.
	swarmHostTimeout = 15 * time.Second
	// swarmStartTimeout bounds one round of starting workers, which on a large repository is mostly checking out files, or cloning it on a host that lacks it.
	swarmStartTimeout = 15 * time.Minute
)

type swarmTask struct {
	Title  string `json:"title" jsonschema:"Short name of the part, shown as the worker's title and used in its branch name"`
	Prompt string `json:"prompt" jsonschema:"Complete, self-contained assignment: the worker knows nothing of your conversation. Say which files or area are its own"`
	Host   string `json:"host,omitempty" jsonschema:"Only when this part needs a certain host: its serverId or name from list_hosts, or local. Omitted: the least loaded host takes it"`

	NodeSelector map[string]string `json:"nodeSelector,omitempty" jsonschema:"Only when this part needs a certain kind of host: labels the host must have, such as {\"os\": \"linux\", \"gpu\": \"yes\"}. Every host has os and arch"`
	Tolerations  []string          `json:"tolerations,omitempty" jsonschema:"Taints of hosts this part may go to all the same: key for any value, key=value for that one, * for all. Hosts with other taints take it only when it names them with host"`
	CPU          float64           `json:"cpu,omitempty" jsonschema:"Cores to set aside for this part when it needs more or less than one, such as 4 for a large build"`
	MemoryGB     float64           `json:"memoryGb,omitempty" jsonschema:"Memory to set aside for this part in GB when it needs more or less than one"`
	Priority     int               `json:"priority,omitempty" jsonschema:"-100 to 100, 0 when omitted. Parts with a higher priority start first"`
	Preempt      bool              `json:"preempt,omitempty" jsonschema:"Let this part pause a running worker of lower priority when no host has room. The paused worker goes on later where it stopped. Use it only when the part really cannot wait"`
}

type swarmInput struct {
	Tasks            []swarmTask  `json:"tasks" jsonschema:"The parts of the work, one worker each, as many as the work really has within the limit in the tool's description; they must not depend on each other. Put first what matters most: tasks start in this order as the computers have room"`
	MaxWorkers       int          `json:"maxWorkers,omitempty" jsonschema:"Fewer workers to run at once than the limit in the tool's description. Omit it to let Kaji add and remove workers with the load of the computers"`
	Provider         string       `json:"provider,omitempty" jsonschema:"Provider ID or provider/model of the workers; omitted: your own provider and model, or the ones the user chose for subagents"`
	Model            string       `json:"model,omitempty" jsonschema:"Optional model ID"`
	ModeID           string       `json:"modeId,omitempty" jsonschema:"Session mode of the workers, at most your own; omitted: your own"`
	ThinkingOptionID string       `json:"thinkingOptionId,omitempty" jsonschema:"Thinking option ID from list_models"`
	Canvas           *canvasInput `json:"canvas,omitempty" jsonschema:"Set it only to let the workers paint one picture together instead of changing code, or to choose the size of your shared canvas for that. Workers have their pointers on the canvas without it"`
	Retries          *int         `json:"retries,omitempty" jsonschema:"How often a worker that fails goes on by itself, in the same session after a growing pause, before you hear of the error: 0 to 5, 2 when omitted"`
	MaxCostUSD       float64      `json:"maxCostUsd,omitempty" jsonschema:"Less money for all workers together than the limit in the tool's description. The swarm ends when it is spent"`
	MaxMinutes       int          `json:"maxMinutes,omitempty" jsonschema:"Fewer minutes of work for the whole swarm than the limit in the tool's description. The swarm ends when they are over"`
	Budget           *budgetInput `json:"budget,omitempty" jsonschema:"What each worker may spend (turns, tokens, costUsd). Omitted: the daemon's default child budget"`
}

type swarmUpdateInput struct {
	Add         []swarmTask `json:"add,omitempty" jsonschema:"More parts of the work, each for a worker of its own"`
	MaxWorkers  *int        `json:"maxWorkers,omitempty" jsonschema:"New cap on the workers that run at once; 0 leaves it to the load of the computers, within the user's limit. Running workers go on"`
	CancelQueue bool        `json:"cancelQueue,omitempty" jsonschema:"Drop the tasks that have no worker yet; running workers go on, and so do those that wait to be tried again"`
}

type swarmWorkerResult struct {
	Title       string `json:"title"`
	SessionID   string `json:"sessionId,omitempty"`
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
	BaseCommit string              `json:"baseCommit,omitempty"`
	Workers    []swarmWorkerResult `json:"workers"`
	Queued     int                 `json:"queued"`
	// The limits that hold for this swarm.
	MaxTasks   int               `json:"maxTasks"`
	MaxWorkers int               `json:"maxWorkers"`
	MaxCostUSD float64           `json:"maxCostUsd"`
	MaxMinutes int               `json:"maxMinutes"`
	Hosts      []swarmHostResult `json:"hosts"`
	Warning    string            `json:"warning,omitempty"`
	Guidance   string            `json:"guidance"`
}

type swarmWaiting struct {
	Title  string `json:"title"`
	Reason string `json:"reason,omitempty"`
}

type swarmStatus struct {
	Queued   int      `json:"queued"`
	Running  []string `json:"running"`
	Done     int      `json:"done"`
	Canceled int      `json:"canceled,omitempty"`
	// Waiting lists the queued tasks in the order they get their turn.
	Waiting    []swarmWaiting `json:"waiting,omitempty"`
	MaxTasks   int            `json:"maxTasks"`
	MaxWorkers int            `json:"maxWorkers"`
	// Budget is what the swarm used and may use.
	Budget protocol.SwarmBudget `json:"budget"`
}

func (s *Server) registerSwarmTool(c *catalog) {
	snap, ok := s.callerSnapshot(c)
	if !ok || s.deps.Ops == nil || snap.Labels[session.LabelSwarm] != "" {
		return
	}
	limits := fmt.Sprintf(" The user allows up to %d tasks in a swarm and %d workers at once. All workers of a swarm together may cost $%.2f and work for %d minutes; then the swarm ends, running workers are stopped and waiting tasks are dropped. When the work needs more, ask the user to raise the limits; do not start several swarms to get around them.", c.cfg.SwarmTaskCap(), c.cfg.SwarmWorkerCap(), c.cfg.SwarmCostCap(), c.cfg.SwarmMinuteCap())
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "swarm",
		Description: "Split work among several workers that run in parallel, each in its own git worktree and branch off your current commit and with a pointer of its own on your shared canvas, where the user sees who is at work. Kaji creates both with the worker and nobody has to ask for them. Give one task per independent part, be it 3 or 30: Kaji runs as many workers at once as this computer and the connected hosts can carry, starts the next task when there is room, and holds back while they are busy. When all are done you get one message with every worker's last response and branch; branches of workers on other hosts are fetched into your repository. Commit first: workers do not see uncommitted changes. End your turn after calling it, then merge the branches when the message arrives." + limits,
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
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "update_swarm",
		Description: "Change the swarm you started while it is at work: add tasks when the work turns out bigger, cap how many workers run at once, or drop the tasks that have not started. Without arguments it only tells how far the swarm is and why tasks wait." + limits,
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in swarmUpdateInput) (*sdkmcp.CallToolResult, any, error) {
		res, err := s.updateSwarm(c.caller, in)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})
}

func checkSwarmTasks(tasks []swarmTask) ([]store.SwarmTask, error) {
	out := make([]store.SwarmTask, len(tasks))
	for i, t := range tasks {
		out[i] = store.SwarmTask{Title: strings.TrimSpace(t.Title), Prompt: t.Prompt, Host: strings.TrimSpace(t.Host)}
		if out[i].Title == "" || strings.TrimSpace(t.Prompt) == "" {
			return nil, fmt.Errorf("task %d needs a title and a prompt", i+1)
		}
		out[i].HostRules = protocol.HostRules{NodeSelector: t.NodeSelector, Tolerations: t.Tolerations}
		out[i].Requests = protocol.WorkRequests{CPU: t.CPU, MemoryGB: t.MemoryGB}
		out[i].Priority, out[i].Preempt = t.Priority, t.Preempt
		if err := cmp.Or(out[i].HostRules.Validate(), out[i].Requests.Validate()); err != nil {
			return nil, fmt.Errorf("task %q: %w", out[i].Title, err)
		}
		if t.Priority < -protocol.MaxSwarmPriority || t.Priority > protocol.MaxSwarmPriority {
			return nil, fmt.Errorf("task %q: priority must be %d to %d", out[i].Title, -protocol.MaxSwarmPriority, protocol.MaxSwarmPriority)
		}
		if t.Preempt && t.Priority == -protocol.MaxSwarmPriority {
			return nil, fmt.Errorf("task %q: preempt needs a priority above that of other tasks", out[i].Title)
		}
	}
	return out, nil
}

// raiseSwarmLimit says how the user allows n where a swarm may have less.
func raiseSwarmLimit(key string, n, most int) string {
	if n > most {
		return fmt.Sprintf("%d is the most the user can allow", most)
	}
	return fmt.Sprintf("only the user may raise this, in Settings > Models & permissions > Limits or with `kaji daemon config set %s %d`", key, n)
}

func (s *Server) checkSwarmSize(n int) error {
	if most := s.config().SwarmTaskCap(); n > most {
		return fmt.Errorf("a swarm has at most %d tasks here, and this one would have %d: give each worker a larger part, or ask the user (%s)", most, n, raiseSwarmLimit("swarm_max_tasks", n, protocol.MaxSwarmTasks))
	}
	return nil
}

func (s *Server) checkSwarmWorkers(n int) error {
	if n < 0 {
		return errors.New("maxWorkers must be 1 or more, or 0 for as many as the computers can carry")
	}
	if most := s.config().SwarmWorkerCap(); n > most {
		return fmt.Errorf("at most %d workers of a swarm run at once here, not %d: omit maxWorkers, or ask the user (%s)", most, n, raiseSwarmLimit("swarm_max_workers", n, protocol.MaxSwarmWorkers))
	}
	return nil
}

// checkSwarmBudget checks the lower budget a lead asks for.
func (s *Server) checkSwarmBudget(usd float64, minutes int) error {
	if usd < 0 || minutes < 0 {
		return errors.New("maxCostUsd and maxMinutes must be above 0, or omitted for the limits of the user")
	}
	if most := s.config().SwarmCostCap(); usd > most {
		return fmt.Errorf("a swarm may cost at most $%.2f here, not $%.2f: omit maxCostUsd, or ask the user (%s)", most, usd, raiseSwarmLimit("swarm_max_cost_usd", int(math.Ceil(usd)), protocol.MaxSwarmMaxCostUSD))
	}
	if most := s.config().SwarmMinuteCap(); minutes > most {
		return fmt.Errorf("a swarm may work for at most %d minutes here, not %d: omit maxMinutes, or ask the user (%s)", most, minutes, raiseSwarmLimit("swarm_max_minutes", minutes, protocol.MaxSwarmMaxMinutes))
	}
	return nil
}

// swarmWorkers is the most workers of sw that may run at once: what its lead asked for, within what the user allows now.
func (s *Server) swarmWorkers(sw store.Swarm) int {
	most := s.config().SwarmWorkerCap()
	if sw.MaxWorkers > 0 {
		return min(sw.MaxWorkers, most)
	}
	return most
}

func (s *Server) startSwarm(ctx context.Context, c *catalog, in swarmInput) (swarmResult, error) {
	if n := len(in.Tasks); n < 2 {
		return swarmResult{}, fmt.Errorf("a swarm has 2 tasks or more, not %d; use create_session for a single one", n)
	}
	if err := s.checkSwarmSize(len(in.Tasks)); err != nil {
		return swarmResult{}, err
	}
	tasks, err := checkSwarmTasks(in.Tasks)
	if err != nil {
		return swarmResult{}, err
	}
	if err := s.checkSwarmWorkers(in.MaxWorkers); err != nil {
		return swarmResult{}, err
	}
	if err := s.checkSwarmBudget(in.MaxCostUSD, in.MaxMinutes); err != nil {
		return swarmResult{}, err
	}
	if n := in.Retries; n != nil && (*n < 0 || *n > protocol.MaxSwarmRetries) {
		return swarmResult{}, fmt.Errorf("retries must be 0 to %d", protocol.MaxSwarmRetries)
	}
	caller, ok := s.callerSnapshot(c)
	if !ok {
		return swarmResult{}, errCallerOnly
	}
	ws, ok := s.callerWorkspace(c)
	if !ok || (ws.ProjectID == "" && in.Canvas == nil) {
		return swarmResult{}, errors.New("a swarm needs a session that works in a project's workspace")
	}
	sw := store.Swarm{CallerSessionID: caller.ID, RepoDir: caller.Cwd, Budget: in.Budget.budget(), MaxWorkers: in.MaxWorkers, Canvas: in.Canvas != nil, Retries: in.Retries, MaxCostUSD: in.MaxCostUSD, MaxMinutes: in.MaxMinutes}
	if sw.Budget != nil {
		if err := sw.Budget.Validate(); err != nil {
			return swarmResult{}, err
		}
	} else if def := s.config().ChildSessionDefaultBudget; !def.IsZero() {
		// Another host does not know that a worker is somebody's child, so the default is spelled out.
		sw.Budget = &def
	}
	var base git.SwarmBase
	if ws.ProjectID != "" {
		// Painters go without worktrees where there is no commit to make them from; they change no files.
		if base, err = s.git.SwarmBase(ctx, caller.Cwd); err != nil && !sw.Canvas {
			return swarmResult{}, err
		}
	}
	sw.BaseSHA, sw.RemoteURL, sw.Pushed = base.HeadSHA, base.RemoteURL, base.Pushed
	provider, model := splitProviderModel(in.Provider, in.Model)
	sw.Config, err = s.sessions.ChildConfig(caller.ID, protocol.SessionConfig{Provider: provider, Model: model, Mode: in.ModeID, ThinkingOption: in.ThinkingOptionID})
	if err != nil {
		return swarmResult{}, err
	}
	// A task that names a host nobody can use is an error of the call, not of the task.
	r, err := s.newSwarmRound(ctx, sw)
	if err != nil {
		return swarmResult{}, err
	}
	for _, t := range tasks {
		r.consider(store.FinishSubscription{Queued: &t})
		if t.Host == "" {
			if !slices.ContainsFunc(r.hosts, (*swarmHost).usable) {
				return swarmResult{}, fmt.Errorf("task %q: %s", t.Title, r.nobody())
			}
			continue
		}
		if h, err := r.pinned(t.Host); err != nil {
			return swarmResult{}, fmt.Errorf("task %q: %w", t.Title, err)
		} else if !h.usable() {
			return swarmResult{}, fmt.Errorf("task %q: host %s cannot take workers: %s", t.Title, h.name, cmp.Or(h.skip, h.unfit))
		}
	}

	if sw.Canvas || s.deps.Canvases != nil {
		// Every worker has a pointer, so every swarm has a canvas.
		if err := s.openCanvas(c, cmp.Or(in.Canvas, &canvasInput{})); err != nil {
			return swarmResult{}, err
		}
	}
	if sw, err = s.sessions.OpenSwarm(sw, tasks); err != nil {
		return swarmResult{}, err
	}
	r.sw = sw
	first := s.swarms.follow(s, r)
	select {
	case <-first:
	case <-ctx.Done():
		return swarmResult{}, ctx.Err()
	}

	res := swarmResult{BaseCommit: base.HeadSHA, Workers: r.out, Hosts: r.hostResults(), MaxTasks: s.config().SwarmTaskCap(), MaxWorkers: s.swarmWorkers(sw), Guidance: "End your turn now; one message arrives when all workers are done. Do not poll. You hear at once when a worker errors or needs permission."}
	budget := s.sessions.SwarmBudget(sw.ID)
	res.MaxCostUSD, res.MaxMinutes = budget.MaxCostUSD, budget.MaxMinutes
	started := 0
	for _, w := range r.out {
		if w.Error == "" {
			started++
		}
	}
	_, queued, _, _ := s.sessions.SwarmState(sw.ID)
	res.Queued = len(queued)
	if started == 0 && res.Queued == 0 {
		return swarmResult{}, fmt.Errorf("no worker could be started: %s", r.out[0].Error)
	}
	if res.Queued > 0 {
		res.Guidance = "The queued tasks get workers as the computers have room. If the work turns out bigger, add tasks with update_swarm. " + res.Guidance
	}
	if started < len(r.out) {
		res.Guidance = "Some workers could not be started (see error); do their part yourself or add it again with update_swarm. " + res.Guidance
	}
	if sw.Canvas {
		res.Guidance += " The message tells what each painter did; look at the picture with canvas_look then. Another swarm with canvas goes on with the same picture, for corrections or details."
	}
	if base.Dirty && !sw.Canvas {
		res.Warning = "Your checkout has uncommitted changes, which the workers do not see: they started from baseCommit."
	}
	return res, nil
}

func (s *Server) updateSwarm(callerID string, in swarmUpdateInput) (swarmStatus, error) {
	sw, ok := s.sessions.SwarmOf(callerID)
	if !ok {
		return swarmStatus{}, session.ErrNoSwarm
	}
	tasks, err := checkSwarmTasks(in.Add)
	if err != nil {
		return swarmStatus{}, err
	}
	var res swarmStatus
	if in.MaxWorkers != nil {
		if err := s.checkSwarmWorkers(*in.MaxWorkers); err != nil {
			return swarmStatus{}, err
		}
	}
	if len(tasks) > 0 {
		_, queued, running, done := s.sessions.SwarmState(sw.ID)
		if err := s.checkSwarmSize(len(queued) + len(running) + done + len(tasks)); err != nil {
			return swarmStatus{}, err
		}
	}
	// Canceled before adding, so new tasks can replace the old ones; added before the last old one may leave, so the swarm does not end in between.
	var old []store.FinishSubscription
	if in.CancelQueue {
		_, old, _, _ = s.sessions.SwarmState(sw.ID)
		old = slices.DeleteFunc(old, func(sub store.FinishSubscription) bool { return sub.Queued.Resume })
	}
	if len(tasks) > 0 {
		if err := s.sessions.AddSwarmTasks(sw.ID, tasks); err != nil {
			return swarmStatus{}, err
		}
	}
	res.Canceled = s.sessions.CancelSwarmTasks(old)
	// A higher cap comes last, or a task that is to be canceled could still start.
	if in.MaxWorkers != nil {
		if err := s.sessions.SetSwarmMaxWorkers(sw.ID, *in.MaxWorkers); err != nil {
			return swarmStatus{}, err
		}
	}
	s.swarms.wake(s, sw.ID)

	now, queued, running, done := s.sessions.SwarmState(sw.ID)
	res.Queued, res.Done, res.MaxTasks, res.MaxWorkers, res.Running = len(queued), done, s.config().SwarmTaskCap(), s.swarmWorkers(now), []string{}
	res.Budget = s.sessions.SwarmBudget(sw.ID)
	for _, sub := range queued {
		res.Waiting = append(res.Waiting, swarmWaiting{sub.Queued.Title, sub.Queued.Waiting})
	}
	for _, sub := range running {
		res.Running = append(res.Running, sub.ChildSessionID)
	}
	return res, nil
}
