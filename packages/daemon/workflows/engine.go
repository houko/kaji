//go:build !js

package workflows

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"github.com/yldm-ai/kaji/packages/daemon/cronwake"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

// Engine compiles and executes Paseo/Kaji YAML workflows (session, shell, condition, parallel, delay, gate steps)
// with {{var}} / ${{steps.<id>.output}} template interpolation, cron triggers, and SQLite run persistence.
type Engine struct {
	store    *store.Store
	sessions *session.Manager
	onUpdate func(protocol.WorkflowRun)

	mu              sync.Mutex
	active          map[string]context.CancelFunc
	gates           map[string]*pendingGate
	subjects        map[string]string // workflow ID + subject key -> run ID holding it
	worktrees       WorktreeFunc
	cron            *cron.Cron
	cronJobs        map[string]cron.EntryID
	hookIndex       map[string][]protocol.WorkflowSpec // lower(hook event) -> matching workflows
	hookIndexLoaded bool
	// stopWake ends the cronwake watch that catches cron triggers up after the host slept.
	stopWake context.CancelFunc
	closing  atomic.Bool
	// startedAt tells the runs of an earlier daemon from this engine's own.
	startedAt time.Time
	// holdOver is closed when the restart hold ends; nil while there is none. parked holds the runs waiting for it, and onParked hears each of them.
	holdActive  atomic.Bool
	parkedCount atomic.Int32
	holdOver    chan struct{}
	parked      map[string]bool
	onParked    func()
}

func NewEngine(st *store.Store, am *session.Manager, onUpdate func(protocol.WorkflowRun)) *Engine {
	e := &Engine{
		store:     st,
		sessions:  am,
		onUpdate:  onUpdate,
		active:    make(map[string]context.CancelFunc),
		gates:     make(map[string]*pendingGate),
		subjects:  make(map[string]string),
		parked:    make(map[string]bool),
		startedAt: time.Now(),
		cron:      cron.New(),
		cronJobs:  make(map[string]cron.EntryID),
		hookIndex: make(map[string][]protocol.WorkflowSpec),
	}
	e.cron.Start()
	wakeCtx, stopWake := context.WithCancel(context.Background())
	e.stopWake = stopWake
	go cronwake.Watch(wakeCtx, e.reconcileCron)
	e.ReloadCronTriggers()
	e.RecoverWaitingGates()
	return e
}

