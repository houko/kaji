//go:build !js

package workflows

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
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// State-machine execution ported from Paseo's workflow engine (packages/workflows/src/internal/engine.ts and machine.ts): one state runs at a time, every attempt is persisted on the run before and after it executes so a restarted daemon resumes where it stopped, and each attempt's outcome is routed through the state's `on` transitions.

// Session labels that tie a workflow-created session to its run, so lifecycle hooks can skip sessions a workflow started itself.
const (
	LabelWorkflowRun   = "kaji.workflowRun"
	LabelWorkflowState = "kaji.workflowState"
)

// Attempt statuses beyond the linear engine's pending/running/completed/failed/skipped.
const (
	attemptWaiting     = "waiting"
	attemptSleeping    = "sleeping"
	attemptInterrupted = "interrupted"
	attemptCanceled    = "canceled"
)

var (
	errStepTimeout = errors.New("step timed out")
	// errSessionStopped ends a step whose session someone stopped, so nothing goes on with half an answer. It does not wrap context.Canceled, which would count the run as canceled.
	errSessionStopped = errors.New("the session was stopped before the step finished")
)

// WorktreeFunc creates the git worktree req asks for, sets it up unless its code comes from outside the repository, and returns its directory.
type WorktreeFunc func(ctx context.Context, req protocol.WorktreeCreateRequest) (string, error)

// SetWorktreeCreator lets session states target a git worktree (`target.worktree`).
func (e *Engine) SetWorktreeCreator(fn WorktreeFunc) {
	e.mu.Lock()
	e.worktrees = fn
	e.mu.Unlock()
}

type gateResolution struct {
	choice string
	note   string
	actor  string
}

// pendingGate is a gate a run is blocked on. choices is nil for linear gates, which accept any choice.
type pendingGate struct {
	ch      chan gateResolution
	choices []protocol.WorkflowGateChoice
}

func isMachine(wf protocol.WorkflowSpec) bool { return len(wf.States) > 0 }

func subjectSlot(workflowID, key string) string { return workflowID + "\x00" + key }

// normalizeMachine fills state IDs and kinds and validates the state graph, inputs, and subject policy.
func normalizeMachine(wf *protocol.WorkflowSpec) error {
	if len(wf.Steps) > 0 {
		return errors.New(`workflow cannot declare both a "steps" list and "states"`)
	}
	var idsBuf [32]string
	ids := idsBuf[:0]
	if len(wf.States) > len(idsBuf) {
		ids = make([]string, 0, len(wf.States))
	}
	for id := range wf.States {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		st := wf.States[id]
		st.ID = id
		if st.Name == "" {
			st.Name = id
		}
		if st.Kind == "" {
			switch {
			case st.Command != "":
				st.Kind = "shell"
			case st.Duration != "" || st.Until != "":
				st.Kind = "sleep"
			case len(st.Choices) > 0:
				st.Kind = "gate"
			default:
				st.Kind = "session"
			}
		}
		switch st.Kind {
		case "session", "shell", "gate", "sleep", "delay":
		default:
			return fmt.Errorf("states.%s: kind %q is not supported in a state machine (use session, shell, gate, or sleep and route with on)", id, st.Kind)
		}
		if st.Kind == "session" && strings.TrimSpace(st.Prompt) == "" {
			return fmt.Errorf("states.%s: session state needs a prompt", id)
		}
		if st.Kind == "shell" && strings.TrimSpace(st.Command) == "" {
			return fmt.Errorf("states.%s: shell state needs a command", id)
		}
		if st.Kind == "sleep" && st.Duration == "" && st.Until == "" && st.TimeoutS <= 0 {
			return fmt.Errorf("states.%s: sleep state needs duration or until", id)
		}
		if st.Duration != "" {
			if _, err := protocol.ParseDuration(st.Duration); err != nil {
				return fmt.Errorf("states.%s.duration: %w", id, err)
			}
		}
		if st.MaxRuntime != "" {
			if _, err := protocol.ParseDuration(st.MaxRuntime); err != nil {
				return fmt.Errorf("states.%s.max_runtime: %w", id, err)
			}
		}
		if st.Target != nil && st.Target.Worktree != nil {
			wt := st.Target.Worktree
			switch wt.Mode {
			case "branch-off":
				if wt.NewBranch == "" {
					return fmt.Errorf("states.%s.target.worktree: branch-off needs new_branch", id)
				}
			case "checkout-branch":
				if wt.Branch == "" {
					return fmt.Errorf("states.%s.target.worktree: checkout-branch needs branch", id)
				}
			case "checkout-pr":
				if wt.PRNumber == "" {
					return fmt.Errorf("states.%s.target.worktree: checkout-pr needs pr_number", id)
				}
			default:
				return fmt.Errorf("states.%s.target.worktree: unknown mode %q", id, wt.Mode)
			}
		}
		for outcome, tr := range st.On {
			if tr.Next == "" && tr.Terminal == "" {
				return fmt.Errorf("states.%s.on.%s: transition needs next or terminal", id, outcome)
			}
			if tr.Terminal != "" && tr.Terminal != protocol.WorkflowTerminalDone && tr.Terminal != protocol.WorkflowTerminalFailed && tr.Terminal != protocol.WorkflowTerminalCancelled {
				return fmt.Errorf("states.%s.on.%s: invalid terminal status %q", id, outcome, tr.Terminal)
			}
		}
		wf.States[id] = st
	}
	if wf.Initial == "" {
		if len(ids) != 1 {
			return errors.New(`multi-state workflow requires "initial"`)
		}
		wf.Initial = ids[0]
	}
	if _, ok := wf.States[wf.Initial]; !ok {
		return fmt.Errorf("initial state %q does not exist", wf.Initial)
	}
	for name, in := range wf.Inputs {
		switch in.Type {
		case "", "string", "number", "boolean":
		default:
			return fmt.Errorf("inputs.%s: unsupported type %q", name, in.Type)
		}
	}
	if wf.Subject != nil {
		if strings.TrimSpace(wf.Subject.Key) == "" {
			return errors.New("subject.key is required")
		}
		switch wf.Subject.OnConflict {
		case "":
			wf.Subject.OnConflict = protocol.WorkflowConflictIgnore
		case protocol.WorkflowConflictIgnore, protocol.WorkflowConflictQueue, protocol.WorkflowConflictCancelPrevious, protocol.WorkflowConflictSignal:
		default:
			return fmt.Errorf("subject.on_conflict: invalid policy %q", wf.Subject.OnConflict)
		}
	}
	if wf.MaxRuntime != "" {
		if _, err := protocol.ParseDuration(wf.MaxRuntime); err != nil {
			return fmt.Errorf("max_runtime: %w", err)
		}
	}
	return validateStateGraphWithIDs(wf.States, ids)
}

