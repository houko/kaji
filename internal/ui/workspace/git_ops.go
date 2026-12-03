package workspace

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uidiff "github.com/nsgo-dev/nsgo/ui/diff"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/protocol"
)

// gitOps holds the git pane's checkout operations ported from Paseo: the merge menu (PR merge methods, auto-merge, merge to and from base, rename, archive), the base branch picker, the commit diff drawer, CI check details and the PR review timeline.
type gitOps struct {
	app     *state.AppState
	refresh func()

	showRename   *core.Signal[bool]
	renameText   *core.Signal[string]
	commitDiff   *core.Signal[*protocol.CommitDiffResponse]
	checkOpen    *core.Signal[bool]
	checkLoading *core.Signal[bool]
	checkName    *core.Signal[string]
	checkDetails *core.Signal[*protocol.CheckDetails]
	showTimeline *core.Signal[bool]
	timeline     *core.Signal[[]protocol.PullRequestTimelineItem]
	// ship holds the agent-driven Ship and Restack actions (see git_ship.go).
	ship *shipOps
}

func newGitOps(cx *core.Scope, app *state.AppState, refresh func(), selection *ui.Selection) *gitOps {
	g := &gitOps{
		app:          app,
		refresh:      refresh,
		showRename:   app.Ship.RenameOpen,
		renameText:   core.NewSignal(cx, ""),
		commitDiff:   core.NewSignal[*protocol.CommitDiffResponse](cx, nil),
		checkOpen:    core.NewSignal(cx, false),
		checkLoading: core.NewSignal(cx, false),
		checkName:    core.NewSignal(cx, ""),
		checkDetails: core.NewSignal[*protocol.CheckDetails](cx, nil),
		showTimeline: core.NewSignal(cx, false),
		timeline:     core.NewSignalFunc(cx, []protocol.PullRequestTimelineItem(nil), nil),
		ship:         newShipOps(cx, app, refresh),
	}
	// Opening the rename form, from the merge menu or Ship's menu, starts from the current branch name.
	cx.Effect(func() {
		if !g.showRename.Get() {
			return
		}
		cx.Untrack(func() {
			if st := app.CheckoutStatus.Get(); st != nil {
				g.renameText.Set(st.Branch)
			}
		})
	})
	// Choosing a commit in the graph opens its diff, as Paseo's commit rows open a commit_diff tab.
	cx.Effect(func() {
		keys := selection.Keys()
		if len(keys) != 1 {
			return
		}
		if sha, ok := keys[0].(string); ok && sha != "" {
			g.loadCommitDiff(sha)
		}
	})
	return g
}

func (g *gitOps) status() *protocol.CheckoutStatus { return g.app.CheckoutStatus.Get() }

func (g *gitOps) baseBranch() string {
	if ws := g.app.SelectedWorkspace(); ws != nil && ws.BaseBranch != "" {
		return ws.BaseBranch
	}
	if st := g.status(); st != nil && st.BaseBranch != "" {
		return st.BaseBranch
	}
	return "main"
}

func (g *gitOps) onBaseBranch() bool {
	st := g.status()
	return st == nil || st.Branch == "" || st.Branch == g.baseBranch()
}

func (g *gitOps) openPR() *protocol.PullRequestInfo {
	if st := g.status(); st != nil && st.PullRequest != nil && st.PullRequest.State == "open" {
		return st.PullRequest
	}
	return nil
}

func (g *gitOps) mergedPR() bool {
	st := g.status()
	return st != nil && st.PullRequest != nil && st.PullRequest.State == "merged"
}

// describeErr renders a checkout error, listing the files of a merge conflict and naming hook failures and push rejections, whose output the recovery card shows.
func describeErr(cx *core.Scope, err error) string {
	var ce *protocol.CheckoutError
	if errors.As(err, &ce) {
		switch {
		case ce.Code == protocol.CheckoutErrMergeConflict && len(ce.ConflictFiles) > 0:
			return locales.GitMergeConflict(cx, strings.Join(ce.ConflictFiles, ", "))
		case ce.Code == protocol.CheckoutErrCommitHookFailed:
			return locales.GitRecoveryCommitHook(cx)
		case ce.Code == protocol.CheckoutErrPushRejected:
			return locales.GitRecoveryPushRejected(cx)
		}
	}
	return err.Error()
}

