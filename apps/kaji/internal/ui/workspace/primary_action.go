package workspace

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ShipMergeMethods are the merge methods in the order Tab steps through them.
var ShipMergeMethods = []string{protocol.MergeMethodSquash, protocol.MergeMethodMerge, protocol.MergeMethodRebase}

// ChangeRequestAbbrev is the checkout's forge word for a change request: PR, or MR on GitLab.
func ChangeRequestAbbrev(app *state.AppState) string {
	st := app.CheckoutStatus.Get()
	switch {
	case st != nil && st.PullRequest != nil && st.PullRequest.Forge != "":
		return protocol.LookupForgeDefinition(st.PullRequest.Forge).ChangeRequestAbbrev
	case st != nil && st.Forge != nil:
		return protocol.LookupForgeDefinition(st.Forge.ID).ChangeRequestAbbrev
	}
	return protocol.LookupForgeDefinition("github").ChangeRequestAbbrev
}

// ChangeRequestRef names a change request as "PR #91" or "MR !9".
func ChangeRequestRef(forge string, number int) string {
	def := protocol.LookupForgeDefinition(forge)
	if forge == "" {
		def = protocol.LookupForgeDefinition("github")
	}
	return def.ChangeRequestAbbrev + " " + def.ChangeRequestPrefix + strconv.Itoa(number)
}

// ShipMergeLabel is Merge's text for a merge method.
func ShipMergeLabel(cx *core.Scope, method string) string {
	switch method {
	case protocol.MergeMethodMerge:
		return locales.ShipMerge(cx)
	case protocol.MergeMethodRebase:
		return locales.GitMergeRebase(cx)
	}
	return locales.GitMergeSquash(cx)
}

// ShipPrimaryLabel is the text of the Ship button of the selected workspace (tracked): its next delivery step, which the command center's Ship row shows.
func ShipPrimaryLabel(cx *core.Scope, app *state.AppState) string {
	primary, _ := app.Ship.Action()
	return ShipStepLabel(cx, app, primary, ChangeRequestAbbrev(app))
}

// ShipStepLabel is a step's text: the next thing to do.
func ShipStepLabel(cx *core.Scope, app *state.AppState, step state.ShipStep, cr string) string {
	switch step.Kind {
	case state.ShipApprove:
		return locales.ShipApprove(cx)
	case state.ShipAnswer:
		return locales.ShipAnswer(cx)
	case state.ShipStop:
		return locales.ShipStop(cx)
	case state.ShipResolve:
		return locales.ShipResolve(cx)
	case state.ShipRebase:
		upstream := ""
		if st := app.CheckoutStatus.Get(); st != nil {
			upstream = st.Upstream
		}
		return locales.ShipRebase(cx, upstream)
	case state.ShipPull:
		return PullLabel(cx, app)
	case state.ShipReview:
		return locales.ShipReview(cx)
	case state.ShipCommitPushPR:
		return locales.ShipCommitPushPR(cx, cr)
	case state.ShipCommitPush:
		return locales.ShipCommitPush(cx)
	case state.ShipCommit:
		return locales.DiffCommit(cx)
	case state.ShipCommitDialog:
		return locales.ShipCommitDialog(cx)
	case state.ShipPush:
		return locales.GitPush(cx)
	case state.ShipPushPR:
		return locales.ShipPushPR(cx, cr)
	case state.ShipPublish:
		return locales.ShipPublish(cx)
	case state.ShipCreatePR:
		return locales.ShipCreatePR(cx, cr)
	case state.ShipCreatePRForm:
		return locales.ShipCreatePRForm(cx, cr)
	case state.ShipFixChecks:
		return locales.ShipFixChecks(cx)
	case state.ShipMerge:
		return ShipMergeLabel(cx, app.MergeMethod.Get())
	case state.ShipArchive:
		return locales.ShipArchive(cx)
	case state.ShipMergeMethod:
		return locales.ShipMergeMethod(cx)
	case state.ShipRenameBranch:
		return locales.GitRenameBranch(cx)
	case state.ShipStash:
		return locales.ShipStash(cx)
	case state.ShipForcePush:
		return locales.ShipForcePush(cx)
	}
	return locales.GitPush(cx)
}

