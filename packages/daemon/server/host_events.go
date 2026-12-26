//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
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

const (
	// hostEventCheck is how often the daemon looks at its own state for what nothing tells it: the readiness of the agents, config.yaml, what cloud nodes cost and the ends of sign-ins. All of it is in memory or on this disk.
	hostEventCheck = 30 * time.Second
	// providerSettle is how long an agent has to be ready, or not ready, before that is reported. A restart of its server or a slow look at its version is shorter.
	providerSettle = time.Minute
	// configSettle leaves an editor the time to finish writing config.yaml.
	configSettle = 3 * time.Second
	// authNotice is how long before its end an access is reported. One that lasts shorter than four times that is reported in its last quarter.
	authNotice = 72 * time.Hour
	// maxSwarmReasons bounds the reasons to wait that are remembered as reported.
	maxSwarmReasons = 1000
)

// hostEvents publishes the events of this host that are not about its sessions (protocol.FleetEventTypes), and knows the state behind them for whoever asks.
type hostEvents struct {
	d    *Daemon
	stop context.CancelFunc
	done chan struct{}

	mu    sync.Mutex
	state hostEventState
	// changed is since when an agent has been in another state than the reported one.
	changed map[string]time.Time
	// checked is the config.yaml that was last read, and invalid what was wrong with it.
	checked os.FileInfo
	invalid string
	queue   []*placementWork
	// waiting has the reasons to wait that were reported of each swarm.
	waiting map[[2]string]bool
	auth    []protocol.HookAuth
	update  *protocol.AutoUpdateStatus
}

// hostEventState is what was reported, kept over a restart so that nothing is reported twice and a change meanwhile is.
type hostEventState struct {
	// Providers has whether each agent was ready.
	Providers map[string]bool `json:"providers,omitempty"`
	// Budgets has the UTC day and the step that was last reported of a cloud provider.
	Budgets     map[string]reportedBudget `json:"budgets,omitempty"`
	ConfigError string                    `json:"configError,omitempty"`
	// Auth has the event type that was last sent for each access.
	Auth map[string]string `json:"auth,omitempty"`
	// UpdateStarted and UpdateFailed are the versions that were reported.
	UpdateStarted string `json:"updateStarted,omitempty"`
	UpdateFailed  string `json:"updateFailed,omitempty"`
}

type reportedBudget struct {
	Day     string `json:"day"`
	Percent int    `json:"percent"`
}

func newHostEvents(d *Daemon) *hostEvents {
	f := &hostEvents{d: d, changed: map[string]time.Time{}, waiting: map[[2]string]bool{}}
	data, err := os.ReadFile(f.file())
	if err == nil {
		err = json.Unmarshal(data, &f.state)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		d.logger().Warn("read the reported state of this host", "error", err)
	}
	if f.state.Auth == nil {
		f.state.Auth = map[string]string{}
	}
	if f.state.Providers == nil {
		f.state.Providers = map[string]bool{}
	}
	if f.state.Budgets == nil {
		f.state.Budgets = map[string]reportedBudget{}
	}
	return f
}

func (f *hostEvents) file() string {
	return filepath.Join(f.d.cfgMgr.HomeDir(), "host-events.json")
}

