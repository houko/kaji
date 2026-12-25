//go:build !js

package session

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSideChatSeedsBoundedContextAndSendsPrompt(t *testing.T) {
	prov := &recordingProvider{id: "plain"}
	mgr, _ := newRewindTestManager(t, prov)
	var prompts []string
	for i := range 6 {
		prompts = append(prompts, "step "+string(rune('a'+i))+" "+strings.Repeat("detail ", 400))
	}
	parent := runTurns(t, mgr, "plain", prompts...)
	parentRows := len(activeRows(t, mgr, parent.ID))

	side, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: parent.ID, Prompt: "Which step touched the parser?"})
	if err != nil {
		t.Fatal(err)
	}
	if side.SideChatOf != parent.ID || side.ParentSessionID != parent.ID || side.Cwd != parent.Cwd || side.Provider != parent.Provider || side.Mode != parent.Mode {
		t.Fatalf("side chat does not inherit its parent: %+v", side)
	}
	if side.Title != "Which step touched the parser?" {
		t.Fatalf("title = %q", side.Title)
	}
	waitTurnFinished(t, mgr, side.ID)

	turn := prov.lastTurn()
	seed, ok := strings.CutSuffix(turn.Prompt, "Which step touched the parser?")
	if !ok || turn.Resume != nil {
		t.Fatalf("side chat turn does not end with its question in a new session:\n%s", turn.Prompt)
	}
	if n := len(strings.TrimRight(seed, "\n")); n > protocol.SideChatContextMaxChars {
		t.Fatalf("seed is %d bytes, over the %d cap", n, protocol.SideChatContextMaxChars)
	}
	for _, want := range []string{"You are in a side chat", "Main session: Demo agent", "[Omitted ", "[User] step f"} {
		if !strings.Contains(seed, want) {
			t.Fatalf("seed lacks %q:\n%s", want, seed)
		}
	}

	// The seed is not copied into the side chat's timeline, and the parent is untouched.
	rows := activeRows(t, mgr, side.ID)
	if len(rows) != 2 || rows[0].Item.Type != protocol.TimelineUserMessage || rows[0].Item.Text != "Which step touched the parser?" {
		t.Fatalf("unexpected side chat timeline: %+v", rows)
	}
	if got := len(activeRows(t, mgr, parent.ID)); got != parentRows {
		t.Fatalf("parent timeline changed: %d rows, want %d", got, parentRows)
	}
	snap, _ := mgr.Get(side.ID)
	if snap.Labels[handoffPendingLabel] != "" {
		t.Fatalf("the seed stays pending after the first turn: %v", snap.Labels)
	}
	if subs := mgr.ListSubagents(parent.ID); len(subs) != 0 {
		t.Fatalf("side chat listed as a subagent: %+v", subs)
	}
	if _, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: side.ID, Prompt: "nested"}); err == nil {
		t.Fatal("expected a side chat of a side chat to be refused")
	}
}