// run executes op against the selected workspace off the UI thread, then reports success or failure and refreshes the pane. A merge that stops on conflicts goes to the recovery card.
func (g *gitOps) run(cx *core.Scope, timeout time.Duration, op func(ctx context.Context, cl *client.Client, ws protocol.Workspace) error, okMsg func() string) {
	cl := g.app.Client()
	ws := g.app.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	w := *ws
	base := g.baseBranch()
	done := g.app.GitRecovery.BeginCheckoutOp(w.ID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err := op(ctx, cl, w)
		g.app.Scope.Post(func() {
			done()
			if err != nil {
				g.app.GitRecovery.RecordFailure(w, err, "", base)
				g.app.NotifyError(describeErr(cx, err))
				return
			}
			if okMsg != nil {
				g.app.NotifyInfo(okMsg())
			}
		})
		g.refresh()
	}()
}

// shipTimeout bounds a Ship run: a commit whose message the daemon generates, a push whose pre-push hooks may run a test suite, and change request text generated from the branch.
const shipTimeout = 2*metadataRequestTimeout + 3*time.Minute

// shipPush pushes the current branch, returning how many commits went up when the branch already had an upstream to count against (0 for a first push).
func shipPush(ctx context.Context, cl *client.Client, ws protocol.Workspace) (int, error) {
	pushed := 0
	if st, err := cl.CheckoutStatus(ctx, ws.Cwd, ws.BaseBranch); err == nil && st.Upstream != "" {
		pushed = st.Ahead
	}
	return pushed, cl.Push(ctx, ws.Cwd)
}

// shipCreatePR opens a change request into the workspace's base branch; a blank title or body is generated by the daemon from the branch diff.
func shipCreatePR(ctx context.Context, cl *client.Client, ws protocol.Workspace, title, body string, draft bool) (*protocol.PullRequestInfo, error) {
	return cl.CreatePR(ctx, ws.Cwd, title, body, ws.BaseBranch, draft)
}

// shipMergePR merges change request number with method.
func shipMergePR(ctx context.Context, cl *client.Client, ws protocol.Workspace, number int, method string) error {
	return cl.MergePRWithMethod(ctx, ws.Cwd, number, method)
}

// shipDeliverOp commits, pushes and opens a change request, each step when asked: the commit takes the staged changes when any are staged, else every change, with a generated message.
func shipDeliverOp(commit, push, openPR bool) state.ShipOp {
	return func(ctx context.Context, cl *client.Client, ws protocol.Workspace, stage func(state.ShipStage)) (state.ShipResult, error) {
		var res state.ShipResult
		if commit {
			stage(state.ShipStageCommit)
			res.Stage = state.ShipStageCommit
			st, err := cl.CheckoutStatus(ctx, ws.Cwd, ws.BaseBranch)
			if err != nil {
				return res, err
			}
			if err := state.CommitChanges(ctx, cl, ws.Cwd, state.CommitSelection{All: st.StagedCount == 0}, ""); err != nil {
				return res, err
			}
		}
		if push {
			stage(state.ShipStagePush)
			res.Stage = state.ShipStagePush
			n, err := shipPush(ctx, cl, ws)
			if err != nil {
				return res, err
			}
			res.Pushed = n
		}
		if openPR {
			stage(state.ShipStagePR)
			res.Stage = state.ShipStagePR
			pr, err := shipCreatePR(ctx, cl, ws, "", "", false)
			if err != nil {
				return res, err
			}
			res.PR = pr
		}
		return res, nil
	}
}

// shipForcePushOp pushes over the upstream with --force-with-lease.
func shipForcePushOp(ctx context.Context, cl *client.Client, ws protocol.Workspace, stage func(state.ShipStage)) (state.ShipResult, error) {
	stage(state.ShipStagePush)
	return state.ShipResult{Stage: state.ShipStagePush}, cl.ForcePush(ctx, ws.Cwd)
}

// shipPullOp pulls the upstream: fast-forward only, or replaying the local commits onto it when rebase is set.
func shipPullOp(rebase bool) state.ShipOp {
	return func(ctx context.Context, cl *client.Client, ws protocol.Workspace, stage func(state.ShipStage)) (state.ShipResult, error) {
		if rebase {
			stage(state.ShipStageRebase)
			return state.ShipResult{Stage: state.ShipStageRebase}, cl.PullRebase(ctx, ws.Cwd)
		}
		stage(state.ShipStagePull)
		return state.ShipResult{Stage: state.ShipStagePull}, cl.Pull(ctx, ws.Cwd)
	}
}

