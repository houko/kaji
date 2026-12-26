package protocol

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Events that let whoever manages the work follow all hosts without asking: what sessions, swarms, placement, cloud nodes, agents, sign-ins and the daemons themselves do. The other events are in event_webhook.go, pull_request_events.go, rollout_events.go and control_center.go.
const (
	HookSessionCreated    = "session.created"              // a session is new on its host
	HookSessionPhase      = "session.phase"                // the session says that its work is in another phase
	HookSessionPermission = "session.permission_requested" // the session asks for a permission
	HookSessionPromptCut  = "session.prompt_cut"           // a restart of the daemon cut the prompt off that the session worked on, and nothing goes on by itself
	HookSessionArchived   = "session.archived"             // the session was archived or deleted

	HookSwarmWorkerSpawned  = "swarm.worker_spawned"  // a task of a swarm got a worker
	HookSwarmWorkerFinished = "swarm.worker_finished" // a task of a swarm ended, whichever way
	HookSwarmBudgetHit      = "swarm.budget_hit"      // a swarm used up its budget and stops

	HookPlacementQueued     = "placement.queued"     // new work waits because no host can take it now
	HookPlacementDispatched = "placement.dispatched" // a host was chosen for new work
	HookPlacementFailed     = "placement.failed"     // no host took the work, or the chosen one could not start it

	HookProviderLost  = "host.provider_lost"  // an agent that worked on a host cannot be used any more
	HookProviderReady = "host.provider_ready" // it can be used, or can be used again

	HookCloudApproved      = "cloud.approved"       // somebody accepted the price of a node, or the cloud pool ordered it within its budget
	HookCloudCreated       = "cloud.created"        // the provider made its machine
	HookCloudReady         = "cloud.ready"          // work can go there
	HookCloudStepFailed    = "cloud.step_failed"    // a step of setting the node up failed
	HookCloudDestroyed     = "cloud.destroyed"      // the machine is gone and costs nothing more
	HookCloudDestroyFailed = "cloud.destroy_failed" // the machine could not be destroyed and goes on costing money
	HookCloudPaused        = "cloud.paused"         // the machine is stopped until the budget allows it to go on
	HookCloudBudget        = "cloud.budget"         // the nodes of a provider used up a part of its budget of the day, or cost more than cloud_pool.daily_alert_usd

	HookDaemonUpdateStarted = "daemon.update_started" // the daemon downloads a newer version of itself; rollout.host_rolled or rollout.host_failed says how it ends
	HookDaemonUpdateFailed  = "daemon.update_failed"  // the newer version could not be downloaded or checked
	HookDaemonConfigError   = "daemon.config_error"   // config.yaml has an error: what was changed does not apply, and the daemon does not start with it
	HookDaemonConfigFixed   = "daemon.config_fixed"   // the error is gone

	HookAuthExpiring = "auth.expiring" // a sign-in or an access ends soon
	HookAuthExpired  = "auth.expired"  // it ended, or is refused
)

// FleetEventTypes lists the events of this file that are not about one session.
var FleetEventTypes = []string{
	HookSwarmWorkerSpawned, HookSwarmWorkerFinished, HookSwarmBudgetHit,
	HookPlacementQueued, HookPlacementDispatched, HookPlacementFailed,
	HookProviderLost, HookProviderReady,
	HookCloudApproved, HookCloudCreated, HookCloudReady, HookCloudPaused, HookCloudStepFailed, HookCloudDestroyed, HookCloudDestroyFailed, HookCloudBudget,
	HookDaemonUpdateStarted, HookDaemonUpdateFailed, HookDaemonConfigError, HookDaemonConfigFixed,
	HookAuthExpiring, HookAuthExpired,
}

// CloudBudgetSteps are the parts of a provider's daily budget, in percent, that cloud.budget is sent for, once a day each.
var CloudBudgetSteps = []int{50, 80, 100}

