//go:build !js

package boards

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/session"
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
	sessions  map[string]protocol.SessionSnapshot
	replies   map[string]string
	st        *store.Store
	project   fakeProject
	changes   []protocol.BoardChanged
	repo      fakeRepo
}

func (o *recordingOps) ProjectExists(string) bool { return true }

func (o *recordingOps) StartWorkspace(ctx context.Context, _ protocol.Board, c protocol.BoardCard) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if until, ok := ctx.Deadline(); ok {
		o.limits = append(o.limits, time.Until(until))
	}
	if o.failStart != nil {
		return o.failStart
	}
	o.started = append(o.started, c.ID)
	o.sessions[c.SessionID] = protocol.SessionSnapshot{ID: c.SessionID, WorkspaceID: c.WorkspaceID, Status: protocol.SessionStatusRunning}
	_, err := o.st.SaveWorkspace(protocol.Workspace{ID: c.WorkspaceID, Title: c.Title, BoardCardID: c.ID})
	return err
}

func (o *recordingOps) Session(id string) (protocol.SessionSnapshot, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	a, ok := o.sessions[id]
	return a, ok
}

func (o *recordingOps) SendMessage(sessionID, text string, _ []protocol.SessionAttachment) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sent = append(o.sent, sessionID+": "+text)
	return nil
}

func (o *recordingOps) LastReply(sessionID string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.replies[sessionID]
}

func (o *recordingOps) ArchiveWorkspace(id string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.archived = append(o.archived, id)
	return nil
}

func (o *recordingOps) IssuePrompt(_ context.Context, _ protocol.Board, issue protocol.ForgeIssue) string {
	return "Resolve: " + issue.Title + "\n\n" + issue.Body
}

func (o *recordingOps) MirrorWorkspaceStatus(workspaceID, _ string, status protocol.WorkspaceBoardStatus) {
	_, _, _ = o.st.UpdateWorkspace(workspaceID, func(ws *protocol.Workspace) bool {
		ws.BoardStatus = status
		return true
	})
}

func (o *recordingOps) DefaultProvider() string { return "claude" }

func (o *recordingOps) ProviderModes(string) []protocol.SessionMode {
	return []protocol.SessionMode{{ID: "default"}, {ID: "full-access"}}
}

func (o *recordingOps) ScheduleCapReached() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.capFull
}

func (o *recordingOps) Changed(ev protocol.BoardChanged) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.changes = append(o.changes, ev)
}