// validateStateGraph requires every `next` target to exist and every cycle to pass through a state that sets max_loops and handles max_loops_exceeded (Paseo machine.ts).
func validateStateGraph(states map[string]protocol.WorkflowStep) error {
	var idsBuf [32]string
	ids := idsBuf[:0]
	if len(states) > len(idsBuf) {
		ids = make([]string, 0, len(states))
	}
	for id := range states {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return validateStateGraphWithIDs(states, ids)
}

func validateStateGraphWithIDs(states map[string]protocol.WorkflowStep, ids []string) error {
	n := len(ids)
	idToIdx := make(map[string]int, n)
	for i, id := range ids {
		idToIdx[id] = i
	}
	var guardedBuf [32]bool
	var guarded []bool
	if n <= len(guardedBuf) {
		guarded = guardedBuf[:n]
	} else {
		guarded = make([]bool, n)
	}
	for i, id := range ids {
		st := states[id]
		for outcome, tr := range st.On {
			if tr.Next != "" {
				if _, ok := idToIdx[tr.Next]; !ok {
					return fmt.Errorf("states.%s.on.%s: transition target %q does not exist", id, outcome, tr.Next)
				}
			}
		}
		if ex, ok := st.On[protocol.WorkflowOutcomeMaxLoopsExceeded]; ok {
			if ex.Next == id {
				return fmt.Errorf("states.%s.on.max_loops_exceeded: cannot target itself", id)
			}
			if st.MaxLoops >= 1 {
				guarded[i] = true
			}
		}
	}
	var colorBuf [32]uint8
	var color []uint8
	if n <= len(colorBuf) {
		color = colorBuf[:n]
	} else {
		color = make([]uint8, n)
	}
	var stackBuf [32]int
	stack := stackBuf[:0]
	if n > len(stackBuf) {
		stack = make([]int, 0, n)
	}
	var dfs func(u int) []string
	dfs = func(u int) []string {
		color[u] = 1
		stack = append(stack, u)
		on := states[ids[u]].On
		if len(on) == 1 {
			for _, tr := range on {
				if tr.Next != "" {
					v := idToIdx[tr.Next]
					if !guarded[v] {
						switch color[v] {
						case 1:
							for i, s := range stack {
								if s == v {
									cyc := make([]string, len(stack)-i+1)
									for k, idx := range stack[i:] {
										cyc[k] = ids[idx]
									}
									cyc[len(cyc)-1] = tr.Next
									return cyc
								}
							}
						case 0:
							if cyc := dfs(v); cyc != nil {
								return cyc
							}
						}
					}
				}
			}
		} else if len(on) > 1 {
			var outsBuf [8]string
			outs := outsBuf[:0]
			if len(on) > len(outsBuf) {
				outs = make([]string, 0, len(on))
			}
			for _, tr := range on {
				if tr.Next != "" {
					outs = append(outs, tr.Next)
				}
			}
			if len(outs) > 1 {
				slices.Sort(outs)
			}
			for _, next := range outs {
				v := idToIdx[next]
				if guarded[v] {
					continue
				}
				switch color[v] {
				case 1:
					for i, s := range stack {
						if s == v {
							cyc := make([]string, len(stack)-i+1)
							for k, idx := range stack[i:] {
								cyc[k] = ids[idx]
							}
							cyc[len(cyc)-1] = next
							return cyc
						}
					}
				case 0:
					if cyc := dfs(v); cyc != nil {
						return cyc
					}
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[u] = 2
		return nil
	}
	for i := range ids {
		if guarded[i] || color[i] != 0 {
			continue
		}
		if cyc := dfs(i); cyc != nil {
			return fmt.Errorf("unguarded cycle detected (%s): at least one state in every cycle must declare both max_loops and on.max_loops_exceeded", strings.Join(cyc, " -> "))
		}
	}
	return nil
}

type transitionKind int

const (
	transitionNext transitionKind = iota
	transitionTerminal
	transitionUnhandled
)

type transitionResult struct {
	kind     transitionKind
	next     string
	terminal protocol.WorkflowTransition
	outcome  string
}

// resolveTransition looks up on[outcome] ?? on["*"]; when the target state has used up its max_loops budget, it follows the target's on.max_loops_exceeded instead.
func resolveTransition(states map[string]protocol.WorkflowStep, current, outcome string, loops map[string]int) transitionResult {
	st, ok := states[current]
	if !ok {
		return transitionResult{kind: transitionUnhandled, outcome: outcome}
	}
	tr, ok := st.On[outcome]
	if !ok {
		tr, ok = st.On["*"]
	}
	if !ok {
		return transitionResult{kind: transitionUnhandled, outcome: outcome}
	}
	var visited map[string]bool
	for {
		if tr.Terminal != "" {
			return transitionResult{kind: transitionTerminal, terminal: tr}
		}
		next, ok := states[tr.Next]
		if !ok {
			return transitionResult{kind: transitionUnhandled, outcome: tr.Next}
		}
		if next.MaxLoops > 0 && loops[next.ID] >= next.MaxLoops {
			ex, ok := next.On[protocol.WorkflowOutcomeMaxLoopsExceeded]
			if !ok || visited[next.ID] {
				return transitionResult{kind: transitionUnhandled, outcome: protocol.WorkflowOutcomeMaxLoopsExceeded}
			}
			if visited == nil {
				visited = make(map[string]bool, 4)
			}
			visited[next.ID] = true
			tr = ex
			continue
		}
		return transitionResult{kind: transitionNext, next: next.ID}
	}
}

// resolveInputs applies declared defaults and validates required, typed, and enumerated inputs. Undeclared variables pass through unchanged.
func resolveInputs(wf protocol.WorkflowSpec, vars map[string]string) error {
	n := len(wf.Inputs)
	if n == 0 {
		return nil
	}
	var namesBuf [8]string
	names := namesBuf[:0]
	if n > len(namesBuf) {
		names = make([]string, 0, n)
	}
	for name := range wf.Inputs {
		names = append(names, name)
	}
	if n > 1 {
		slices.Sort(names)
	}
	for _, name := range names {
		spec := wf.Inputs[name]
		v, ok := vars[name]
		if !ok || v == "" {
			if spec.Default != nil {
				vars[name] = stringify(spec.Default)
				v, ok = vars[name], true
			}
		}
		if !ok {
			if spec.Required {
				return fmt.Errorf("input %q is required", name)
			}
			continue
		}
		switch spec.Type {
		case "number":
			if _, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err != nil {
				return fmt.Errorf("input %q must be a number, got %q", name, v)
			}
		case "boolean":
			if _, err := strconv.ParseBool(strings.TrimSpace(v)); err != nil {
				return fmt.Errorf("input %q must be true or false, got %q", name, v)
			}
		}
		if len(spec.Choices) > 0 {
			allowed := false
			for _, c := range spec.Choices {
				if equalValues(c, v) {
					allowed = true
					break
				}
			}
			if !allowed {
				opts := make([]string, len(spec.Choices))
				for i, c := range spec.Choices {
					opts[i] = stringify(c)
				}
				return fmt.Errorf("input %q must be one of %s, got %q", name, strings.Join(opts, ", "), v)
			}
		}
	}
	return nil
}

func (e *Engine) machineContext(run *protocol.WorkflowRun) *evalContext {
	c := &evalContext{
		vars:     run.Variables,
		values:   run.Values,
		attempts: run.LoopCounts,
		runSteps: run.Steps,
		runID:    run.ID,
		subject:  run.SubjectKey,
	}
	if g := run.Gate; g != nil {
		c.gate = map[string]string{"choice": g.Choice, "note": g.Note, "actor": g.Actor}
	}
	return c
}

// startMachineRun accepts a run under the workflow's subject conflict policy and starts driving it.
func (e *Engine) startMachineRun(wf protocol.WorkflowSpec, cwd string, vars map[string]string) (protocol.WorkflowRun, error) {
	run := protocol.WorkflowRun{
		ID:         "wfrun-" + uuid.NewString()[:8],
		WorkflowID: wf.ID,
		Name:       wf.Name,
		Status:     "running",
		Cwd:        cwd,
		Variables:  vars,
		Steps:      []protocol.WorkflowStepRun{},
		StartedAt:  time.Now().UTC(),
	}
	run.CurrentState = wf.Initial
	run.LoopCounts = map[string]int{}
	ctxVals := &evalContext{vars: vars, values: map[string]string{}, runID: run.ID}
	if len(wf.Values) > 0 {
		names := make([]string, 0, len(wf.Values))
		for n := range wf.Values {
			names = append(names, n)
		}
		sort.Strings(names)
		run.Values = map[string]string{}
		for _, n := range names {
			run.Values[n] = renderTemplate(wf.Values[n], ctxVals)
			ctxVals.values[n] = run.Values[n]
		}
	}
	if wf.Subject != nil {
		run.SubjectKey = strings.TrimSpace(renderTemplate(wf.Subject.Key, ctxVals))
	}

	e.mu.Lock()
	if run.SubjectKey != "" {
		slot := subjectSlot(wf.ID, run.SubjectKey)
		if activeID, busy := e.subjects[slot]; busy {
			switch wf.Subject.OnConflict {
			case protocol.WorkflowConflictQueue:
				if _, ok, err := e.store.GetWorkflow(wf.ID); err != nil || !ok {
					// Deleted since Run read it, so nothing would ever start the queued run.
					e.mu.Unlock()
					return protocol.WorkflowRun{}, cmp.Or(err, fmt.Errorf("workflow %q not found", wf.ID))
				}
				run.Status = "queued"
				// Persist while holding the lock: the holder's release lists queued runs under the same lock, so it either sees this run or runs strictly before it and this run finds the slot busy.
				err := e.store.SaveWorkflowRun(run)
				e.mu.Unlock()
				if err != nil {
					return protocol.WorkflowRun{}, err
				}
				e.notify(run)
				return run, nil
			case protocol.WorkflowConflictCancelPrevious:
				if cancel, ok := e.active[activeID]; ok {
					cancel()
				}
			default:
				// ignore, and signal: Kaji has no integration events to deliver to a suspended run, so a duplicate start returns the run already holding the subject.
				e.mu.Unlock()
				if existing, ok, err := e.store.GetWorkflowRun(activeID); err == nil && ok {
					return existing, nil
				}
				return protocol.WorkflowRun{}, fmt.Errorf("workflow %q is already running for subject %q", wf.ID, run.SubjectKey)
			}
		}
		e.subjects[slot] = run.ID
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.active[run.ID] = cancel
	e.mu.Unlock()

	if err := e.store.SaveWorkflowRun(run); err != nil {
		cancel()
		e.release(run)
		return protocol.WorkflowRun{}, err
	}
	e.notify(run)
	go e.driveMachine(ctx, wf, run)
	return run, nil
}

func (e *Engine) notify(run protocol.WorkflowRun) {
	if e.onUpdate != nil {
		e.onUpdate(run)
	}
}

// release frees the run's active slot and subject, then starts the next queued run for the subject.
func (e *Engine) release(run protocol.WorkflowRun) {
	e.mu.Lock()
	delete(e.active, run.ID)
	delete(e.gates, run.ID)
	freed := false
	if run.SubjectKey != "" {
		slot := subjectSlot(run.WorkflowID, run.SubjectKey)
		if e.subjects[slot] == run.ID {
			delete(e.subjects, slot)
			freed = true
		}
	}
	closing := e.closing.Load()
	e.mu.Unlock()
	if freed && !closing {
		e.startNextQueued(run.WorkflowID, run.SubjectKey)
	}
}

// startNextQueued starts the oldest queued run holding subject key when no other run holds it. It lists and claims under the engine lock, so a queued run canceled or enqueued concurrently is never missed or started after its cancellation.
func (e *Engine) startNextQueued(workflowID, key string) {
	wf, ok, err := e.store.GetWorkflow(workflowID)
	if err != nil || !ok || !isMachine(wf) {
		return
	}
	e.mu.Lock()
	slot := subjectSlot(workflowID, key)
	if _, busy := e.subjects[slot]; busy {
		e.mu.Unlock()
		return
	}
	runs, err := e.store.ListUnfinishedWorkflowRuns(workflowID)
	if err != nil {
		e.mu.Unlock()
		return
	}
	var next *protocol.WorkflowRun
	for i := range runs {
		r := runs[i]
		if r.Status == "queued" && r.SubjectKey == key && (next == nil || r.StartedAt.Before(next.StartedAt)) {
			next = &runs[i]
		}
	}
	if next == nil {
		e.mu.Unlock()
		return
	}
	e.subjects[slot] = next.ID
	ctx, cancel := context.WithCancel(context.Background())
	e.active[next.ID] = cancel
	e.mu.Unlock()
	run := *next
	run.Status = "running"
	go e.driveMachine(ctx, wf, run)
}

// driveMachine executes states until the run reaches a terminal status. Every attempt is persisted before and after it runs.
func (e *Engine) driveMachine(ctx context.Context, wf protocol.WorkflowSpec, run protocol.WorkflowRun) {
	defer e.release(run)
	// The caller of Run still reads the run it got.
	run.LoopCounts = maps.Clone(run.LoopCounts)
	if run.LoopCounts == nil {
		run.LoopCounts = map[string]int{}
	}
	persist := func() {
		_ = e.store.SaveWorkflowRun(run)
		e.notify(run)
	}
	finish := func(status, reason string, outputs map[string]any) {
		now := time.Now().UTC()
		run.Status = status
		run.FinishedAt = &now
		run.PendingGate = nil
		run.WakeAt = nil
		run.TerminalReason = reason
		if status == "failed" && reason != "" {
			run.Error = reason
		}
		if outputs != nil {
			run.Outputs = outputs
		}
		persist()
	}

	runCtx := ctx
	if wf.MaxRuntime != "" {
		if d, err := protocol.ParseDuration(wf.MaxRuntime); err == nil && d > 0 {
			var cancel context.CancelFunc
			runCtx, cancel = context.WithDeadline(ctx, run.StartedAt.Add(d))
			defer cancel()
		}
	}
	persist()

	for {
		if err := runCtx.Err(); err != nil {
			if e.closing.Load() {
				return
			}
			if errors.Is(err, context.DeadlineExceeded) {
				finish("failed", "workflow exceeded max_runtime "+wf.MaxRuntime, nil)
			} else {
				finish("canceled", "canceled", nil)
			}
			return
		}
		stateID := run.CurrentState
		idx, resuming := resumableAttempt(&run, stateID)
		if !resuming && !e.waitRestartHold(runCtx, run.ID) {
			continue
		}
		step, ok := wf.States[stateID]
		if !ok {
			finish("failed", fmt.Sprintf("state %q does not exist", stateID), nil)
			return
		}

		var ectx *evalContext
		if !resuming {
			if step.When != "" {
				ectx = e.machineContext(&run)
				pass, err := evalCondition(step.When, ectx)
				if err != nil {
					finish("failed", fmt.Sprintf("states.%s.when: %v", stateID, err), nil)
					return
				}
				if !pass {
					now := time.Now().UTC()
					run.Steps = append(run.Steps, protocol.WorkflowStepRun{StepID: stateID, Name: step.Name, Kind: step.Kind, Status: "skipped", StartedAt: now, FinishedAt: &now, WorkflowAttemptFields: protocol.WorkflowAttemptFields{Outcome: protocol.WorkflowOutcomeSkipped}})
					if !e.transition(&run, wf, stateID, protocol.WorkflowOutcomeSkipped, persist, finish) {
						return
					}
					continue
				}
			}
			if step.MaxLoops > 0 && run.LoopCounts[stateID] >= step.MaxLoops {
				if !e.transition(&run, wf, stateID, protocol.WorkflowOutcomeMaxLoopsExceeded, persist, finish) {
					return
				}
				continue
			}
			run.LoopCounts[stateID]++
			if ectx != nil {
				ectx.attempts[stateID] = run.LoopCounts[stateID]
			}
			run.Steps = append(run.Steps, protocol.WorkflowStepRun{
				StepID: stateID, Name: step.Name, Kind: step.Kind, Status: "running", StartedAt: time.Now().UTC(),
				WorkflowAttemptFields: protocol.WorkflowAttemptFields{Attempt: run.LoopCounts[stateID]},
			})
			idx = len(run.Steps) - 1
			persist()
		}

		outcome, err := e.execState(runCtx, wf, &run, idx, step, ectx, persist)
		if runCtx.Err() != nil {
			if e.closing.Load() {
				return
			}
			now := time.Now().UTC()
			run.Steps[idx].Status = attemptCanceled
			run.Steps[idx].FinishedAt = &now
			continue
		}
		now := time.Now().UTC()
		run.Steps[idx].FinishedAt = &now
		if err != nil {
			run.Steps[idx].Status = "failed"
			run.Steps[idx].Error = err.Error()
			if _, handled := step.On[outcome]; !handled {
				run.Steps[idx].Outcome = outcome
				finish("failed", fmt.Sprintf("state %q failed: %v", stateID, err), nil)
				return
			}
		} else {
			run.Steps[idx].Status = "completed"
		}
		run.Steps[idx].Outcome = outcome
		if !e.transition(&run, wf, stateID, outcome, persist, finish) {
			return
		}
	}
}

// resumableAttempt reports whether the run's last attempt is an unfinished gate, sleep, or session attempt of stateID that a recovered run should continue instead of starting over.
func resumableAttempt(run *protocol.WorkflowRun, stateID string) (int, bool) {
	if len(run.Steps) == 0 {
		return 0, false
	}
	i := len(run.Steps) - 1
	a := &run.Steps[i]
	if a.StepID != stateID || a.FinishedAt != nil {
		return 0, false
	}
	switch {
	case a.Status == attemptWaiting, a.Status == attemptSleeping:
		return i, true
	case a.Status == "running" && a.Kind == "session" && a.SessionID != "":
		return i, true
	}
	return 0, false
}

// transition applies the outcome; it returns false once the run has reached a terminal status.
func (e *Engine) transition(run *protocol.WorkflowRun, wf protocol.WorkflowSpec, stateID, outcome string, persist func(), finish func(string, string, map[string]any)) bool {
	res := resolveTransition(wf.States, stateID, outcome, run.LoopCounts)
	switch res.kind {
	case transitionNext:
		run.CurrentState = res.next
		persist()
		return true
	case transitionTerminal:
		var outputs map[string]any
		var ectx *evalContext
		if len(res.terminal.Outputs) > 0 || strings.Contains(res.terminal.Reason, "{{") {
			ectx = e.machineContext(run)
		}
		if len(res.terminal.Outputs) > 0 {
			outputs = make(map[string]any, len(res.terminal.Outputs))
			for k, tpl := range res.terminal.Outputs {
				outputs[k] = renderTemplate(tpl, ectx)
			}
		}
		reason := res.terminal.Reason
		if ectx != nil {
			reason = renderTemplate(reason, ectx)
		}
		switch res.terminal.Terminal {
		case protocol.WorkflowTerminalDone:
			finish("completed", reason, outputs)
		case protocol.WorkflowTerminalCancelled:
			finish("canceled", reason, outputs)
		default:
			if reason == "" {
				reason = fmt.Sprintf("state %q ended with outcome %q", stateID, outcome)
			}
			finish("failed", reason, outputs)
		}
		return false
	default:
		finish("failed", fmt.Sprintf("unhandled outcome %q on state %q", res.outcome, stateID), nil)
		return false
	}
}

// stepContext bounds a state by timeout_seconds or max_runtime.
func stepContext(ctx context.Context, step protocol.WorkflowStep) (context.Context, context.CancelFunc) {
	var d time.Duration
	if step.TimeoutS > 0 {
		d = time.Duration(step.TimeoutS) * time.Second
	}
	if step.MaxRuntime != "" {
		if md, err := protocol.ParseDuration(step.MaxRuntime); err == nil && md > 0 {
			d = md
		}
	}
	if d <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}

// classify maps a step error to the outcome a state can route: "timeout" when the state's own deadline fired, otherwise "error".
func classify(parent, stepCtx context.Context, err error) string {
	if errors.Is(err, errStepTimeout) || (parent.Err() == nil && errors.Is(stepCtx.Err(), context.DeadlineExceeded)) {
		return protocol.WorkflowOutcomeTimeout
	}
	return protocol.WorkflowOutcomeError
}

func (e *Engine) execState(ctx context.Context, wf protocol.WorkflowSpec, run *protocol.WorkflowRun, idx int, step protocol.WorkflowStep, ectx *evalContext, persist func()) (string, error) {
	sctx, cancel := stepContext(ctx, step)
	defer cancel()
	if ectx == nil {
		ectx = e.machineContext(run)
	}
	attempt := &run.Steps[idx]

	switch step.Kind {
	case "shell":
		cmd := shellCommand(sctx, renderTemplate(step.Command, ectx), e.stateCwd(run, step, ectx))
		if len(step.Env) > 0 {
			cmd.Env = os.Environ()
			for k, v := range step.Env {
				cmd.Env = append(cmd.Env, k+"="+renderTemplate(v, ectx))
			}
		}
		out, err := runShell(sctx, cmd)
		attempt.Output = out
		attempt.Outputs = extractJSONObject(attempt.Output)
		if err != nil {
			attempt.ExitCode = 1
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				attempt.ExitCode = ee.ExitCode()
			}
			return classify(ctx, sctx, err), err
		}
		return outcomeOf(attempt.Outputs), nil

	case "session":
		return e.execSessionState(ctx, sctx, run, idx, step, ectx, persist)

	case "gate":
		return e.execGateState(ctx, sctx, run, idx, step, ectx, persist)

	case "sleep", "delay":
		if run.WakeAt == nil {
			var wake time.Time
			switch {
			case step.Until != "":
				t, err := time.Parse(time.RFC3339, strings.TrimSpace(renderTemplate(step.Until, ectx)))
				if err != nil {
					return protocol.WorkflowOutcomeError, fmt.Errorf("until: %w", err)
				}
				wake = t
			case step.Duration != "":
				d, err := protocol.ParseDuration(step.Duration)
				if err != nil {
					return protocol.WorkflowOutcomeError, err
				}
				wake = time.Now().Add(d)
			default:
				wake = time.Now().Add(time.Duration(step.TimeoutS) * time.Second)
			}
			w := wake.UTC()
			run.WakeAt = &w
			attempt.Status = attemptSleeping
			persist()
		}
		timer := time.NewTimer(time.Until(*run.WakeAt))
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return protocol.WorkflowOutcomeError, ctx.Err()
		case <-timer.C:
		}
		run.WakeAt = nil
		attempt.Output = "woke at " + time.Now().UTC().Format(time.RFC3339)
		return protocol.WorkflowOutcomeOK, nil
	}
	return protocol.WorkflowOutcomeError, fmt.Errorf("unsupported state kind %q", step.Kind)
}

func (e *Engine) stateCwd(run *protocol.WorkflowRun, step protocol.WorkflowStep, ectx *evalContext) string {
	if step.Target != nil && step.Target.Cwd != "" {
		return renderTemplate(step.Target.Cwd, ectx)
	}
	if step.Cwd != "" {
		return renderTemplate(step.Cwd, ectx)
	}
	return run.Cwd
}

func (e *Engine) execSessionState(ctx, sctx context.Context, run *protocol.WorkflowRun, idx int, step protocol.WorkflowStep, ectx *evalContext, persist func()) (string, error) {
	attempt := &run.Steps[idx]
	sessionID := attempt.SessionID
	if sessionID == "" {
		cwd := e.stateCwd(run, step, ectx)
		if step.Target != nil && step.Target.Worktree != nil {
			wt, err := e.prepareWorktree(sctx, cwd, *step.Target.Worktree, ectx)
			if err != nil {
				return protocol.WorkflowOutcomeError, err
			}
			cwd = wt
		}
		title := renderTemplate(step.Title, ectx)
		if title == "" {
			title = "Workflow · " + step.Name
		}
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
				Title:    title,
				Labels:   map[string]string{LabelWorkflowRun: run.ID, LabelWorkflowState: step.ID},
			},
			Prompt: sessionPrompt(renderTemplate(step.Prompt, ectx), step),
		})
		if err != nil {
			return protocol.WorkflowOutcomeError, err
		}
		sessionID = ag.ID
		attempt.SessionID = ag.ID
		persist()
	}
	res, err := e.sessions.WaitForFinish(sctx, sessionID)
	if err != nil {
		return protocol.WorkflowOutcomeError, err
	}
	if res.TimedOut {
		if !e.closing.Load() {
			_ = e.sessions.Abort(sessionID)
		}
		if ctx.Err() != nil {
			return protocol.WorkflowOutcomeError, ctx.Err()
		}
		return protocol.WorkflowOutcomeTimeout, errStepTimeout
	}
	attempt.Output = strings.TrimSpace(res.LastMessage)
	attempt.Outputs = extractJSONObject(attempt.Output)
	if res.Canceled {
		// The session is kept, because its work is not done.
		return protocol.WorkflowOutcomeError, errSessionStopped
	}
	if step.AutoArchive {
		_, _ = e.sessions.Archive(sessionID, true)
	}
	if res.Session.Status == protocol.SessionStatusError {
		return protocol.WorkflowOutcomeError, errors.New(res.Session.LastError)
	}
	return outcomeOf(attempt.Outputs), nil
}

