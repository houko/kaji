package state

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// feature is a pushed, clean feature branch with a remote, the base every case changes.
func feature() GitState {
	return GitState{IsRepo: true, Branch: "feat/x", Base: "main", Upstream: "origin/feat/x", HasRemote: true}
}

func TestShipActionPrimary(t *testing.T) {
	open := PRState{Number: 91, State: "open"}
	with := func(f func(*GitState)) GitState { g := feature(); f(&g); return g }
	cases := []struct {
		name    string
		g       GitState
		pr      PRState
		pending PendingKind
		running bool
		want    ShipStep
	}{
		{"permission", with(func(g *GitState) { g.Dirty = true }), PRState{}, PendingPermission, true, ShipStep{Kind: ShipApprove}},
		{"question", feature(), PRState{}, PendingQuestion, false, ShipStep{Kind: ShipAnswer}},
		{"running", with(func(g *GitState) { g.Dirty = true }), PRState{}, PendingNone, true, ShipStep{Kind: ShipStop}},
		{"not a repo", GitState{}, PRState{}, PendingNone, false, ShipStep{Kind: ShipNone, DisabledReason: ShipBlockNotRepo}},
		{"conflict", with(func(g *GitState) { g.Conflicted, g.Dirty, g.Behind = true, true, 2 }), PRState{}, PendingNone, false, ShipStep{Kind: ShipResolve}},
		{"detached", with(func(g *GitState) { g.Branch = "(detached)" }), PRState{}, PendingNone, false, ShipStep{Kind: ShipPush, DisabledReason: ShipBlockDetached}},
		{"diverged", with(func(g *GitState) { g.Ahead, g.Behind, g.Dirty = 1, 2, true }), PRState{}, PendingNone, false, ShipStep{Kind: ShipPushPR, DisabledReason: ShipBlockDiverged}},
		{"diverged with a PR", with(func(g *GitState) { g.Ahead, g.Behind = 1, 2 }), open, PendingNone, false, ShipStep{Kind: ShipPush, DisabledReason: ShipBlockDiverged}},
		{"behind", with(func(g *GitState) { g.Behind = 3 }), PRState{}, PendingNone, false, ShipStep{Kind: ShipPull}},
		{"changes and behind", with(func(g *GitState) { g.Behind, g.Dirty = 3, true }), PRState{}, PendingNone, false, ShipStep{Kind: ShipPull}},
		{"unreviewed", with(func(g *GitState) { g.Dirty, g.Unreviewed = true, true }), PRState{}, PendingNone, false, ShipStep{Kind: ShipReview}},
		{"changes, no PR", with(func(g *GitState) { g.Dirty = true }), PRState{}, PendingNone, false, ShipStep{Kind: ShipCommitPushPR}},
		{"changes, PR open", with(func(g *GitState) { g.Dirty = true }), open, PendingNone, false, ShipStep{Kind: ShipCommitPush}},
		{"changes on default", with(func(g *GitState) { g.Dirty, g.Branch, g.Upstream = true, "main", "origin/main" }), PRState{}, PendingNone, false, ShipStep{Kind: ShipCommitPush, Confirm: true}},
		{"changes, no remote", with(func(g *GitState) { g.Dirty, g.HasRemote, g.Upstream = true, false, "" }), PRState{}, PendingNone, false, ShipStep{Kind: ShipCommit}},
		{"changes on default, no remote", with(func(g *GitState) { g.Dirty, g.Branch, g.HasRemote, g.Upstream = true, "main", false, "" }), PRState{}, PendingNone, false, ShipStep{Kind: ShipCommit, Confirm: true}},
		{"ahead, PR open", with(func(g *GitState) { g.Ahead = 2 }), open, PendingNone, false, ShipStep{Kind: ShipPush}},
		{"ahead, no PR", with(func(g *GitState) { g.Ahead = 2 }), PRState{}, PendingNone, false, ShipStep{Kind: ShipPushPR}},
		{"never pushed", with(func(g *GitState) { g.Upstream = "" }), PRState{}, PendingNone, false, ShipStep{Kind: ShipPushPR}},
		{"ahead on default", with(func(g *GitState) { g.Branch, g.Upstream, g.Ahead = "main", "origin/main", 1 }), PRState{}, PendingNone, false, ShipStep{Kind: ShipPush, Confirm: true}},
		{"no remote", with(func(g *GitState) { g.HasRemote, g.Upstream = false, "" }), PRState{}, PendingNone, false, ShipStep{Kind: ShipPublish, Confirm: true}},
		{"checks failed", feature(), PRState{Number: 91, State: "open", ChecksPassed: 3, ChecksFailed: 1}, PendingNone, false, ShipStep{Kind: ShipFixChecks}},
		{"checks running", feature(), PRState{Number: 91, State: "open", ChecksPassed: 3, ChecksPending: 1}, PendingNone, false, ShipStep{Kind: ShipMerge, DisabledReason: ShipBlockChecksPending, ChecksDone: 3, ChecksTotal: 4}},
		{"draft", feature(), PRState{Number: 91, State: "open", Draft: true}, PendingNone, false, ShipStep{Kind: ShipMerge, DisabledReason: ShipBlockDraft}},
		{"not mergeable", feature(), PRState{Number: 91, State: "open", NotMergeable: true}, PendingNone, false, ShipStep{Kind: ShipMerge, DisabledReason: ShipBlockNotMergeable}},
		{"mergeable", feature(), PRState{Number: 91, State: "open", ChecksPassed: 4}, PendingNone, false, ShipStep{Kind: ShipMerge, Confirm: true}},
		{"merged", feature(), PRState{Number: 91, State: "merged"}, PendingNone, false, ShipStep{Kind: ShipArchive}},
		{"merged without upstream", with(func(g *GitState) { g.Upstream = "" }), PRState{Number: 91, State: "merged"}, PendingNone, false, ShipStep{Kind: ShipArchive}},
		{"pushed, no PR", feature(), PRState{}, PendingNone, false, ShipStep{Kind: ShipCreatePR}},
		{"closed PR", feature(), PRState{Number: 91, State: "closed"}, PendingNone, false, ShipStep{Kind: ShipCreatePR}},
		{"default up to date", with(func(g *GitState) { g.Branch, g.Upstream = "main", "origin/main" }), PRState{}, PendingNone, false, ShipStep{Kind: ShipPush, DisabledReason: ShipBlockUpToDate}},
	}
	for _, c := range cases {
		got, _ := ShipAction(c.g, c.pr, c.pending, c.running)
		if got != c.want {
			t.Errorf("%s: primary = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestShipActionReasonText(t *testing.T) {
	en := locales.In("en")
	g := feature()
	got, _ := ShipAction(g, PRState{Number: 91, State: "open", ChecksPassed: 3, ChecksPending: 1}, PendingNone, false)
	if !got.Disabled() || got.ReasonText(en) != "checks 3/4" {
		t.Fatalf("checks running: disabled=%v reason=%q", got.Disabled(), got.ReasonText(en))
	}
	g.Ahead, g.Behind = 1, 1
	got, menu := ShipAction(g, PRState{}, PendingNone, false)
	if got.ReasonText(en) != "Rebase first" || menu[0].Kind != ShipRebase || menu[0].Disabled() {
		t.Fatalf("diverged: reason=%q menu[0]=%+v", got.ReasonText(en), menu[0])
	}
	if ok, _ := ShipAction(feature(), PRState{Number: 1, State: "open"}, PendingNone, false); ok.ReasonText(en) != "" {
		t.Fatalf("a step that can run has no reason, got %q", ok.ReasonText(en))
	}
}

func TestShipActionMenu(t *testing.T) {
	kinds := func(menu []ShipStep) []ShipStepKind {
		out := make([]ShipStepKind, len(menu))
		for i, s := range menu {
			out[i] = s.Kind
		}
		return out
	}
	byKind := func(menu []ShipStep, k ShipStepKind) ShipStep {
		for _, s := range menu {
			if s.Kind == k {
				return s
			}
		}
		t.Fatalf("menu lacks %s", k)
		return ShipStep{}
	}
	fixed := []ShipStepKind{ShipCommitDialog, ShipPush, ShipCreatePRForm, ShipMergeMethod, ShipRenameBranch, ShipStash, ShipForcePush}

	g := feature()
	g.Dirty = true
	_, menu := ShipAction(g, PRState{}, PendingNone, false)
	if got := kinds(menu); len(got) != len(fixed) {
		t.Fatalf("menu = %v, want %v", got, fixed)
	}
	for i, k := range fixed {
		if menu[i].Kind != k {
			t.Fatalf("menu[%d] = %s, want %s", i, menu[i].Kind, k)
		}
	}
	if s := byKind(menu, ShipCommitDialog); s.Disabled() {
		t.Fatalf("Commit… with changes = %+v", s)
	}
	if s := byKind(menu, ShipForcePush); !s.Confirm || s.Disabled() {
		t.Fatalf("Force push confirms and runs on a pushed branch: %+v", s)
	}
	if s := byKind(menu, ShipPush); s.DisabledReason != ShipBlockUpToDate {
		t.Fatalf("Push with nothing ahead = %+v", s)
	}

	// On the default branch Push confirms, Create PR… has nothing to compare, and a clean tree has nothing to commit or stash.
	def := GitState{IsRepo: true, Branch: "main", Base: "main", HasRemote: true, Ahead: 1, Upstream: "origin/main"}
	_, menu = ShipAction(def, PRState{}, PendingNone, false)
	if s := byKind(menu, ShipPush); !s.Confirm || s.Disabled() {
		t.Fatalf("Push on the default branch = %+v", s)
	}
	if s := byKind(menu, ShipCreatePRForm); s.DisabledReason != ShipBlockOnDefault {
		t.Fatalf("Create PR… on the default branch = %+v", s)
	}
	if byKind(menu, ShipCommitDialog).DisabledReason != ShipBlockNoChanges || byKind(menu, ShipStash).DisabledReason != ShipBlockNoChanges {
		t.Fatal("a clean tree has nothing to commit or stash")
	}

	// An open change request blocks a second one; a branch never pushed has nothing to force over.
	unpushed := feature()
	unpushed.Upstream = ""
	_, menu = ShipAction(unpushed, PRState{Number: 3, State: "open"}, PendingNone, false)
	if byKind(menu, ShipCreatePRForm).DisabledReason != ShipBlockPROpen || byKind(menu, ShipForcePush).DisabledReason != ShipBlockNotPushed {
		t.Fatalf("menu = %+v", menu)
	}

	_, menu = ShipAction(GitState{}, PRState{}, PendingNone, false)
	for _, s := range menu {
		if s.DisabledReason != ShipBlockNotRepo {
			t.Fatalf("outside a repository %s = %+v", s.Kind, s)
		}
	}
}

func TestNewGitAndPRState(t *testing.T) {
	st := &protocol.CheckoutStatus{IsGitRepo: true, Branch: "feat/x", BaseBranch: "main", Dirty: true, Ahead: 1, Operation: protocol.GitOperationRebase}
	g := NewGitState(st, false, true)
	if !g.Conflicted || !g.Unreviewed || g.HasRemote || g.OnDefault() {
		t.Fatalf("git state = %+v", g)
	}
	st.Forge = &protocol.ForgeInfo{ID: "github"}
	if !NewGitState(st, false, false).HasRemote {
		t.Fatal("a recognized forge means a remote")
	}
	if NewGitState(&protocol.CheckoutStatus{}, true, true).IsRepo {
		t.Fatal("a checkout outside git is no repository")
	}

	no := false
	pr := NewPRState(&protocol.PullRequestInfo{Number: 7, State: "draft", Mergeable: &no, Checks: []protocol.CICheck{
		{Name: "a", Conclusion: "success"}, {Name: "b", Conclusion: "failure"}, {Name: "c", Status: "in_progress"}, {Name: "d", Conclusion: "skipped"},
	}})
	if !pr.Open() || !pr.Draft || !pr.NotMergeable || pr.ChecksPassed != 2 || pr.ChecksFailed != 1 || pr.ChecksPending != 1 {
		t.Fatalf("pr state = %+v", pr)
	}
	if NewPRState(nil).Number != 0 || NewPRState(&protocol.PullRequestInfo{State: "merged", Number: 2}).Merged() != true {
		t.Fatal("nil is no change request; merged is merged")
	}
}

func TestShipShownOnPhone(t *testing.T) {
	feature := GitState{IsRepo: true, Branch: "feat/share", Base: "main", HasRemote: true}
	dirty, ahead := feature, feature
	dirty.Dirty = true
	ahead.Ahead = 2
	for _, tc := range []struct {
		name    string
		primary ShipStepKind
		g       GitState
		want    bool
	}{
		{"idle with uncommitted changes", ShipCommitPushPR, dirty, true},
		{"idle with commits to push", ShipPushPR, ahead, true},
		{"idle with unreviewed changes", ShipReview, dirty, true},
		{"nothing to deliver", ShipCreatePR, feature, false},
		{"merge of a pushed branch", ShipMerge, feature, false},
		{"agent running", ShipStop, dirty, false},
		{"permission pending", ShipApprove, dirty, false},
		{"question pending", ShipAnswer, dirty, false},
		{"not a repository", ShipNone, GitState{}, false},
	} {
		if got := ShipShownOnPhone(ShipStep{Kind: tc.primary}, tc.g); got != tc.want {
			t.Errorf("%s: ShipShownOnPhone = %v, want %v", tc.name, got, tc.want)
		}
	}
}
