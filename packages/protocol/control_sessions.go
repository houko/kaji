package protocol

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Reasons a session counts as stuck.
const (
	// StuckNoAnswer is a session that has waited for an answer for control_center.needs_input_after.
	StuckNoAnswer = "no_answer"
	// StuckNoProgress is a session that works or waits, and has shown no progress for control_center.no_progress_after.
	StuckNoProgress = "no_progress"
	// StuckStopped is a session that stopped that long ago in the middle of a phase, without saying that it is done.
	StuckStopped = "stopped"
)

// ControlStuck says why a session is stuck.
type ControlStuck struct {
	Reason string `json:"reason"`
	// Since is when the wait began.
	Since time.Time `json:"since"`
	// Text says it in one sentence.
	Text string `json:"text"`
}

// ControlSessionsRequest chooses the sessions to report; the zero value reports all that are not archived.
type ControlSessionsRequest struct {
	// SessionIDs are IDs or the start of one.
	SessionIDs []string `json:"sessionIds,omitempty"`
	// Host is the name, the host ID or the server ID of a host.
	Host string `json:"host,omitempty"`
	// States are HookState constants.
	States []string `json:"states,omitempty"`
	// Stuck and NeedsInput leave only the sessions that are stuck, or wait for somebody.
	Stuck      bool `json:"stuck,omitempty"`
	NeedsInput bool `json:"needsInput,omitempty"`
	// Local asks for the daemon's own sessions only, as the control center does with its hosts.
	Local bool `json:"local,omitempty"`
}

// ControlSessionsResponse has one report for each session, the ones that wait for somebody or are stuck first and the finished ones last.
type ControlSessionsResponse struct {
	Sessions []ControlSessionReport `json:"sessions"`
	// NeedsInputAfterSeconds and NoProgressAfterSeconds are the times after which a session counts as stuck, 0 for never.
	NeedsInputAfterSeconds int64 `json:"needsInputAfterSeconds"`
	NoProgressAfterSeconds int64 `json:"noProgressAfterSeconds"`
}

// ControlSessionReport is everything the control center knows of one session. What is not known is left out.
type ControlSessionReport struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title,omitempty"`
	// Summary says in plain words what the session does, how far it is, what it needs and what is wrong.
	Summary string `json:"summary"`

	HostID   string `json:"hostId,omitempty"`
	ServerID string `json:"serverId,omitempty"`
	HostName string `json:"hostName"`
	// HostOffline says that all of this is the last known state.
	HostOffline bool `json:"hostOffline,omitempty"`
	// Incomplete says why a part of the report is missing.
	Incomplete string `json:"incomplete,omitempty"`

	// TaskKey is the task the session is registered for.
	TaskKey         string `json:"taskKey,omitempty"`
	ParentSessionID string `json:"parentSessionId,omitempty"`
	Provider        string `json:"provider"`
	Model           string `json:"model,omitempty"`

	WorkspaceID string `json:"workspaceId,omitempty"`
	// Repository is the GitHub repository as owner/name.
	Repository string `json:"repository,omitempty"`
	Branch     string `json:"branch,omitempty"`
	BaseBranch string `json:"baseBranch,omitempty"`
	// Directory is where the session works, and Worktree says that it is a worktree of its own.
	Directory string `json:"directory,omitempty"`
	Worktree  bool   `json:"worktree,omitempty"`

	// State is one of the HookState constants: what the session does as the daemon sees it.
	State string `json:"state"`
	// Phase is one of SessionPhases. PhaseReported says that the session named it; otherwise it is what its tool calls look like.
	Phase         string `json:"phase,omitempty"`
	PhaseReported bool   `json:"phaseReported,omitempty"`
	// Activity is what the session does at the moment, in one line.
	Activity string `json:"activity,omitempty"`
	Percent  *int   `json:"percent,omitempty"`
	Step     int    `json:"step,omitempty"`
	Steps    int    `json:"steps,omitempty"`
	// WaitingFor is what a session between turns goes on after.
	WaitingFor string `json:"waitingFor,omitempty"`
	// ProgressAt is the last sign of progress (ControlSession.ProgressAt), ReportedAt the last report of the session itself, and LastActivityAt the last output or tool call.
	ProgressAt          *time.Time `json:"progressAt,omitempty"`
	ProgressAgeSeconds  *int64     `json:"progressAgeSeconds,omitempty"`
	ReportedAt          *time.Time `json:"reportedAt,omitempty"`
	LastActivityAt      *time.Time `json:"lastActivityAt,omitempty"`
	LastActivitySeconds *int64     `json:"lastActivityAgeSeconds,omitempty"`

	// Needs is what the session needs from somebody, the oldest first.
	Needs []ControlNeed `json:"needs,omitempty"`
	// PullRequests are the change requests the session opened, and the one of its branch.
	PullRequests []ControlSessionPullRequest `json:"pullRequests,omitempty"`
	Tests        *SessionTestResults         `json:"tests,omitempty"`
	Git          *ControlSessionGit          `json:"git,omitempty"`

	// Error is why the last turn failed.
	Error string        `json:"error,omitempty"`
	Stuck *ControlStuck `json:"stuck,omitempty"`
}

