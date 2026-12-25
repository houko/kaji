//go:build !js

package boards

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// recordingOps is the daemon side of the dispatcher reduced to what these tests watch: the workspaces it starts, the messages it sends and the schedule cap.
type recordingOps struct {
	mu        sync.Mutex
	started   []string
	sent      []string
	archived  []string
	failStart error
	capFull   bool
	limits    []time.Duration // how long each StartWorkspace was given
	hang      chan struct{}   // when set, StartWorkspace closes it and waits for its context
	agents    map[string]protocol.AgentSnapshot
	replies   map[string]string
	st        *store.Store
}

func (o *recordingOps) ProjectExists(string) bool { return true }

func (o *recordingOps) StartWorkspace(ctx context.Context, _ protocol.Board, c protocol.BoardCard) error {
	if o.hang != nil {
		close(o.hang)
		<-ctx.Done()
		return ctx.Err()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if until, ok := ctx.Deadline(); ok {
		o.limits = append(o.limits, time.Until(until))
	}
	if o.failStart != nil {
		return o.failStart
	}
	o.started = append(o.started, c.ID)
	o.agents[c.AgentID] = protocol.AgentSnapshot{ID: c.AgentID, WorkspaceID: c.WorkspaceID, Status: protocol.AgentStatusRunning}
	_, err := o.st.SaveWorkspace(protocol.Workspace{ID: c.WorkspaceID, Title: c.Title, BoardCardID: c.ID})
	return err
}

func (o *recordingOps) Agent(id string) (protocol.AgentSnapshot, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	a, ok := o.agents[id]
	return a, ok
}

func (o *recordingOps) SendMessage(agentID, text string, _ []protocol.AgentAttachment) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sent = append(o.sent, agentID+": "+text)
	return nil
}

func (o *recordingOps) LastReply(agentID string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.replies[agentID]
}

func (o *recordingOps) ArchiveWorkspace(id string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.archived = append(o.archived, id)
	return nil
}

func (o *recordingOps) MirrorWorkspaceStatus(workspaceID, _ string, status protocol.WorkspaceBoardStatus) {
	_, _, _ = o.st.UpdateWorkspace(workspaceID, func(ws *protocol.Workspace) bool {
		ws.BoardStatus = status
		return true
	})
}

func (o *recordingOps) ScheduleCapReached() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.capFull
}

func (o *recordingOps) Changed(protocol.BoardChanged) {}

func newTestDispatcher(t *testing.T) (*Dispatcher, *recordingOps, protocol.Board) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ops := &recordingOps{agents: map[string]protocol.AgentSnapshot{}, replies: map[string]string{}, st: st}
	d := New(st, ops)
	boards, err := d.ListBoards("proj-1")
	if err != nil || len(boards) != 1 || boards[0].Name != protocol.DefaultBoardName {
		t.Fatalf("default board: %+v %v", boards, err)
	}
	return d, ops, boards[0]
}