// sessionPrompt tells the session how to report its outcome and outputs when the state routes on outcomes other than ok or declares output keys.
func sessionPrompt(prompt string, step protocol.WorkflowStep) string {
	var outcomes []string
	for k := range step.On {
		switch k {
		case "*", protocol.WorkflowOutcomeOK, protocol.WorkflowOutcomeError, protocol.WorkflowOutcomeTimeout, protocol.WorkflowOutcomeSkipped, protocol.WorkflowOutcomeMaxLoopsExceeded:
			continue
		}
		outcomes = append(outcomes, k)
	}
	if len(outcomes) == 0 && len(step.Outputs) == 0 {
		return prompt
	}
	sort.Strings(outcomes)
	fields := make([]string, 0, len(step.Outputs)+1)
	if len(outcomes) > 0 {
		fields = append(fields, fmt.Sprintf(`"outcome": one of %s`, strings.Join(quoteAll(outcomes), ", ")))
	}
	for _, k := range step.Outputs {
		fields = append(fields, fmt.Sprintf("%q", k))
	}
	return prompt + "\n\nWhen you finish, end your final message with a JSON object containing " + strings.Join(fields, "; ") + "."
}

func quoteAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strconv.Quote(s)
	}
	return out
}

func outcomeOf(outputs map[string]any) string {
	if s, ok := outputs["outcome"].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	return protocol.WorkflowOutcomeOK
}