// ControlNeed is one thing a session needs from somebody.
type ControlNeed struct {
	SessionNeed
	AgeSeconds int64 `json:"ageSeconds"`
	// RequestID is the permission request or the question to answer. Without one the session told of the need itself, and a message to it is the answer.
	RequestID string `json:"requestId,omitempty"`
}

// ControlSessionPullRequest is a change request of a session as it was last read.
type ControlSessionPullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	Title  string `json:"title,omitempty"`
	// State is open, merged or closed; empty while the change request was not read yet.
	State string `json:"state,omitempty"`
	Draft bool   `json:"draft,omitempty"`
	// Checks is passing, failed, pending or none; empty when it is not known.
	Checks       string   `json:"checks,omitempty"`
	FailedChecks []string `json:"failedChecks,omitempty"`
	Review       string   `json:"review,omitempty"`
	// Conflict says that it cannot be merged into its base branch as it is.
	Conflict bool `json:"conflict,omitempty"`
	// BehindBase says that its base branch has commits that it does not have.
	BehindBase bool       `json:"behindBase,omitempty"`
	CheckedAt  *time.Time `json:"checkedAt,omitempty"`
}

// ControlSessionGit compares the session's directory with the base branch.
type ControlSessionGit struct {
	// CommitsAhead counts the commits since the branch left its base.
	CommitsAhead int `json:"commitsAhead"`
	// FilesChanged, Additions and Deletions compare the files with that point, whether committed or not.
	FilesChanged int `json:"filesChanged"`
	Additions    int `json:"additions"`
	Deletions    int `json:"deletions"`
	// Uncommitted counts the files with changes that are not committed, new ones too.
	Uncommitted int       `json:"uncommitted"`
	ReadAt      time.Time `json:"readAt"`
}

// Complete fills in what follows from the rest at now: the ages, whether the session is stuck, and the summary. progressAt is the last sign of progress that counts for the session, its own or that of the sessions it waits for. A zero needsAfter or progressAfter never calls a session stuck.
func (r *ControlSessionReport) Complete(now time.Time, progressAt *time.Time, needsAfter, progressAfter time.Duration) {
	r.ProgressAgeSeconds, r.LastActivitySeconds = ageSeconds(now, r.ProgressAt), ageSeconds(now, r.LastActivityAt)
	for i := range r.Needs {
		r.Needs[i].AgeSeconds = *ageSeconds(now, &r.Needs[i].Since)
	}
	r.Stuck = nil
	if len(r.Needs) > 0 && r.State != HookStateDone && r.State != HookStateFailed {
		r.Stuck = NoAnswer(r.Needs[0].Since, now, needsAfter)
	}
	if r.Stuck == nil {
		r.Stuck = NoProgress(r.State, r.reportedPhase(), len(r.Needs) > 0, progressAt, now, progressAfter)
	}
	r.Summary = r.summarize(now)
}

func (r *ControlSessionReport) reportedPhase() string {
	if r.PhaseReported {
		return r.Phase
	}
	return ""
}

func ageSeconds(now time.Time, at *time.Time) *int64 {
	if at == nil {
		return nil
	}
	// The clock of a host can be ahead.
	return new(int64(max(0, now.Sub(*at)) / time.Second))
}

// NoAnswer says that a session has waited for an answer since then, if that is at least after; nil otherwise and when after is 0.
func NoAnswer(since, now time.Time, after time.Duration) *ControlStuck {
	if after == 0 || now.Sub(since) < after {
		return nil
	}
	return &ControlStuck{Reason: StuckNoAnswer, Since: since, Text: fmt.Sprintf("Nobody has answered for %s.", PlainAge(now.Sub(since)))}
}

// NoProgress says that a session has shown no progress since at, if it should have: nil when it has, when it is finished, failed or waits for somebody, when at is not known and when after is 0. phase is the one the session named, or empty.
func NoProgress(state, phase string, waits bool, at *time.Time, now time.Time, after time.Duration) *ControlStuck {
	if after == 0 || waits || at == nil || now.Sub(*at) < after {
		return nil
	}
	age := PlainAge(now.Sub(*at))
	switch state {
	case HookStateRunning, HookStateWaiting:
		return &ControlStuck{Reason: StuckNoProgress, Since: *at, Text: fmt.Sprintf("No progress update for %s.", age)}
	case HookStateDone, HookStateWaitingInput:
		if phase != "" && phase != PhaseDone {
			return &ControlStuck{Reason: StuckStopped, Since: *at, Text: fmt.Sprintf("Stopped %s ago while %s, without saying that it is done.", age, phase)}
		}
	}
	return nil
}

// PlainAge writes a time span as people say it, in minutes up to a day: under 1m, 12m, 3h 5m, 2d 4h.
func PlainAge(d time.Duration) string {
	m := int(d / time.Minute)
	switch {
	case m < 1:
		return "under 1m"
	case m < 60:
		return fmt.Sprintf("%dm", m)
	case m < 24*60:
		return strings.TrimSuffix(fmt.Sprintf("%dh %dm", m/60, m%60), " 0m")
	}
	h := m / 60
	return strings.TrimSuffix(fmt.Sprintf("%dd %dh", h/24, h%24), " 0h")
}

