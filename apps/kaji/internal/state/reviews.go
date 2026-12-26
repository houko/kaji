package state

import (
	"context"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReviewsState holds the review session runs of the workspaces the app opened (Amp's code review): a separate reviewer session applies the repository's checks to a session's changes, writes its findings as review notes, and a card on the reviewed session's chat sends them to it.
type ReviewsState struct {
	app *AppState
	// byID maps run ID to the run as the daemon last listed or pushed it.
	byID *core.Signal[map[string]protocol.ReviewRun]
	// Checks are the selected workspace's checks for the diff pane's Review menu, loaded when it opens; ChecksError describes repository checks that were left out.
	Checks      *core.Signal[[]protocol.ReviewCheck]
	ChecksError *core.Signal[string]
	// Picked names the checks the Review menu applies; empty applies every check that covers the changed files.
	Picked *core.Signal[[]string]
}

func newReviewsState(cx *core.Scope, s *AppState) *ReviewsState {
	return &ReviewsState{
		app:         s,
		byID:        core.NewSignalFunc(cx, map[string]protocol.ReviewRun(nil), nil),
		Checks:      core.NewSignalFunc(cx, []protocol.ReviewCheck(nil), nil),
		ChecksError: core.NewSignal(cx, ""),
		Picked:      core.NewSignalFunc(cx, []string(nil), slices.Equal[[]string]),
	}
}

// apply shows runs as the daemon listed or pushed them; a run older than the one shown is ignored.
func (r *ReviewsState) apply(runs ...protocol.ReviewRun) {
	cur := r.byID.GetUntracked()
	next := make(map[string]protocol.ReviewRun, len(cur)+len(runs))
	for id, run := range cur {
		next[id] = run
	}
	for _, run := range runs {
		if old, ok := next[run.ID]; ok && run.UpdatedAt.Before(old.UpdatedAt) {
			continue
		}
		next[run.ID] = run
	}
	r.byID.Set(next)
}

// ForSession returns the newest review of sessionID whose card is still open, nil when there is none (tracked).
func (r *ReviewsState) ForSession(sessionID string) *protocol.ReviewRun {
	var best *protocol.ReviewRun
	for _, run := range r.byID.Get() {
		if run.SessionID != sessionID || run.Acknowledged || sessionID == "" {
			continue
		}
		if best == nil || run.CreatedAt.After(best.CreatedAt) {
			best = &run
		}
	}
	return best
}

// Run returns one run by ID (tracked).
func (r *ReviewsState) Run(id string) (protocol.ReviewRun, bool) {
	run, ok := r.byID.Get()[id]
	return run, ok
}

// call runs a review request and shows the run the daemon answers with, or the error; done, when set, gets the run on the UI thread.
func (r *ReviewsState) call(op func(ctx context.Context, cl *client.Client) (protocol.ReviewRun, error), done func(protocol.ReviewRun)) {
	cl := r.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		run, err := op(ctx, cl)
		r.app.Scope.Post(func() {
			if err != nil {
				r.app.NotifyError(err.Error())
				return
			}
			r.apply(run)
			if done != nil {
				done(run)
			}
		})
	}()
}

// Start asks for a review of sessionID's changes in scope with the checks named (all that apply when none) and focus; a review of the session still running takes the request instead of a second reviewer.
func (r *ReviewsState) Start(sessionID string, scope protocol.ReviewScope, checks []string, focus string) {
	if sessionID == "" {
		r.app.NotifyError(locales.ReviewNeedsSession(r.app.Scope))
		return
	}
	attached := false
	r.call(func(ctx context.Context, cl *client.Client) (protocol.ReviewRun, error) {
		res, err := cl.RunReview(ctx, protocol.ReviewRunRequest{SessionID: sessionID, Scope: scope, Checks: checks, Focus: focus})
		attached = res.Attached
		return res.Run, err
	}, func(protocol.ReviewRun) {
		if attached {
			r.app.NotifyInfo(locales.ReviewAttached(r.app.Scope))
		}
	})
}

// StartFromDiff reviews the selected session's changes in the scope the diff pane shows, with the checks picked in its Review menu.
func (r *ReviewsState) StartFromDiff() {
	// The daemon reviews what changed in the session's folder, which one of several repositories is not.
	if r.app.ActiveRepository() != "" {
		r.app.NotifyError(locales.ReviewNeedsWorkspace(r.app.Scope))
		return
	}
	sessionID := ""
	if a := r.app.SelectedSession(); a != nil && a.SideChatOf == "" && !protocol.IsReviewSession(*a) {
		sessionID = a.ID
	}
	r.Start(sessionID, r.DiffScope(), r.Picked.GetUntracked(), "")
}

// DiffScope is the review scope of what the diff pane shows: a turn's changes, the uncommitted ones, or the whole branch.
func (r *ReviewsState) DiffScope() protocol.ReviewScope {
	switch r.app.DiffMode.GetUntracked() {
	case protocol.DiffModeTurn:
		if t := core.Untracked(r.app.Scope, r.app.DiffReview.SelectedTurn); t != nil {
			return protocol.ReviewTurnScope(t.TurnID)
		}
		return protocol.ReviewScopeWorkingTree
	case protocol.DiffModeWorkingTree, protocol.DiffModeStaged:
		return protocol.ReviewScopeWorkingTree
	default:
		return protocol.ReviewScopeBranch
	}
}

// SendToSession sends a finished review's findings to the session it reviewed and closes its card.
func (r *ReviewsState) SendToSession(id string) {
	r.call(func(ctx context.Context, cl *client.Client) (protocol.ReviewRun, error) {
		if _, err := cl.SendReview(ctx, id); err != nil {
			return protocol.ReviewRun{}, err
		}
		return cl.AcknowledgeReview(ctx, id)
	}, nil)
}

// Dismiss closes a finished review's card; its reviewer moves to the archive and its notes stay in the diff.
func (r *ReviewsState) Dismiss(id string) {
	r.call(func(ctx context.Context, cl *client.Client) (protocol.ReviewRun, error) {
		return cl.AcknowledgeReview(ctx, id)
	}, nil)
}

// OpenInDiff shows a review's notes in the diff pane, scoped to the changes it reviewed.
func (r *ReviewsState) OpenInDiff(run protocol.ReviewRun) {
	app := r.app
	if turnID, ok := run.Scope.TurnID(); ok {
		if run.SessionID != app.SelectedSessionID.GetUntracked() {
			app.SelectSession(run.SessionID)
		}
		app.DiffReview.OpenTurn(turnID)
		return
	}
	mode := protocol.DiffModeAll
	if run.Scope == protocol.ReviewScopeWorkingTree {
		mode = protocol.DiffModeWorkingTree
	}
	app.DiffMode.Set(mode)
	app.SelectedDiffPath.Set("")
	if app.SplitPane.GetUntracked() != PaneDiff {
		app.ActivePane.Set(PaneDiff)
	}
}

// OpenReviewer opens a review's reviewer session.
func (r *ReviewsState) OpenReviewer(run protocol.ReviewRun) {
	r.app.ActivePane.Set(PaneChat)
	r.app.SelectSession(run.ReviewerSessionID)
}

// LoadChecks lists the selected workspace's checks for the Review menu.
func (r *ReviewsState) LoadChecks() {
	cl := r.app.Client()
	wsID := r.app.SelectedWorkspaceID.GetUntracked()
	if cl == nil || wsID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := cl.ReviewChecks(ctx, wsID)
		r.app.Scope.Post(func() {
			if r.app.SelectedWorkspaceID.GetUntracked() != wsID {
				return
			}
			if err != nil {
				r.ChecksError.Set(err.Error())
				return
			}
			r.Checks.Set(resp.Checks)
			r.ChecksError.Set(resp.RepoError)
			// A picked check the workspace no longer has is dropped.
			r.Picked.Set(slices.DeleteFunc(slices.Clone(r.Picked.GetUntracked()), func(name string) bool {
				return !slices.ContainsFunc(resp.Checks, func(c protocol.ReviewCheck) bool { return c.Name == name })
			}))
		})
	}()
}

// TogglePicked adds a check to the Review menu's picks or removes it.
func (r *ReviewsState) TogglePicked(name string) {
	picked := slices.Clone(r.Picked.GetUntracked())
	if i := slices.Index(picked, name); i >= 0 {
		picked = slices.Delete(picked, i, i+1)
	} else {
		picked = append(picked, name)
	}
	r.Picked.Set(picked)
}
