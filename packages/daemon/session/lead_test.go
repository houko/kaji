//go:build !js

package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func createChild(t *testing.T, mgr *Manager, parentID, title string) protocol.SessionSnapshot {
	t.Helper()
	child, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: parentID, Config: protocol.SessionConfig{Provider: "scripted", Title: title}})
	if err != nil {
		t.Fatal(err)
	}
	return child
}

func queueIDs(snap protocol.SessionSnapshot) []string {
	out := make([]string, 0, len(snap.QueuedMessages))
	for _, q := range snap.QueuedMessages {
		out = append(out, q.ID)
	}
	return out
}

// The sender of a queued message learns at once that it was withdrawn, whether it waited already or not, and never gets the reply to another message instead.
func TestWaitForQueuedMessageEndsWhenItIsWithdrawn(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	a, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Busy"}})
	if err != nil {
		t.Fatal(err)
	}
	sp.gate(a.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: a.ID, Text: "long task"}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, a.ID)
	queue := func(text string) string {
		t.Helper()
		snap, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: a.ID, Text: text})
		if err != nil || len(snap.QueuedMessages) == 0 || snap.QueuedMessages[len(snap.QueuedMessages)-1].Text != text {
			t.Fatalf("queue %q: %+v, %v", text, snap.QueuedMessages, err)
		}
		return snap.QueuedMessages[len(snap.QueuedMessages)-1].ID
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	first, second, kept := queue("first"), queue("second"), queue("kept")
	type result struct {
		res protocol.WaitForFinishResponse
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := mgr.WaitForQueuedMessage(ctx, a.ID, first)
		done <- result{res, err}
	}()
	if _, err := mgr.RemoveQueuedMessage(a.ID, first); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.err != nil || !r.res.Withdrawn || r.res.TimedOut || r.res.Session.Status != protocol.SessionStatusRunning {
		t.Fatalf("wait for a withdrawn message = %+v, %v", r.res, r.err)
	}
	if _, err := mgr.WithdrawQueuedMessage(a.ID, "", second); err != nil {
		t.Fatal(err)
	}
	if res, err := mgr.WaitForQueuedMessage(ctx, a.ID, second); err != nil || !res.Withdrawn {
		t.Fatalf("wait for a message withdrawn before = %+v, %v", res, err)
	}

	sp.release(a.ID)
	waitSettled(t, mgr, a.ID)
	if res, err := mgr.WaitForQueuedMessage(ctx, a.ID, kept); err != nil || res.Withdrawn || res.TimedOut {
		t.Fatalf("wait for a message that ran = %+v, %v", res, err)
	}
	if res, err := mgr.WaitForQueuedMessage(ctx, a.ID, first); err != nil || !res.Withdrawn {
		t.Fatalf("a withdrawn message counts as run once the session is idle: %+v, %v", res, err)
	}
}