// parseFlatJSONObject fast-paths flat RFC 8259 JSON objects with unescaped string, number,
// boolean, or null values without allocating a []byte copy or running encoding/json reflection.
// Any nested object/array, backslash escape, or syntax edge case returns (nil, false) for json.Unmarshal fallback.
func parseFlatJSONObject(s string) (map[string]any, bool) {
	n := len(s)
	i := 1
	skipWS := func() {
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
	}
	skipWS()
	if i < n && s[i] == '}' {
		i++
		skipWS()
		if i == n {
			return map[string]any{}, true
		}
		return nil, false
	}
	out := make(map[string]any, 4)
	for {
		if i >= n || s[i] != '"' {
			return nil, false
		}
		i++
		kStart := i
		for i < n && s[i] != '"' {
			if s[i] == '\\' || s[i] < 0x20 {
				return nil, false
			}
			i++
		}
		if i >= n {
			return nil, false
		}
		key := s[kStart:i]
		i++ // closing '"'
		skipWS()
		if i >= n || s[i] != ':' {
			return nil, false
		}
		i++
		skipWS()
		if i >= n {
			return nil, false
		}
		var val any
		switch s[i] {
		case '"':
			i++
			vStart := i
			for i < n && s[i] != '"' {
				if s[i] == '\\' || s[i] < 0x20 {
					return nil, false
				}
				i++
			}
			if i >= n {
				return nil, false
			}
			val = s[vStart:i]
			i++
		case 't':
			if i+4 <= n && s[i:i+4] == "true" {
				val = true
				i += 4
			} else {
				return nil, false
			}
		case 'f':
			if i+5 <= n && s[i:i+5] == "false" {
				val = false
				i += 5
			} else {
				return nil, false
			}
		case 'n':
			if i+4 <= n && s[i:i+4] == "null" {
				val = nil
				i += 4
			} else {
				return nil, false
			}
		case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			numStart := i
			if s[i] == '-' {
				i++
				if i >= n || s[i] < '0' || s[i] > '9' {
					return nil, false
				}
			}
			if s[i] == '0' {
				i++
				if i < n && s[i] >= '0' && s[i] <= '9' {
					return nil, false
				}
			} else {
				for i < n && s[i] >= '0' && s[i] <= '9' {
					i++
				}
			}
			if i < n && s[i] == '.' {
				i++
				if i >= n || s[i] < '0' || s[i] > '9' {
					return nil, false
				}
				for i < n && s[i] >= '0' && s[i] <= '9' {
					i++
				}
			}
			if i < n && (s[i] == 'e' || s[i] == 'E') {
				i++
				if i < n && (s[i] == '+' || s[i] == '-') {
					i++
				}
				if i >= n || s[i] < '0' || s[i] > '9' {
					return nil, false
				}
				for i < n && s[i] >= '0' && s[i] <= '9' {
					i++
				}
			}
			f, err := strconv.ParseFloat(s[numStart:i], 64)
			if err != nil {
				return nil, false
			}
			val = f
		default:
			return nil, false
		}
		out[key] = val
		skipWS()
		if i >= n {
			return nil, false
		}
		if s[i] == ',' {
			i++
			skipWS()
			continue
		}
		if s[i] == '}' {
			i++
			skipWS()
			if i == n {
				return out, true
			}
			return nil, false
		}
		return nil, false
	}
}