// ShipStepIcon is a step's glyph.
func ShipStepIcon(kind state.ShipStepKind) func() *core.SVG {
	switch kind {
	case state.ShipApprove, state.ShipAnswer:
		return lucide.ShieldCheck
	case state.ShipStop:
		return lucide.Square
	case state.ShipResolve, state.ShipFixChecks:
		return lucide.Bot
	case state.ShipRebase:
		return lucide.GitBranch
	case state.ShipPull:
		return lucide.ArrowDown
	case state.ShipReview:
		return lucide.FileDiff
	case state.ShipCommit, state.ShipCommitDialog:
		return lucide.GitCommitHorizontal
	case state.ShipCommitPushPR, state.ShipPushPR, state.ShipCreatePR, state.ShipCreatePRForm:
		return lucide.GitPullRequest
	case state.ShipMerge:
		return lucide.GitMerge
	case state.ShipArchive:
		return lucide.Archive
	case state.ShipStash:
		return lucide.Archive
	}
	return lucide.ArrowUp
}

// ShipProgressLabel names the git step a run is at.
func ShipProgressLabel(cx *core.Scope, r state.ShipRun, app *state.AppState, cr string) string {
	switch r.Stage {
	case state.ShipStageCommit:
		return locales.ShipStageCommit(cx)
	case state.ShipStagePush:
		return locales.ShipStagePush(cx)
	case state.ShipStagePR:
		return locales.ShipStagePR(cx, cr)
	case state.ShipStageMerge:
		return locales.ShipStageMerge(cx)
	case state.ShipStagePull:
		return locales.ShipStagePull(cx)
	case state.ShipStageRebase:
		return locales.ShipStageRebase(cx)
	case state.ShipStageStash:
		return locales.ShipStageStash(cx)
	}
	return ShipStepLabel(cx, app, state.ShipStep{Kind: r.Kind}, cr)
}

// ShipConfirmTarget is what a confirmed step acts on: the change request and the branch it merges into, or the branch and where it goes.
func ShipConfirmTarget(app *state.AppState, step state.ShipStep) string {
	st := app.CheckoutStatus.Get()
	if st == nil {
		return ""
	}
	switch step.Kind {
	case state.ShipMerge:
		if pr := st.PullRequest; pr != nil {
			base := pr.BaseBranch
			if base == "" {
				base = st.BaseBranch
			}
			return ChangeRequestRef(pr.Forge, pr.Number) + " → " + base
		}
	case state.ShipCommit:
		return st.Branch
	case state.ShipPublish:
		return st.Branch + " → origin"
	}
	if st.Upstream != "" {
		return st.Branch + " → " + st.Upstream
	}
	return st.Branch + " → origin/" + st.Branch
}

// ShipTarget is what a delivery step works on: the checkout and its status when the user pressed. A step that asks first keeps them until the answer, so that it never runs on another repository or merges another change request than the one it asked about.
type ShipTarget struct {
	ws protocol.Workspace
	st *protocol.CheckoutStatus
}

func ShipTargetNow(cx *core.Scope, app *state.AppState) ShipTarget {
	in := ShipTarget{st: app.CheckoutStatus.GetUntracked()}
	if ws := core.Untracked(cx, app.GitWorkspace); ws != nil {
		in.ws = *ws
	}
	return in
}