// Close stops workflow cron triggers and cancels active runs while preserving
// any waiting_gate checkpoints in SQLite so they resume seamlessly on restart.
func (e *Engine) Close() {
	e.closing.Store(true)
	if e.stopWake != nil {
		e.stopWake()
	}
	e.mu.Lock()
	if e.cron != nil {
		e.cron.Stop()
	}
	cancels := make([]context.CancelFunc, 0, len(e.active))
	for _, fn := range e.active {
		cancels = append(cancels, fn)
	}
	e.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

// RecoverWaitingGates rehydrates any workflow runs that were paused at a human-approval
// gate when the daemon stopped, re-registering their gate channels so ResolveGate resumes them.
func (e *Engine) RecoverWaitingGates() {
	if e.store == nil {
		return
	}
	runs, err := e.store.ListUnfinishedWorkflowRuns("")
	if err != nil {
		return
	}
	workflows, err := e.store.ListWorkflows()
	if err != nil {
		return
	}
	byID := make(map[string]protocol.WorkflowSpec, len(workflows))
	for _, wf := range workflows {
		byID[wf.ID] = wf
	}
	for _, run := range runs {
		if run.CurrentState != "" || run.Status != "waiting_gate" || run.PendingGate == nil {
			continue
		}
		wf, ok := byID[run.WorkflowID]
		startIdx := slices.IndexFunc(wf.Steps, func(st protocol.WorkflowStep) bool { return st.ID == run.PendingGate.StepID })
		if !ok || startIdx < 0 || !sameSteps(wf, run) {
			e.failRun(run, errWorkflowChanged)
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		e.mu.Lock()
		if _, already := e.active[run.ID]; already {
			e.mu.Unlock()
			cancel()
			continue
		}
		e.active[run.ID] = cancel
		e.mu.Unlock()
		go e.executeRunFrom(ctx, wf, run, startIdx)
	}
}

// reconcileCron runs each cron trigger missed while the host slept once, and re-arms the triggers after a sleep.
func (e *Engine) reconcileCron(now time.Time, slept bool) {
	e.mu.Lock()
	if e.closing.Load() {
		e.mu.Unlock()
		return
	}
	missed := cronwake.Reconcile(e.cron, e.cronJobs, now, slept)
	e.mu.Unlock()
	for _, job := range missed {
		go job.Run()
	}
}

// ReloadCronTriggers synchronizes all workflows with trigger: "cron:<expr>" into the cron scheduler and refreshes the in-memory hook trigger index.
func (e *Engine) ReloadCronTriggers() {
	if e.store == nil || e.cron == nil {
		return
	}
	e.mu.Lock()
	for wfID, entryID := range e.cronJobs {
		e.cron.Remove(entryID)
		delete(e.cronJobs, wfID)
	}
	e.mu.Unlock()

	list, err := e.store.ListWorkflows()
	if err != nil {
		return
	}
	hooks := make(map[string][]protocol.WorkflowSpec)
	for _, wf := range list {
		trig := strings.TrimSpace(wf.Trigger)
		if name, ok := cutPrefixFold(trig, "hook:"); ok {
			if key := strings.ToLower(strings.TrimSpace(name)); key != "" {
				hooks[key] = append(hooks[key], wf)
			}
			continue
		}
		if !strings.HasPrefix(strings.ToLower(trig), "cron:") {
			continue
		}
		expr := strings.TrimSpace(trig[5:])
		if expr == "" {
			continue
		}
		id := wf.ID
		cwd := wf.Cwd
		entryID, err := e.cron.AddFunc(expr, func() {
			_, _ = e.Run(id, cwd, nil)
		})
		if err == nil {
			e.mu.Lock()
			e.cronJobs[id] = entryID
			e.mu.Unlock()
		}
	}
	e.mu.Lock()
	e.hookIndex = hooks
	e.hookIndexLoaded = true
	e.mu.Unlock()
}

func (e *Engine) syncWorkflowTriggers(wf protocol.WorkflowSpec) {
	e.mu.Lock()
	if e.cron != nil {
		if oldID, ok := e.cronJobs[wf.ID]; ok {
			e.cron.Remove(oldID)
			delete(e.cronJobs, wf.ID)
		}
	}
	if e.hookIndexLoaded {
		e.removeHookIndexLocked(wf.ID)
	}
	e.mu.Unlock()

	trig := strings.TrimSpace(wf.Trigger)
	if name, ok := cutPrefixFold(trig, "hook:"); ok {
		if key := strings.ToLower(strings.TrimSpace(name)); key != "" {
			e.mu.Lock()
			if e.hookIndexLoaded {
				if e.hookIndex == nil {
					e.hookIndex = make(map[string][]protocol.WorkflowSpec)
				}
				e.hookIndex[key] = append(e.hookIndex[key], wf)
			}
			e.mu.Unlock()
		}
		return
	}
	if e.cron != nil && strings.HasPrefix(strings.ToLower(trig), "cron:") {
		if expr := strings.TrimSpace(trig[5:]); expr != "" {
			id, cwd := wf.ID, wf.Cwd
			if entryID, err := e.cron.AddFunc(expr, func() { _, _ = e.Run(id, cwd, nil) }); err == nil {
				e.mu.Lock()
				e.cronJobs[id] = entryID
				e.mu.Unlock()
			}
		}
	}
}

func (e *Engine) removeHookIndexLocked(workflowID string) {
	for key, list := range e.hookIndex {
		filtered := list[:0]
		for _, wf := range list {
			if wf.ID != workflowID {
				filtered = append(filtered, wf)
			}
		}
		if len(filtered) == 0 {
			delete(e.hookIndex, key)
		} else {
			e.hookIndex[key] = filtered
		}
	}
}

// ParseYAML compiles a YAML document into a validated WorkflowSpec: either a linear `steps` list or a state machine with `initial` and `states` (a `steps` mapping is accepted as `states`, as in Paseo).
func ParseYAML(src string) (protocol.WorkflowSpec, error) {
	var wf protocol.WorkflowSpec
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		return wf, fmt.Errorf("parse workflow yaml: %w", err)
	}
	if len(doc.Content) == 1 && doc.Content[0].Kind == yaml.MappingNode {
		root := doc.Content[0]
		hasStates := false
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value == "states" {
				hasStates = true
			}
		}
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value == "steps" && root.Content[i+1].Kind == yaml.MappingNode && !hasStates {
				root.Content[i].Value = "states"
			}
		}
	}
	if err := doc.Decode(&wf); err != nil {
		return wf, fmt.Errorf("parse workflow yaml: %w", err)
	}
	if err := normalizeSpec(&wf); err != nil {
		return wf, err
	}
	wf.YAMLSource = src
	return wf, nil
}