// extractJSONObject finds the structured result in a step's text output: the whole text, the last ```json fenced block, or the last balanced {...} object.
func extractJSONObject(text string) map[string]any {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	try := func(s string) map[string]any {
		s = strings.TrimSpace(s)
		if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' {
			return nil
		}
		// RFC 8259: a JSON object must begin with `}` (empty) or `"` (quoted key) after `{`.
		k := 1
		for k < len(s) && (s[k] == ' ' || s[k] == '\t' || s[k] == '\n' || s[k] == '\r') {
			k++
		}
		if k >= len(s) || (s[k] != '"' && s[k] != '}') {
			return nil
		}
		if m, ok := parseFlatJSONObject(s); ok {
			return m
		}
		var m map[string]any
		if json.Unmarshal([]byte(s), &m) == nil {
			return m
		}
		return nil
	}
	if m := try(text); m != nil {
		return m
	}
	const fence = "```json"
	fenceIdx := -1
	if len(text) > 4096 {
		tailStart := len(text) - 4096
		if rel := strings.LastIndex(text[tailStart:], fence); rel >= 0 {
			fenceIdx = tailStart + rel
		} else if strings.IndexByte(text[:tailStart+len(fence)-1], '`') >= 0 {
			fenceIdx = strings.LastIndex(text, fence)
		}
	} else if strings.IndexByte(text, '`') >= 0 {
		fenceIdx = strings.LastIndex(text, fence)
	}
	if fenceIdx >= 0 {
		rest := text[fenceIdx+len(fence):]
		if j := strings.Index(rest, "```"); j >= 0 {
			if m := try(rest[:j]); m != nil {
				return m
			}
		}
	}
	n := len(text)
	// Fast scan for the first '{' that could start a JSON object (RFC 8259: followed by optional whitespace then '"' or '}').
	// If none exists anywhere in text, skip brace matching altogether.
	firstMaybe := -1
	for pos := 0; pos < n; {
		o := strings.IndexByte(text[pos:], '{')
		if o < 0 {
			return nil
		}
		i := pos + o
		k := i + 1
		if k < n {
			c := text[k]
			if c == '"' || c == '}' {
				firstMaybe = i
				break
			}
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
				k++
				for k < n && (text[k] == ' ' || text[k] == '\t' || text[k] == '\n' || text[k] == '\r') {
					k++
				}
				if k < n && (text[k] == '"' || text[k] == '}') {
					firstMaybe = i
					break
				}
			}
		}
		pos = i + 1
	}
	if firstMaybe < 0 {
		return nil
	}
	firstClose := strings.IndexByte(text[firstMaybe+1:], '}')
	if firstClose < 0 {
		return nil
	}
	firstClose += firstMaybe + 1
	type openBrace struct {
		pos       int
		maybeJSON bool
	}
	type span struct{ start, end int }
	var stackBuf [32]openBrace
	stack := stackBuf[:0]
	var spansBuf [32]span
	spans := spansBuf[:0]
	nextOpen := firstMaybe
	nextClose := firstClose
	for nextOpen >= 0 || nextClose >= 0 {
		if len(stack) == 0 {
			if nextOpen < 0 {
				break
			}
			if nextClose >= 0 && nextClose < nextOpen {
				if c := strings.IndexByte(text[nextOpen+1:], '}'); c >= 0 {
					nextClose = nextOpen + 1 + c
				} else {
					break
				}
			}
		}
		if nextOpen >= 0 && (nextClose < 0 || nextOpen < nextClose) {
			i := nextOpen
			k := i + 1
			for k < n && (text[k] == ' ' || text[k] == '\t' || text[k] == '\n' || text[k] == '\r') {
				k++
			}
			maybe := k < n && (text[k] == '"' || text[k] == '}')
			stack = append(stack, openBrace{pos: i, maybeJSON: maybe})
			if o := strings.IndexByte(text[i+1:], '{'); o >= 0 {
				nextOpen = i + 1 + o
			} else {
				nextOpen = -1
			}
		} else {
			i := nextClose
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if top.maybeJSON {
					spans = append(spans, span{start: top.pos, end: i})
				}
			}
			if c := strings.IndexByte(text[i+1:], '}'); c >= 0 {
				nextClose = i + 1 + c
			} else {
				nextClose = -1
			}
		}
	}
	for i := len(spans) - 1; i >= 0; i-- {
		if m := try(text[spans[i].start : spans[i].end+1]); m != nil {
			return m
		}
	}
	return nil
}

