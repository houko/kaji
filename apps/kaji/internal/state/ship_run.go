package state

import (
	"context"
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ShipPhase is where the last delivery run of a workspace is.
type ShipPhase uint8

const (
	ShipIdle ShipPhase = iota
	ShipRunning
	ShipDone
	ShipFailed
)

// ShipStage is the git step a run is at, which the button names while it runs.
type ShipStage string

const (
	ShipStageCommit ShipStage = "commit"
	ShipStagePush   ShipStage = "push"
	ShipStagePR     ShipStage = "pr"
	ShipStageMerge  ShipStage = "merge"
	ShipStagePull   ShipStage = "pull"
	ShipStageRebase ShipStage = "rebase"
	ShipStageStash  ShipStage = "stash"
)

// ShipResult is what a run did: the last stage it reached, the commits it pushed (0 when the branch had no upstream to count against), the change request it opened (PR) or merged (Merged), and the commit message it used, which the recovery card quotes when a hook stops the commit.
type ShipResult struct {
	Stage         ShipStage
	Pushed        int
	PR            *protocol.PullRequestInfo
	Merged        *protocol.PullRequestInfo
	CommitMessage string
}

// ShipRun is the last delivery run of a workspace: running at Stage, done with Result, or failed with Err and its full Output.
type ShipRun struct {
	Kind   ShipStepKind
	Phase  ShipPhase
	Stage  ShipStage
	Result ShipResult
	Err    error
	Output string
	seq    int
}

// shipResultLifetime is how long a finished run's result stays beside the button.
const shipResultLifetime = 20 * time.Second

// ShipOp runs one delivery step against ws, calling stage as each git step starts.
type ShipOp func(ctx context.Context, cl *client.Client, ws protocol.Workspace, stage func(ShipStage)) (ShipResult, error)

// ShipState holds the Ship primary action's runs per checkout (CheckoutID), the turns the user has reviewed, and the Commit… dialog and change request form it opens.
type ShipState struct {
	app  *AppState
	runs *core.Signal[map[string]ShipRun]
	// reviewed maps a session to the latest turn of it the Review pane has shown, kept across restarts so a reviewed turn does not ask for review again.
	reviewed *core.Persisted[map[string]ShipReviewedTurn]
	// CommitOpen shows the Commit… dialog; PRFormOpen and RenameOpen the change request form and the branch rename form of the PR pane.
	CommitOpen *core.Signal[bool]
	PRFormOpen *core.Signal[bool]
	RenameOpen *core.Signal[bool]
	// PressPrimary is raised by ship.primary; the header's primary action presses its button, confirmation included, and lowers it.
	PressPrimary *core.Signal[bool]
	seq          int
}

// ShipReviewedTurn is the latest turn of a session the Review pane has shown, and when, for pruning the oldest.
type ShipReviewedTurn struct {
	TurnID string `json:"turnId"`
	At     int64  `json:"at"`
}

func newShipState(cx *core.Scope, s *AppState) *ShipState {
	sh := &ShipState{
		app:          s,
		runs:         core.NewSignalFunc(cx, map[string]ShipRun{}, nil),
		reviewed:     core.NewPersisted(cx, "kaji.shipReviewed", map[string]ShipReviewedTurn{}, core.PersistOptions{}),
		CommitOpen:   core.NewSignal(cx, false),
		PRFormOpen:   core.NewSignal(cx, false),
		RenameOpen:   core.NewSignal(cx, false),
		PressPrimary: core.NewSignal(cx, false),
	}
	// The forms belong to the checkout they opened in.
	cx.Effect(func() {
		s.CheckoutID()
		cx.Untrack(func() {
			sh.CommitOpen.Set(false)
			sh.PRFormOpen.Set(false)
			sh.RenameOpen.Set(false)
		})
	})
	// A finished run's result is about the branch it ran on, so checking out another branch clears it; a rebase passing through a detached HEAD while it runs does not count.
	lastBranch := map[string]string{}
	cx.Effect(func() {
		st := s.CheckoutStatus.Get()
		if st == nil {
			return
		}
		ws, id := s.GitWorkspace(), s.CheckoutID()
		if ws == nil || st.Cwd != ws.Cwd || sh.runs.GetUntracked()[id].Phase == ShipRunning {
			return
		}
		prev, seen := lastBranch[id]
		lastBranch[id] = st.Branch
		if seen && prev != st.Branch {
			cx.Untrack(sh.Dismiss)
		}
	})
	// Showing the Review pane reviews the selected session's latest turn.
	cx.Effect(func() {
		if s.ActivePane.Get() != PaneDiff && s.SplitPane.Get() != PaneDiff {
			return
		}
		sessionID := s.SelectedSessionID.Get()
		turns := s.DiffReview.Turns.Get()
		if sessionID == "" || len(turns) == 0 || turns[0].Running() {
			return
		}
		turnID := turns[0].TurnID
		cx.Untrack(func() {
			cur := sh.reviewed.Get()
			if cur[sessionID].TurnID == turnID {
				return
			}
			out := make(map[string]ShipReviewedTurn, len(cur)+1)
			for k, v := range cur {
				out[k] = v
			}
			out[sessionID] = ShipReviewedTurn{TurnID: turnID, At: time.Now().UnixMilli()}
			_ = sh.reviewed.Set(pruneOldest(out, func(v ShipReviewedTurn) int64 { return v.At }))
		})
	})
	return sh
}

// Unreviewed reports that the selected session's latest finished turn changed files the Review pane has not shown yet.
func (sh *ShipState) Unreviewed() bool {
	sessionID := sh.app.SelectedSessionID.Get()
	turns := sh.app.DiffReview.Turns.Get()
	if sessionID == "" || len(turns) == 0 {
		return false
	}
	t := turns[0]
	return !t.Running() && t.Stat != nil && t.Stat.Files > 0 && sh.reviewed.Get()[sessionID].TurnID != t.TurnID
}

// hasRemote reports that the project of ws, a GitWorkspace, was registered with an origin remote, which a branch without an upstream still pushes to. A repository chosen in a folder is not registered, so its status st tells.
func (sh *ShipState) hasRemote(ws *protocol.Workspace, st *protocol.CheckoutStatus) bool {
	if sh.app.ActiveRepository() != "" {
		return st.HasOrigin
	}
	for _, p := range sh.app.Projects.Get() {
		if (ws.ProjectID != "" && p.ID == ws.ProjectID) || sameDir(ws.Cwd, p.Path) {
			return p.RemoteURL != ""
		}
	}
	return false
}

// Pending is what the selected session of the selected workspace waits on the user for.
func (sh *ShipState) Pending() PendingKind {
	ws := sh.app.SelectedWorkspace()
	ag := sh.app.SelectedSession()
	switch {
	case ws == nil || ag == nil || ag.WorkspaceID != ws.ID:
		return PendingNone
	case len(ag.PendingPermissions) > 0:
		return PendingPermission
	case len(ag.PendingQuestions) > 0:
		return PendingQuestion
	}
	return PendingNone
}

// Action derives the selected workspace's primary step and menu (tracked).
func (sh *ShipState) Action() (ShipStep, []ShipStep) {
	ws := sh.app.GitWorkspace()
	st := sh.app.CheckoutStatus.Get()
	if ws == nil || st == nil || st.Cwd != ws.Cwd {
		return ShipAction(GitState{Unread: true}, PRState{}, PendingNone, false)
	}
	ag := sh.app.SelectedSession()
	running := ag != nil && ag.WorkspaceID == ws.ID && ag.Status == protocol.SessionStatusRunning
	primary, menu := ShipAction(NewGitState(st, sh.hasRemote(ws, st), sh.Unreviewed()), NewPRState(st.PullRequest), sh.Pending(), running)
	return sh.ofFolder(primary), menu
}

// ofFolder keeps a merged change request of a repository chosen in a folder from offering to archive the workspace, which holds the other repositories too.
func (sh *ShipState) ofFolder(step ShipStep) ShipStep {
	if step.Kind == ShipArchive && sh.app.ActiveRepository() != "" {
		return ShipStep{Kind: ShipPush, DisabledReason: ShipBlockUpToDate}
	}
	return step
}

// Current is the last run in the selected workspace's checkout (tracked).
func (sh *ShipState) Current() ShipRun { return sh.runs.Get()[sh.app.CheckoutID()] }

// Running reports a run in progress in the selected workspace's checkout (tracked).
func (sh *ShipState) Running() bool { return sh.Current().Phase == ShipRunning }

// Dismiss clears the finished or failed run of the selected workspace's checkout.
func (sh *ShipState) Dismiss() {
	id := sh.app.CheckoutID()
	if r := sh.runs.GetUntracked()[id]; r.Phase != ShipRunning {
		sh.setRun(id, ShipRun{})
	}
}

func (sh *ShipState) setRun(checkout string, r ShipRun) {
	sh.runs.Update(func(m map[string]ShipRun) map[string]ShipRun {
		out := make(map[string]ShipRun, len(m)+1)
		for k, v := range m {
			out[k] = v
		}
		if r.Phase == ShipIdle {
			delete(out, checkout)
		} else {
			out[checkout] = r
		}
		return out
	})
}

// Run is RunIn for the selected workspace's checkout.
func (sh *ShipState) Run(kind ShipStepKind, timeout time.Duration, op ShipOp) {
	if ws := sh.app.GitWorkspace(); ws != nil {
		sh.RunIn(*ws, kind, timeout, op)
	}
}

// RunIn runs op off the UI thread for w, the GitWorkspace the user started it in, whatever is selected by now. One run per checkout goes at a time. The run shows on the button: its stage while it runs, then its result, or the readable failure with the full output. A failed commit, rejected push or conflict also goes to the recovery card.
func (sh *ShipState) RunIn(w protocol.Workspace, kind ShipStepKind, timeout time.Duration, op ShipOp) {
	cl := sh.app.Client()
	id := sh.app.checkoutIDOf(w)
	if cl == nil || sh.runs.GetUntracked()[id].Phase == ShipRunning {
		return
	}
	sh.seq++
	seq := sh.seq
	sh.setRun(id, ShipRun{Kind: kind, Phase: ShipRunning, seq: seq})
	done := sh.app.GitRecovery.BeginCheckoutOp(w)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		stage := func(s ShipStage) {
			sh.app.Scope.Post(func() {
				if r := sh.runs.GetUntracked()[id]; r.seq == seq {
					r.Stage = s
					sh.setRun(id, r)
				}
			})
		}
		res, err := op(ctx, cl, w, stage)
		sh.app.Scope.Post(func() {
			done()
			r := ShipRun{Kind: kind, Phase: ShipDone, Stage: res.Stage, Result: res, seq: seq}
			if err != nil {
				r.Phase, r.Err, r.Output = ShipFailed, err, shipOutput(err)
				sh.app.GitRecovery.RecordFailure(w, err, res.CommitMessage, "")
			}
			sh.setRun(id, r)
			if err == nil {
				sh.app.Scope.AfterFunc(shipResultLifetime, func() {
					if cur := sh.runs.GetUntracked()[id]; cur.seq == seq && cur.Phase == ShipDone {
						sh.setRun(id, ShipRun{})
					}
				})
			}
			sh.app.RefreshWorkspaceSurface(w.ID, w.Cwd, w.BaseBranch)
		})
	}()
}