// normalizeSpec fills IDs, names, and step kinds and validates the workflow.
func normalizeSpec(wf *protocol.WorkflowSpec) error {
	if strings.TrimSpace(wf.Name) == "" && strings.TrimSpace(wf.ID) != "" {
		wf.Name = wf.ID
	}
	if strings.TrimSpace(wf.ID) == "" {
		wf.ID = "wf-" + uuid.NewString()[:8]
	}
	if strings.TrimSpace(wf.Name) == "" {
		wf.Name = wf.ID
	}
	if isMachine(*wf) {
		return normalizeMachine(wf)
	}
	if len(wf.Steps) == 0 {
		return errors.New("workflow must define at least one step")
	}
	for i := range wf.Steps {
		if wf.Steps[i].ID == "" {
			wf.Steps[i].ID = fmt.Sprintf("step_%d", i+1)
		}
		if wf.Steps[i].Name == "" {
			wf.Steps[i].Name = wf.Steps[i].ID
		}
		if wf.Steps[i].Kind == "" {
			if wf.Steps[i].Command != "" {
				wf.Steps[i].Kind = "shell"
			} else {
				wf.Steps[i].Kind = "session"
			}
		}
	}
	return nil
}

func (e *Engine) List() ([]protocol.WorkflowSpec, error) {
	return e.store.ListWorkflows()
}

func (e *Engine) Save(wf protocol.WorkflowSpec) (protocol.WorkflowSpec, error) {
	if strings.TrimSpace(wf.YAMLSource) != "" && len(wf.Steps) == 0 && len(wf.States) == 0 {
		parsed, err := ParseYAML(wf.YAMLSource)
		if err != nil {
			return protocol.WorkflowSpec{}, err
		}
		if wf.ID != "" {
			parsed.ID = wf.ID
		}
		if wf.Cwd != "" {
			parsed.Cwd = wf.Cwd
		}
		wf = parsed
	} else if err := normalizeSpec(&wf); err != nil {
		return protocol.WorkflowSpec{}, err
	}
	trig := strings.TrimSpace(wf.Trigger)
	preset, _, isWebhook := protocol.ParseWorkflowWebhookTrigger(trig)
	if !isWebhook && strings.HasPrefix(strings.ToLower(trig), protocol.WorkflowWebhookTriggerPrefix) {
		return protocol.WorkflowSpec{}, fmt.Errorf("invalid webhook trigger %q (expected webhook:<%s>[:<event>,...])", trig, strings.Join(protocol.WebhookPresets, "|"))
	}
	saved, err := e.store.SaveWorkflow(wf)
	if err != nil {
		return saved, err
	}
	e.syncWorkflowTriggers(saved)
	// A webhook trigger gets an inbound endpoint (its id and secret survive edits); any other trigger drops it.
	if isWebhook {
		_, err = e.store.EnsureWebhookEndpoint(protocol.WebhookTargetWorkflow, saved.ID, preset)
	} else {
		err = e.store.DeleteWebhookEndpoint(protocol.WebhookTargetWorkflow, saved.ID)
	}
	return saved, err
}

// Delete deletes a workflow with its history. A run that goes on may finish; one that was queued never starts, which clients learn as its cancellation.
func (e *Engine) Delete(id string) error {
	// Under the lock that startNextQueued claims under, so no run both starts and counts as canceled.
	e.mu.Lock()
	runs, err := e.store.ListWorkflowRuns(id, 200)
	if err == nil {
		err = e.store.DeleteWorkflow(id)
	}
	var queued []protocol.WorkflowRun
	for _, run := range runs {
		if _, claimed := e.active[run.ID]; run.Status == "queued" && !claimed {
			queued = append(queued, run)
		}
	}
	e.mu.Unlock()
	if err == nil {
		now := time.Now().UTC()
		for _, run := range queued {
			run.Status, run.FinishedAt = "canceled", &now
			e.notify(run)
		}
		e.mu.Lock()
		if e.cron != nil {
			if entryID, ok := e.cronJobs[id]; ok {
				e.cron.Remove(entryID)
				delete(e.cronJobs, id)
			}
		}
		if e.hookIndexLoaded {
			e.removeHookIndexLocked(id)
		}
		e.mu.Unlock()
		err = e.store.DeleteWebhookEndpoint(protocol.WebhookTargetWorkflow, id)
	}
	return err
}

func (e *Engine) ListRuns(workflowID string, limit int) ([]protocol.WorkflowRun, error) {
	return e.store.ListWorkflowRuns(workflowID, limit)
}