// HookSwarm is the task or the swarm of an event.
type HookSwarm struct {
	SwarmID string `json:"swarmId"`
	// LeadSessionID is the session that started the swarm.
	LeadSessionID string `json:"leadSessionId,omitempty"`
	TaskID        string `json:"taskId,omitempty"`
	Title         string `json:"title,omitempty"`
	// WorkerSessionID is the worker's session, and WorkerHost the name of its host when that is another than the one that leads the swarm.
	WorkerSessionID string `json:"workerSessionId,omitempty"`
	WorkerHost      string `json:"workerHost,omitempty"`
	// Outcome is finished, failed, canceled or stopped, on swarm.worker_finished.
	Outcome SwarmEventKind `json:"outcome,omitempty"`
	Detail  string         `json:"detail,omitempty"`
	// Budget is the limit that was reached, on swarm.budget_hit.
	Budget *TurnLimit `json:"budget,omitempty"`
}

// HookPlacement is new work for which the daemon chooses the host.
type HookPlacement struct {
	// Key is the idempotency key of the request, which for a registered task is that of the control center.
	Key      string `json:"key,omitempty"`
	Title    string `json:"title,omitempty"`
	Provider string `json:"provider,omitempty"`
	// QueuedAt is since when the work waits, and Reasons says of each host why it does not get it.
	QueuedAt *time.Time `json:"queuedAt,omitempty"`
	Reasons  []string   `json:"reasons,omitempty"`
	// ChosenHost is the name of the host that got the work, and Why the reason for it.
	ChosenHost  string `json:"chosenHost,omitempty"`
	Why         string `json:"why,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Error       string `json:"error,omitempty"`
}

// HookProvider is an agent on a host.
type HookProvider struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Ready bool   `json:"ready"`
	// Error says why it cannot be used.
	Error string `json:"error,omitempty"`
}

// HookCloud is a cloud node, or on cloud.budget a provider of them.
type HookCloud struct {
	Provider     string `json:"provider"`
	NodeID       string `json:"nodeId,omitempty"`
	Name         string `json:"name,omitempty"`
	Region       string `json:"region,omitempty"`
	InstanceType string `json:"instanceType,omitempty"`
	// HostID is the connected host that the node is once it is ready.
	HostID string      `json:"hostId,omitempty"`
	Price  *CloudPrice `json:"price,omitempty"`
	// Step names what failed, and Fatal says that the node is destroyed because of it. Otherwise it comes up without that part.
	Step  string `json:"step,omitempty"`
	Fatal bool   `json:"fatal,omitempty"`
	Error string `json:"error,omitempty"`
	// Missing is what a ready node lacks of what it was meant to have.
	Missing string `json:"missing,omitempty"`
	// Pool says that the daemon ordered the node by itself, within the budget of the cloud pool.
	Pool bool `json:"pool,omitempty"`
	// Budget is the provider's, and Percent the step of CloudBudgetSteps that was crossed. Without it, cloud_pool.daily_alert_usd was.
	Budget  *CloudBudget `json:"budget,omitempty"`
	Percent int          `json:"percent,omitempty"`
}

// HookDaemon is the daemon of an event about itself.
type HookDaemon struct {
	Version string `json:"version,omitempty"`
	// NextVersion is the version it updates to.
	NextVersion string `json:"nextVersion,omitempty"`
	Error       string `json:"error,omitempty"`
}

// HookAuth is a sign-in or an access that ends.
type HookAuth struct {
	// Kind is AuthGitHub or AuthDevice.
	Kind      string     `json:"kind"`
	ID        string     `json:"id,omitempty"`
	Name      string     `json:"name"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// Kinds of HookAuth.
const (
	AuthGitHub = "github" // the daemon's sign-in to GitHub
	AuthDevice = "device" // the access of a paired device, an MCP client or a link to the control pages
)

const (
	// MsgControlHostReq asks a daemon what goes on on its host besides its sessions. The control center asks its hosts when its own state is read.
	MsgControlHostReq  = "control.host.request"
	MsgControlHostResp = "control.host.response"
)

// HostDetails is what a daemon knows of its host besides the sessions: the state behind the fleet events.
type HostDetails struct {
	// Providers are the agents that are switched on.
	Providers []HookProvider `json:"providers"`
	// CloudNodes are the nodes that this daemon created, and CloudBudgets those of the providers that have or had nodes today.
	CloudNodes   []CloudNode `json:"cloudNodes,omitempty"`
	CloudBudgets []HookCloud `json:"cloudBudgets,omitempty"`
	// Queue is the new work that waits for a host, the oldest first.
	Queue  []HookPlacement `json:"queue,omitempty"`
	Swarms []SwarmSummary  `json:"swarms,omitempty"`
	// Update is what the updater does; nil for a daemon that does not update itself.
	Update *AutoUpdateStatus `json:"update,omitempty"`
	// ConfigError is what is wrong with config.yaml.
	ConfigError string `json:"configError,omitempty"`
	// Auth are the sign-ins and accesses that end soon or are refused.
	Auth []HookAuth `json:"auth,omitempty"`
}

// SwarmSummary is a swarm at work.
type SwarmSummary struct {
	SwarmID       string `json:"swarmId"`
	LeadSessionID string `json:"leadSessionId"`
	Queued        int    `json:"queued"`
	Running       int    `json:"running"`
	Done          int    `json:"done"`
	// Waiting says why the next task has no worker yet.
	Waiting string      `json:"waiting,omitempty"`
	Budget  SwarmBudget `json:"budget"`
}

// HasPayload reports whether an event of FleetEventTypes says what it is about.
func (ev *HookEvent) HasPayload() bool {
	switch kind, _, _ := strings.Cut(ev.Type, "."); kind {
	case "swarm":
		return ev.Swarm != nil
	case "placement":
		return ev.Placement != nil
	case "host":
		return ev.Provider != nil
	case "cloud":
		// A daemon that predates Cloud sends cloud.budget with Budget alone.
		return ev.Cloud != nil || ev.Type == HookCloudBudget && ev.Budget != nil
	case "daemon":
		return ev.Daemon != nil
	case "auth":
		return ev.Auth != nil
	}
	return false
}

// Describe says the event in one plain line.
func (ev *HookEvent) Describe() string {
	return oneLine(ev.describe(), maxEventSummary)
}

const (
	maxEventSummary = 1000
	maxEventError   = 300
)

func (ev *HookEvent) describe() string {
	host := cmp.Or(ev.HostName, "This computer")
	switch {
	case ev.Type == HookControlTest:
		return "This is a test of the control center's webhook."
	case ev.Digest != nil:
		return ev.Digest.describe()
	case ev.Rollout != nil:
		return ev.Rollout.Summary
	case ev.PullRequest != nil:
		return ev.describePull()
	case ev.Swarm != nil:
		return ev.Swarm.describe(ev.Type)
	case ev.Placement != nil:
		return ev.Placement.describe(ev.Type)
	case ev.GC != nil:
		return fmt.Sprintf("%s freed %.1f GB of disk space and has %.1f GB free.", host, float64(ev.GC.FreedBytes)/1e9, float64(ev.GC.DiskFree)/1e9)
	case ev.Provider != nil:
		name := cmp.Or(ev.Provider.Name, ev.Provider.ID)
		if ev.Provider.Ready {
			return fmt.Sprintf("%s: %s can be used now.", host, name)
		}
		return fmt.Sprintf("%s: %s cannot be used any more.%s", host, name, because(ev.Provider.Error))
	case ev.Cloud != nil:
		return ev.Cloud.describe(ev.Type)
	case ev.Budget != nil:
		return fmt.Sprintf("%s: its cloud nodes cost %.2f of %.2f USD today.", host, ev.Budget.SpentUSD, ev.Budget.DailyUSD)
	case ev.Daemon != nil:
		return ev.Daemon.describe(ev.Type, host)
	case ev.Auth != nil:
		return ev.Auth.describe(ev.Type, ev.Time, host)
	case ev.Session != nil:
		return ev.describeSession()
	}
	switch ev.Type {
	case HookHostOffline:
		return host + " is offline." + because(ev.Error)
	case HookHostOnline:
		return host + " is online again."
	case HookHostPressure:
		return host + " " + ev.Host.describe()
	}
	return ev.Type
}

func (h *HookHost) describe() string {
	if h == nil || h.Level == PressureNone {
		return "is no longer short of anything."
	}
	short, free := "resources", ""
	if h.Pressure != nil {
		short = h.Pressure.Kind
	}
	if d, ok := h.Machine.LowestDiskFree(); ok && short == PressureDisk {
		free = fmt.Sprintf(": %.1f of %.0f GB are free", float64(d.Free)/1e9, float64(d.Total)/1e9)
	}
	if h.Level == PressureSevere {
		return "is very short of " + short + free + "."
	}
	return "is getting short of " + short + free + "."
}

func (ev *HookEvent) describeSession() string {
	s := ev.Session
	who := fmt.Sprintf("%q", cmp.Or(oneLine(s.Title, 80), s.ID))
	if s.Title != "" {
		who += " (" + s.ID + ")"
	}
	if ev.HostName != "" {
		who += " on " + ev.HostName
	}
	needs := ""
	for _, n := range ev.Needs {
		needs += fmt.Sprintf(" It needs %s, asked %s ago: %s.", needWords(n.Kind), PlainAge(time.Duration(n.AgeSeconds)*time.Second), strings.TrimRight(oneLine(n.Text, maxEventError), "."))
	}
	switch ev.Type {
	case HookSessionCreated:
		out := who + " was created with " + s.Provider
		if s.Repository != "" {
			out += " for " + s.Repository
		}
		return out + "."
	case HookSessionStarted:
		return who + " started a turn."
	case HookSessionFinished:
		out := who + " finished a turn"
		if ev.Turn != nil && ev.Turn.Outcome == HookTurnCanceled {
			out = who + " was stopped"
		}
		if ev.Turn != nil && ev.Turn.Continues {
			out += " and goes on"
		}
		return out + "."
	case HookSessionFailed:
		out := who + " failed."
		if ev.Turn != nil {
			out += because(ev.Turn.Error)
		}
		return out
	case HookSessionIdle:
		return who + " is done and has nothing left to do."
	case HookSessionPromptCut:
		out := who + ": a restart of the daemon cut its prompt off."
		if ev.Cut != nil && ev.Cut.Queued > 0 {
			out += " Behind it wait " + plural(ev.Cut.Queued, "prompt") + "."
		}
		return out + " It goes on when somebody writes to it."
	case HookSessionArchived:
		return who + " was archived."
	case HookSessionPhase:
		out := who + " is now in the phase " + phaseWord(ev.Progress)
		if ev.PreviousPhase != "" {
			out += ", before " + ev.PreviousPhase
		}
		return out + ev.progressWords() + "."
	case HookSessionProgress:
		return who + " reports: " + phaseWord(ev.Progress) + ev.progressWords() + "."
	case HookSessionPermission:
		return who + " asks for a permission." + needs
	case HookSessionQuestion:
		if ev.State == HookStateWaitingInput {
			return who + " stopped and goes on only when somebody says so."
		}
		return who + " waits for an answer." + needs
	case HookSessionStuck:
		out := who + " is stuck."
		if ev.Stuck != nil {
			out += " " + ev.Stuck.Text
		}
		return out + needs
	}
	state := strings.ToLower(cmp.Or(plainStates[ev.State], ev.State))
	switch ev.State {
	case HookStateDone:
		state = "done"
	case HookStateArchived:
		return who + " was archived."
	}
	return who + ": " + cmp.Or(state, ev.Type) + "." + needs
}

func phaseWord(p *SessionProgress) string {
	if p == nil || p.Phase == "" {
		return "working"
	}
	return p.Phase
}

// progressWords is how far the session is and what it does, with what goes before it.
func (ev *HookEvent) progressWords() string {
	activity, percent, step, steps := ev.Progress.Now()
	r := ControlSessionReport{Percent: percent, Step: step, Steps: steps}
	out := ""
	if how := r.ProgressText(); how != "" {
		out += ", " + how
	}
	if activity != "" {
		out += ": " + strings.TrimRight(activity, ".")
	}
	return out
}

func (ev *HookEvent) describePull() string {
	p := ev.PullRequest
	what := "The pull request " + p.Label()
	if p.Title != "" {
		what += fmt.Sprintf(" (%s)", oneLine(p.Title, 100))
	}
	switch ev.Type {
	case HookPROpened:
		what += " is open."
	case HookPRMerged:
		what += " is merged."
	case HookPRClosed:
		what += " was closed without being merged."
	case HookPRReviewRequested:
		what += " waits for a review by " + cmp.Or(strings.Join(p.Reviewers, ", "), "somebody") + "."
	case HookPRChecksFailed:
		var names []string
		for _, c := range p.FailedChecks {
			names = append(names, c.Name)
		}
		what += " has failed checks: " + cmp.Or(strings.Join(names, ", "), "not known which") + "."
	case HookPRChecksPassed:
		what += " passed all checks."
	case HookPRConflict:
		what += " conflicts with " + cmp.Or(p.BaseBranch, "its base branch") + "."
	case HookPRConflictSolved:
		what += " no longer conflicts with " + cmp.Or(p.BaseBranch, "its base branch") + "."
	case HookPRReady:
		what += " is no longer a draft and is ready for review."
	case HookPRReviewComment:
		what += describeComments(p.Comments)
	case HookPRBehind:
		what += fmt.Sprintf(" is behind %s by %s.", cmp.Or(p.BaseBranch, "its base branch"), plural(p.BehindBy, "commit"))
	}
	if ev.Session != nil {
		what += fmt.Sprintf(" It belongs to %q", cmp.Or(oneLine(ev.Session.Title, 80), ev.Session.ID))
		if ev.HostName != "" {
			what += " on " + ev.HostName
		}
		what += "."
	}
	return what
}

func describeComments(list []HookReviewComment) string {
	if len(list) == 0 {
		return " has a new review comment."
	}
	// A review says more than the comments that came with it.
	c := list[0]
	for _, o := range list {
		if o.Verdict != "" && (c.Verdict == "" || o.Verdict != "commented") {
			c = o
		}
	}
	out := " has a comment by "
	switch c.Verdict {
	case "approved":
		out = " was approved by "
	case "changes_requested":
		out = " needs changes, says "
	case "commented":
		out = " was reviewed by "
	}
	out += c.Author
	if c.Path != "" {
		out += " on " + c.Path
	}
	if c.Text != "" {
		out += fmt.Sprintf(": %q", c.Text)
	}
	out += "."
	if n := len(list) - 1; n > 0 {
		out += fmt.Sprintf(" There %s more.", map[bool]string{true: "is 1", false: fmt.Sprintf("are %d", n)}[n == 1])
	}
	return out
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func (s *HookSwarm) describe(eventType string) string {
	task := fmt.Sprintf("The swarm task %q", cmp.Or(oneLine(s.Title, 80), s.TaskID))
	switch eventType {
	case HookSwarmWorkerSpawned:
		out := task + " got a worker"
		if s.WorkerSessionID != "" {
			out += ", " + s.WorkerSessionID
		}
		if s.WorkerHost != "" {
			out += ", on " + s.WorkerHost
		}
		return out + "."
	case HookSwarmBudgetHit:
		return "The swarm " + s.SwarmID + " used up its budget, so its workers stop." + because(s.Detail)
	}
	out := task + " " + string(s.Outcome) + "."
	switch s.Outcome {
	case SwarmTaskFinished:
		return out
	case SwarmTaskCanceled, SwarmTaskStopped:
		out = task + " was " + string(s.Outcome) + "."
	}
	return out + because(s.Detail)
}

func (p *HookPlacement) describe(eventType string) string {
	what := "New work"
	if name := cmp.Or(oneLine(p.Title, 80), p.Key); name != "" {
		what = fmt.Sprintf("The work %q", name)
	}
	switch eventType {
	case HookPlacementQueued:
		return what + " waits for a host. " + strings.Join(p.Reasons, "; ") + "."
	case HookPlacementDispatched:
		return what + " went to " + p.ChosenHost + "." + because(p.Why)
	}
	if p.ChosenHost != "" {
		return what + " could not be started on " + p.ChosenHost + "." + because(p.Error)
	}
	return what + " got no host." + because(p.Error)
}

func (c *HookCloud) describe(eventType string) string {
	node := fmt.Sprintf("The cloud node %s at %s", cmp.Or(c.Name, c.NodeID), c.Provider)
	switch eventType {
	case HookCloudApproved:
		how := "was approved"
		if c.Pool {
			how = "was ordered by the cloud pool"
		}
		out := fmt.Sprintf("%s %s: %s in %s", node, how, c.InstanceType, c.Region)
		if c.Price != nil && c.Price.Known {
			return fmt.Sprintf("%s for %.4g %s per hour.", out, c.Price.Hourly, c.Price.Currency)
		}
		return out + ", at a price that is not known."
	case HookCloudCreated:
		return node + " has its machine and is being set up."
	case HookCloudReady:
		out := node + " is ready for work."
		if c.Missing != "" {
			out += " It lacks something: " + c.Missing
		}
		return out
	case HookCloudPaused:
		return node + " is stopped, because the budget of today is used up. It keeps its disk and goes on when the budget allows."
	case HookCloudStepFailed:
		out := fmt.Sprintf("%s: the step %q failed", node, c.Step)
		if c.Fatal {
			out += ", so the machine is destroyed"
		} else {
			out += "; the node is kept"
		}
		return out + "." + because(c.Error)
	case HookCloudDestroyed:
		return node + " is destroyed and costs nothing more." + because(c.Error)
	case HookCloudDestroyFailed:
		return node + " could not be destroyed and may go on costing money." + because(c.Error)
	}
	if c.Budget == nil {
		return "The cloud nodes at " + c.Provider + " used a part of their budget."
	}
	if c.Percent == 0 {
		return fmt.Sprintf("The cloud nodes at %s cost more than the daily alert allows: %.2f of %.2f USD today.", c.Provider, c.Budget.SpentUSD, c.Budget.DailyUSD)
	}
	return fmt.Sprintf("The cloud nodes at %s have used %d%% of the budget of today: %.2f of %.2f USD.", c.Provider, c.Percent, c.Budget.SpentUSD, c.Budget.DailyUSD)
}

func (d *HookDaemon) describe(eventType, host string) string {
	switch eventType {
	case HookDaemonUpdateStarted:
		return fmt.Sprintf("%s updates Kaji from %s to %s.", host, d.Version, d.NextVersion)
	case HookDaemonUpdateFailed:
		return fmt.Sprintf("%s could not get Kaji %s and still runs %s.%s", host, d.NextVersion, d.Version, because(d.Error))
	case HookDaemonConfigError:
		return host + " has an error in its config.yaml. What was changed does not apply, and the daemon will not start with it." + because(d.Error)
	}
	return host + " has a config.yaml without errors again."
}

func (a *HookAuth) describe(eventType string, now time.Time, host string) string {
	if eventType == HookAuthExpiring && a.ExpiresAt != nil {
		return fmt.Sprintf("%s: %s ends in %s.", host, a.Name, PlainAge(max(0, a.ExpiresAt.Sub(now))))
	}
	return fmt.Sprintf("%s: %s has ended or is refused.%s", host, a.Name, because(a.Error))
}

func (d *ControlDigest) describe() string {
	counts := map[string]int{}
	online := 0
	for _, h := range d.Hosts {
		if h.Online {
			online++
		}
		for state, n := range h.Sessions {
			counts[state] += n
		}
	}
	return fmt.Sprintf("%d of %d hosts are online, %d sessions work, %d wait for an answer, %d failed.", online, len(d.Hosts), counts[HookStateRunning]+counts[HookStateWaiting], len(d.NeedsInput), counts[HookStateFailed])
}

// AllNeeds is everything that the session waits for, the oldest first: its open requests, and what it said that it needs.
func (s ControlSession) AllNeeds() []ControlNeed {
	out := slices.Clone(s.Requests)
	if s.Progress != nil {
		for _, n := range s.Progress.Needs {
			out = append(out, ControlNeed{SessionNeed: n})
		}
	}
	slices.SortStableFunc(out, func(a, b ControlNeed) int { return a.Since.Compare(b.Since) })
	return out
}

// WithAges returns needs with the age that each has at now.
func WithAges(needs []ControlNeed, now time.Time) []ControlNeed {
	out := slices.Clone(needs)
	for i := range out {
		out[i].AgeSeconds = *ageSeconds(now, &out[i].Since)
	}
	return out
}
