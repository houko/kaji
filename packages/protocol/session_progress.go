package protocol

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Progress of a session: what it says about its own work with the report_progress tool or kaji session progress, and what its to-do list shows meanwhile. The control center reads it for whoever manages the work.

const (
	// MsgSessionProgressReportReq changes what a session says about its progress.
	MsgSessionProgressReportReq  = "session.progress.report.request"
	MsgSessionProgressReportResp = "session.progress.report.response"
)

// Phases of a session's work.
const (
	PhaseInvestigating = "investigating" // finds out what is to be done
	PhaseImplementing  = "implementing"  // makes the change
	PhaseTesting       = "testing"       // checks that it works
	PhaseWaiting       = "waiting"       // for something that ends by itself, such as CI or a review
	PhaseBlocked       = "blocked"       // cannot go on until somebody helps
	PhaseDone          = "done"          // everything asked for is finished
)

// SessionPhases lists the phases in the order that work goes through them.
var SessionPhases = []string{PhaseInvestigating, PhaseImplementing, PhaseTesting, PhaseWaiting, PhaseBlocked, PhaseDone}

// Kinds of what a session needs from somebody.
const (
	NeedInput       = "input"       // information that only a person has
	NeedApproval    = "approval"    // permission for something it may not do by itself
	NeedCredentials = "credentials" // an account, a key or a sign-in
	NeedDecision    = "decision"    // a choice between ways to go on
)

// SessionNeedKinds lists the kinds of needs.
var SessionNeedKinds = []string{NeedInput, NeedApproval, NeedCredentials, NeedDecision}

const (
	maxProgressLine = 200
	maxNeedText     = 500
	maxNeeds        = 10
	maxSteps        = 10000
)

// SessionProgress is the last known progress of a session. It is replaced, never changed in place.
type SessionProgress struct {
	// Phase is one of SessionPhases; empty while the session has not named one, or since a new message ended a phase that waited or was done.
	Phase string `json:"phase,omitempty"`
	// Activity is what the session does at the moment, in one line.
	Activity string `json:"activity,omitempty"`
	// Percent is how much of the work is done, and Step of Steps the same in steps. Either is set only when the session knows it.
	Percent *int `json:"percent,omitempty"`
	Step    int  `json:"step,omitempty"`
	Steps   int  `json:"steps,omitempty"`
	// Needs is what the session needs from somebody, the oldest first.
	Needs []SessionNeed `json:"needs,omitempty"`
	// PullRequest is the URL of the change request the session opened.
	PullRequest string              `json:"pullRequest,omitempty"`
	Tests       *SessionTestResults `json:"tests,omitempty"`
	// ReportedAt is when the session last reported; nil when it never did and only Todo is known.
	ReportedAt *time.Time `json:"reportedAt,omitempty"`
	// Todo is the session's own to-do list, which the daemon follows without a report.
	Todo *SessionTodoProgress `json:"todo,omitempty"`
}

// SessionNeed is one thing a session needs from somebody.
type SessionNeed struct {
	// Kind is one of SessionNeedKinds.
	Kind string `json:"kind"`
	Text string `json:"text"`
	// Since is when the session first asked for it.
	Since time.Time `json:"since"`
}

// SessionTestResults sums up the last test run a session told about.
type SessionTestResults struct {
	Passed  int `json:"passed,omitempty"`
	Failed  int `json:"failed,omitempty"`
	Skipped int `json:"skipped,omitempty"`
	// Summary says in one line what was run, or what fails.
	Summary string    `json:"summary,omitempty"`
	At      time.Time `json:"at"`
}

// SessionTodoProgress counts a session's to-do list.
type SessionTodoProgress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
	// Current is the item in progress.
	Current string `json:"current,omitempty"`
	// At is when the list last changed.
	At time.Time `json:"at"`
}