// FetchUpstream has the daemon look at what the selected workspace's branch pulls from, so the number of commits to pull is not the one of the last fetch. Nobody asked for it, so a failure is not reported and the numbers stay as they are.
func (sh *ShipState) FetchUpstream() {
	cl := sh.app.Client()
	ws := sh.app.GitWorkspace()
	if cl == nil || ws == nil || ws.Cwd == "" {
		return
	}
	w := *ws
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if res, err := cl.FetchUpstream(ctx, w.Cwd); err == nil && res.Moved {
			sh.app.RefreshWorkspaceSurface(w.ID, w.Cwd, w.BaseBranch)
		}
	}()
}

// shipOutput is a failure's full output: the git or forge output a typed checkout error carries, else its text.
func shipOutput(err error) string {
	var ce *protocol.CheckoutError
	if errors.As(err, &ce) && ce.Output != "" {
		return ce.Output
	}
	return err.Error()
}

// CommitSelection is what a commit takes: every change, or the listed paths, with Exclude unstaged first.
type CommitSelection struct {
	All     bool
	Paths   []string
	Exclude []string
}

// StageSelection stages sel: Exclude leaves the index first, then every change or the listed paths enter it.
func StageSelection(ctx context.Context, cl *client.Client, cwd string, sel CommitSelection) error {
	if len(sel.Exclude) > 0 {
		if err := cl.UnstageFiles(ctx, cwd, sel.Exclude); err != nil {
			return err
		}
	}
	switch {
	case sel.All:
		return cl.StageFiles(ctx, cwd, nil)
	case len(sel.Paths) > 0:
		return cl.StageFiles(ctx, cwd, sel.Paths)
	}
	return nil
}

// CommitChanges stages sel and commits it; a blank message asks the daemon to generate one from the staged changes.
func CommitChanges(ctx context.Context, cl *client.Client, cwd string, sel CommitSelection, message string) error {
	if err := StageSelection(ctx, cl, cwd, sel); err != nil {
		return err
	}
	return cl.Commit(ctx, cwd, message)
}