// Run starts asynchronous execution of a saved workflow and immediately returns the initial WorkflowRun.
func (e *Engine) Run(workflowID, cwd string, vars map[string]string) (protocol.WorkflowRun, error) {
	wf, ok, err := e.store.GetWorkflow(workflowID)
	if err != nil {
		return protocol.WorkflowRun{}, err
	}
	if !ok {
		return protocol.WorkflowRun{}, fmt.Errorf("workflow %q not found", workflowID)
	}
	if cwd == "" {
		cwd = wf.Cwd
	}
	mergedVars := make(map[string]string, len(wf.Variables)+len(vars))
	for k, v := range wf.Variables {
		mergedVars[k] = v
	}
	for k, v := range vars {
		mergedVars[k] = v
	}
	if err := resolveInputs(wf, mergedVars); err != nil {
		return protocol.WorkflowRun{}, err
	}
	if isMachine(wf) {
		return e.startMachineRun(wf, cwd, mergedVars)
	}

	steps := make([]protocol.WorkflowStepRun, len(wf.Steps))
	for i, st := range wf.Steps {
		steps[i] = protocol.WorkflowStepRun{
			StepID: st.ID,
			Name:   st.Name,
			Kind:   st.Kind,
			Status: "pending",
		}
	}
	run := protocol.WorkflowRun{
		ID:         "wfrun-" + uuid.NewString()[:8],
		WorkflowID: wf.ID,
		Name:       wf.Name,
		Status:     "running",
		Cwd:        cwd,
		Variables:  mergedVars,
		Steps:      steps,
		StartedAt:  time.Now().UTC(),
	}
	if err := e.store.SaveWorkflowRun(run); err != nil {
		return protocol.WorkflowRun{}, err
	}
	if e.onUpdate != nil {
		e.onUpdate(run)
	}

	ctx, cancel := context.WithCancel(context.Background())
	e.mu.Lock()
	e.active[run.ID] = cancel
	e.mu.Unlock()

	go e.executeRun(ctx, wf, run)
	return run, nil
}

func (e *Engine) Cancel(runID string) error {
	e.mu.Lock()
	cancel, ok := e.active[runID]
	if ok {
		e.mu.Unlock()
		cancel()
		return nil
	}
	// A queued run is not executing yet; cancel it in place. This holds the lock startNextQueued claims under, so the run cannot start between the status check and the save.
	run, found, err := e.store.GetWorkflowRun(runID)
	if err != nil || !found || run.Status != "queued" {
		e.mu.Unlock()
		return fmt.Errorf("workflow run %q is not active", runID)
	}
	now := time.Now().UTC()
	run.Status = "canceled"
	run.FinishedAt = &now
	err = e.store.SaveWorkflowRun(run)
	e.mu.Unlock()
	if err != nil {
		return err
	}
	e.notify(run)
	return nil
}

// ResolveGate resolves a waiting human-approval gate step on a running workflow.
func (e *Engine) ResolveGate(runID, choice string) error {
	return e.ResolveGateWithNote(runID, choice, "", "")
}

// ResolveGateWithNote resolves a pending gate with a choice plus an optional note and actor. State-machine gates accept only their declared choices (by ID, or case-insensitively by ID or label).
func (e *Engine) ResolveGateWithNote(runID, choice, note, actor string) error {
	e.mu.Lock()
	pg, ok := e.gates[runID]
	e.mu.Unlock()
	if !ok {
		return fmt.Errorf("workflow run %q has no pending gate", runID)
	}
	choice = strings.TrimSpace(choice)
	if pg.choices != nil {
		id, valid := matchGateChoice(pg.choices, choice)
		if !valid {
			ids := make([]string, len(pg.choices))
			for i, c := range pg.choices {
				ids[i] = c.ID
			}
			return fmt.Errorf("choice %q is not one of %s", choice, strings.Join(ids, ", "))
		}
		choice = id
	}
	select {
	case pg.ch <- gateResolution{choice: choice, note: strings.TrimSpace(note), actor: strings.TrimSpace(actor)}:
		return nil
	default:
		return fmt.Errorf("workflow run %q gate already resolved", runID)
	}
}

// WaitingSession returns the session whose turn run waits for, when that is all it does: the run then goes on after a daemon restart if the turn does. A session inside a condition or parallel step does not count, since such a step starts over.
func WaitingSession(run protocol.WorkflowRun) string {
	for i := len(run.Steps) - 1; i >= 0; i-- {
		st := run.Steps[i]
		if st.Status == "running" && st.Kind == "session" && st.FinishedAt == nil {
			return st.SessionID
		}
	}
	return ""
}

