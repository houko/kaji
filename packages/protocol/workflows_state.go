package protocol

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Workflow state-machine mode, ported from Paseo's workflow IR (packages/workflows/src/ir.ts): a workflow that declares
// `initial` and `states` runs one state at a time and routes each step's outcome through the state's `on` transitions to
// the next state or a terminal status, with bounded loops, typed inputs, computed values, and subject-key conflict policies.

// Terminal statuses a transition can end a run with.
const (
	WorkflowTerminalDone      = "done"
	WorkflowTerminalFailed    = "failed"
	WorkflowTerminalCancelled = "cancelled"
)

// Outcomes the engine produces itself, besides the ones a step reports.
const (
	WorkflowOutcomeOK               = "ok"
	WorkflowOutcomeError            = "error"
	WorkflowOutcomeTimeout          = "timeout"
	WorkflowOutcomeSkipped          = "skipped"
	WorkflowOutcomeMaxLoopsExceeded = "max_loops_exceeded"
)

// Subject conflict policies, applied when a run starts while another run of the same workflow holds the same subject key.
const (
	WorkflowConflictIgnore         = "ignore"
	WorkflowConflictQueue          = "queue"
	WorkflowConflictCancelPrevious = "cancel_previous"
	WorkflowConflictSignal         = "signal"
)

// WorkflowMachineFields are the state-machine additions to WorkflowSpec.
type WorkflowMachineFields struct {
	Initial    string                       `json:"initial,omitempty" yaml:"initial,omitempty"`
	States     map[string]WorkflowStep      `json:"states,omitempty" yaml:"states,omitempty"`
	Inputs     map[string]WorkflowInputSpec `json:"inputs,omitempty" yaml:"inputs,omitempty"`
	Values     map[string]string            `json:"values,omitempty" yaml:"values,omitempty"`
	Subject    *WorkflowSubject             `json:"subject,omitempty" yaml:"subject,omitempty"`
	MaxRuntime string                       `json:"maxRuntime,omitempty" yaml:"max_runtime,omitempty"`
}

// WorkflowStateFields are the state-machine additions to WorkflowStep.
type WorkflowStateFields struct {
	On          map[string]WorkflowTransition `json:"on,omitempty" yaml:"on,omitempty"`
	MaxLoops    int                           `json:"maxLoops,omitempty" yaml:"max_loops,omitempty"`
	When        string                        `json:"when,omitempty" yaml:"when,omitempty"`
	Title       string                        `json:"title,omitempty" yaml:"title,omitempty"`
	Summary     string                        `json:"summary,omitempty" yaml:"summary,omitempty"`
	Recommended string                        `json:"recommended,omitempty" yaml:"recommended,omitempty"`
	Duration    string                        `json:"duration,omitempty" yaml:"duration,omitempty"`
	Until       string                        `json:"until,omitempty" yaml:"until,omitempty"`
	MaxRuntime  string                        `json:"maxRuntime,omitempty" yaml:"max_runtime,omitempty"`
	Target      *WorkflowSessionTarget        `json:"target,omitempty" yaml:"target,omitempty"`
	AutoArchive bool                          `json:"autoArchive,omitempty" yaml:"auto_archive,omitempty"`
	Outputs     []string                      `json:"outputs,omitempty" yaml:"outputs,omitempty"`
}

// WorkflowAttemptFields are the per-attempt additions to WorkflowStepRun.
type WorkflowAttemptFields struct {
	Attempt int            `json:"attempt,omitempty"`
	Outcome string         `json:"outcome,omitempty"`
	Outputs map[string]any `json:"outputs,omitempty"`
}

// WorkflowMachineRunFields are the durable state-machine additions to WorkflowRun.
type WorkflowMachineRunFields struct {
	CurrentState   string              `json:"currentState,omitempty"`
	LoopCounts     map[string]int      `json:"loopCounts,omitempty"`
	Values         map[string]string   `json:"values,omitempty"`
	Outputs        map[string]any      `json:"outputs,omitempty"`
	SubjectKey     string              `json:"subjectKey,omitempty"`
	TerminalReason string              `json:"terminalReason,omitempty"`
	WakeAt         *time.Time          `json:"wakeAt,omitempty"`
	Gate           *WorkflowGateResult `json:"gate,omitempty"`
}

// WorkflowTransition is a state's target for one outcome: another state, or a terminal status with an optional reason and outputs. In YAML it is either a bare state name / terminal status or a mapping.
type WorkflowTransition struct {
	Next     string            `json:"next,omitempty" yaml:"next,omitempty"`
	Terminal string            `json:"terminal,omitempty" yaml:"terminal,omitempty"`
	Reason   string            `json:"reason,omitempty" yaml:"reason,omitempty"`
	Outputs  map[string]string `json:"outputs,omitempty" yaml:"outputs,omitempty"`
}