func TestLeadQueueEditing(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Other"}})
	if err != nil {
		t.Fatal(err)
	}
	child := createChild(t, mgr, lead.ID, "Worker")
	sp.gate(child.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "long task"}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, child.ID)

	a, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "use sqlite", SourceSessionID: lead.ID})
	if err != nil {
		t.Fatal(err)
	}
	if a.QueuedMessageID == "" || len(a.PendingFromSender) != 0 {
		t.Fatalf("first receipt: %+v", a)
	}
	b, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "note from other", SourceSessionID: other.ID})
	if err != nil {
		t.Fatal(err)
	}
	c, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "add an index", SourceSessionID: lead.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.PendingFromSender) != 1 || c.PendingFromSender[0].ID != a.QueuedMessageID || !strings.Contains(c.Guidance, "merge_queued_messages") {
		t.Fatalf("receipt should list the sender's earlier waiting message: %+v", c)
	}

	// Another session sees and edits only its own message; the parent sees and edits everything.
	view, err := mgr.QueueFor(child.ID, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Length != 3 || len(view.Messages) != 1 || view.Messages[0].ID != b.QueuedMessageID || view.Messages[0].Position != 1 {
		t.Fatalf("other's view: %+v", view)
	}
	if _, err := mgr.UpdateQueuedMessage(child.ID, other.ID, a.QueuedMessageID, "hijack"); err == nil || errors.As(err, new(*QueueChangedError)) {
		t.Fatalf("a non-owner edit must be refused: %v", err)
	}
	if _, err := mgr.UpdateQueuedMessage(child.ID, lead.ID, b.QueuedMessageID, "note from other, edited"); err != nil {
		t.Fatalf("the parent manages the whole queue: %v", err)
	}

	// Merging non-adjacent messages changes nothing and returns the current queue.
	_, err = mgr.MergeQueuedMessages(child.ID, lead.ID, []string{a.QueuedMessageID, c.QueuedMessageID})
	var changed *QueueChangedError
	if !errors.As(err, &changed) || changed.Queue.Length != 3 {
		t.Fatalf("expected QUEUE_CHANGED with the queue: %v", err)
	}
	moved, err := mgr.MoveQueuedMessage(child.ID, lead.ID, c.QueuedMessageID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := queueIDs(moved); got[0] != a.QueuedMessageID || got[1] != c.QueuedMessageID || got[2] != b.QueuedMessageID {
		t.Fatalf("move: %v", got)
	}
	// Listing out of queue order is refused too, so a merge never reorders.
	if _, err := mgr.MergeQueuedMessages(child.ID, lead.ID, []string{c.QueuedMessageID, a.QueuedMessageID}); !errors.As(err, &changed) {
		t.Fatalf("reversed merge: %v", err)
	}
	merged, err := mgr.MergeQueuedMessages(child.ID, lead.ID, []string{a.QueuedMessageID, c.QueuedMessageID})
	if err != nil {
		t.Fatal(err)
	}
	if got := queueIDs(merged); len(got) != 2 || got[0] != a.QueuedMessageID || got[1] != b.QueuedMessageID {
		t.Fatalf("merge kept the wrong entries: %v", got)
	}
	if merged.QueuedMessages[0].Text != "use sqlite\n\nadd an index" || merged.QueuedMessages[0].Source.SessionID != lead.ID {
		t.Fatalf("merged entry: %+v", merged.QueuedMessages[0])
	}

	if _, err := mgr.WithdrawQueuedMessage(child.ID, other.ID, b.QueuedMessageID); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.UpdateQueuedMessage(child.ID, other.ID, b.QueuedMessageID, "late"); !errors.As(err, &changed) || changed.Queue.Length != 1 {
		t.Fatalf("editing a withdrawn message: %v", err)
	}

	sp.release(child.ID)
	waitSettled(t, mgr, child.ID)
	reqs := sp.requestsFor(child.ID)
	if len(reqs) != 2 || !strings.HasPrefix(reqs[1].Prompt, "use sqlite\n\nadd an index\n\n<kaji-message kind=\"session-message\"") {
		t.Fatalf("the child should read one merged order: %+v", reqs)
	}
}

func TestSendQueuedNowChecksOwner(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	child := createChild(t, mgr, lead.ID, "Worker")
	sp.gate(child.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "long task"}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, child.ID)
	r, err := mgr.Deliver(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "urgent fix", SourceSessionID: lead.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendQueuedNow(child.ID, other.ID, r.QueuedMessageID); err == nil {
		t.Fatal("a non-owner must not promote the lead's message")
	}
	if _, err := mgr.SendQueuedNow(child.ID, lead.ID, r.QueuedMessageID); err != nil {
		t.Fatal(err)
	}
	sp.release(child.ID)
	waitSettled(t, mgr, child.ID)
	if reqs := sp.requestsFor(child.ID); len(reqs) != 2 || !strings.HasPrefix(reqs[1].Prompt, "urgent fix") {
		t.Fatalf("send now should interrupt and run the message: %+v", reqs)
	}
	var changed *QueueChangedError
	if _, err := mgr.SendQueuedNow(child.ID, lead.ID, r.QueuedMessageID); !errors.As(err, &changed) {
		t.Fatalf("a dispatched message reports QUEUE_CHANGED: %v", err)
	}
}

func TestAskParentReplyWakesAsker(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: lead.ID, NotifyOnFinish: true, Config: protocol.SessionConfig{Provider: "scripted", Title: "Worker"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.AskParent(lead.ID, "who is my parent?"); err == nil {
		t.Fatal("a session without a parent cannot ask one")
	}

	// The child asks during a turn; that turn's end is covered by the question, so no separate finish notice arrives.
	sp.gate(child.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "design the schema"}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, child.ID)
	q, err := mgr.AskParent(child.ID, "Postgres or SQLite?")
	if err != nil {
		t.Fatal(err)
	}
	if open, ok := mgr.OpenParentQuestion(child.ID); !ok || open.ID != q.ID {
		t.Fatalf("awaiting state not recorded: %+v", open)
	}
	sp.release(child.ID)
	waitSettled(t, mgr, child.ID)
	waitSettled(t, mgr, lead.ID)
	if rows := toolRows(t, mgr, lead.ID, "session_question"); len(rows) != 1 || !strings.Contains(rows[0].Item.Detail.Output, q.ID) {
		t.Fatalf("question row: %+v", rows)
	}
	if rows := toolRows(t, mgr, lead.ID, "session_finished"); len(rows) != 0 {
		t.Fatalf("the asking turn should not also report finished: %d", len(rows))
	}
	leadReqs := sp.requestsFor(lead.ID)
	if len(leadReqs) != 1 || !strings.Contains(leadReqs[0].Prompt, `kind="session-question"`) || !strings.Contains(leadReqs[0].Prompt, "Postgres or SQLite?") {
		t.Fatalf("lead prompt: %+v", leadReqs)
	}

	other, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Reply(other.ID, q.ID, "SQLite"); err == nil {
		t.Fatal("only the asked session may reply")
	}
	if _, err := mgr.Reply(lead.ID, q.ID, "SQLite, with WAL"); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, child.ID)
	reqs := sp.requestsFor(child.ID)
	if len(reqs) != 2 || !strings.Contains(reqs[1].Prompt, "SQLite, with WAL") || !strings.Contains(reqs[1].Prompt, `kind="session-reply"`) {
		t.Fatalf("the reply should wake the child: %+v", reqs)
	}
	if _, ok := mgr.OpenParentQuestion(child.ID); ok {
		t.Fatal("answered question still open")
	}
	if _, err := mgr.Reply(lead.ID, q.ID, "again"); err == nil {
		t.Fatal("a question is answered once")
	}
	// The reply re-subscribes the lead, so it hears how the resumed work ends.
	waitFor(t, "finish notice after the reply", func() bool { return len(toolRows(t, mgr, lead.ID, "session_finished")) == 1 })
}