func (e *Engine) prepareWorktree(ctx context.Context, repoRoot string, wt protocol.WorkflowWorktreeTarget, ectx *evalContext) (string, error) {
	e.mu.Lock()
	create := e.worktrees
	e.mu.Unlock()
	if create == nil {
		return "", errors.New("worktree targets are unavailable in this daemon")
	}
	if repoRoot == "" {
		return "", errors.New("worktree target needs a repository directory (run cwd or target.cwd)")
	}
	switch wt.Mode {
	case "branch-off":
		return create(ctx, protocol.WorktreeCreateRequest{RepoRoot: repoRoot, Branch: renderTemplate(wt.NewBranch, ectx), BaseBranch: wt.Base})
	case "checkout-branch":
		return create(ctx, protocol.WorktreeCreateRequest{RepoRoot: repoRoot, Branch: renderTemplate(wt.Branch, ectx)})
	case "checkout-pr":
		number := strings.TrimPrefix(strings.TrimSpace(renderTemplate(wt.PRNumber, ectx)), "#")
		n, err := strconv.Atoi(number)
		if err != nil || n <= 0 {
			return "", fmt.Errorf("checkout-pr: invalid pull request number %q", number)
		}
		return create(ctx, protocol.WorktreeCreateRequest{
			RepoRoot:       repoRoot,
			Branch:         fmt.Sprintf("kaji-pr-%d", n),
			Action:         protocol.WorktreeActionCheckout,
			CheckoutSource: &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Number: n},
		})
	}
	return "", fmt.Errorf("unknown worktree mode %q", wt.Mode)
}