// SetRestartHold switches the restart hold: while it holds, a run stops before its next step (see Parked) instead of starting work the restart would cut short. Steps already running are not touched.
func (e *Engine) SetRestartHold(hold bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case hold && e.holdOver == nil:
		e.holdOver = make(chan struct{})
		e.holdActive.Store(true)
	case !hold && e.holdOver != nil:
		close(e.holdOver)
		e.holdOver = nil
		e.holdActive.Store(false)
	}
}

// OnParked sets the callback that hears each run the restart hold stops, once Parked reports it.
func (e *Engine) OnParked(fn func()) {
	e.mu.Lock()
	e.onParked = fn
	e.mu.Unlock()
}

// Parked reports whether the run waits for the end of the restart hold before its next step.
func (e *Engine) Parked(runID string) bool {
	if e.parkedCount.Load() == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.parked[runID]
}

// waitRestartHold parks the run while a restart hold is in effect; it returns false when ctx ends first.
func (e *Engine) waitRestartHold(ctx context.Context, runID string) bool {
	if !e.holdActive.Load() && e.parkedCount.Load() == 0 {
		return ctx.Err() == nil
	}
	for {
		e.mu.Lock()
		over := e.holdOver
		if over == nil {
			if _, ok := e.parked[runID]; ok {
				delete(e.parked, runID)
				e.parkedCount.Store(int32(len(e.parked)))
			}
			e.mu.Unlock()
			return ctx.Err() == nil
		}
		parked := e.parked[runID]
		if !parked {
			e.parked[runID] = true
			e.parkedCount.Store(int32(len(e.parked)))
		}
		onParked := e.onParked
		e.mu.Unlock()
		if !parked && onParked != nil {
			onParked()
		}
		select {
		case <-over:
		case <-ctx.Done():
			e.mu.Lock()
			if _, ok := e.parked[runID]; ok {
				delete(e.parked, runID)
				e.parkedCount.Store(int32(len(e.parked)))
			}
			e.mu.Unlock()
			return false
		}
	}
}

// RecoverStepRuns takes up the linear runs the previous daemon left running: a run waiting for a session whose turn outlived that daemon waits on, a run between two steps continues with the next one, and any other fails, since repeating a step that was cut short may not be safe. The owner calls it once, together with RecoverMachineRuns.
func (e *Engine) RecoverStepRuns() {
	if e.store == nil {
		return
	}
	runs, err := e.store.ListUnfinishedWorkflowRuns("")
	if err != nil {
		return
	}
	for _, run := range runs {
		if run.CurrentState != "" || run.Status != "running" || run.StartedAt.After(e.startedAt) {
			continue
		}
		e.mu.Lock()
		_, already := e.active[run.ID]
		e.mu.Unlock()
		if already {
			continue
		}
		wf, ok, err := e.store.GetWorkflow(run.WorkflowID)
		if idx, resumable := e.resumableStep(run); err == nil && ok && resumable && sameSteps(wf, run) {
			ctx, cancel := context.WithCancel(context.Background())
			e.mu.Lock()
			e.active[run.ID] = cancel
			e.mu.Unlock()
			if e.onUpdate != nil {
				e.onUpdate(run)
			}
			go e.executeRunFrom(ctx, wf, run, idx)
			continue
		}
		e.failRun(run, errRunInterrupted)
	}
}

var (
	errRunInterrupted  = errors.New("the daemon stopped before the workflow run finished")
	errWorkflowChanged = errors.New("the steps of the workflow changed while the run waited, so it cannot go on after the daemon restarted")
)

// failRun ends a linear run of the previous daemon that this one cannot continue.
func (e *Engine) failRun(run protocol.WorkflowRun, reason error) {
	now := time.Now().UTC()
	for i := range run.Steps {
		if st := &run.Steps[i]; st.Status == "running" || st.Status == "waiting" {
			st.Status, st.Error, st.FinishedAt = "failed", reason.Error(), &now
		}
	}
	run.Status, run.Error, run.FinishedAt, run.PendingGate = "failed", reason.Error(), &now, nil
	_ = e.store.SaveWorkflowRun(run)
	e.notify(run)
}

