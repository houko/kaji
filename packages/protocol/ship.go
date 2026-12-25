package protocol

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Ship and Restack (Amp's Ship button and Restack): Ship hands delivery of a workspace's work to its session under the delivery policy its project chose, and Restack asks the session to rewrite the branch's commits into a clean series while the daemon proves the final tree did not change.
const (
	MsgWorkspaceShipReq            = "workspace.ship.request"
	MsgWorkspaceShipResp           = "workspace.ship.response"
	MsgWorkspaceRestackReq         = "workspace.restack.request"
	MsgWorkspaceRestackResp        = "workspace.restack.response"
	MsgWorkspaceRestackResolveReq  = "workspace.restack.resolve.request"
	MsgWorkspaceRestackResolveResp = "workspace.restack.resolve.response"
)

// ShipMode is how a project delivers finished work.
type ShipMode string

const (
	// ShipTrunk commits, replays the branch onto the base branch, tests and pushes straight to the base branch.
	ShipTrunk ShipMode = "trunk"
	// ShipBranchPR pushes the feature branch and opens a pull request into the base branch.
	ShipBranchPR ShipMode = "branch_pr"
	// ShipCustom runs a saved prompt the project names.
	ShipCustom ShipMode = "custom"
)

// ShipModes lists the ship modes in the order the project settings offer them.
var ShipModes = []ShipMode{ShipBranchPR, ShipTrunk, ShipCustom}

// Built-in saved prompts Ship and Restack run.
const (
	ShipTrunkPrompt  = "ship-trunk"
	ShipBranchPrompt = "ship-branch"
	RestackPrompt    = "restack"
	// ShipTestCommandField is the field of the ship prompts that names the test command.
	ShipTestCommandField = "test_command"
)

// LabelShip marks a session whose ship prompt is queued or running; its value is the user message ID of that prompt, and the daemon removes it when the turn the prompt started ends.
const LabelShip = "kaji.ship"

// Message ID prefixes of the prompts Ship and Restack send, so their user rows can be found again.
const (
	ShipMessagePrefix    = "ship-"
	RestackMessagePrefix = "restack-"
)

// ShipPolicy is a project's delivery policy: kaji.yaml's top-level ship section, or the project settings' ShipMode and ShipPrompt when the repository declares none.
type ShipPolicy struct {
	Mode ShipMode `json:"mode,omitempty" yaml:"mode,omitempty"`
	// Prompt names the saved prompt to run; empty runs the mode's built-in prompt (ship-trunk or ship-branch). A custom policy must name one.
	Prompt string `json:"prompt,omitempty" yaml:"prompt,omitempty"`
	// TestCommand fills the ship prompt's test_command field.
	TestCommand string `json:"testCommand,omitempty" yaml:"test_command,omitempty"`
	// Confirm asks before shipping; nil means true.
	Confirm *bool `json:"confirm,omitempty" yaml:"confirm,omitempty"`
}

// Valid reports whether m is a known ship mode.
func (m ShipMode) Valid() bool {
	switch m {
	case ShipTrunk, ShipBranchPR, ShipCustom:
		return true
	}
	return false
}

// ResolveShipPolicy picks the policy that applies: the repository's when it declares one, else the project's settings, else branch_pr. It fills the mode's built-in prompt and validates the result.
func ResolveShipPolicy(repo *ShipPolicy, project *Project) (ShipPolicy, error) {
	var p ShipPolicy
	switch {
	case repo != nil:
		p = *repo
	case project != nil:
		p = ShipPolicy{Mode: project.ShipMode, Prompt: strings.TrimSpace(project.ShipPrompt)}
	}
	if p.Mode == "" {
		p.Mode = ShipBranchPR
	}
	if !p.Mode.Valid() {
		return ShipPolicy{}, fmt.Errorf("unknown ship mode %q (want trunk, branch_pr or custom)", p.Mode)
	}
	p.Prompt = strings.TrimSpace(p.Prompt)
	p.TestCommand = strings.TrimSpace(p.TestCommand)
	if p.Prompt == "" {
		switch p.Mode {
		case ShipTrunk:
			p.Prompt = ShipTrunkPrompt
		case ShipBranchPR:
			p.Prompt = ShipBranchPrompt
		default:
			return ShipPolicy{}, errors.New("ship mode custom needs the name of a saved prompt")
		}
	}
	if err := ValidatePromptName(p.Prompt); err != nil {
		return ShipPolicy{}, err
	}
	return p, nil
}

// Confirms reports whether shipping asks for confirmation first.
func (p ShipPolicy) Confirms() bool { return p.Confirm == nil || *p.Confirm }

// ShipTarget is where a ship delivers, as the confirmation names it.
type ShipTarget struct {
	Mode   ShipMode `json:"mode"`
	Prompt string   `json:"prompt"`
	Branch string   `json:"branch,omitempty"`
	Base   string   `json:"base,omitempty"`
	// Remote is the remote the base branch tracks, origin when it tracks none.
	Remote string `json:"remote,omitempty"`
	// PullRequestURL is the branch's open pull request, which a branch_pr ship updates instead of opening another.
	PullRequestURL string `json:"pullRequestUrl,omitempty"`
}

// Describe is the target in English for the CLI's confirmation; the app words it in the user's language.
func (t ShipTarget) Describe() string {
	switch t.Mode {
	case ShipTrunk:
		return fmt.Sprintf("Push to %s on %s after replaying onto it", t.Base, t.Remote)
	case ShipBranchPR:
		if t.PullRequestURL != "" {
			return fmt.Sprintf("Push branch %s and update its pull request %s", t.Branch, t.PullRequestURL)
		}
		return fmt.Sprintf("Push branch %s and open a pull request into %s", t.Branch, t.Base)
	}
	return fmt.Sprintf("Run the saved prompt %s on %s", t.Prompt, t.Branch)
}

// WorkspaceShipRequest ships a workspace: it renders the policy's prompt and sends it to SessionID, or to the workspace's running session, its most recent one, or a new session when it has none. Fields add or override prompt field values. DryRun only resolves the target and the session for the confirmation.
type WorkspaceShipRequest struct {
	WorkspaceID string            `json:"workspaceId"`
	SessionID   string            `json:"sessionId,omitempty"`
	Fields      map[string]string `json:"fields,omitempty"`
	DryRun      bool              `json:"dryRun,omitempty"`
}

// WorkspaceShipResponse is the resolved target and the session that receives (or, for a dry run, would receive) the ship prompt. A dry run without a session in the workspace leaves Session nil: shipping starts a new one.
type WorkspaceShipResponse struct {
	Target  ShipTarget       `json:"target"`
	Confirm bool             `json:"confirm"`
	Session *SessionSnapshot `json:"session,omitempty"`
	// Created is set when the ship started a new session.
	Created bool `json:"created,omitempty"`
	// Text is the rendered prompt that was sent; empty for a dry run.
	Text string `json:"text,omitempty"`
}

// RestackStatus is where a restack stands.
type RestackStatus string

const (
	// RestackPending waits for the session's restack turn to end.
	RestackPending RestackStatus = "pending"
	// RestackEqual is a rewrite whose final tree matches the old head's.
	RestackEqual RestackStatus = "equal"
	// RestackMismatch is a rewrite whose final tree differs; the user resets or keeps it.
	RestackMismatch RestackStatus = "mismatch"
	// RestackReset is a mismatch the user reset to the old head.
	RestackReset RestackStatus = "reset"
	// RestackKept is a mismatch the user kept.
	RestackKept RestackStatus = "kept"
)

// RestackFileStat is one file whose content a restack changed.
type RestackFileStat struct {
	Path      string `json:"path"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

// Restack is one restack request and its verification. The daemon records the branch's head, tree and merge base before the session starts, saves the head as BackupRef, and compares the trees when the session's restack turn ends.
type Restack struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	SessionID   string `json:"sessionId,omitempty"`
	// MessageID is the user row ID of the restack prompt, which ties the turn it starts to this restack.
	MessageID string `json:"messageId"`
	Cwd       string `json:"cwd"`
	Branch    string `json:"branch"`
	Base      string `json:"base"`
	MergeBase string `json:"mergeBase"`
	OldHead   string `json:"oldHead"`
	OldTree   string `json:"oldTree"`
	BackupRef string `json:"backupRef"`
	// OldCommits and NewCommits count the branch's commits since the merge base before and after the rewrite.
	OldCommits int    `json:"oldCommits"`
	NewCommits int    `json:"newCommits,omitempty"`
	NewHead    string `json:"newHead,omitempty"`
	// Pushed marks a branch whose upstream already had its commits, so the rewrite needs a force push that Kaji never does itself.
	Pushed bool          `json:"pushed,omitempty"`
	Status RestackStatus `json:"status"`
	// Files is the difference between the old and the new head of a mismatch.
	Files []RestackFileStat `json:"files,omitempty"`
	// TurnID and RowSequence locate the restack card in the session's timeline.
	TurnID      string    `json:"turnId,omitempty"`
	RowSequence int64     `json:"rowSequence,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// RestackBackupRef is the ref a restack saves the old head under.
func RestackBackupRef(unix int64) string { return fmt.Sprintf("refs/kaji/restack/%d", unix) }

// WorkspaceRestackRequest asks the session SessionID, or the workspace's running, most recent or a new session, to restack the workspace's branch.
type WorkspaceRestackRequest struct {
	WorkspaceID string `json:"workspaceId"`
	SessionID   string `json:"sessionId,omitempty"`
}

// WorkspaceRestackResponse is the recorded restack and the session that received the prompt.
type WorkspaceRestackResponse struct {
	Restack Restack         `json:"restack"`
	Session SessionSnapshot `json:"session"`
	Created bool            `json:"created,omitempty"`
}

// Actions on a restack whose tree changed.
const (
	RestackActionReset = "reset"
	RestackActionKeep  = "keep"
)

// WorkspaceRestackResolveRequest settles a mismatched restack: reset hard-resets the branch to the saved old head, keep accepts the rewrite.
type WorkspaceRestackResolveRequest struct {
	RestackID string `json:"restackId"`
	Action    string `json:"action"`
}

// ValidateShip checks the project's ship settings: a known mode, and a saved prompt name for a custom one.
func (p Project) ValidateShip() error {
	if p.ShipMode == "" && p.ShipPrompt == "" {
		return nil
	}
	_, err := ResolveShipPolicy(nil, &p)
	return err
}