func (e *Engine) execGateState(ctx, sctx context.Context, run *protocol.WorkflowRun, idx int, step protocol.WorkflowStep, ectx *evalContext, persist func()) (string, error) {
	attempt := &run.Steps[idx]
	choices := step.Choices
	if len(choices) == 0 {
		choices = []protocol.WorkflowGateChoice{{ID: "approve", Label: "Approve"}, {ID: "reject", Label: "Reject"}}
	}
	prompt := renderTemplate(step.Title, ectx)
	if prompt == "" {
		prompt = renderTemplate(step.Prompt, ectx)
	}
	if prompt == "" {
		prompt = step.Name
	}
	ids := make([]string, len(choices))
	for i, c := range choices {
		ids[i] = c.ID
	}
	run.Status = "waiting_gate"
	run.PendingGate = &protocol.WorkflowGateState{
		StepID:      step.ID,
		Prompt:      prompt,
		Choices:     ids,
		Options:     choices,
		Summary:     renderTemplate(step.Summary, ectx),
		Recommended: step.Recommended,
	}
	attempt.Status = attemptWaiting
	pg := &pendingGate{ch: make(chan gateResolution, 1), choices: choices}
	e.mu.Lock()
	e.gates[run.ID] = pg
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		if e.gates[run.ID] == pg {
			delete(e.gates, run.ID)
		}
		e.mu.Unlock()
	}()
	persist()

	select {
	case res := <-pg.ch:
		run.Status = "running"
		run.PendingGate = nil
		run.Gate = &protocol.WorkflowGateResult{StepID: step.ID, Choice: res.choice, Note: res.note, Actor: res.actor}
		attempt.Output = res.choice
		attempt.Outputs = map[string]any{"choice": res.choice}
		if res.note != "" {
			attempt.Outputs["note"] = res.note
		}
		if res.actor != "" {
			attempt.Outputs["actor"] = res.actor
		}
		return res.choice, nil
	case <-sctx.Done():
		if ctx.Err() != nil {
			return protocol.WorkflowOutcomeError, ctx.Err()
		}
		run.Status = "running"
		run.PendingGate = nil
		return protocol.WorkflowOutcomeTimeout, errStepTimeout
	}
}