// start checks the host until close.
func (f *hostEvents) start() {
	ctx, cancel := context.WithCancel(context.Background())
	f.stop, f.done = cancel, make(chan struct{})
	go func() {
		defer close(f.done)
		t := time.NewTicker(hostEventCheck)
		defer t.Stop()
		for {
			f.check(ctx, time.Now())
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (f *hostEvents) close() {
	if f.stop != nil {
		f.stop()
		<-f.done
	}
}

// check looks at everything once and publishes what changed.
func (f *hostEvents) check(ctx context.Context, now time.Time) {
	f.mu.Lock()
	before, _ := json.Marshal(f.state)
	f.mu.Unlock()
	f.checkProviders(ctx, now)
	f.checkConfig(now)
	f.checkBudgets(now)
	f.checkAuth(now)
	f.save(before)
}

// save writes the state down when it is another than before.
func (f *hostEvents) save(before []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	after, _ := json.Marshal(f.state)
	if string(before) == string(after) {
		return
	}
	if err := devrelease.WriteJSON(f.file(), f.state); err != nil {
		f.d.logger().Warn("remember the reported state of this host", "error", err)
	}
}

func (f *hostEvents) publish(ev protocol.HookEvent) { f.d.eventHooks.publish(ev) }

// eventError makes the text of an error fit for an event, which leaves the computer.
func eventError(text string) string {
	const limit = 2000
	text = redactDiagnostic(text)
	if r := []rune(text); len(r) > limit {
		// What went wrong comes last in the output of a command.
		text = "…" + string(r[len(r)-limit:])
	}
	return text
}

// providers lists the agents that are switched on. known is false for one whose state is still being looked up.
func (f *hostEvents) providers(ctx context.Context) (list []protocol.HookProvider, known []bool) {
	list = []protocol.HookProvider{}
	for _, p := range f.d.providers.Snapshots(ctx) {
		if !p.Enabled {
			continue
		}
		hp := protocol.HookProvider{ID: p.Provider, Name: p.Label, Ready: p.Status == protocol.ProviderStatusReady}
		if !hp.Ready {
			hp.Error = eventError(p.Error)
		}
		list, known = append(list, hp), append(known, p.Status != protocol.ProviderStatusLoading)
	}
	return list, known
}

func (f *hostEvents) checkProviders(ctx context.Context, now time.Time) {
	list, known := f.providers(ctx)
	if ctx.Err() != nil {
		return
	}
	var news []protocol.HookProvider
	f.mu.Lock()
	here := map[string]bool{}
	for i, p := range list {
		here[p.ID] = true
		if !known[i] {
			continue
		}
		last, reported := f.state.Providers[p.ID]
		if !reported {
			// How an agent was when it was first seen is no change.
			f.state.Providers[p.ID] = p.Ready
			continue
		}
		since, changing := f.changed[p.ID]
		switch {
		case last == p.Ready:
			delete(f.changed, p.ID)
		case !changing:
			f.changed[p.ID] = now
		case now.Sub(since) >= providerSettle:
			delete(f.changed, p.ID)
			f.state.Providers[p.ID] = p.Ready
			news = append(news, p)
		}
	}
	// One that was switched off or removed was not lost.
	maps.DeleteFunc(f.state.Providers, func(id string, _ bool) bool { return !here[id] })
	maps.DeleteFunc(f.changed, func(id string, _ time.Time) bool { return !here[id] })
	f.mu.Unlock()
	for _, p := range news {
		typ := protocol.HookProviderLost
		if p.Ready {
			typ = protocol.HookProviderReady
		}
		f.publish(protocol.HookEvent{Type: typ, Provider: &p})
	}
}

// checkConfig reads config.yaml after it changed, as the next start of the daemon will.
func (f *hostEvents) checkConfig(now time.Time) {
	info, err := os.Stat(filepath.Join(f.d.cfgMgr.HomeDir(), "config.yaml"))
	f.mu.Lock()
	seen, invalid, last := f.checked, f.invalid, f.state.ConfigError
	f.mu.Unlock()
	if err != nil || now.Sub(info.ModTime()) < configSettle && now.After(info.ModTime()) {
		return
	}
	if seen == nil || !os.SameFile(seen, info) || !seen.ModTime().Equal(info.ModTime()) || seen.Size() != info.Size() {
		invalid = ""
		if _, err := config.Open(f.d.cfgMgr.HomeDir()); err != nil {
			invalid = err.Error()
		}
	}
	problem := invalid
	if problem == "" {
		// The daemon runs without them.
		problem = strings.Join(f.d.providers.InvalidProfiles(), "; ")
	}
	problem = eventError(problem)
	f.mu.Lock()
	f.checked, f.invalid, f.state.ConfigError = info, invalid, problem
	f.mu.Unlock()
	switch {
	case problem == last:
	case problem == "":
		f.publish(protocol.HookEvent{Type: protocol.HookDaemonConfigFixed, Daemon: &protocol.HookDaemon{Version: Version}})
	default:
		f.publish(protocol.HookEvent{Type: protocol.HookDaemonConfigError, Daemon: &protocol.HookDaemon{Version: Version, Error: problem}})
	}
}

func (f *hostEvents) checkBudgets(now time.Time) {
	today := now.UTC().Format(time.DateOnly)
	for _, c := range f.d.cloud.Budgets(now) {
		if c.Budget.DailyUSD <= 0 {
			continue
		}
		used := 100 * c.Budget.SpentUSD / c.Budget.DailyUSD
		for _, step := range protocol.CloudBudgetSteps {
			// The margin absorbs the rounding of the sums.
			if used+1e-9 >= float64(step) {
				c.Percent = step
			}
		}
		f.mu.Lock()
		last := f.state.Budgets[c.Provider]
		news := c.Percent > 0 && (last.Day != today || c.Percent > last.Percent)
		if news {
			f.state.Budgets[c.Provider] = reportedBudget{Day: today, Percent: c.Percent}
		}
		f.mu.Unlock()
		if news {
			f.budgetEvent(c)
		}
	}
}

// checkAuth looks for accesses that end soon or have ended.
func (f *hostEvents) checkAuth(now time.Time) {
	type access struct {
		protocol.HookAuth
		from time.Time
	}
	var list []access
	principals, err := f.d.store.ListPrincipals()
	if err != nil {
		f.d.logger().Warn("look for accesses that end soon", "error", err)
		return
	}
	for _, p := range principals {
		// One that ended long ago is no news, and stays in the list of devices until somebody removes it.
		if p.ExpiresAt != nil && now.Sub(*p.ExpiresAt) < authNotice {
			list = append(list, access{protocol.HookAuth{Kind: protocol.AuthDevice, ID: p.ID, Name: "the access of " + p.Name, ExpiresAt: p.ExpiresAt}, p.CreatedAt})
		}
	}
	expires, refused := f.d.pulls.signIn()
	gitHub := protocol.HookAuth{Kind: protocol.AuthGitHub, ID: protocol.AuthGitHub, Name: "the sign-in to GitHub", Error: refused}
	if !expires.IsZero() {
		gitHub.ExpiresAt = &expires
	}
	list = append(list, access{HookAuth: gitHub})

	var news []protocol.HookEvent
	f.mu.Lock()
	f.auth = nil
	here := map[string]bool{}
	for _, a := range list {
		notice := authNotice
		if !a.from.IsZero() && a.ExpiresAt != nil {
			notice = min(notice, a.ExpiresAt.Sub(a.from)/4)
		}
		typ := ""
		switch {
		case a.Error != "", a.ExpiresAt != nil && !now.Before(*a.ExpiresAt):
			typ = protocol.HookAuthExpired
		case a.ExpiresAt != nil && a.ExpiresAt.Sub(now) <= notice:
			typ = protocol.HookAuthExpiring
		default:
			continue
		}
		here[a.ID] = true
		f.auth = append(f.auth, a.HookAuth)
		if f.state.Auth[a.ID] != typ {
			f.state.Auth[a.ID] = typ
			news = append(news, protocol.HookEvent{Type: typ, Auth: &a.HookAuth})
		}
	}
	// One that was renewed is reported again the next time.
	maps.DeleteFunc(f.state.Auth, func(id, _ string) bool { return !here[id] })
	f.mu.Unlock()
	for _, ev := range news {
		f.publish(ev)
	}
}

// AutoUpdateChanged hears from the updater of this daemon what it does.
func (d *Daemon) AutoUpdateChanged(st protocol.AutoUpdateStatus) { d.hostEvents.updateChanged(st) }

// updateChanged reports the download of a newer version, and that it failed, once for each version. How the change itself ends is an event of the rollout.
func (f *hostEvents) updateChanged(st protocol.AutoUpdateStatus) {
	f.mu.Lock()
	before, _ := json.Marshal(f.state)
	installing := f.update != nil && f.update.State == protocol.AutoUpdateInstalling
	f.update = &st
	typ, about := "", &protocol.HookDaemon{Version: Version, NextVersion: st.Latest}
	switch {
	case st.State == protocol.AutoUpdateInstalling && f.state.UpdateStarted != st.Latest:
		typ, f.state.UpdateStarted = protocol.HookDaemonUpdateStarted, st.Latest
	case st.State == protocol.AutoUpdateError && installing && f.state.UpdateFailed != st.Latest:
		typ, f.state.UpdateFailed = protocol.HookDaemonUpdateFailed, st.Latest
		about.Error = eventError(st.Detail)
	}
	f.mu.Unlock()
	if typ != "" {
		f.publish(protocol.HookEvent{Type: typ, Daemon: about})
		f.save(before)
	}
}

// budgetEvent publishes what the nodes of a provider cost.
func (f *hostEvents) budgetEvent(c protocol.HookCloud) {
	b := c.Budget
	f.publish(protocol.HookEvent{Type: protocol.HookCloudBudget, Cloud: &c, Budget: &protocol.HookBudget{SpentUSD: b.SpentUSD, HourlyUSD: b.HourlyUSD, DailyUSD: b.DailyUSD}})
}

// cloudEvent publishes what happened to a cloud node.
func (f *hostEvents) cloudEvent(eventType string, c protocol.HookCloud) {
	c.Error, c.Missing = eventError(c.Error), eventError(c.Missing)
	f.publish(protocol.HookEvent{Type: eventType, Cloud: &c})
}

// swarmEvent publishes an entry of the swarm log, and with stop that the budget of the swarm is used up. The caller can hold the lock of a session.
func (f *hostEvents) swarmEvent(ev protocol.SwarmEvent, stop *protocol.TurnLimit) {
	s := &protocol.HookSwarm{SwarmID: ev.SwarmID, LeadSessionID: ev.CallerSessionID, TaskID: ev.TaskID, Title: ev.Title, WorkerSessionID: ev.SessionID, WorkerHost: ev.Host, Detail: eventError(ev.Detail)}
	out := protocol.HookEvent{Swarm: s}
	switch {
	case stop != nil:
		out.Type, s.Budget, s.Detail = protocol.HookSwarmBudgetHit, stop, stop.Text()
	case ev.Kind == protocol.SwarmTaskStarted:
		out.Type = protocol.HookSwarmWorkerSpawned
	case ev.Kind == protocol.SwarmTaskFinished, ev.Kind == protocol.SwarmTaskFailed, ev.Kind == protocol.SwarmTaskCanceled, ev.Kind == protocol.SwarmTaskStopped:
		out.Type, s.Outcome = protocol.HookSwarmWorkerFinished, ev.Kind
	case ev.Kind == protocol.SwarmTaskWaiting:
		// Many tasks of a swarm wait for the same reason, which is news once.
		key := [2]string{ev.SwarmID, ev.Detail}
		f.mu.Lock()
		told := f.waiting[key]
		if len(f.waiting) >= maxSwarmReasons {
			clear(f.waiting)
		}
		f.waiting[key] = true
		f.mu.Unlock()
		if told {
			return
		}
		out.Type = protocol.HookPlacementQueued
		out.Placement = &protocol.HookPlacement{Title: ev.Title, QueuedAt: &ev.At, Reasons: []string{strings.TrimRight(s.Detail, ".")}}
	default:
		return
	}
	f.publish(out)
}

// placementWork is new work that this daemon finds a host for.
type placementWork struct {
	f *hostEvents
	protocol.HookPlacement
}

func (f *hostEvents) place(req protocol.CreateWorkspaceRequest, provider string) *placementWork {
	w := &placementWork{f: f, HookPlacement: protocol.HookPlacement{Key: req.IdempotencyKey, Title: req.Title, Provider: provider}}
	if s := req.InitialSession; s != nil && s.Title != "" {
		w.Title = s.Title
	}
	return w
}

// queued notes that the work waits. The reasons change with the load of the hosts, so only the first ones are an event.
func (w *placementWork) queued(reasons []string) {
	w.f.mu.Lock()
	w.Reasons = reasons
	first := w.QueuedAt == nil
	if first {
		w.QueuedAt = new(time.Now().UTC())
		w.f.queue = append(w.f.queue, w)
	}
	p := w.HookPlacement
	w.f.mu.Unlock()
	if first {
		w.f.publish(protocol.HookEvent{Type: protocol.HookPlacementQueued, Placement: &p})
	}
}

func (w *placementWork) chosen(host, why string) {
	w.f.mu.Lock()
	defer w.f.mu.Unlock()
	w.ChosenHost, w.Why = host, why
}

// done reports how the search for a host ended. When the client is gone, the host that was chosen still counts: the client asks for the work again under the same key, and gets it from there.
func (w *placementWork) done(resp protocol.CreateWorkspaceResponse, err error, gone bool) {
	w.f.mu.Lock()
	w.f.queue = slices.DeleteFunc(w.f.queue, func(o *placementWork) bool { return o == w })
	p := w.HookPlacement
	w.f.mu.Unlock()
	p.Reasons = nil
	typ := protocol.HookPlacementDispatched
	switch {
	case err != nil && !gone:
		typ, p.Error = protocol.HookPlacementFailed, eventError(err.Error())
	case p.ChosenHost == "":
		return
	}
	p.WorkspaceID = resp.Workspace.ID
	if resp.Session != nil {
		p.SessionID = resp.Session.ID
	}
	w.f.publish(protocol.HookEvent{Type: typ, Placement: &p})
}

// details is the state behind the events.
func (f *hostEvents) details(ctx context.Context) protocol.HostDetails {
	var out protocol.HostDetails
	out.Providers, _ = f.providers(ctx)
	if st, err := f.d.cloud.Status(); err == nil {
		out.CloudNodes = st.Nodes
	}
	out.CloudBudgets = f.d.cloud.Budgets(time.Now())
	for _, sw := range f.d.sessions.Swarms() {
		_, queued, running, done := f.d.sessions.SwarmState(sw.ID)
		s := protocol.SwarmSummary{SwarmID: sw.ID, LeadSessionID: sw.CallerSessionID, Queued: len(queued), Running: len(running), Done: done, Budget: f.d.sessions.SwarmBudget(sw.ID)}
		if len(queued) > 0 {
			s.Waiting = queued[0].Queued.Waiting
		}
		out.Swarms = append(out.Swarms, s)
	}
	slices.SortFunc(out.Swarms, func(a, b protocol.SwarmSummary) int { return strings.Compare(a.SwarmID, b.SwarmID) })
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, w := range f.queue {
		out.Queue = append(out.Queue, w.HookPlacement)
	}
	out.Update, out.ConfigError, out.Auth = f.update, f.state.ConfigError, slices.Clone(f.auth)
	return out
}