// plainStates says a state in words.
var plainStates = map[string]string{
	HookStateRunning:      "Working",
	HookStateNeedsInput:   "Waiting for an answer",
	HookStateWaiting:      "Waiting",
	HookStateWaitingReset: "Waiting for the usage limit to reset",
	HookStateFailed:       "Failed",
	HookStateWaitingInput: "Waiting for a message or a decision",
	HookStateDone:         "Not working",
	HookStateClosed:       "Closed",
}

func (r *ControlSessionReport) summarize(now time.Time) string {
	head := cmp.Or(plainStates[r.State], r.State)
	switch {
	case r.State == HookStateDone && r.reportedPhase() == PhaseDone:
		head = "Done"
	case r.State == HookStateWaiting && r.WaitingFor != "":
		head += " for " + r.WaitingFor
	case r.State == HookStateFailed && r.Error != "":
		head += ": " + oneLine(r.Error, maxProgressLine)
	}
	if p := r.reportedPhase(); p != "" && p != PhaseDone {
		head += ", " + p
	}
	if how := r.ProgressText(); how != "" {
		head += ", " + how
	}
	if r.Activity != "" && r.State != HookStateFailed {
		head += ": " + strings.TrimRight(r.Activity, ".")
	}
	out := []string{strings.TrimRight(head, ".") + "."}
	for _, n := range r.Needs {
		out = append(out, fmt.Sprintf("Needs %s for %s: %s.", needWords(n.Kind), PlainAge(now.Sub(n.Since)), strings.TrimRight(n.Text, ".")))
	}
	for _, p := range r.PullRequests {
		s := fmt.Sprintf("PR #%d", p.Number)
		if p.State != "" {
			s += " is " + p.State
		}
		if p.State == "open" && p.Checks != "" && p.Checks != ChecksNone {
			s += ", checks " + p.Checks
		}
		if p.State == "open" && p.Conflict {
			s += ", conflicts with its base branch"
		}
		if p.State == "open" && p.BehindBase {
			s += ", is behind its base branch"
		}
		out = append(out, s+".")
	}
	if t := r.Tests; t != nil {
		out = append(out, "Tests: "+strings.TrimRight(t.Plain(), ".")+".")
	}
	if r.Stuck != nil && r.Stuck.Reason != StuckNoAnswer {
		out = append(out, r.Stuck.Text)
	}
	if r.HostOffline {
		out = append(out, "Its host is offline, so this is the last known state.")
	}
	return strings.Join(out, " ")
}

// needWords names a kind of need with its article.
func needWords(kind string) string {
	switch kind {
	case NeedApproval:
		return "an approval"
	case NeedDecision:
		return "a decision"
	}
	return kind
}

// ProgressText is how far the session is, as in "step 3 of 8" or "40%"; empty when that is not known.
func (r *ControlSessionReport) ProgressText() string {
	var parts []string
	if r.Steps > 0 {
		parts = append(parts, fmt.Sprintf("step %d of %d", r.Step, r.Steps))
	}
	if r.Percent != nil {
		parts = append(parts, fmt.Sprintf("%d%%", *r.Percent))
	}
	return strings.Join(parts, ", ")
}

// Plain is t in words, as in "120 passed, 2 failed (go test ./...)".
func (t SessionTestResults) Plain() string {
	var parts []string
	for _, c := range []struct {
		n    int
		what string
	}{{t.Passed, "passed"}, {t.Failed, "failed"}, {t.Skipped, "skipped"}} {
		if c.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", c.n, c.what))
		}
	}
	counts := strings.Join(parts, ", ")
	switch {
	case counts == "":
		return cmp.Or(t.Summary, "no counts given")
	case t.Summary == "":
		return counts
	}
	return counts + " (" + t.Summary + ")"
}

// What the checks of a change request say.
const (
	ChecksPassing = "passing"
	ChecksFailed  = "failed"
	ChecksPending = "pending"
	ChecksNone    = "none"
)

// SortControlSessions puts the sessions that are stuck or wait for somebody first, then those at work, then the finished ones, each by host and title.
func SortControlSessions(list []ControlSessionReport) {
	rank := func(r *ControlSessionReport) int {
		switch {
		case r.Stuck != nil, r.State == HookStateNeedsInput, r.State == HookStateFailed:
			return 0
		case len(r.Needs) > 0, r.State == HookStateWaitingInput:
			return 1
		case r.State == HookStateDone, r.State == HookStateClosed:
			return 3
		}
		return 2
	}
	slices.SortStableFunc(list, func(a, b ControlSessionReport) int {
		return cmp.Or(cmp.Compare(rank(&a), rank(&b)), cmp.Compare(a.HostName, b.HostName), cmp.Compare(a.Title, b.Title), cmp.Compare(a.SessionID, b.SessionID))
	})
}