// UnmarshalYAML accepts `next_state`, `done` / `succeeded` / `failed` / `cancelled`, or a {next | terminal, reason, outputs} mapping.
func (t *WorkflowTransition) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*t = transitionFromString(n.Value)
		return nil
	}
	type plain WorkflowTransition
	var p plain
	if err := n.Decode(&p); err != nil {
		return err
	}
	*t = WorkflowTransition(p)
	t.Terminal = normalizeTerminal(t.Terminal)
	return nil
}

// UnmarshalJSON accepts the same string shorthand as YAML.
func (t *WorkflowTransition) UnmarshalJSON(b []byte) error {
	var str string
	if json.Unmarshal(b, &str) == nil {
		*t = transitionFromString(str)
		return nil
	}
	type plain WorkflowTransition
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*t = WorkflowTransition(p)
	t.Terminal = normalizeTerminal(t.Terminal)
	return nil
}

func transitionFromString(v string) WorkflowTransition {
	v = strings.TrimSpace(v)
	switch v {
	case "done", "succeeded", "failed", "cancelled", "canceled":
		return WorkflowTransition{Terminal: normalizeTerminal(v)}
	}
	return WorkflowTransition{Next: v}
}

func normalizeTerminal(v string) string {
	switch v {
	case "succeeded":
		return WorkflowTerminalDone
	case "canceled":
		return WorkflowTerminalCancelled
	}
	return v
}

// WorkflowInputSpec declares a typed run input.
type WorkflowInputSpec struct {
	Type     string `json:"type,omitempty" yaml:"type,omitempty"` // "string" | "number" | "boolean"
	Required bool   `json:"required,omitempty" yaml:"required,omitempty"`
	Default  any    `json:"default,omitempty" yaml:"default,omitempty"`
	Choices  []any  `json:"choices,omitempty" yaml:"choices,omitempty"`
}

// WorkflowSubject keys a run by a template evaluated at start, so concurrent runs about the same subject follow OnConflict.
type WorkflowSubject struct {
	Key        string `json:"key" yaml:"key"`
	OnConflict string `json:"onConflict,omitempty" yaml:"on_conflict,omitempty"`
}

// WorkflowSessionTarget places a session step in a directory or a git worktree created for it.
type WorkflowSessionTarget struct {
	Cwd      string                  `json:"cwd,omitempty" yaml:"cwd,omitempty"`
	Worktree *WorkflowWorktreeTarget `json:"worktree,omitempty" yaml:"worktree,omitempty"`
}

// WorkflowWorktreeTarget mirrors Paseo's worktree modes: branch-off a new branch, check out an existing branch, or check out a pull request.
type WorkflowWorktreeTarget struct {
	Mode      string `json:"mode" yaml:"mode"` // "branch-off" | "checkout-branch" | "checkout-pr"
	NewBranch string `json:"newBranch,omitempty" yaml:"new_branch,omitempty"`
	Base      string `json:"base,omitempty" yaml:"base,omitempty"`
	Branch    string `json:"branch,omitempty" yaml:"branch,omitempty"`
	PRNumber  string `json:"prNumber,omitempty" yaml:"pr_number,omitempty"`
}

// GateChoices are a gate's options; YAML and JSON accept plain strings or {id, label, description} mappings.
type GateChoices []WorkflowGateChoice

// WorkflowGateChoice is one option of a gate. A plain string in YAML or JSON is both its ID and label.
type WorkflowGateChoice struct {
	ID          string `json:"id" yaml:"id"`
	Label       string `json:"label,omitempty" yaml:"label,omitempty"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
}

func (c *WorkflowGateChoice) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*c = WorkflowGateChoice{ID: n.Value, Label: n.Value}
		return nil
	}
	type plain WorkflowGateChoice
	var p plain
	if err := n.Decode(&p); err != nil {
		return err
	}
	*c = WorkflowGateChoice(p)
	return c.fill()
}

func (c *WorkflowGateChoice) UnmarshalJSON(b []byte) error {
	var str string
	if json.Unmarshal(b, &str) == nil {
		*c = WorkflowGateChoice{ID: str, Label: str}
		return nil
	}
	type plain WorkflowGateChoice
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*c = WorkflowGateChoice(p)
	return c.fill()
}

func (c *WorkflowGateChoice) fill() error {
	if strings.TrimSpace(c.ID) == "" {
		if strings.TrimSpace(c.Label) == "" {
			return errors.New("gate choice needs an id or label")
		}
		c.ID = c.Label
	}
	if c.Label == "" {
		c.Label = c.ID
	}
	return nil
}

// WorkflowGateResult is how the last gate of a run was resolved, available as ${{ gate.choice }}, ${{ gate.note }}, ${{ gate.actor }}.
type WorkflowGateResult struct {
	StepID string `json:"stepId"`
	Choice string `json:"choice"`
	Note   string `json:"note,omitempty"`
	Actor  string `json:"actor,omitempty"`
}

// WorkflowGateResolveRequest resolves a run's pending gate.
type WorkflowGateResolveRequest struct {
	RunID  string `json:"runId"`
	Choice string `json:"choice"`
	Note   string `json:"note,omitempty"`
	Actor  string `json:"actor,omitempty"`
}