// SessionProgressReport changes the progress of a session. What is left out stays as it is, except that Activity is cleared by a new Phase, Percent and Step replace each other, and the phase done clears the needs.
type SessionProgressReport struct {
	SessionID string `json:"sessionId"`
	Phase     string `json:"phase,omitempty"`
	Activity  string `json:"activity,omitempty"`
	Percent   *int   `json:"percent,omitempty"`
	Step      int    `json:"step,omitempty"`
	Steps     int    `json:"steps,omitempty"`
	// Needs replaces the list; an empty one that is not nil clears it. A need that was there before keeps its age. Since is ignored.
	Needs       []SessionNeed `json:"needs,omitzero"`
	PullRequest string        `json:"pullRequest,omitempty"`
	// Tests replaces the last results. At is ignored.
	Tests *SessionTestResults `json:"tests,omitempty"`
}

// SessionProgressResponse is the session after a report.
type SessionProgressResponse struct {
	Session SessionSnapshot `json:"session"`
}

// Apply returns p after the report r, made at now. p may be nil and is not changed.
func (p *SessionProgress) Apply(r SessionProgressReport, now time.Time) (*SessionProgress, error) {
	var next SessionProgress
	if p != nil {
		next = *p
	}
	r.Phase = strings.ToLower(strings.TrimSpace(r.Phase))
	r.Activity = oneLine(r.Activity, maxProgressLine)
	r.PullRequest = strings.TrimSpace(r.PullRequest)
	if r.Phase == "" && r.Activity == "" && r.Percent == nil && r.Step == 0 && r.Steps == 0 && r.Needs == nil && r.PullRequest == "" && r.Tests == nil {
		return nil, errors.New("the report says nothing; give at least a phase or an activity")
	}
	if r.Phase != "" {
		if !slices.Contains(SessionPhases, r.Phase) {
			return nil, fmt.Errorf("unknown phase %q (expected %s)", r.Phase, strings.Join(SessionPhases, ", "))
		}
		if r.Phase != next.Phase {
			next.Phase, next.Activity = r.Phase, ""
		}
	}
	if r.Activity != "" {
		next.Activity = r.Activity
	}
	if r.Percent != nil && (*r.Percent < 0 || *r.Percent > 100) {
		return nil, errors.New("percent must be between 0 and 100")
	}
	if r.Step < 0 || r.Steps < 0 || r.Step > r.Steps || r.Steps > maxSteps {
		return nil, fmt.Errorf("step must be between 0 and steps, and steps at most %d", maxSteps)
	}
	if r.Percent != nil || r.Steps > 0 {
		next.Percent, next.Step, next.Steps = nil, r.Step, r.Steps
		if r.Percent != nil {
			next.Percent = new(*r.Percent)
		}
	}
	if r.Phase == PhaseDone {
		if len(r.Needs) > 0 {
			return nil, errors.New("a session that is done needs nothing; use blocked or waiting")
		}
		next.Needs = nil
	}
	if r.Needs != nil {
		needs, err := mergeNeeds(next.Needs, r.Needs, now)
		if err != nil {
			return nil, err
		}
		next.Needs = needs
	}
	if r.PullRequest != "" {
		ref, ok := ParseChangeRequestURL(r.PullRequest)
		if !ok {
			return nil, fmt.Errorf("%q is not the URL of a pull request", r.PullRequest)
		}
		next.PullRequest = ref.URL
	}
	if t := r.Tests; t != nil {
		if t.Passed < 0 || t.Failed < 0 || t.Skipped < 0 {
			return nil, errors.New("test counts must not be negative")
		}
		next.Tests = &SessionTestResults{Passed: t.Passed, Failed: t.Failed, Skipped: t.Skipped, Summary: oneLine(t.Summary, maxProgressLine), At: now}
	}
	next.ReportedAt = &now
	return &next, nil
}

