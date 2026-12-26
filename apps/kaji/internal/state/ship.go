package state

import (
	"strconv"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The Ship primary action: one button whose text is the next delivery step, derived from the checkout and its change request by ShipAction, with the other steps in its menu.

// PendingKind is what the selected session waits on the user for, which comes before any delivery step.
type PendingKind uint8

const (
	PendingNone PendingKind = iota
	PendingPermission
	PendingQuestion
)

// ShipStepKind names a delivery step.
type ShipStepKind string

const (
	// ShipNone is no step: the checkout is not a git repository.
	ShipNone ShipStepKind = ""
	// ShipApprove and ShipAnswer focus the card of the session's pending permission request or question.
	ShipApprove ShipStepKind = "approve"
	ShipAnswer  ShipStepKind = "answer"
	ShipStop    ShipStepKind = "stop"
	// ShipResolve drafts a prompt in the composer asking the session to resolve the merge, rebase or cherry-pick stopped on conflicts.
	ShipResolve ShipStepKind = "resolve"
	// ShipRebase replays the local commits onto the upstream branch of a diverged checkout.
	ShipRebase ShipStepKind = "rebase"
	ShipPull   ShipStepKind = "pull"
	// ShipReview opens the Review pane on the session's latest turn.
	ShipReview       ShipStepKind = "review"
	ShipCommitPushPR ShipStepKind = "commit_push_pr"
	ShipCommitPush   ShipStepKind = "commit_push"
	// ShipCommit commits every change locally, for a checkout without a remote.
	ShipCommit ShipStepKind = "commit"
	// ShipCommitDialog opens the Commit… dialog that picks the files and the message.
	ShipCommitDialog ShipStepKind = "commit_dialog"
	ShipPush         ShipStepKind = "push"
	ShipPushPR       ShipStepKind = "push_pr"
	// ShipPublish pushes a branch that no known remote holds yet, setting its upstream.
	ShipPublish ShipStepKind = "publish"
	// ShipCreatePR opens a change request for a pushed branch with generated text; ShipCreatePRForm opens the form that edits it first.
	ShipCreatePR     ShipStepKind = "create_pr"
	ShipCreatePRForm ShipStepKind = "create_pr_form"
	// ShipFixChecks hands the change request's failed checks to the session.
	ShipFixChecks ShipStepKind = "fix_checks"
	ShipMerge     ShipStepKind = "merge"
	ShipArchive   ShipStepKind = "archive"
	// ShipMergeMethod picks the merge method Merge remembers.
	ShipMergeMethod  ShipStepKind = "merge_method"
	ShipRenameBranch ShipStepKind = "rename_branch"
	ShipStash        ShipStepKind = "stash"
	// ShipForcePush pushes with --force-with-lease.
	ShipForcePush ShipStepKind = "force_push"
)

// ShipBlock is why a step cannot run now; empty when it can. The button shows it as visible text beside the step, not only on hover.
type ShipBlock string

const (
	ShipBlockNone    ShipBlock = ""
	ShipBlockNotRepo ShipBlock = "not_repo"
	// ShipBlockUnread holds every step until the checkout has been read. It has no text of its own: the Git pane says whether the read still runs or failed.
	ShipBlockUnread        ShipBlock = "unread"
	ShipBlockDetached      ShipBlock = "detached"
	ShipBlockDiverged      ShipBlock = "diverged"
	ShipBlockChecksPending ShipBlock = "checks_pending"
	ShipBlockDraft         ShipBlock = "draft"
	ShipBlockNotMergeable  ShipBlock = "not_mergeable"
	ShipBlockUpToDate      ShipBlock = "up_to_date"
	ShipBlockNoChanges     ShipBlock = "no_changes"
	ShipBlockNoRemote      ShipBlock = "no_remote"
	ShipBlockNotPushed     ShipBlock = "not_pushed"
	ShipBlockOnDefault     ShipBlock = "on_default"
	ShipBlockPROpen        ShipBlock = "pr_open"
)

// ShipStep is one delivery step: Confirm asks first in a layer anchored on the button (merges, steps on the default branch, publishing and force pushes), and DisabledReason says why it cannot run.
type ShipStep struct {
	Kind           ShipStepKind
	Confirm        bool
	DisabledReason ShipBlock
	// ChecksDone and ChecksTotal count the change request's finished and all checks, for ShipBlockChecksPending.
	ChecksDone, ChecksTotal int
}

// Disabled reports whether the step cannot run now.
func (s ShipStep) Disabled() bool { return s.DisabledReason != ShipBlockNone }

// AboutSession reports whether the step answers or stops the selected session, which has its own place for that, instead of delivering its work.
func (s ShipStep) AboutSession() bool {
	return s.Kind == ShipApprove || s.Kind == ShipAnswer || s.Kind == ShipStop
}

// ReasonText is the visible text of DisabledReason in the language of m, "" for a step that can run and for ShipBlockUnread.
func (s ShipStep) ReasonText(m locales.Messages) string {
	switch s.DisabledReason {
	case ShipBlockNotRepo:
		return m.ShipBlockNotRepo()
	case ShipBlockDetached:
		return m.ShipBlockDetached()
	case ShipBlockDiverged:
		return m.ShipBlockDiverged()
	case ShipBlockChecksPending:
		return m.ShipBlockChecksPending(strconv.Itoa(s.ChecksDone), strconv.Itoa(s.ChecksTotal))
	case ShipBlockDraft:
		return m.ShipBlockDraft()
	case ShipBlockNotMergeable:
		return m.ShipBlockNotMergeable()
	case ShipBlockUpToDate:
		return m.ShipBlockUpToDate()
	case ShipBlockNoChanges:
		return m.ShipBlockNoChanges()
	case ShipBlockNoRemote:
		return m.ShipBlockNoRemote()
	case ShipBlockNotPushed:
		return m.ShipBlockNotPushed()
	case ShipBlockOnDefault:
		return m.ShipBlockOnDefault()
	case ShipBlockPROpen:
		return m.ShipBlockPROpen()
	}
	return ""
}

// GitState is the checkout as delivery sees it, read from protocol.CheckoutStatus by NewGitState.
type GitState struct {
	// Unread marks a checkout whose status has not arrived or could not be read, which says nothing about whether it is a repository.
	Unread bool
	IsRepo bool
	Branch string
	// Base is the branch the workspace merges into, the default branch for delivery.
	Base     string
	Upstream string
	// HasRemote reports that the branch can be pushed: it tracks an upstream, or the repository has an origin remote.
	HasRemote     bool
	Ahead, Behind int
	Dirty         bool
	// Conflicted marks a merge, rebase or cherry-pick stopped in the checkout.
	Conflicted bool
	// Unreviewed marks changes of the session's latest turn the user has not opened in Review yet.
	Unreviewed bool
}

// NewGitState reads st; hasRemote adds what the status does not carry, such as the project's origin URL, and unreviewed the Review state of the session's latest turn.
func NewGitState(st *protocol.CheckoutStatus, hasRemote, unreviewed bool) GitState {
	if st == nil {
		return GitState{Unread: true}
	}
	if !st.IsGitRepo {
		return GitState{}
	}
	return GitState{
		IsRepo:     true,
		Branch:     st.Branch,
		Base:       st.BaseBranch,
		Upstream:   st.Upstream,
		HasRemote:  hasRemote || st.Upstream != "" || st.Forge != nil,
		Ahead:      st.Ahead,
		Behind:     st.Behind,
		Dirty:      st.Dirty,
		Conflicted: len(st.ConflictFiles) > 0 || st.Operation != "",
		Unreviewed: unreviewed,
	}
}

// OnDefault reports a checkout on the base branch, where every step that publishes asks first.
func (g GitState) OnDefault() bool { return g.Branch == "" || g.Branch == g.Base }

// Detached reports a checkout with no branch to push.
func (g GitState) Detached() bool { return g.Branch == "(detached)" || g.Branch == "HEAD" }

// Diverged reports local and upstream commits on both sides.
func (g GitState) Diverged() bool { return g.Ahead > 0 && g.Behind > 0 }

// PRState is the branch's change request as delivery sees it, read from protocol.PullRequestInfo by NewPRState.
type PRState struct {
	Number int
	// State is "open", "merged" or "closed"; empty without a change request.
	State                                     string
	Draft                                     bool
	NotMergeable                              bool
	ChecksPassed, ChecksFailed, ChecksPending int
}

// NewPRState reads pr; nil is no change request.
func NewPRState(pr *protocol.PullRequestInfo) PRState {
	if pr == nil || pr.Number == 0 {
		return PRState{}
	}
	out := PRState{Number: pr.Number, State: pr.State, Draft: pr.Draft, NotMergeable: pr.Mergeable != nil && !*pr.Mergeable}
	if pr.State == "draft" {
		out.State, out.Draft = "open", true
	}
	for _, c := range pr.Checks {
		switch c.Conclusion {
		case "success", "neutral", "skipped":
			out.ChecksPassed++
		case "failure", "cancelled", "timed_out", "action_required", "startup_failure":
			out.ChecksFailed++
		default:
			out.ChecksPending++
		}
	}
	return out
}

// Open reports an open change request.
func (p PRState) Open() bool { return p.State == "open" }

// Merged reports a merged change request.
func (p PRState) Merged() bool { return p.State == "merged" }

// ShipAction derives the delivery step the primary button runs and the steps of its menu. Local, undoable steps and pushes of a feature branch run at once; merges, steps on the default branch, publishing and force pushes confirm first.
func ShipAction(g GitState, pr PRState, pending PendingKind, running bool) (primary ShipStep, menu []ShipStep) {
	return shipPrimary(g, pr, pending, running), shipMenu(g, pr)
}

func shipPrimary(g GitState, pr PRState, pending PendingKind, running bool) ShipStep {
	switch pending {
	case PendingPermission:
		return ShipStep{Kind: ShipApprove}
	case PendingQuestion:
		return ShipStep{Kind: ShipAnswer}
	}
	if running {
		return ShipStep{Kind: ShipStop}
	}
	switch {
	case g.Unread:
		return ShipStep{Kind: ShipNone, DisabledReason: ShipBlockUnread}
	case !g.IsRepo:
		return ShipStep{Kind: ShipNone, DisabledReason: ShipBlockNotRepo}
	case g.Conflicted:
		return ShipStep{Kind: ShipResolve}
	case g.Detached():
		return ShipStep{Kind: ShipPush, DisabledReason: ShipBlockDetached}
	case g.Diverged():
		return ShipStep{Kind: shipPushKind(pr), DisabledReason: ShipBlockDiverged}
	case g.Behind > 0:
		return ShipStep{Kind: ShipPull}
	case g.Unreviewed:
		return ShipStep{Kind: ShipReview}
	}
	if g.Dirty {
		switch {
		case !g.HasRemote:
			return ShipStep{Kind: ShipCommit, Confirm: g.OnDefault()}
		case g.OnDefault():
			return ShipStep{Kind: ShipCommitPush, Confirm: true}
		case pr.Open():
			return ShipStep{Kind: ShipCommitPush}
		}
		return ShipStep{Kind: ShipCommitPushPR}
	}
	if !g.HasRemote {
		return ShipStep{Kind: ShipPublish, Confirm: true}
	}
	// A feature branch never pushed counts as ahead: publishing it is the next step.
	if g.Ahead > 0 || (g.Upstream == "" && !g.OnDefault() && !pr.Open() && !pr.Merged()) {
		if g.OnDefault() {
			return ShipStep{Kind: ShipPush, Confirm: true}
		}
		return ShipStep{Kind: shipPushKind(pr)}
	}
	if pr.Merged() {
		return ShipStep{Kind: ShipArchive}
	}
	if pr.Open() {
		total := pr.ChecksPassed + pr.ChecksFailed + pr.ChecksPending
		switch {
		case pr.ChecksFailed > 0:
			return ShipStep{Kind: ShipFixChecks}
		case pr.ChecksPending > 0:
			return ShipStep{Kind: ShipMerge, DisabledReason: ShipBlockChecksPending, ChecksDone: total - pr.ChecksPending, ChecksTotal: total}
		case pr.Draft:
			return ShipStep{Kind: ShipMerge, DisabledReason: ShipBlockDraft}
		case pr.NotMergeable:
			return ShipStep{Kind: ShipMerge, DisabledReason: ShipBlockNotMergeable}
		}
		return ShipStep{Kind: ShipMerge, Confirm: true}
	}
	if !g.OnDefault() {
		return ShipStep{Kind: ShipCreatePR}
	}
	return ShipStep{Kind: ShipPush, DisabledReason: ShipBlockUpToDate}
}

// shipPushKind pushes into an open change request, or opens one after the push.
func shipPushKind(pr PRState) ShipStepKind {
	if pr.Open() {
		return ShipPush
	}
	return ShipPushPR
}

// shipMenu is the fixed menu: Commit…, Push, Create PR…, the merge method, Rename branch, Stash and Force push, with Rebase first while the branch has diverged.
func shipMenu(g GitState, pr PRState) []ShipStep {
	menu := []ShipStep{
		{Kind: ShipCommitDialog},
		{Kind: ShipPush, Confirm: g.OnDefault()},
		{Kind: ShipCreatePRForm},
		{Kind: ShipMergeMethod},
		{Kind: ShipRenameBranch},
		{Kind: ShipStash},
		{Kind: ShipForcePush, Confirm: true},
	}
	if g.Unread || !g.IsRepo {
		reason := ShipBlockNotRepo
		if g.Unread {
			reason = ShipBlockUnread
		}
		for i := range menu {
			menu[i].DisabledReason = reason
		}
		return menu
	}
	if !g.Dirty {
		menu[0].DisabledReason = ShipBlockNoChanges
		menu[5].DisabledReason = ShipBlockNoChanges
	}
	switch {
	case g.Detached():
		menu[1].DisabledReason = ShipBlockDetached
	case !g.HasRemote:
		menu[1].DisabledReason = ShipBlockNoRemote
	case g.Diverged():
		menu[1].DisabledReason = ShipBlockDiverged
	case g.Upstream != "" && g.Ahead == 0:
		menu[1].DisabledReason = ShipBlockUpToDate
	}
	switch {
	case g.Detached():
		menu[2].DisabledReason = ShipBlockDetached
	case g.OnDefault():
		menu[2].DisabledReason = ShipBlockOnDefault
	case pr.Open():
		menu[2].DisabledReason = ShipBlockPROpen
	case !g.HasRemote:
		menu[2].DisabledReason = ShipBlockNoRemote
	}
	if g.Detached() || g.Branch == "" {
		menu[4].DisabledReason = ShipBlockDetached
	}
	switch {
	case g.Detached():
		menu[6].DisabledReason = ShipBlockDetached
	case g.Upstream == "":
		menu[6].DisabledReason = ShipBlockNotPushed
	}
	if g.Diverged() {
		menu = append([]ShipStep{{Kind: ShipRebase}}, menu...)
	}
	return menu
}