func TestAskParentTimeoutAndClose(t *testing.T) {
	mgr, sp, st := newOrchestrationManager(t)
	mgr.SetRuntimeTools(RuntimeTools{AskTimeout: func() time.Duration { return 30 * time.Millisecond }})
	lead, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	child := createChild(t, mgr, lead.ID, "Worker")
	q, err := mgr.AskParent(child.ID, "which port?")
	if err != nil {
		t.Fatal(err)
	}
	if q.Deadline == nil {
		t.Fatal("deadline not set from the ask timeout")
	}
	waitFor(t, "timeout reply", func() bool { return len(toolRows(t, mgr, child.ID, "session_reply")) == 1 })
	waitSettled(t, mgr, child.ID)
	if reqs := sp.requestsFor(child.ID); len(reqs) != 1 || !strings.Contains(reqs[0].Prompt, `event="question-timed-out"`) {
		t.Fatalf("timeout prompt: %+v", reqs)
	}
	if left, _ := st.ListParentQuestions(); len(left) != 0 {
		t.Fatalf("timed-out question kept: %+v", left)
	}

	// Without a timeout the question waits, survives a restart and is released when the parent is deleted.
	mgr.SetRuntimeTools(RuntimeTools{})
	waitSettled(t, mgr, lead.ID)
	if _, err := mgr.AskParent(child.ID, "which host?"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second question", func() bool { return len(toolRows(t, mgr, lead.ID, "session_question")) == 2 })
	waitSettled(t, mgr, lead.ID)
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	sp2 := newScriptedProvider()
	reg.Register(sp2)
	restarted, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := restarted.OpenParentQuestion(child.ID); !ok {
		t.Fatal("open question lost across restart")
	}
	if err := restarted.Delete(lead.ID); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, restarted, child.ID)
	if reqs := sp2.requestsFor(child.ID); len(reqs) != 1 || !strings.Contains(reqs[0].Prompt, "was closed before it answered") {
		t.Fatalf("closing the parent should release the child: %+v", reqs)
	}
	if left, _ := st.ListParentQuestions(); len(left) != 0 {
		t.Fatalf("released question kept: %+v", left)
	}
}