func newTestDispatcher(t *testing.T) (*Dispatcher, *recordingOps, protocol.Board) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ops := &recordingOps{sessions: map[string]protocol.SessionSnapshot{}, replies: map[string]string{}, st: st}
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
	if err != nil || started.Status != protocol.BoardInProgress || started.WorkspaceID == "" || started.SessionID == "" || !started.Started() {
		t.Fatalf("start: %+v %v", started, err)
	}
	if _, err := d.StartCard(context.Background(), protocol.BoardCardStartRequest{CardID: card.ID}); err == nil {
		t.Fatal("a card started twice")
	}

	// A turn followed by queued input is not the end of the card's work.
	d.TurnSettled(session.TurnSettled{Session: protocol.SessionSnapshot{ID: started.SessionID}, Continues: true})
	if c, _ := d.Card(card.ID); c.Status != protocol.BoardInProgress {
		t.Fatalf("continuing turn moved the card: %+v", c)
	}
	// A failed turn keeps the card in progress with the error.
	d.TurnSettled(session.TurnSettled{Session: protocol.SessionSnapshot{ID: started.SessionID, LastError: "provider crashed"}, Failed: true})
	if c, _ := d.Card(card.ID); c.Status != protocol.BoardInProgress || c.Error != "provider crashed" {
		t.Fatalf("failed turn: %+v", c)
	}
	// A finished turn puts it in review with the session's last words and clears the error.
	ops.replies[started.SessionID] = "Fixed the redirect and added a test."
	d.TurnSettled(session.TurnSettled{Session: protocol.SessionSnapshot{ID: started.SessionID}})
	review, _ := d.Card(card.ID)
	if review.Status != protocol.BoardInReview || review.LastMessage != "Fixed the redirect and added a test." || review.Error != "" {
		t.Fatalf("review: %+v", review)
	}

	// The session waiting on a permission shows as needing the user.
	ops.sessions[started.SessionID] = protocol.SessionSnapshot{ID: started.SessionID, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1"}}}
	if c, _ := d.Card(card.ID); !c.NeedsYou {
		t.Fatal("pending permission not shown as needs you")
	}

	back, err := d.SendBack(protocol.BoardCardSendBackRequest{CardID: card.ID, Message: "Cover the logout path too"})
	if err != nil || back.Status != protocol.BoardInProgress {
		t.Fatalf("send back: %+v %v", back, err)
	}
	if len(ops.sent) != 1 || ops.sent[0] != started.SessionID+": Cover the logout path too" {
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
	if c.Status != protocol.BoardTodo || c.Error != `unknown provider "nope"` || c.Started() || c.WorkspaceID != "" || c.SessionID != "" {
		t.Fatalf("after failed start: %+v", c)
	}
	// Auto-run leaves a card whose start failed to the user.
	if _, ok := PickAutoRun([]protocol.BoardCard{c}, 5); ok {
		t.Fatal("auto-run would retry a failed card")
	}
}

func TestDispatcherProviderChangeFitsTheCardsThatFollowTheBoard(t *testing.T) {
	d, _, b := newTestDispatcher(t)
	add := func(c protocol.BoardCard) protocol.BoardCard {
		t.Helper()
		c.BoardID = b.ID
		saved, err := d.UpsertCard(c)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	follows := add(protocol.BoardCard{Title: "Follows", Model: "opus", ModeID: "plan"})
	keeps := add(protocol.BoardCard{Title: "Keeps its mode", Model: "opus", ModeID: "full-access"})
	own := add(protocol.BoardCard{Title: "Own provider", Provider: "claude", Model: "opus", ModeID: "plan"})
	started := add(protocol.BoardCard{Title: "Started", Model: "opus"})
	if _, err := d.StartCard(t.Context(), protocol.BoardCardStartRequest{CardID: started.ID}); err != nil {
		t.Fatal(err)
	}
	expect := func(what string, want map[string][2]string) {
		t.Helper()
		for id, w := range want {
			c, err := d.Card(id)
			if err != nil {
				t.Fatal(err)
			}
			if c.Model != w[0] || c.ModeID != w[1] {
				t.Errorf("%s: %q has model %q and mode %q, want %v", what, c.Title, c.Model, c.ModeID, w)
			}
		}
	}

	// The board had no provider, so its cards ran on the default one already.
	if _, err := d.UpsertBoard(protocol.Board{ID: b.ID, Name: b.Name, Provider: "claude"}); err != nil {
		t.Fatal(err)
	}
	expect("on the same provider", map[string][2]string{follows.ID: {"opus", "plan"}, keeps.ID: {"opus", "full-access"}})
	if _, err := d.UpsertBoard(protocol.Board{ID: b.ID, Name: b.Name, Provider: "codex"}); err != nil {
		t.Fatal(err)
	}
	expect("on another provider", map[string][2]string{follows.ID: {"", ""}, keeps.ID: {"", "full-access"}, own.ID: {"opus", "plan"}, started.ID: {"opus", ""}})
}

func TestDispatcherAutoRunRestsInThePauseHours(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	now := time.Date(2026, 12, 1, 21, 0, 0, 0, time.Local)
	d.now = func() time.Time { return now.UTC() }
	var ids []string
	for _, title := range []string{"One", "Two", "Three"} {
		c, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	bad, hours := "at night", "22-6"
	if _, err := d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true, Pause: &bad}); err == nil {
		t.Fatal("pause hours that are none were saved")
	}
	saved, err := d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true, Concurrency: 1, Pause: &hours})
	if err != nil || saved.AutoRun.Pause != "22:00-06:00" || saved.AutoRun.PausedUntil != nil {
		t.Fatalf("pause hours: %+v, %v", saved.AutoRun, err)
	}
	// Neither an app that knows no pause hours nor an edit of the board loses them.
	if saved, _ = d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true, Concurrency: 1}); saved.AutoRun.Pause != "22:00-06:00" {
		t.Fatalf("pause hours after another change of auto-run: %+v", saved.AutoRun)
	}
	if saved, _ = d.UpsertBoard(protocol.Board{ID: b.ID, Name: "Night"}); saved.AutoRun.Pause != "22:00-06:00" {
		t.Fatalf("pause hours after an edit: %+v", saved.AutoRun)
	}

	d.autoRun()
	if len(ops.started) != 1 || ops.started[0] != ids[0] {
		t.Fatalf("before the pause hours: %v", ops.started)
	}
	now = now.Add(time.Hour)
	if _, err := d.Accept(protocol.BoardCardAcceptRequest{CardID: ids[0]}); err != nil {
		t.Fatal(err)
	}
	ops.changes = nil
	d.autoRun()
	d.autoRun()
	if len(ops.started) != 1 {
		t.Fatalf("auto-run started cards in the pause hours: %v", ops.started)
	}
	morning := time.Date(2026, 12, 2, 6, 0, 0, 0, time.Local)
	if len(ops.changes) != 1 || ops.changes[0].Board == nil || ops.changes[0].Board.AutoRun.PausedUntil == nil || !ops.changes[0].Board.AutoRun.PausedUntil.Equal(morning) {
		t.Fatalf("clients were told %+v as the pause hours began", ops.changes)
	}
	if got, _, _ := d.Cards(b.ID); got.AutoRun.PausedUntil == nil || !got.AutoRun.PausedUntil.Equal(morning) {
		t.Fatalf("the board says %+v", got.AutoRun)
	}
	// The user still starts what they want.
	if _, err := d.StartCard(t.Context(), protocol.BoardCardStartRequest{CardID: ids[2]}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Accept(protocol.BoardCardAcceptRequest{CardID: ids[2]}); err != nil {
		t.Fatal(err)
	}
	now = morning
	ops.changes = nil
	d.autoRun()
	if len(ops.started) != 3 || ops.started[2] != ids[1] {
		t.Fatalf("after the pause hours: %v", ops.started)
	}
	if len(ops.changes) == 0 || ops.changes[0].Board == nil || ops.changes[0].Board.AutoRun.PausedUntil != nil {
		t.Fatalf("clients were told %+v as the pause hours ended", ops.changes)
	}
	none := ""
	if saved, _ = d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true, Pause: &none}); saved.AutoRun.Pause != "" {
		t.Fatalf("pause hours after they were cleared: %+v", saved.AutoRun)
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
	ops.sessions[first.SessionID] = protocol.SessionSnapshot{ID: first.SessionID, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q1"}}}
	d.autoRun()
	if len(ops.started) != 2 {
		t.Fatalf("a card needing the user freed a slot: %v", ops.started)
	}

	// Finishing a card frees its slot only once it leaves in progress; accepting it lets the next card start.
	d.TurnSettled(session.TurnSettled{Session: protocol.SessionSnapshot{ID: first.SessionID}})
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
	d.TurnSettled(session.TurnSettled{Session: protocol.SessionSnapshot{ID: started.SessionID}})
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

func TestLeavingDoneClearsTheFinishTime(t *testing.T) {
	d, _, b := newTestDispatcher(t)
	c, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: "Ship"})
	if err != nil {
		t.Fatal(err)
	}
	move := func(to protocol.WorkspaceBoardStatus) protocol.BoardCard {
		t.Helper()
		moved, err := d.MoveCard(protocol.BoardCardMoveRequest{CardID: c.ID, Status: to})
		if err != nil {
			t.Fatal(err)
		}
		return moved
	}
	done := move(protocol.BoardDone)
	if again := move(protocol.BoardDone); done.FinishedAt == nil || again.FinishedAt == nil || !again.FinishedAt.Equal(*done.FinishedAt) {
		t.Fatalf("finish time in Done: %v, then %v", done.FinishedAt, again.FinishedAt)
	}
	if back := move(protocol.BoardTodo); back.FinishedAt != nil {
		t.Fatalf("a card in To do finished at %v", back.FinishedAt)
	}
}