// shipMergeOp merges the change request with method.
func shipMergeOp(pr protocol.PullRequestInfo, method string) state.ShipOp {
	return func(ctx context.Context, cl *client.Client, ws protocol.Workspace, stage func(state.ShipStage)) (state.ShipResult, error) {
		stage(state.ShipStageMerge)
		res := state.ShipResult{Stage: state.ShipStageMerge}
		if err := shipMergePR(ctx, cl, ws, pr.Number, method); err != nil {
			return res, err
		}
		res.Merged = pr.Number
		return res, nil
	}
}

// shipStashOp stashes every change, untracked files included.
func shipStashOp(ctx context.Context, cl *client.Client, ws protocol.Workspace, stage func(state.ShipStage)) (state.ShipResult, error) {
	stage(state.ShipStageStash)
	_, err := cl.Stash(ctx, ws.Cwd, "push", "")
	return state.ShipResult{Stage: state.ShipStageStash}, err
}

// failedChecksPrompt asks the agent to fix the change request's failed checks.
func failedChecksPrompt(pr protocol.PullRequestInfo) string {
	lines := []string{fmt.Sprintf("Please investigate and fix the failing CI checks on %s (%s):", protocol.ForgeItemLabel(pr.Forge, protocol.ForgeItemChangeRequest, pr.Number), pr.Title)}
	for _, c := range pr.Checks {
		if isFailedCheck(c) {
			lines = append(lines, fmt.Sprintf("- %s (%s) %s", c.Name, c.Conclusion, c.URL))
		}
	}
	return strings.Join(lines, "\n")
}

func (g *gitOps) mergePR(cx *core.Scope, method string) {
	pr := g.openPR()
	if pr == nil {
		return
	}
	n := pr.Number
	g.run(cx, 2*time.Minute, func(ctx context.Context, cl *client.Client, ws protocol.Workspace) error {
		return shipMergePR(ctx, cl, ws, n, method)
	}, func() string { return locales.GitPRMerged(cx) })
}

func (g *gitOps) setAutoMerge(cx *core.Scope, enabled bool, method string) {
	pr := g.openPR()
	if pr == nil {
		return
	}
	n := pr.Number
	g.run(cx, time.Minute, func(ctx context.Context, cl *client.Client, ws protocol.Workspace) error {
		return cl.SetPRAutoMerge(ctx, ws.Cwd, n, enabled, method)
	}, func() string {
		if enabled {
			return locales.GitAutoMergeEnabled(cx)
		}
		return locales.GitAutoMergeDisabled(cx)
	})
}

func (g *gitOps) mergeToBase(cx *core.Scope, strategy string) {
	base := g.baseBranch()
	g.run(cx, 3*time.Minute, func(ctx context.Context, cl *client.Client, ws protocol.Workspace) error {
		_, err := cl.MergeToBase(ctx, protocol.MergeToBaseRequest{Cwd: ws.Cwd, BaseRef: base, Strategy: strategy, RequireCleanTarget: true})
		return err
	}, func() string { return locales.GitMergedIntoBase(cx, base) })
}

func (g *gitOps) mergeFromBase(cx *core.Scope) {
	base := g.baseBranch()
	g.run(cx, 3*time.Minute, func(ctx context.Context, cl *client.Client, ws protocol.Workspace) error {
		return cl.MergeFromBase(ctx, protocol.MergeFromBaseRequest{Cwd: ws.Cwd, BaseRef: base})
	}, func() string { return locales.GitMergedFromBase(cx, base) })
}

func (g *gitOps) renameBranch(cx *core.Scope) {
	name := strings.TrimSpace(g.renameText.GetUntracked())
	if name == "" {
		return
	}
	g.showRename.Set(false)
	g.run(cx, 30*time.Second, func(ctx context.Context, cl *client.Client, ws protocol.Workspace) error {
		_, err := cl.RenameBranch(ctx, ws.Cwd, name)
		return err
	}, func() string { return locales.GitBranchRenamed(cx, name) })
}