func TestResolveGroupAddress(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	first := createChild(t, mgr, lead.ID, "First")
	second, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: lead.ID, WorkspaceID: "ws-2", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Second"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Stranger"}}); err != nil {
		t.Fatal(err)
	}
	sp.gate(second.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: second.ID, Text: "busy"}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, second.ID)
	defer sp.release(second.ID)

	ids := func(addr string) []string {
		t.Helper()
		list, err := mgr.ResolveGroupAddress(lead.ID, addr)
		if err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
		var out []string
		for _, a := range list {
			out = append(out, a.ID)
		}
		return out
	}
	if got := ids("@children"); len(got) != 2 || got[0] != first.ID || got[1] != second.ID {
		t.Fatalf("@children: %v", got)
	}
	if got := ids("@idle"); len(got) != 1 || got[0] != first.ID {
		t.Fatalf("@idle: %v", got)
	}
	if got := ids("@workspace:ws-2"); len(got) != 1 || got[0] != second.ID {
		t.Fatalf("@workspace: %v", got)
	}
	if got := ids("@scripted"); len(got) != 2 {
		t.Fatalf("@provider: %v", got)
	}
	for _, bad := range []string{"@codex", "@nope:x", "@"} {
		if _, err := mgr.ResolveGroupAddress(lead.ID, bad); err == nil {
			t.Fatalf("%s should not resolve", bad)
		}
	}
	if _, err := mgr.ResolveGroupAddress("", "@children"); err == nil {
		t.Fatal("group addresses need a session caller")
	}
}

func TestReorderWaitingPrompts(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	a, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	sp.gate(a.ID)
	defer func() { sp.release(a.ID); waitSettled(t, mgr, a.ID) }()
	send := func(text string) {
		t.Helper()
		if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: a.ID, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	send("working")
	waitStarted(t, sp, a.ID)
	send("first")
	send("second")
	snap, ok := mgr.Get(a.ID)
	if !ok || len(snap.QueuedMessages) != 2 {
		t.Fatalf("queue: %v", snap.QueuedMessages)
	}
	ids := queueIDs(snap)
	req := protocol.QueueReorderRequest{SessionID: a.ID, ExpectedIDs: ids, MessageIDs: []string{ids[1], ids[0]}}
	moved, err := mgr.ReorderQueue(req)
	if err != nil || moved.QueuedMessages[0].ID != ids[1] || moved.ActiveTurnID != snap.ActiveTurnID {
		t.Fatalf("reorder: %v %v", moved.QueuedMessages, err)
	}
	var changed *QueueChangedError
	if _, err = mgr.ReorderQueue(req); !errors.As(err, &changed) {
		t.Fatalf("stale reorder: %v", err)
	}
	send("third")
	if _, err = mgr.ReorderQueue(protocol.QueueReorderRequest{SessionID: a.ID, ExpectedIDs: req.MessageIDs, MessageIDs: ids}); !errors.As(err, &changed) {
		t.Fatalf("stale append: %v", err)
	}
	if _, err = mgr.RemoveQueuedMessage(a.ID, ids[1]); err != nil {
		t.Fatal(err)
	}
	latest, err := mgr.ReorderQueuedMessages(a.ID, []string{ids[1], ids[0], ids[0]})
	if err != nil || len(latest.QueuedMessages) != 2 || latest.QueuedMessages[0].ID != ids[0] || latest.QueuedMessages[1].Text != "third" {
		t.Fatalf("old client: %v %v", latest.QueuedMessages, err)
	}
}