func TestSortCardsParityAndStability(t *testing.T) {
	refSort := func(in []protocol.BoardCard) []protocol.BoardCard {
		out := slices.Clone(in)
		slices.SortStableFunc(out, func(a, b protocol.BoardCard) int {
			return cmp.Or(cmp.Compare(boardColumnRank(a.Status), boardColumnRank(b.Status)), cmp.Compare(a.Order, b.Order), a.CreatedAt.Compare(b.CreatedAt))
		})
		return out
	}

	base := time.Unix(1_800_000_000, 0).UTC()
	statuses := []protocol.WorkspaceBoardStatus{
		protocol.BoardDone,
		protocol.BoardInReview,
		protocol.BoardTodo,
		protocol.BoardInProgress,
		protocol.WorkspaceBoardStatus("unknown"),
	}

	// Build 150 cards (> sortCardsStackCap) covering ties in Order, ties in CreatedAt, NaN, and all columns.
	cards := make([]protocol.BoardCard, 150)
	for i := range cards {
		ord := float64((i * 17) % 13)
		if i == 11 || i == 77 {
			ord = math.NaN()
		}
		cards[i] = protocol.BoardCard{
			ID:        fmt.Sprintf("card-%03d", i),
			Status:    statuses[i%len(statuses)],
			Order:     ord,
			CreatedAt: base.Add(time.Duration((i*7)%9) * time.Second),
		}
	}

	want := refSort(cards)
	got := slices.Clone(cards)
	SortCards(got)
	for i := range want {
		if got[i].ID != want[i].ID {
			t.Fatalf("index %d: got %s, want %s", i, got[i].ID, want[i].ID)
		}
	}

	// Calling SortCards on an already-sorted slice must be a no-op and preserve exact order.
	already := slices.Clone(got)
	SortCards(already)
	for i := range want {
		if already[i].ID != want[i].ID {
			t.Fatalf("already-sorted index %d: got %s, want %s", i, already[i].ID, want[i].ID)
		}
	}

	// Edge cases: empty and 1 card.
	SortCards(nil)
	one := []protocol.BoardCard{{ID: "only"}}
	SortCards(one)
	if one[0].ID != "only" {
		t.Fatalf("single card mutated: %+v", one)
	}
}

