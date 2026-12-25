package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSlotCardsOrderAndScope(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	sessions := []protocol.SessionSnapshot{
		{ID: "parent", WorkspaceID: "ws", PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q1", CreatedAt: t0}}},
		{ID: "child", WorkspaceID: "ws", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p2", CreatedAt: t0.Add(2 * time.Second)}}},
		{ID: "side", WorkspaceID: "ws", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1", CreatedAt: t0.Add(time.Second)}}},
		{ID: "elsewhere", WorkspaceID: "other", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p3", CreatedAt: t0}}},
		{ID: "archived", WorkspaceID: "ws", Archived: true, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p4", CreatedAt: t0}}},
		// A child the parent placed in another workspace, and that child's own child, still wait on the parent's workspace.
		{ID: "delegate", WorkspaceID: "other", ParentSessionID: "parent", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p5", CreatedAt: t0.Add(3 * time.Second)}}},
		{ID: "grandchild", WorkspaceID: "third", ParentSessionID: "delegate", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p6", CreatedAt: t0.Add(4 * time.Second)}}},
	}
	failure := &GitFailure{Kind: GitRecoveryCommit, WorkspaceID: "ws"}
	got := slotCards("ws", "parent", sessions, failure, "")
	want := []string{"permission:p1", "permission:p2", "permission:p5", "permission:p6", "question:q1", "git:commit:"}
	if len(got) != len(want) {
		t.Fatalf("cards %+v, want %v", got, want)
	}
	for i, k := range want {
		if got[i].Key != k {
			t.Fatalf("card %d = %q, want %q (all %+v)", i, got[i].Key, k, got)
		}
	}
	if got[1].Session.ID != "child" {
		t.Fatalf("a child's permission names the child, got %q", got[1].Session.ID)
	}
	if cards := slotCards("", "", sessions, failure, ""); len(cards) != 0 {
		t.Fatalf("no workspace shows no cards, got %+v", cards)
	}
}

// testSlot is an attention slot over fixed cards, with no daemon to answer them.
func testSlot(cards []SlotCard) *AttentionSlotState {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	app := &AppState{
		Scope:             cx,
		Toasts:            ui.NewToaster(cx),
		SelectedSessionID: core.NewSignal(cx, "a"),
		ComposerDraft:     core.NewSignal(cx, ""),
		QuestionAnswers:   core.NewSignalFunc(cx, map[string]QuestionAnswer(nil), nil),
		Sessions:          core.NewSignalFunc(cx, []protocol.SessionSnapshot(nil), nil),
		ServerInfo:        core.NewSignal(cx, protocol.ServerInfoPayload{}),
		RemoteSessions:    core.NewSignalFunc(cx, map[string]RemoteHost(nil), nil),
	}
	sl := &AttentionSlotState{app: app, current: core.NewSignal(cx, ""), Next: core.NewSignal(cx, ""), Open: core.NewSignal(cx, false)}
	sl.Cards = core.NewMemoFunc(cx, func() []SlotCard { return cards }, nil)
	return sl
}

func TestAttentionSlotStepWraps(t *testing.T) {
	sl := testSlot([]SlotCard{{Key: "a"}, {Key: "b"}, {Key: "c"}})
	if c, i, ok := sl.Current(); !ok || i != 0 || c.Key != "a" {
		t.Fatalf("the first card shows first, got %q at %d", c.Key, i)
	}
	sl.Step(-1)
	if c, _, _ := sl.Current(); c.Key != "c" {
		t.Fatalf("stepping back from the first card wraps to the last, got %q", c.Key)
	}
	sl.Step(1)
	sl.Step(1)
	if c, _, _ := sl.Current(); c.Key != "b" {
		t.Fatalf("got %q, want b", c.Key)
	}
	if testSlot([]SlotCard{{Key: "a"}}).Step(1) {
		t.Fatal("one card has nothing to step to")
	}
}

func TestAttentionSlotDenyWithReasonOnlyForPermissions(t *testing.T) {
	q := testSlot([]SlotCard{{Key: "question:q", Kind: SlotQuestion}})
	if q.DenyWithReason("not now") || q.DeniesOnSend() {
		t.Fatal("a question card leaves the composer's text a prompt")
	}
	p := testSlot([]SlotCard{{Key: "permission:p", Kind: SlotPermission, Session: protocol.SessionSnapshot{ID: "a"}, Permission: protocol.SessionPermissionRequest{ID: "p"}}})
	p.app.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}}})
	p.app.SelectedSessionID.Set("other")
	if p.DeniesOnSend() || p.DenyWithReason("message to other") {
		t.Fatal("another session intercepted the composer")
	}
	p.app.SelectedSessionID.Set("a")
	if !p.DeniesOnSend() {
		t.Fatal("a permission card denies on send")
	}
	for _, text := range []string{"", "   ", "/compact"} {
		if p.DenyWithReason(text) {
			t.Fatalf("%q must not deny", text)
		}
	}
	p.app.ComposerDraft.Set("not on this branch")
	if !p.DenyWithReason("not on this branch") {
		t.Fatal("a reason denies the permission")
	}
	if got := p.app.ComposerDraft.GetUntracked(); got != "not on this branch" {
		t.Fatalf("offline decision lost the reason: %q", got)
	}
}

func TestPickQuestionDigitAdvancesThroughSingleChoices(t *testing.T) {
	sl := testSlot(nil)
	app := sl.app
	q := protocol.SessionQuestionRequest{ID: "q", Kind: "question", Questions: []protocol.SessionQuestionItem{
		{Header: "Database", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "PostgreSQL"}}},
		{Header: "Extras", MultiSelect: true, Options: []protocol.SessionQuestionOption{{Label: "Cache"}, {Label: "Search"}}},
	}}
	if a := app.QuestionAnswerOf(q); a.Picked["Database"] != "SQLite" {
		t.Fatalf("a single choice starts on its first option, got %+v", a.Picked)
	}
	if app.PickQuestionDigit(q, 3) {
		t.Fatal("3 names no option of the first question")
	}
	if !app.PickQuestionDigit(q, 2) {
		t.Fatal("2 names the second option")
	}
	a := app.QuestionAnswerOf(q)
	if a.Picked["Database"] != "PostgreSQL" || a.Active != 1 {
		t.Fatalf("2 picks PostgreSQL and moves on, got %+v", a)
	}
	app.PickQuestionDigit(q, 1)
	app.PickQuestionDigit(q, 2)
	if got := app.QuestionAnswerOf(q).Picked["Extras"]; got != "Cache, Search" {
		t.Fatalf("a multiple choice toggles its picks, got %q", got)
	}
	if app.PickQuestionDigit(protocol.SessionQuestionRequest{ID: "plan", Kind: QuestionKindPlan}, 1) {
		t.Fatal("a plan has no options")
	}
}
