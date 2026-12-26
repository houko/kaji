package state

import "github.com/yldm-ai/kaji/packages/protocol"

// Next is the selected workspace's next delivery step as a phone offers it, one git step a time and whatever the session does or the user has looked at (tracked).
func (sh *ShipState) Next() ShipStep {
	ws, st := sh.app.GitWorkspace(), sh.app.CheckoutStatus.Get()
	if ws == nil || st == nil || st.Cwd != ws.Cwd {
		return ShipStep{DisabledReason: ShipBlockUnread}
	}
	return sh.ofFolder(shipNext(NewGitState(st, sh.hasRemote(ws, st), false), NewPRState(st.PullRequest)))
}

func shipNext(g GitState, pr PRState) ShipStep {
	step, _ := ShipAction(g, pr, PendingNone, false)
	switch {
	case step.Kind == ShipCommitPushPR:
		step.Kind = ShipCommitPush
	case step.DisabledReason == ShipBlockDiverged:
		return ShipStep{Kind: ShipRebase}
	}
	return step
}

// Delivers reports whether the selected workspace has something to deliver, or a change request that says how its delivery stands (tracked).
func (sh *ShipState) Delivers() bool {
	ws, st := sh.app.GitWorkspace(), sh.app.CheckoutStatus.Get()
	if ws == nil || st == nil || st.Cwd != ws.Cwd || !st.IsGitRepo {
		return false
	}
	pr := NewPRState(st.PullRequest)
	return st.Dirty || st.Ahead > 0 || pr.Open() || pr.Merged()
}

// ChangeRequest is the selected workspace's change request, nil without one (tracked).
func (sh *ShipState) ChangeRequest() *protocol.PullRequestInfo {
	ws, st := sh.app.GitWorkspace(), sh.app.CheckoutStatus.Get()
	if ws == nil || st == nil || st.Cwd != ws.Cwd || st.PullRequest == nil || st.PullRequest.Number == 0 {
		return nil
	}
	return st.PullRequest
}