func (g *gitOps) setBaseBranch(cx *core.Scope, branch string) {
	if branch == "" || branch == g.baseBranch() {
		return
	}
	g.run(cx, 20*time.Second, func(ctx context.Context, cl *client.Client, ws protocol.Workspace) error {
		_, err := cl.SetWorkspaceBaseBranch(ctx, ws.ID, branch)
		return err
	}, func() string { return locales.GitBaseBranchChanged(cx, branch) })
}

func (g *gitOps) loadCommitDiff(sha string) {
	cl := g.app.Client()
	ws := g.app.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	cwd := ws.Cwd
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := cl.CommitDiff(ctx, cwd, sha)
		g.app.Scope.Post(func() {
			if err != nil {
				g.app.NotifyError(err.Error())
				return
			}
			g.commitDiff.Set(&resp)
		})
	}()
}

func (g *gitOps) openCheckDetails(check protocol.CICheck) {
	cl := g.app.Client()
	ws := g.app.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	cwd := ws.Cwd
	g.checkName.Set(check.Name)
	g.checkDetails.Set(&protocol.CheckDetails{Name: check.Name, URL: check.URL, Conclusion: check.Conclusion})
	g.checkLoading.Set(true)
	g.checkOpen.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		details, err := cl.CheckDetails(ctx, protocol.CheckDetailsRequest{Cwd: cwd, Name: check.Name, URL: check.URL})
		g.app.Scope.Post(func() {
			g.checkLoading.Set(false)
			if err != nil {
				g.app.NotifyError(err.Error())
				return
			}
			g.checkDetails.Set(&details)
		})
	}()
}

func (g *gitOps) toggleTimeline() {
	next := !g.showTimeline.GetUntracked()
	g.showTimeline.Set(next)
	if !next {
		return
	}
	cl := g.app.Client()
	ws := g.app.SelectedWorkspace()
	st := g.app.CheckoutStatus.GetUntracked()
	if cl == nil || ws == nil || st == nil || st.PullRequest == nil {
		return
	}
	cwd, n := ws.Cwd, st.PullRequest.Number
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		tl, err := cl.PullRequestTimeline(ctx, cwd, n)
		g.app.Scope.Post(func() {
			if err != nil {
				g.app.NotifyError(err.Error())
				return
			}
			g.timeline.Set(tl.Items)
		})
	}()
}

// baseBranchSelect picks the branch the workspace compares and merges against (Paseo's workspace-base-branch-picker).
func (g *gitOps) baseBranchSelect(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
		Children: []core.Node{
			ui.Icon(lucide.GitCompare, 14, colors.Muted),
			ui.Select[string]{
				TestID:    "git-base-branch-select",
				Style:     core.Style{Width: core.Pt(124), Height: core.Pt(28), FontSize: 12},
				LabelFunc: func() string { return locales.GitBaseBranch(cx) },
				Value:     g.baseBranch,
				OnChange:  func(b string) { g.setBaseBranch(cx, b) },
				OptionsFunc: func() []ui.Option[string] {
					branches := g.app.GitBranches.Get()
					out := make([]ui.Option[string], 0, len(branches)+1)
					seen := false
					for _, b := range branches {
						seen = seen || b == g.baseBranch()
						out = append(out, ui.Option[string]{Value: b, Label: b})
					}
					if !seen {
						out = append(out, ui.Option[string]{Value: g.baseBranch(), Label: g.baseBranch()})
					}
					return out
				},
			},
		},
	}
}