// resumableStep returns the step a linear run left running continues with.
func (e *Engine) resumableStep(run protocol.WorkflowRun) (int, bool) {
	for i, st := range run.Steps {
		switch {
		case st.Status == "running" && st.Kind == "session" && st.SessionID != "":
			// The session manager settled every turn that ended with the previous daemon, so a running session is still at this step.
			ag, ok := e.sessions.Get(st.SessionID)
			return i, ok && ag.Status == protocol.SessionStatusRunning
		case st.Status == "pending":
			// Every step before it is settled and it has not started.
			return i, true
		case st.Status == "running", st.Status == "failed":
			return 0, false
		}
	}
	return 0, false
}

// sameSteps reports whether wf still has the steps run was started with.
func sameSteps(wf protocol.WorkflowSpec, run protocol.WorkflowRun) bool {
	return slices.EqualFunc(wf.Steps, run.Steps, func(a protocol.WorkflowStep, b protocol.WorkflowStepRun) bool {
		return a.ID == b.StepID && a.Kind == b.Kind
	})
}

func (e *Engine) executeRun(ctx context.Context, wf protocol.WorkflowSpec, run protocol.WorkflowRun) {
	e.executeRunFrom(ctx, wf, run, 0)
}

func (e *Engine) executeRunFrom(ctx context.Context, wf protocol.WorkflowSpec, run protocol.WorkflowRun, startIdx int) {
	// The caller of Run still reads the run it got.
	run.Steps = slices.Clone(run.Steps)
	defer func() {
		e.mu.Lock()
		delete(e.active, run.ID)
		delete(e.gates, run.ID)
		e.mu.Unlock()
	}()

	outputs := make(map[string]string)
	exitCodes := make(map[string]int)
	// Hydrate completed predecessor step outputs for checkpoint resumption.
	for i := 0; i < startIdx && i < len(run.Steps); i++ {
		outputs[run.Steps[i].StepID] = run.Steps[i].Output
		exitCodes[run.Steps[i].StepID] = run.Steps[i].ExitCode
	}

	persist := func() {
		_ = e.store.SaveWorkflowRun(run)
		if e.onUpdate != nil {
			e.onUpdate(run)
		}
	}

	var runErr error
	for i := startIdx; i < len(wf.Steps); i++ {
		step := wf.Steps[i]
		// A session the previous daemon started for this step goes on.
		sessionID := run.Steps[i].SessionID
		if sessionID == "" && !e.waitRestartHold(ctx, run.ID) && e.closing.Load() {
			// The next daemon continues with this step.
			return
		}
		if ctx.Err() != nil {
			runErr = ctx.Err()
			break
		}
		if step.Kind == "gate" {
			stepRes, err := e.runGateStep(ctx, &run, i, step, outputs, exitCodes, persist)
			if err != nil && errors.Is(err, context.Canceled) && e.closing.Load() {
				// Graceful daemon shutdown: keep waiting_gate persisted for recovery on next boot.
				return
			}
			run.Steps[i] = stepRes
			run.PendingGate = nil
			run.Status = "running"
			outputs[step.ID] = stepRes.Output
			exitCodes[step.ID] = stepRes.ExitCode
			persist()
			if err != nil {
				runErr = err
				break
			}
			continue
		}
		if sessionID == "" {
			run.Steps[i].Status, run.Steps[i].StartedAt = "running", time.Now().UTC()
			persist()
		}
		stepRes, err := e.runStep(ctx, run.Cwd, step, run.Variables, outputs, exitCodes, sessionID, func(id string) {
			run.Steps[i].SessionID = id
			persist()
		})
		if ctx.Err() != nil && e.closing.Load() && (err != nil || run.Steps[i].SessionID != "") {
			// The next daemon settles the step: a session's turn may outlive this one, and any other step was cut short.
			return
		}
		stepRes.StartedAt = run.Steps[i].StartedAt
		run.Steps[i] = stepRes
		outputs[step.ID] = stepRes.Output
		exitCodes[step.ID] = stepRes.ExitCode
		persist()
		if err != nil {
			runErr = err
			break
		}
	}

	now := time.Now().UTC()
	run.FinishedAt = &now
	run.PendingGate = nil
	switch {
	case errors.Is(runErr, context.Canceled):
		run.Status = "canceled"
	case runErr != nil:
		run.Status = "failed"
		run.Error = runErr.Error()
	default:
		run.Status = "completed"
	}
	persist()
}