// An issue is one card of its project, however often, from wherever and to whichever board it is added.
func TestDispatcherIssueCard(t *testing.T) {
	d, _, b := newTestDispatcher(t)
	ctx := context.Background()
	issue := protocol.ForgeIssue{Provider: "github", Number: 12, Title: "Checkout crashes", Body: "Open an empty cart.", URL: "https://github.com/acme/shop/issues/12"}
	card, err := d.AddIssueCard(ctx, protocol.BoardCard{BoardID: b.ID, Provider: "codex"}, issue)
	if err != nil {
		t.Fatal(err)
	}
	if card.Title != "Checkout crashes" || card.Prompt != "Resolve: Checkout crashes\n\nOpen an empty cart." || card.Status != protocol.BoardTodo || card.Provider != "codex" || card.Issue == nil || card.Issue.Ref() != "#12" || card.Issue.URL != issue.URL {
		t.Fatalf("card: %+v, issue %+v", card, card.Issue)
	}

	card.Title, card.Issue = "Checkout crashes on an empty cart", nil
	if card, err = d.UpsertCard(card); err != nil || card.Issue == nil {
		t.Fatalf("an edited card lost its issue: %+v %v", card, err)
	}
	if card, err = d.MoveCard(protocol.BoardCardMoveRequest{CardID: card.ID, Status: protocol.BoardDone}); err != nil {
		t.Fatal(err)
	}
	other, err := d.UpsertBoard(protocol.Board{ProjectID: "proj-1", Name: "Later"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			again, err := d.AddIssueCard(ctx, protocol.BoardCard{BoardID: other.ID}, issue)
			if err != nil || again.ID != card.ID || again.Status != protocol.BoardDone || again.Title != card.Title {
				t.Errorf("added again: %+v %v", again, err)
			}
		})
	}
	wg.Wait()
	if n := statuses(t, d, other.ID); len(n) != 0 {
		t.Fatalf("the other board got %v", n)
	}

	issue.URL = "https://github.com/acme/docs/issues/12"
	var ids [4]string
	for i := range ids {
		wg.Go(func() {
			c, err := d.AddIssueCard(ctx, protocol.BoardCard{BoardID: other.ID, Title: "Typo", Prompt: "Fix the typo"}, issue)
			if err != nil || c.Title != "Typo" || c.Prompt != "Fix the typo" {
				t.Errorf("issue of another repository: %+v %v", c, err)
			}
			ids[i] = c.ID
		})
	}
	wg.Wait()
	if n := statuses(t, d, other.ID); n[protocol.BoardTodo] != 1 || slices.ContainsFunc(ids[:], func(id string) bool { return id != ids[0] }) {
		t.Fatalf("four adds at once made %v, answers %v", n, ids)
	}

	issue.Number, issue.URL, issue.Body = 13, "https://github.com/acme/shop/issues/13", strings.Repeat("é", 2*protocol.MaxBoardCardPromptRunes)
	long, err := d.AddIssueCard(ctx, protocol.BoardCard{BoardID: b.ID}, issue)
	if err != nil || !strings.HasSuffix(long.Prompt, "[Shortened. Read the whole issue: "+issue.URL+"]") {
		t.Fatalf("a long issue: %d characters, %v", len([]rune(long.Prompt)), err)
	}

	if _, err := d.AddIssueCard(ctx, protocol.BoardCard{BoardID: b.ID}, protocol.ForgeIssue{Title: "Nameless"}); err == nil {
		t.Fatal("an issue without a number or a key was added")
	}
	if c, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: "Plain", Issue: card.Issue}); err != nil || c.Issue != nil {
		t.Fatalf("a plain card claims an issue: %+v %v", c, err)
	}
}