// mergeMenu is the split of Paseo's git actions: the agent-driven Ship and Restack, PR merge methods, auto-merge, local merges with the base branch, branch rename and archive after merge.
func (g *gitOps) mergeMenu(cx *core.Scope) core.Node {
	noOpenPR := func() bool { return g.openPR() == nil }
	autoMergeOn := func() bool { pr := g.openPR(); return pr != nil && pr.AutoMerge }
	return ui.Menu{
		TestID:    "git-merge-menu",
		LabelFunc: func() string { return locales.GitMergeMenu(cx) },
		Trigger: ui.Button{
			TextFunc: func() string { return locales.GitMergeMenu(cx) },
			Icon:     lucide.GitMerge,
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
		},
		Children: []core.Node{
			ui.MenuItem{TestID: "git-ship", Icon: lucide.Rocket, TextFunc: func() string { return locales.GitShip(cx) }, Disabled: g.ship.disabled, OnSelect: func() { g.ship.start(cx) }},
			ui.MenuItem{TestID: "git-restack", Icon: lucide.Layers, TextFunc: func() string { return locales.GitRestack(cx) }, Disabled: func() bool { return g.ship.restackDisabled() || g.onBaseBranch() }, OnSelect: func() { g.ship.restack(cx) }},
			ui.MenuSeparator{},
			ui.MenuItem{TestID: "git-merge-pr-squash", TextFunc: func() string { return locales.GitMergeSquash(cx) }, Disabled: noOpenPR, OnSelect: func() { g.mergePR(cx, protocol.MergeMethodSquash) }},
			ui.MenuItem{TestID: "git-merge-pr-merge", TextFunc: func() string { return locales.GitMergeCommit(cx) }, Disabled: noOpenPR, OnSelect: func() { g.mergePR(cx, protocol.MergeMethodMerge) }},
			ui.MenuItem{TestID: "git-merge-pr-rebase", TextFunc: func() string { return locales.GitMergeRebase(cx) }, Disabled: noOpenPR, OnSelect: func() { g.mergePR(cx, protocol.MergeMethodRebase) }},
			ui.MenuSeparator{},
			ui.MenuItem{TestID: "git-auto-merge-squash", TextFunc: func() string { return locales.GitAutoMergeSquash(cx) }, Disabled: func() bool { return noOpenPR() || autoMergeOn() }, OnSelect: func() { g.setAutoMerge(cx, true, protocol.MergeMethodSquash) }},
			ui.MenuItem{TestID: "git-auto-merge-merge", TextFunc: func() string { return locales.GitAutoMergeCommit(cx) }, Disabled: func() bool { return noOpenPR() || autoMergeOn() }, OnSelect: func() { g.setAutoMerge(cx, true, protocol.MergeMethodMerge) }},
			ui.MenuItem{TestID: "git-auto-merge-rebase", TextFunc: func() string { return locales.GitAutoMergeRebase(cx) }, Disabled: func() bool { return noOpenPR() || autoMergeOn() }, OnSelect: func() { g.setAutoMerge(cx, true, protocol.MergeMethodRebase) }},
			ui.MenuItem{TestID: "git-auto-merge-disable", TextFunc: func() string { return locales.GitAutoMergeDisable(cx) }, Disabled: func() bool { return !autoMergeOn() }, OnSelect: func() { g.setAutoMerge(cx, false, "") }},
			ui.MenuSeparator{},
			ui.MenuItem{TestID: "git-merge-into-base", Icon: lucide.GitMerge, TextFunc: func() string { return locales.GitMergeIntoBase(cx, g.baseBranch()) }, Disabled: g.onBaseBranch, OnSelect: func() { g.mergeToBase(cx, protocol.MergeMethodMerge) }},
			ui.MenuItem{TestID: "git-squash-into-base", TextFunc: func() string { return locales.GitSquashIntoBase(cx, g.baseBranch()) }, Disabled: g.onBaseBranch, OnSelect: func() { g.mergeToBase(cx, protocol.MergeMethodSquash) }},
			ui.MenuItem{TestID: "git-merge-from-base", Icon: lucide.GitPullRequestArrow, TextFunc: func() string { return locales.GitMergeFromBase(cx, g.baseBranch()) }, Disabled: g.onBaseBranch, OnSelect: func() { g.mergeFromBase(cx) }},
			ui.MenuSeparator{},
			ui.MenuItem{TestID: "git-rename-branch", Icon: lucide.Pencil, TextFunc: func() string { return locales.GitRenameBranch(cx) },
				Disabled: func() bool { st := g.status(); return st == nil || st.Branch == "" || st.Branch == "(detached)" },
				OnSelect: func() { g.showRename.Set(true) }},
			ui.MenuItem{TestID: "git-archive-workspace", Icon: lucide.Archive, TextFunc: func() string { return locales.GitArchiveWorkspace(cx) },
				Disabled: func() bool { return !g.mergedPR() },
				OnSelect: func() {
					if ws := g.app.SelectedWorkspace(); ws != nil {
						g.app.Shell.ConfirmArchiveWorkspace(*ws, true)
					}
				}},
		},
	}
}