// RunShipStep runs a step in a checkout: git steps through app.Ship.RunIn, which shows their progress and result on the button, and the others by opening where the user acts.
func RunShipStep(cx *core.Scope, app *state.AppState, in ShipTarget, step state.ShipStep, method string) {
	st := in.st
	switch step.Kind {
	case state.ShipApprove, state.ShipAnswer:
		// The cards are most urgent first, so the session's first is the one the step names.
		id := app.SelectedSessionID.GetUntracked()
		for _, c := range app.Slot.Cards.GetUntracked() {
			if c.Session.ID == id {
				app.Slot.Show(c.Key)
				break
			}
		}
		app.Shell.FocusAttentionSlot.Set(true)
	case state.ShipStop:
		app.StopActiveSession()
	case state.ShipResolve:
		// The recovery card's conflict when it has one, else the merge, rebase or cherry-pick the checkout is stopped in without conflicted files left.
		f := core.Untracked(cx, app.GitRecovery.Active)
		if (f == nil || f.Kind != state.GitRecoveryConflict) && st != nil {
			f = &state.GitFailure{Kind: state.GitRecoveryConflict, WorkspaceID: in.ws.ID, Cwd: st.Cwd, Branch: st.Branch, Operation: st.Operation, ConflictFiles: st.ConflictFiles, Paused: true}
		}
		if f != nil {
			app.UpdateComposerDraft(state.BuildGitRecoveryPrompt(*f, ""))
			app.ActivePane.Set(state.PaneChat)
		}
	case state.ShipRebase:
		app.Ship.RunIn(in.ws, step.Kind, ShipTimeout, ShipPullOp(true))
	case state.ShipPull:
		app.Ship.RunIn(in.ws, step.Kind, ShipTimeout, ShipPullOp(false))
	case state.ShipReview:
		app.DiffReview.OpenTurn("")
	case state.ShipCommitPushPR:
		app.Ship.RunIn(in.ws, step.Kind, ShipTimeout, shipDeliverOp(true, true, true, app.SelectedSessionID.GetUntracked()))
	case state.ShipCommitPush:
		app.Ship.RunIn(in.ws, step.Kind, ShipTimeout, shipDeliverOp(true, true, false, ""))
	case state.ShipCommit:
		app.Ship.RunIn(in.ws, step.Kind, ShipTimeout, shipDeliverOp(true, false, false, ""))
	case state.ShipCommitDialog:
		app.Ship.CommitOpen.Set(true)
	case state.ShipPush, state.ShipPublish:
		app.Ship.RunIn(in.ws, step.Kind, ShipTimeout, shipDeliverOp(false, true, false, ""))
	case state.ShipPushPR:
		app.Ship.RunIn(in.ws, step.Kind, ShipTimeout, shipDeliverOp(false, true, true, app.SelectedSessionID.GetUntracked()))
	case state.ShipCreatePR:
		app.Ship.RunIn(in.ws, step.Kind, ShipTimeout, shipDeliverOp(false, false, true, app.SelectedSessionID.GetUntracked()))
	case state.ShipCreatePRForm:
		app.ActivePane.Set(state.PaneGit)
		app.Ship.PRFormOpen.Set(true)
	case state.ShipFixChecks:
		if st != nil && st.PullRequest != nil {
			app.ActivePane.Set(state.PaneChat)
			app.SendRawPrompt(app.InRepository(FailedChecksPrompt(*st.PullRequest)))
		}
	case state.ShipMerge:
		if st != nil && st.PullRequest != nil {
			app.Ship.RunIn(in.ws, step.Kind, ShipTimeout, shipMergeOp(*st.PullRequest, method))
		}
	case state.ShipArchive:
		if ws := core.Untracked(cx, app.SelectedWorkspace); ws != nil {
			app.Shell.ConfirmArchiveWorkspace(*ws, true)
		}
	case state.ShipRenameBranch:
		app.ActivePane.Set(state.PaneGit)
		app.Ship.RenameOpen.Set(true)
	case state.ShipStash:
		app.Ship.RunIn(in.ws, step.Kind, ShipTimeout, shipStashOp)
	case state.ShipForcePush:
		app.Ship.RunIn(in.ws, step.Kind, ShipTimeout, shipForcePushOp)
	}
}