func TestEmptySideChatSeedSurvivesRestart(t *testing.T) {
	prov := &recordingProvider{id: "plain"}
	mgr, st := newRewindTestManager(t, prov)
	parent := runTurns(t, mgr, "plain", "Refactor the lexer")

	side, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	if side.Title != "Side chat" || side.Status != protocol.SessionStatusIdle || side.Labels[handoffPendingLabel] != sideChatSeedPending {
		t.Fatalf("unexpected empty side chat: %+v", side)
	}
	if rows := activeRows(t, mgr, side.ID); len(rows) != 0 {
		t.Fatalf("empty side chat has rows: %+v", rows)
	}

	restarted, err := NewManager(st, mgr.getRegistry())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.SendMessage(protocol.SendSessionMessageRequest{SessionID: side.ID, Text: "Is the lexer done?"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, restarted, side.ID)
	turn := prov.lastTurn()
	if !strings.Contains(turn.Prompt, "You are in a side chat") || !strings.Contains(turn.Prompt, "[User] Refactor the lexer") || !strings.HasSuffix(turn.Prompt, "Is the lexer done?") {
		t.Fatalf("restarted side chat lost its seed:\n%s", turn.Prompt)
	}
}

func TestUsedSideChatHandoffKeepsItsOwnHistoryAfterRestart(t *testing.T) {
	prov := &recordingProvider{id: "plain"}
	mgr, st := newRewindTestManager(t, prov)
	parent := runTurns(t, mgr, "plain", "Refactor the lexer")
	side, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: parent.ID, Prompt: "Is the lexer done?"})
	if err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, side.ID)

	// A later handoff of the side chat's own history, as a provider switch leaves, must not be replaced by its parent's seed on restart.
	la, _ := mgr.lookup(side.ID)
	la.mu.Lock()
	mgr.setPendingHandoffLocked(la, "pending")
	if _, err := st.SaveSession(la.snap); err != nil {
		la.mu.Unlock()
		t.Fatal(err)
	}
	la.mu.Unlock()

	restarted, err := NewManager(st, mgr.getRegistry())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.SendMessage(protocol.SendSessionMessageRequest{SessionID: side.ID, Text: "And the parser?"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, restarted, side.ID)
	turn := prov.lastTurn()
	if strings.Contains(turn.Prompt, "You are in a side chat") || !strings.Contains(turn.Prompt, "Is the lexer done?") {
		t.Fatalf("restarted side chat lost its own history:\n%s", turn.Prompt)
	}
}

func TestSideChatFollowsParentArchiveAndDelete(t *testing.T) {
	prov := &recordingProvider{id: "plain"}
	mgr, st := newRewindTestManager(t, prov)
	parent := runTurns(t, mgr, "plain", "one")
	other := runTurns(t, mgr, "plain", "two")
	side, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	archived := func(id string) bool {
		t.Helper()
		snap, ok := mgr.Get(id)
		if !ok {
			t.Fatalf("session %s is gone", id)
		}
		return snap.Archived
	}

	if _, err := mgr.Archive(parent.ID, true); err != nil {
		t.Fatal(err)
	}
	if !archived(side.ID) || archived(other.ID) {
		t.Fatal("archiving the parent must archive its side chat and nothing else")
	}
	if _, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: parent.ID}); err == nil {
		t.Fatal("expected an archived session to refuse new side chats")
	}
	if _, err := mgr.Archive(parent.ID, false); err != nil {
		t.Fatal(err)
	}
	if archived(side.ID) {
		t.Fatal("restoring the parent must restore its side chat")
	}

	if err := mgr.Delete(parent.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := mgr.Get(side.ID); ok {
		t.Fatal("deleting the parent left its side chat behind")
	}
	if _, ok, _ := st.GetSession(side.ID); ok {
		t.Fatal("deleting the parent left its side chat in the store")
	}
	if _, ok := mgr.Get(other.ID); !ok {
		t.Fatal("deleting the parent removed an unrelated session")
	}
}

// closingHooks closes every session as it is created, so its first prompt is refused.
type closingHooks struct {
	fakeHooks
	mgr *Manager
}

func (h *closingHooks) AfterCreate(snap protocol.SessionSnapshot) {
	if la, ok := h.mgr.lookup(snap.ID); ok {
		la.mu.Lock()
		la.snap.Status = protocol.SessionStatusClosed
		la.mu.Unlock()
	}
}

func TestSideChatFailedStartRemovesFork(t *testing.T) {
	prov := &recordingProvider{id: "plain"}
	mgr, _ := newRewindTestManager(t, prov)
	parent := runTurns(t, mgr, "plain", "one")
	mgr.SetLifecycleHooks(&closingHooks{mgr: mgr})

	if _, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: parent.ID, Prompt: "Still there?"}); err == nil {
		t.Fatal("expected the side chat's first prompt to fail")
	}
	for _, a := range mgr.List(parent.WorkspaceID, true) {
		if a.SideChatOf != "" {
			t.Fatalf("a failed side chat was left behind: %+v", a)
		}
	}
}