func mergeNeeds(last, given []SessionNeed, now time.Time) ([]SessionNeed, error) {
	if len(given) > maxNeeds {
		return nil, fmt.Errorf("at most %d needs can be reported", maxNeeds)
	}
	var out []SessionNeed
	for _, n := range given {
		n.Kind, n.Text, n.Since = strings.ToLower(strings.TrimSpace(n.Kind)), oneLine(n.Text, maxNeedText), now
		if !slices.Contains(SessionNeedKinds, n.Kind) {
			return nil, fmt.Errorf("unknown need %q (expected %s)", n.Kind, strings.Join(SessionNeedKinds, ", "))
		}
		if n.Text == "" {
			return nil, fmt.Errorf("say in text what the %s is about", n.Kind)
		}
		same := func(o SessionNeed) bool { return o.Kind == n.Kind && o.Text == n.Text }
		if i := slices.IndexFunc(last, same); i >= 0 {
			n.Since = last[i].Since
		}
		if !slices.ContainsFunc(out, same) {
			out = append(out, n)
		}
	}
	slices.SortStableFunc(out, func(a, b SessionNeed) int { return a.Since.Compare(b.Since) })
	return out, nil
}

// Resumed returns p after a message started or reached a turn: what the session waited for has happened, and one that was done has new work. With answered the message is from a person or another session, which also answers what the session needed.
func (p *SessionProgress) Resumed(answered bool) *SessionProgress {
	if p == nil {
		return nil
	}
	next := *p
	if answered {
		next.Needs = nil
	}
	switch {
	case next.Phase == PhaseDone:
		next.Percent, next.Step, next.Steps, next.Tests = nil, 0, 0, nil
		fallthrough
	case next.Phase == PhaseWaiting, next.Phase == PhaseBlocked && answered:
		next.Phase, next.Activity = "", ""
	}
	if t := next.Todo; t != nil && t.Done == t.Total {
		next.Todo = nil
	}
	if next.isEmpty() {
		return nil
	}
	return &next
}

func (p *SessionProgress) isEmpty() bool {
	return p == nil || reflect.DeepEqual(*p, SessionProgress{ReportedAt: p.ReportedAt})
}

// WithTodos returns p with the state of the session's to-do list, and whether that is news. An empty list takes it away.
func (p *SessionProgress) WithTodos(todos []TodoItem, now time.Time) (*SessionProgress, bool) {
	var next SessionProgress
	if p != nil {
		next = *p
	}
	last := next.Todo
	if len(todos) == 0 {
		if last == nil {
			return p, false
		}
		next.Todo = nil
		return &next, true
	}
	t := SessionTodoProgress{Total: len(todos), At: now}
	for _, item := range todos {
		switch item.Status {
		case "completed":
			t.Done++
		case "in_progress":
			if t.Current == "" {
				t.Current = oneLine(item.Content, maxProgressLine)
			}
		}
	}
	if last != nil && last.Done == t.Done && last.Total == t.Total && last.Current == t.Current {
		return p, false
	}
	next.Todo = &t
	return &next, true
}

// Equal reports whether p and o say the same.
func (p *SessionProgress) Equal(o *SessionProgress) bool { return p == o || reflect.DeepEqual(p, o) }

// UpdatedAt is when p last changed by a report or by the to-do list; zero when p is nil.
func (p *SessionProgress) UpdatedAt() time.Time {
	var at time.Time
	if p == nil {
		return at
	}
	if p.ReportedAt != nil {
		at = *p.ReportedAt
	}
	if p.Todo != nil && p.Todo.At.After(at) {
		at = p.Todo.At
	}
	return at
}

// NeedsSince is when the oldest need was reported, nil without one.
func (p *SessionProgress) NeedsSince() *time.Time {
	if p == nil || len(p.Needs) == 0 {
		return nil
	}
	return new(p.Needs[0].Since)
}

// Now is what the session does and how far it is, whichever of its report and its to-do list is newer. Percent and steps come from the same one of the two.
func (p *SessionProgress) Now() (activity string, percent *int, step, steps int) {
	if p == nil {
		return "", nil, 0, 0
	}
	activity, percent, step, steps = p.Activity, p.Percent, p.Step, p.Steps
	t := p.Todo
	if t == nil {
		return activity, percent, step, steps
	}
	newer := p.ReportedAt == nil || t.At.After(*p.ReportedAt)
	if t.Current != "" && (newer || activity == "") {
		activity = t.Current
	}
	if newer || percent == nil && steps == 0 {
		percent, step, steps = nil, t.Done, t.Total
	}
	return activity, percent, step, steps
}

// oneLine puts text on one line of at most limit characters.
func oneLine(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:limit-1])) + "…"
}