// renameForm edits the current branch name inline.
func (g *gitOps) renameForm(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: g.showRename.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(6, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					ui.Input{
						TestID:    "git-rename-branch-input",
						Value:     g.renameText.Get,
						OnChange:  g.renameText.Set,
						OnSubmit:  func(string) { g.renameBranch(cx) },
						LabelFunc: func() string { return locales.GitRenameBranch(cx) },
						Style:     core.Style{FlexGrow: 1, Height: core.Pt(28)},
					},
					ui.Button{TestID: "git-rename-branch-submit", TextFunc: func() string { return locales.ActionRename(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: func() { g.renameBranch(cx) }},
					ui.Button{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { g.showRename.Set(false) }},
				},
			}
		},
	}
}

// commitDiffPanel shows the selected commit's patch beneath the graph.
func (g *gitOps) commitDiffPanel(cx *core.Scope, selection *ui.Selection) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return g.commitDiff.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			cd := func() *protocol.CommitDiffResponse { return g.commitDiff.Get() }
			return core.View{
				TestID:    "git-commit-diff",
				Style:     core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0), MinWidth: core.Pt(0), Borders: core.Edges{Top: 1}},
				StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}} },
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(6, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							ui.Icon(lucide.GitCommitHorizontal, 14, colors.Muted),
							core.Text{
								ContentFunc: func() string {
									if d := cd(); d != nil && len(d.Sha) >= 7 {
										return d.Sha[:7]
									}
									return ""
								},
								Style:     core.Style{FontFamily: ui.Mono, FontSize: 12},
								StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
							},
							core.Text{
								ContentFunc: func() string {
									if d := cd(); d != nil {
										return d.Subject
									}
									return ""
								},
								MaxLines:  1,
								Style:     core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
								StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
							},
							core.Text{
								ContentFunc: func() string {
									d := cd()
									if d == nil {
										return ""
									}
									add, del := 0, 0
									for _, f := range d.Files {
										add += f.Additions
										del += f.Deletions
									}
									return fmt.Sprintf("%s  +%d -%d", locales.GitCommitFiles(cx, len(d.Files)), add, del)
								},
								Style:     core.Style{FontFamily: ui.Mono, FontSize: 11},
								StyleFunc: func() core.Style { return core.Style{Color: colors.Faint()} },
							},
							ui.IconButton{
								TestID:    "git-commit-diff-close",
								Icon:      lucide.X,
								Size:      22,
								LabelFunc: func() string { return locales.GitCommitDiffClose(cx) },
								OnPress: func() {
									g.commitDiff.Set(nil)
									selection.Clear()
								},
							},
						},
					},
					uidiff.View{
						TestID: "git-commit-diff-viewer",
						Patch: func() string {
							if d := cd(); d != nil {
								return d.Patch
							}
							return ""
						},
						UnifiedFunc: func() bool { return true },
						FontSize:    core.Points(g.app.CodeSize.Get()),
						Style:       core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
					},
				},
			}
		},
	}
}

func isFailedCheck(c protocol.CICheck) bool {
	switch c.Conclusion {
	case "failure", "cancelled", "timed_out":
		return true
	}
	return false
}