func statuses(t *testing.T, d *Dispatcher, boardID string) map[protocol.WorkspaceBoardStatus]int {
	t.Helper()
	_, cards, err := d.Cards(boardID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[protocol.WorkspaceBoardStatus]int{}
	for _, c := range cards {
		out[c.Status]++
	}
	return out
}

func TestDispatcherCardLifecycle(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	card, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: "Fix login", Prompt: "Fix the login redirect"})
	if err != nil || card.Status != protocol.BoardTodo {
		t.Fatalf("add card: %+v %v", card, err)
	}
	if _, err := d.MoveCard(protocol.BoardCardMoveRequest{CardID: card.ID, Status: protocol.BoardInProgress}); err == nil {
		t.Fatal("an unstarted card was moved into in progress")
	}

	started, err := d.StartCard(context.Background(), protocol.BoardCardStartRequest{CardID: card.ID})
	if err != nil || started.Status != protocol.BoardInProgress || started.WorkspaceID == "" || started.AgentID == "" || !started.Started() {
		t.Fatalf("start: %+v %v", started, err)
	}
	if _, err := d.StartCard(context.Background(), protocol.BoardCardStartRequest{CardID: card.ID}); err == nil {
		t.Fatal("a card started twice")
	}

	// A turn followed by queued input is not the end of the card's work.
	d.TurnSettled(agent.TurnSettled{Agent: protocol.AgentSnapshot{ID: started.AgentID}, Continues: true})
	if c, _ := d.Card(card.ID); c.Status != protocol.BoardInProgress {
		t.Fatalf("continuing turn moved the card: %+v", c)
	}
	// A failed turn keeps the card in progress with the error.
	d.TurnSettled(agent.TurnSettled{Agent: protocol.AgentSnapshot{ID: started.AgentID, LastError: "provider crashed"}, Failed: true})
	if c, _ := d.Card(card.ID); c.Status != protocol.BoardInProgress || c.Error != "provider crashed" {
		t.Fatalf("failed turn: %+v", c)
	}
	// A finished turn puts it in review with the agent's last words and clears the error.
	ops.replies[started.AgentID] = "Fixed the redirect and added a test."
	d.TurnSettled(agent.TurnSettled{Agent: protocol.AgentSnapshot{ID: started.AgentID}})
	review, _ := d.Card(card.ID)
	if review.Status != protocol.BoardInReview || review.LastMessage != "Fixed the redirect and added a test." || review.Error != "" {
		t.Fatalf("review: %+v", review)
	}

	// The agent waiting on a permission shows as needing the user.
	ops.agents[started.AgentID] = protocol.AgentSnapshot{ID: started.AgentID, PendingPermissions: []protocol.AgentPermissionRequest{{ID: "p1"}}}
	if c, _ := d.Card(card.ID); !c.NeedsYou {
		t.Fatal("pending permission not shown as needs you")
	}

	back, err := d.SendBack(protocol.BoardCardSendBackRequest{CardID: card.ID, Message: "Cover the logout path too"})
	if err != nil || back.Status != protocol.BoardInProgress {
		t.Fatalf("send back: %+v %v", back, err)
	}
	if len(ops.sent) != 1 || ops.sent[0] != started.AgentID+": Cover the logout path too" {
		t.Fatalf("sent: %v", ops.sent)
	}

	if _, err := d.UpsertBoard(protocol.Board{ID: b.ID, Name: b.Name, ArchiveOnAccept: true}); err != nil {
		t.Fatal(err)
	}
	done, err := d.Accept(protocol.BoardCardAcceptRequest{CardID: card.ID})
	if err != nil || done.Status != protocol.BoardDone || done.FinishedAt == nil {
		t.Fatalf("accept: %+v %v", done, err)
	}
	if len(ops.archived) != 1 || ops.archived[0] != started.WorkspaceID {
		t.Fatalf("archived on accept: %v", ops.archived)
	}
}

func TestDispatcherFailedStartReturnsCardToTodo(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	card, _ := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: "Broken provider"})
	ops.failStart = errors.New(`unknown provider "nope"`)
	if _, err := d.StartCard(context.Background(), protocol.BoardCardStartRequest{CardID: card.ID}); err == nil {
		t.Fatal("failed start reported success")
	}
	c, _ := d.Card(card.ID)
	if c.Status != protocol.BoardTodo || c.Error != `unknown provider "nope"` || c.Started() || c.WorkspaceID != "" || c.AgentID != "" {
		t.Fatalf("after failed start: %+v", c)
	}
	// Auto-run leaves a card whose start failed to the user.
	if _, ok := PickAutoRun([]protocol.BoardCard{c}, 5); ok {
		t.Fatal("auto-run would retry a failed card")
	}
}