func (e *Engine) runGateStep(
	ctx context.Context,
	run *protocol.WorkflowRun,
	stepIdx int,
	step protocol.WorkflowStep,
	outputs map[string]string,
	exitCodes map[string]int,
	persist func(),
) (protocol.WorkflowStepRun, error) {
	choices := make([]string, 0, len(step.Choices))
	for _, c := range step.Choices {
		choices = append(choices, c.ID)
	}
	if len(choices) == 0 {
		choices = []string{"Approve", "Reject"}
	}
	prompt := interpolate(step.Prompt, run.Variables, outputs, exitCodes)
	if prompt == "" {
		prompt = "Approve step: " + step.Name
	}
	sr := protocol.WorkflowStepRun{
		StepID:    step.ID,
		Name:      step.Name,
		Kind:      "gate",
		Status:    "waiting",
		StartedAt: time.Now().UTC(),
	}
	run.Steps[stepIdx] = sr
	run.Status = "waiting_gate"
	run.PendingGate = &protocol.WorkflowGateState{
		StepID:  step.ID,
		Prompt:  prompt,
		Choices: choices,
	}

	pg := &pendingGate{ch: make(chan gateResolution, 1)}
	e.mu.Lock()
	e.gates[run.ID] = pg
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.gates, run.ID)
		e.mu.Unlock()
	}()
	persist()

	stepCtx := ctx
	var cancel context.CancelFunc
	if step.TimeoutS > 0 {
		stepCtx, cancel = context.WithTimeout(ctx, time.Duration(step.TimeoutS)*time.Second)
		defer cancel()
	}

	select {
	case res := <-pg.ch:
		choice := res.choice
		now := time.Now().UTC()
		sr.FinishedAt = &now
		sr.Output = choice
		low := strings.ToLower(choice)
		if low == "reject" || low == "deny" || low == "cancel" || low == "abort" {
			sr.Status = "failed"
			sr.Error = "rejected at gate: " + choice
			sr.ExitCode = 1
			return sr, errors.New(sr.Error)
		}
		sr.Status = "completed"
		sr.ExitCode = 0
		return sr, nil
	case <-stepCtx.Done():
		now := time.Now().UTC()
		sr.FinishedAt = &now
		sr.Status = "failed"
		sr.Error = stepCtx.Err().Error()
		sr.ExitCode = 1
		return sr, stepCtx.Err()
	}
}