// checkDetailsDialog shows a failed CI check's failed jobs with their log tails (Paseo's checkout.forge.get_check_details).
func (g *gitOps) checkDetailsDialog(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	details := func() *protocol.CheckDetails { return g.checkDetails.Get() }
	return ui.Dialog{
		TestID:    "git-check-details-dialog",
		Open:      g.checkOpen.Get,
		TitleFunc: g.checkName.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				g.checkOpen.Set(false)
			}
		},
		Style: core.Style{Width: core.Pt(680), MaxWidth: core.Pct(100)},
		Children: []core.Node{
			core.Show{
				When: g.checkLoading.Get,
				Then: func(cx *core.Scope) core.Node { return ui.Spinner{} },
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { d := details(); return d == nil || len(d.FailedJobs) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return ui.Textf(func() string { return locales.GitCheckNoFailedJobs(cx) }, 12.5, ui.Regular, colors.Muted)
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Scroll{
								Style: core.Style{MaxHeight: core.Pt(420)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 10},
										Children: []core.Node{
											core.Each(func() []protocol.CheckFailedJob { return details().FailedJobs },
												func(j protocol.CheckFailedJob) int64 { return j.JobID },
												func(cx *core.Scope, item func() protocol.CheckFailedJob, _ func() int) core.Node {
													j := item()
													return core.View{
														TestID: fmt.Sprintf("git-check-job-%d", j.JobID),
														Style:  core.Style{Gap: 6},
														Children: []core.Node{
															core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
																Children: []core.Node{
																	core.View{
																		Style:     core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3},
																		StyleFunc: func() core.Style { return core.Style{Background: theme.DotDanger(cx.Dark())} },
																	},
																	ui.Text(j.Name, 12.5, ui.Semibold, colors.Text),
																	ui.Badge{Text: j.Conclusion},
																},
															},
															core.View{
																Style:     core.Style{Padding: core.All(8), CornerRadius: 6, BorderWidth: 1},
																StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
																Children: []core.Node{
																	core.Text{Content: j.LogTail, Selectable: core.SelectableOn, Style: core.Style{FontFamily: ui.Mono, FontSize: 11}},
																},
															},
														},
													}
												}),
										},
									},
								},
							}
						},
					}
				},
			},
		},
		Footer: []core.Node{
			ui.Button{
				TestID:   "git-check-send-logs",
				TextFunc: func() string { return locales.GitSendLogsToAgent(cx) },
				Icon:     lucide.Bot,
				Variant:  ui.ButtonSecondary,
				Disabled: func() bool { d := details(); return d == nil || len(d.FailedJobs) == 0 },
				OnPress: func() {
					d := g.checkDetails.GetUntracked()
					if d == nil {
						return
					}
					var b strings.Builder
					fmt.Fprintf(&b, "The CI check %q failed (%s). Please investigate and fix it.\n", d.Name, d.URL)
					for _, j := range d.FailedJobs {
						fmt.Fprintf(&b, "\n### %s (%s)\n```\n%s\n```\n", j.Name, j.Conclusion, j.LogTail)
					}
					g.checkOpen.Set(false)
					g.app.ActivePane.Set(state.PaneChat)
					g.app.SendRawPrompt(b.String())
				},
			},
			ui.Button{
				TextFunc: func() string { return locales.GitOpenInBrowser(cx) },
				Variant:  ui.ButtonOutline,
				Disabled: func() bool { d := details(); return d == nil || d.URL == "" },
				OnPress: func() {
					if d := g.checkDetails.GetUntracked(); d != nil && d.URL != "" {
						cx.OpenURL(d.URL, nil)
					}
				},
			},
			ui.Button{TextFunc: func() string { return locales.ActionClose(cx) }, Variant: ui.ButtonGhost, OnPress: func() { g.checkOpen.Set(false) }},
		},
	}
}

// timelineSection lists the pull request's reviews and comments (Paseo's pull_request_timeline).
func (g *gitOps) timelineSection(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: g.showTimeline.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool { return len(g.timeline.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return ui.Textf(func() string { return locales.GitReviewsEmpty(cx) }, 12, ui.Regular, colors.Muted)
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Scroll{
						TestID: "git-pr-timeline",
						Style:  core.Style{MaxHeight: core.Pt(180)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Gap: 6},
								Children: []core.Node{
									core.Each(g.timeline.Get,
										func(it protocol.PullRequestTimelineItem) string {
											return it.Kind + it.Author + it.CreatedAt.Format(time.RFC3339Nano)
										},
										func(cx *core.Scope, item func() protocol.PullRequestTimelineItem, _ func() int) core.Node {
											it := item()
											label := it.Author
											if it.State != "" {
												label += " · " + strings.ReplaceAll(it.State, "_", " ")
											}
											return core.View{
												Style:     core.Style{Gap: 3, Padding: core.Symmetric(6, 8), CornerRadius: 6},
												StyleFunc: func() core.Style { return core.Style{Background: colors.Surface()} },
												Children: []core.Node{
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
														Children: []core.Node{
															ui.Text(label, 12, ui.Semibold, colors.Text),
															ui.Text(it.CreatedAt.Local().Format("2006-01-02 15:04"), 11, ui.Regular, colors.Faint),
														},
													},
													core.Show{
														When: func() bool { return strings.TrimSpace(it.Body) != "" },
														Then: func(cx *core.Scope) core.Node {
															return core.Text{Content: strings.TrimSpace(it.Body), MaxLines: 4, Style: core.Style{FontSize: 12}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }}
														},
													},
												},
											}
										}),
								},
							},
						},
					}
				},
			}
		},
	}
}