// matchGateChoice resolves a submitted choice against a gate's options by ID, then case-insensitively by ID or label.
func matchGateChoice(choices []protocol.WorkflowGateChoice, submitted string) (string, bool) {
	submitted = strings.TrimSpace(submitted)
	for _, c := range choices {
		if c.ID == submitted {
			return c.ID, true
		}
	}
	for _, c := range choices {
		if strings.EqualFold(c.ID, submitted) || strings.EqualFold(c.Label, submitted) {
			return c.ID, true
		}
	}
	return "", false
}

// RecoverMachineRuns resumes state-machine runs the daemon stopped in the middle of: waiting gates and sleeps continue, a session attempt reattaches to its session, any other interrupted attempt runs again, and queued runs start once their subject is free. NewEngine does not call it: the owner calls it once after SetWorktreeCreator, because a recovered attempt reruns immediately and a session state targeting a worktree would otherwise fail for lack of a creator.
func (e *Engine) RecoverMachineRuns() {
	if e.store == nil {
		return
	}
	runs, err := e.store.ListUnfinishedWorkflowRuns("")
	if err != nil {
		return
	}
	cache := map[string]*protocol.WorkflowSpec{}
	lookup := func(id string) *protocol.WorkflowSpec {
		if wf, ok := cache[id]; ok {
			return wf
		}
		wf, ok, err := e.store.GetWorkflow(id)
		if err != nil || !ok || !isMachine(wf) {
			cache[id] = nil
			return nil
		}
		cache[id] = &wf
		return &wf
	}
	queuedSlots := map[string][2]string{}
	for _, run := range runs {
		if run.CurrentState == "" {
			continue
		}
		switch run.Status {
		case "queued":
			queuedSlots[subjectSlot(run.WorkflowID, run.SubjectKey)] = [2]string{run.WorkflowID, run.SubjectKey}
			continue
		case "running", "waiting_gate":
		default:
			continue
		}
		wf := lookup(run.WorkflowID)
		if wf == nil {
			now := time.Now().UTC()
			run.Status = "failed"
			run.Error = "workflow definition no longer exists"
			run.FinishedAt = &now
			_ = e.store.SaveWorkflowRun(run)
			continue
		}
		if n := len(run.Steps); n > 0 {
			last := &run.Steps[n-1]
			if last.FinishedAt == nil && last.Status == "running" && !(last.Kind == "session" && last.SessionID != "") {
				now := time.Now().UTC()
				last.Status = attemptInterrupted
				last.FinishedAt = &now
				if run.LoopCounts[last.StepID] > 0 {
					run.LoopCounts[last.StepID]--
				}
			}
		}
		e.mu.Lock()
		if _, already := e.active[run.ID]; already {
			e.mu.Unlock()
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		e.active[run.ID] = cancel
		if run.SubjectKey != "" {
			e.subjects[subjectSlot(run.WorkflowID, run.SubjectKey)] = run.ID
		}
		e.mu.Unlock()
		go e.driveMachine(ctx, *wf, run)
	}
	for _, slot := range queuedSlots {
		e.startNextQueued(slot[0], slot[1])
	}
}

// DispatchHook starts every saved workflow whose trigger is "hook:<event>" (case-insensitive). Payload fields are exposed to the run as ${{ event.<field> }} and the event name as ${{ event.name }}.
func (e *Engine) DispatchHook(event, cwd string, payload map[string]string) []protocol.WorkflowRun {
	event = strings.TrimSpace(event)
	if e.store == nil || event == "" || e.closing.Load() {
		return nil
	}
	key := strings.ToLower(event)
	e.mu.Lock()
	loaded := e.hookIndexLoaded
	var matches []protocol.WorkflowSpec
	if loaded {
		if list := e.hookIndex[key]; len(list) > 0 {
			matches = append([]protocol.WorkflowSpec(nil), list...)
		}
	}
	e.mu.Unlock()

	if !loaded {
		list, err := e.store.ListWorkflows()
		if err != nil {
			return nil
		}
		hooks := make(map[string][]protocol.WorkflowSpec)
		for _, wf := range list {
			trig := strings.TrimSpace(wf.Trigger)
			if name, ok := cutPrefixFold(trig, "hook:"); ok {
				if k := strings.ToLower(strings.TrimSpace(name)); k != "" {
					hooks[k] = append(hooks[k], wf)
				}
			}
		}
		e.mu.Lock()
		e.hookIndex = hooks
		e.hookIndexLoaded = true
		if list := e.hookIndex[key]; len(list) > 0 {
			matches = append([]protocol.WorkflowSpec(nil), list...)
		}
		e.mu.Unlock()
	}

	if len(matches) == 0 {
		return nil
	}
	var started []protocol.WorkflowRun
	for _, wf := range matches {
		vars := make(map[string]string, len(payload)+1)
		vars["event.name"] = event
		for k, v := range payload {
			vars["event."+k] = v
		}
		dir := wf.Cwd
		if dir == "" {
			dir = cwd
		}
		run, err := e.Run(wf.ID, dir, vars)
		if err == nil {
			started = append(started, run)
		}
	}
	return started
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return "", false
}