func TestDispatcherAutoRunKeepsConcurrency(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	var ids []string
	for _, title := range []string{"One", "Two", "Three", "Four"} {
		c, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}

	// Auto-run off starts nothing.
	d.autoRun()
	if len(ops.started) != 0 {
		t.Fatalf("auto-run off started %v", ops.started)
	}
	// Edits cannot turn auto-run on; only SetAutoRun can.
	if saved, _ := d.UpsertBoard(protocol.Board{ID: b.ID, Name: b.Name, AutoRun: protocol.BoardAutoRun{Enabled: true}}); saved.AutoRun.Enabled {
		t.Fatal("board edit turned auto-run on")
	}
	if _, err := d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true, Concurrency: 21}); err == nil {
		t.Fatal("concurrency above 20 accepted")
	}

	// The schedule runner holding every run slot pauses auto-run.
	ops.capFull = true
	if _, err := d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true, Concurrency: 2}); err != nil {
		t.Fatal(err)
	}
	d.autoRun()
	if len(ops.started) != 0 {
		t.Fatalf("auto-run ignored the schedule cap: %v", ops.started)
	}

	ops.capFull = false
	d.autoRun()
	if got := statuses(t, d, b.ID); got[protocol.BoardInProgress] != 2 || got[protocol.BoardTodo] != 2 {
		t.Fatalf("auto-run with concurrency 2: %v", got)
	}
	if len(ops.started) != 2 || ops.started[0] != ids[0] || ops.started[1] != ids[1] {
		t.Fatalf("auto-run starts the top cards: %v", ops.started)
	}
	// The host gives git thirty minutes to check out a worktree.
	if len(ops.limits) != 2 || ops.limits[0] < 30*time.Minute {
		t.Fatalf("auto-run waits %v for a card's worktree", ops.limits)
	}
	d.autoRun()
	if len(ops.started) != 2 {
		t.Fatalf("auto-run went past its concurrency: %v", ops.started)
	}

	// A card waiting on the user still counts as in progress.
	first, _ := d.Card(ids[0])
	ops.agents[first.AgentID] = protocol.AgentSnapshot{ID: first.AgentID, PendingQuestions: []protocol.AgentQuestionRequest{{ID: "q1"}}}
	d.autoRun()
	if len(ops.started) != 2 {
		t.Fatalf("a card needing the user freed a slot: %v", ops.started)
	}

	// Finishing a card frees its slot only once it leaves in progress; accepting it lets the next card start.
	d.TurnSettled(agent.TurnSettled{Agent: protocol.AgentSnapshot{ID: first.AgentID}})
	d.autoRun()
	if len(ops.started) != 3 || ops.started[2] != ids[2] {
		t.Fatalf("a card in review freed its slot for the next: %v", ops.started)
	}
	second, _ := d.Card(ids[1])
	if _, err := d.Accept(protocol.BoardCardAcceptRequest{CardID: second.ID}); err != nil {
		t.Fatal(err)
	}
	d.autoRun()
	if got := statuses(t, d, b.ID); got[protocol.BoardInProgress] != 2 || got[protocol.BoardTodo] != 0 || len(ops.started) != 4 {
		t.Fatalf("after accept: %v started %v", got, ops.started)
	}
}

// A turn that settles as its card is accepted shows the card's column late; the workspace must keep the column the card has by then.
func TestLateMirrorKeepsTheCardsColumn(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	card, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: "Fix login", Prompt: "Fix the login redirect"})
	if err != nil {
		t.Fatal(err)
	}
	started, err := d.StartCard(context.Background(), protocol.BoardCardStartRequest{CardID: card.ID})
	if err != nil {
		t.Fatal(err)
	}
	d.TurnSettled(agent.TurnSettled{Agent: protocol.AgentSnapshot{ID: started.AgentID}})
	review, err := d.Card(card.ID)
	if err != nil || review.Status != protocol.BoardInReview {
		t.Fatalf("settled card: %+v %v", review, err)
	}
	if _, err := d.Accept(protocol.BoardCardAcceptRequest{CardID: card.ID}); err != nil {
		t.Fatal(err)
	}
	d.mirror(review)
	if ws, _, _ := ops.st.GetWorkspace(started.WorkspaceID); ws.BoardStatus != protocol.BoardDone {
		t.Fatalf("the workspace of an accepted card shows %q", ws.BoardStatus)
	}
}

// A worktree may take longer than a closing daemon waits for it. Its start ends then, so that git stops and takes back what it had checked out.
func TestCloseEndsAStartItNoLongerWaitsFor(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	d.closeTimeout = 50 * time.Millisecond
	ops.hang = make(chan struct{})
	card, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: "Large repository"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true, Concurrency: 1}); err != nil {
		t.Fatal(err)
	}
	d.Start()
	<-ops.hang
	d.Close()
	select {
	case <-d.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the start went on after Close")
	}
	if c, _ := d.Card(card.ID); c.Status != protocol.BoardTodo || c.Error == "" {
		t.Fatalf("the card after its start was ended: %+v", c)
	}
}