// runStep runs one step. sessionID is the session that already works on a session step; started hears the session a step creates, and is nil for a step inside another one.
func (e *Engine) runStep(
	ctx context.Context,
	defaultCwd string,
	step protocol.WorkflowStep,
	vars map[string]string,
	outputs map[string]string,
	exitCodes map[string]int,
	sessionID string,
	started func(sessionID string),
) (protocol.WorkflowStepRun, error) {
	sr := protocol.WorkflowStepRun{
		StepID:    step.ID,
		Name:      step.Name,
		Kind:      step.Kind,
		Status:    "running",
		StartedAt: time.Now().UTC(),
	}
	cwd := step.Cwd
	if cwd == "" {
		cwd = defaultCwd
	}
	stepCtx := ctx
	var cancel context.CancelFunc
	// The time of a delay is how long it waits, not a limit on it.
	if step.TimeoutS > 0 && step.Kind != "delay" {
		stepCtx, cancel = context.WithTimeout(ctx, time.Duration(step.TimeoutS)*time.Second)
		defer cancel()
	}

	finish := func(status string, err error) (protocol.WorkflowStepRun, error) {
		now := time.Now().UTC()
		sr.FinishedAt = &now
		sr.Status = status
		if err != nil {
			sr.Error = err.Error()
		}
		return sr, err
	}

	switch step.Kind {
	case "shell":
		cmdStr := interpolate(step.Command, vars, outputs, exitCodes)
		out, err := runShell(stepCtx, shellCommand(stepCtx, cmdStr, cwd))
		sr.Output = out
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				sr.ExitCode = ee.ExitCode()
			} else {
				sr.ExitCode = 1
			}
			if stepCtx.Err() != nil {
				err = stepCtx.Err()
			}
			return finish("failed", err)
		}
		sr.ExitCode = 0
		return finish("completed", nil)

	case "session":
		if sessionID == "" {
			prompt := interpolate(step.Prompt, vars, outputs, exitCodes)
			prov := step.Provider
			if prov == "" {
				prov = "demo"
			}
			ag, err := e.sessions.Create(protocol.CreateSessionRequest{
				Cwd: cwd,
				Config: protocol.SessionConfig{
					Provider: prov,
					Model:    step.Model,
					Mode:     step.Mode,
					Title:    "Workflow · " + step.Name,
					Labels:   map[string]string{LabelWorkflowState: step.ID},
				},
				Prompt: prompt,
			})
			if err != nil {
				return finish("failed", err)
			}
			sessionID = ag.ID
			if started != nil {
				started(sessionID)
			}
		}
		sr.SessionID = sessionID
		res, err := e.sessions.WaitForFinish(stepCtx, sessionID)
		if err != nil {
			return finish("failed", err)
		}
		if res.TimedOut {
			if !e.closing.Load() {
				_ = e.sessions.Abort(sessionID)
			}
			return finish("failed", stepCtx.Err())
		}
		sr.Output = strings.TrimSpace(res.LastMessage)
		if res.Session.Status == protocol.SessionStatusError {
			return finish("failed", errors.New(res.Session.LastError))
		}
		if res.Canceled {
			return finish("failed", errSessionStopped)
		}
		return finish("completed", nil)

	case "condition":
		cond := interpolate(step.Condition, vars, outputs, exitCodes)
		branch := step.Else
		if evalSimpleCondition(cond) {
			branch = step.Then
		}
		if len(branch) == 0 {
			return finish("skipped", nil)
		}
		var lastOut string
		for _, sub := range branch {
			subRes, err := e.runStep(stepCtx, cwd, sub, vars, outputs, exitCodes, "", nil)
			outputs[sub.ID] = subRes.Output
			exitCodes[sub.ID] = subRes.ExitCode
			lastOut = subRes.Output
			if err != nil {
				sr.Output = lastOut
				return finish("failed", err)
			}
		}
		sr.Output = lastOut
		return finish("completed", nil)

	case "parallel":
		type branch struct {
			outputs   map[string]string
			exitCodes map[string]int
			err       error
		}
		// Every branch reads the results from before this step and adds its own to its copy.
		branches := make([]branch, len(step.Branches))
		var wg sync.WaitGroup
		for i, sub := range step.Branches {
			b := &branches[i]
			b.outputs, b.exitCodes = maps.Clone(outputs), maps.Clone(exitCodes)
			wg.Go(func() {
				res, err := e.runStep(stepCtx, cwd, sub, vars, b.outputs, b.exitCodes, "", nil)
				b.outputs[sub.ID], b.exitCodes[sub.ID], b.err = res.Output, res.ExitCode, err
			})
		}
		wg.Wait()
		var firstErr error
		var parts []string
		for i, b := range branches {
			maps.Copy(outputs, b.outputs)
			maps.Copy(exitCodes, b.exitCodes)
			id := step.Branches[i].ID
			if out := b.outputs[id]; out != "" {
				parts = append(parts, id+": "+out)
			}
			if firstErr == nil {
				firstErr = b.err
			}
		}
		sr.Output = strings.Join(parts, "\n")
		if firstErr != nil {
			return finish("failed", firstErr)
		}
		return finish("completed", nil)

	case "delay":
		secs := step.TimeoutS
		if secs <= 0 {
			secs = 1
		}
		select {
		case <-stepCtx.Done():
			return finish("failed", stepCtx.Err())
		case <-time.After(time.Duration(secs) * time.Second):
			sr.Output = fmt.Sprintf("waited %ds", secs)
			return finish("completed", nil)
		}

	default:
		return finish("failed", fmt.Errorf("unsupported workflow step kind %q", step.Kind))
	}
}

// shellCommand prepares a shell step in its own process group, so that the end of ctx stops everything the command started.
func shellCommand(ctx context.Context, command, cwd string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = cwd
	providers.IsolateProcessGroup(cmd)
	cmd.Cancel = func() error {
		providers.KillProcessGroup(cmd)
		return nil
	}
	// A process the command left running may hold its output open.
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// runShell runs a command of shellCommand and returns its output. A process it left in the background does not make it fail.
func runShell(ctx context.Context, cmd *exec.Cmd) (string, error) {
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil {
		err = nil
	}
	return strings.TrimSpace(out.String()), err
}

// interpolate renders a linear workflow template against its variables and earlier step results.
func interpolate(s string, vars, outputs map[string]string, exitCodes map[string]int) string {
	return renderTemplate(s, &evalContext{vars: vars, outputs: outputs, exitCodes: exitCodes})
}

func evalSimpleCondition(expr string) bool {
	e := strings.TrimSpace(expr)
	if e == "" || strings.EqualFold(e, "false") || e == "0" {
		return false
	}
	if strings.Contains(e, "==") {
		p := strings.SplitN(e, "==", 2)
		return strings.TrimSpace(p[0]) == strings.TrimSpace(p[1])
	}
	if strings.Contains(e, "!=") {
		p := strings.SplitN(e, "!=", 2)
		return strings.TrimSpace(p[0]) != strings.TrimSpace(p[1])
	}
	return true
}
