//go:build !js

package boards

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeRepo is a repository whose issues a board follows, with a clock that moves on with every change.
type fakeRepo struct {
	issues []git.FeedIssue
	clock  time.Time
	// readErr fails every reading. sendErr fails opening and closing, before the change or, when lost is set, after it.
	readErr, sendErr error
	lost             bool
	opened, closed   int
	label            string
	// onClose runs as an issue is about to be closed.
	onClose func()
}

func (r *fakeRepo) tick() time.Time {
	if r.clock.IsZero() {
		r.clock = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	}
	r.clock = r.clock.Add(time.Minute)
	return r.clock
}

func (r *fakeRepo) add(title string, labels ...string) *git.FeedIssue {
	issue := githubIssue(len(r.issues)+1, title)
	issue.Labels, issue.UpdatedAt = labels, r.tick()
	r.issues = append(r.issues, git.FeedIssue{ForgeIssue: *issue})
	return &r.issues[len(r.issues)-1]
}

func (r *fakeRepo) set(number int, state string) {
	r.issues[number-1].State, r.issues[number-1].UpdatedAt = state, r.tick()
}

func (o *recordingOps) ReadIssues(_ context.Context, _ protocol.Board, label string, since time.Time) (git.IssueFeed, error) {
	if o.repo.readErr != nil {
		return git.IssueFeed{}, o.repo.readErr
	}
	out := git.IssueFeed{Next: since, Complete: true}
	for _, i := range o.repo.issues {
		if since.IsZero() && (i.State != "open" || label != "" && !slices.Contains(i.Labels, label)) || i.UpdatedAt.Before(since) {
			continue
		}
		out.Issues = append(out.Issues, i)
		if i.UpdatedAt.After(out.Next) {
			out.Next = i.UpdatedAt
		}
	}
	return out, nil
}

func (o *recordingOps) NewestIssues(context.Context, protocol.Board) ([]git.FeedIssue, error) {
	return slices.Clone(o.repo.issues), o.repo.readErr
}

func (o *recordingOps) ReadIssue(_ context.Context, _ protocol.Board, number int) (protocol.ForgeIssue, error) {
	if o.repo.readErr != nil {
		return protocol.ForgeIssue{}, o.repo.readErr
	}
	if number < 1 || number > len(o.repo.issues) {
		return protocol.ForgeIssue{}, fmt.Errorf("no issue #%d", number)
	}
	return o.repo.issues[number-1].ForgeIssue, nil
}

func (o *recordingOps) OpenIssue(_ context.Context, _ protocol.Board, title, body, label string) (protocol.ForgeIssue, error) {
	if o.repo.sendErr != nil && !o.repo.lost {
		return protocol.ForgeIssue{}, o.repo.sendErr
	}
	issue := o.repo.add(title, label)
	issue.Body = body
	o.repo.opened++
	return issue.ForgeIssue, o.repo.sendErr
}

func (o *recordingOps) CloseIssue(_ context.Context, _ protocol.Board, number int) error {
	if o.repo.onClose != nil {
		o.repo.onClose()
	}
	if o.repo.sendErr != nil && !o.repo.lost {
		return o.repo.sendErr
	}
	o.repo.set(number, "closed")
	o.repo.closed++
	return o.repo.sendErr
}

func followNow(t *testing.T, d *Dispatcher, req protocol.BoardIssuesSetRequest) protocol.Board {
	t.Helper()
	req.Follow = true
	b, err := d.SetIssues(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func syncIssuesNow(t *testing.T, d *Dispatcher, boardID string) {
	t.Helper()
	if _, err := d.SyncIssues(t.Context(), boardID); err != nil {
		t.Fatal(err)
	}
}

func cardOfIssue(t *testing.T, d *Dispatcher, boardID string, number int) protocol.BoardCard {
	t.Helper()
	var found []protocol.BoardCard
	_, cards, err := d.Cards(boardID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cards {
		if c.Issue != nil && c.Issue.Number == number {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		t.Fatalf("#%d has %d cards", number, len(found))
	}
	return found[0]
}

func cardCount(t *testing.T, d *Dispatcher, boardID string) int {
	t.Helper()
	_, cards, err := d.Cards(boardID)
	if err != nil {
		t.Fatal(err)
	}
	return len(cards)
}

func accept(t *testing.T, d *Dispatcher, cardID string) {
	t.Helper()
	if _, err := d.Accept(protocol.BoardCardAcceptRequest{CardID: cardID}); err != nil {
		t.Fatal(err)
	}
}

func TestOpenIssuesBecomeCardsOnce(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	ops.repo.add("Leak", "kaji")
	ops.repo.add("Someday")
	ops.repo.add("From a stranger", "Kaji").Outside = true
	ops.repo.add("Over", "kaji").State = "closed"
	b = followNow(t, d, protocol.BoardIssuesSetRequest{BoardID: b.ID, Label: "kaji"})
	if b.Issues == nil || b.Issues.Label != "kaji" || b.Issues.Write || b.Issues.Error != "" || b.Issues.Reread {
		t.Fatalf("the board follows %+v", b.Issues)
	}
	leak := cardOfIssue(t, d, b.ID, 1)
	if leak.Status != protocol.BoardTodo || leak.Title != "Leak" || leak.Prompt != "Resolve: Leak\n\nBecause." || leak.ByHand || leak.Issue.State != "open" {
		t.Fatalf("card of the issue: %+v", leak)
	}
	// The label came with another capital, which only a change brings in here, as the forge compares it.
	ops.repo.set(3, "open")
	ops.repo.add("New", "kaji")
	for range 3 {
		syncIssuesNow(t, d, b.ID)
	}
	if n := cardCount(t, d, b.ID); n != 3 {
		t.Fatalf("%d cards, want those of #1, #3 and #5", n)
	}
	if !cardOfIssue(t, d, b.ID, 3).ByHand {
		t.Fatal("auto-run may start what a stranger wrote")
	}
	cardOfIssue(t, d, b.ID, 5)

	// A label given later brings the issue in, and a deleted card stays deleted.
	ops.repo.issues[1].Labels = []string{"kaji"}
	ops.repo.set(2, "open")
	if err := d.DeleteCard(leak.ID); err != nil {
		t.Fatal(err)
	}
	ops.repo.set(1, "open")
	syncIssuesNow(t, d, b.ID)
	cardOfIssue(t, d, b.ID, 2)
	if n := cardCount(t, d, b.ID); n != 3 {
		t.Fatalf("%d cards after one was deleted and one came", n)
	}
	// Without the label every open issue belongs on the board, but the deleted one.
	ops.repo.add("Plain")
	ops.repo.issues[5].UpdatedAt = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	followNow(t, d, protocol.BoardIssuesSetRequest{BoardID: b.ID})
	cardOfIssue(t, d, b.ID, 6)
	if n := cardCount(t, d, b.ID); n != 4 {
		t.Fatalf("%d cards without a label", n)
	}
}

func TestCardsGoWhereTheirIssuesAre(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	ops.repo.add("Leak")
	ops.repo.add("Crack")
	b = followNow(t, d, protocol.BoardIssuesSetRequest{BoardID: b.ID})
	crack := cardOfIssue(t, d, b.ID, 2)
	if _, err := d.StartCard(t.Context(), protocol.BoardCardStartRequest{CardID: crack.ID}); err != nil {
		t.Fatal(err)
	}
	ops.repo.set(1, "closed")
	ops.repo.set(2, "closed")
	syncIssuesNow(t, d, b.ID)
	for n := 1; n <= 2; n++ {
		if c := cardOfIssue(t, d, b.ID, n); c.Status != protocol.BoardDone || c.FinishedAt == nil || c.Issue.State != "closed" {
			t.Fatalf("#%d was closed, its card is %+v", n, c)
		}
	}
	ops.repo.set(1, "open")
	ops.repo.set(2, "open")
	syncIssuesNow(t, d, b.ID)
	if c := cardOfIssue(t, d, b.ID, 1); c.Status != protocol.BoardTodo || c.Issue.State != "open" {
		t.Fatalf("#1 was reopened, its card is %+v", c)
	}
	if c := cardOfIssue(t, d, b.ID, 2); c.Status != protocol.BoardInReview {
		t.Fatalf("#2 was reopened, the card its session works on is in %s", c.Status)
	}
	// The board only reads: a card that is done says nothing in the repository.
	accept(t, d, cardOfIssue(t, d, b.ID, 1).ID)
	syncIssuesNow(t, d, b.ID)
	if ops.repo.closed != 0 || ops.repo.issues[0].State != "open" {
		t.Fatal("a board that only follows closed an issue")
	}
	// Turning Write on does not close what was done before.
	followNow(t, d, protocol.BoardIssuesSetRequest{BoardID: b.ID, Write: true})
	if ops.repo.closed != 0 {
		t.Fatal("an issue was closed for a card that was done before the board might")
	}
}

func TestDoneCardsCloseTheirIssues(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	ops.repo.add("Leak")
	ops.repo.add("Crack")
	b = followNow(t, d, protocol.BoardIssuesSetRequest{BoardID: b.ID, Write: true})
	leak, crack := cardOfIssue(t, d, b.ID, 1), cardOfIssue(t, d, b.ID, 2)
	if !b.ClosesIssue(leak) {
		t.Fatal("the card does not say that it closes its issue")
	}
	accept(t, d, leak.ID)
	if c := cardOfIssue(t, d, b.ID, 1); !c.Issue.Closing || ops.repo.closed != 0 {
		t.Fatalf("a card that has just been done: %+v", c.Issue)
	}
	// A card that comes back in time keeps its issue open.
	accept(t, d, crack.ID)
	if _, err := d.MoveCard(protocol.BoardCardMoveRequest{CardID: crack.ID, Status: protocol.BoardTodo}); err != nil {
		t.Fatal(err)
	}
	syncIssuesNow(t, d, b.ID)
	if c := cardOfIssue(t, d, b.ID, 1); ops.repo.closed != 1 || c.Issue.State != "closed" || c.Issue.Closing || c.Issue.ClosingSince != nil || c.Error != "" {
		t.Fatalf("%d issues closed, the card is %+v", ops.repo.closed, c)
	}
	if c := cardOfIssue(t, d, b.ID, 2); c.Issue.Closing || c.Issue.State != "open" {
		t.Fatalf("the card that came back: %+v", c.Issue)
	}

	// What somebody reopens stays open, and its card comes back.
	ops.repo.set(1, "open")
	syncIssuesNow(t, d, b.ID)
	syncIssuesNow(t, d, b.ID)
	if c := cardOfIssue(t, d, b.ID, 1); ops.repo.closed != 1 || c.Status != protocol.BoardTodo {
		t.Fatalf("after it was reopened: %d closed, card in %s", ops.repo.closed, c.Status)
	}
	// So it does when the user moves the card before the board has seen it.
	accept(t, d, leak.ID)
	syncIssuesNow(t, d, b.ID)
	ops.repo.set(1, "open")
	if _, err := d.MoveCard(protocol.BoardCardMoveRequest{CardID: leak.ID, Status: protocol.BoardInReview}); err != nil {
		t.Fatal(err)
	}
	accept(t, d, leak.ID)
	syncIssuesNow(t, d, b.ID)
	if ops.repo.closed != 2 || ops.repo.issues[0].State != "open" {
		t.Fatalf("%d closed, the reopened issue is %s", ops.repo.closed, ops.repo.issues[0].State)
	}
}

func TestClosingAnIssueThatFails(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	ops.repo.add("Leak")
	b = followNow(t, d, protocol.BoardIssuesSetRequest{BoardID: b.ID, Write: true})
	leak := cardOfIssue(t, d, b.ID, 1)
	accept(t, d, leak.ID)

	ops.repo.sendErr = errors.New("HTTP 403: you may not")
	if _, err := d.SyncIssues(t.Context(), b.ID); err == nil {
		t.Fatal("a refused request reported success")
	}
	if c := cardOfIssue(t, d, b.ID, 1); !strings.Contains(c.Error, "you may not") || !c.Issue.Closing || c.Issue.ClosingSince != nil {
		t.Fatalf("after a refusal: %+v %+v", c, c.Issue)
	}
	// The answer got lost, and the issue is closed all the same.
	ops.repo.lost = true
	syncIssuesNow(t, d, b.ID)
	if c := cardOfIssue(t, d, b.ID, 1); ops.repo.closed != 1 || c.Issue.State != "closed" || c.Error != "" {
		t.Fatalf("after a lost answer: %+v %+v", c, c.Issue)
	}

	// The daemon stops as the request is on its way, somebody opens the issue again, and the next daemon leaves it open.
	ops.repo.lost, ops.repo.sendErr = false, nil
	ops.repo.set(1, "open")
	syncIssuesNow(t, d, b.ID)
	accept(t, d, leak.ID)
	ctx, stop := context.WithCancel(t.Context())
	ops.repo.onClose, ops.repo.sendErr, ops.repo.lost = stop, context.Canceled, true
	if _, err := d.SyncIssues(ctx, b.ID); err == nil {
		t.Fatal("a sync that was cut off reported success")
	}
	if c := cardOfIssue(t, d, b.ID, 1); ops.repo.closed != 2 || c.Issue.ClosingSince == nil {
		t.Fatalf("%d closed, the card is %+v", ops.repo.closed, c.Issue)
	}
	ops.repo.onClose, ops.repo.sendErr, ops.repo.lost = nil, nil, false
	ops.repo.set(1, "open")
	d = New(ops.st, ops)
	for range 2 {
		syncIssuesNow(t, d, b.ID)
	}
	if c := cardOfIssue(t, d, b.ID, 1); ops.repo.closed != 2 || ops.repo.issues[0].State != "open" || c.Issue.Closing || !strings.Contains(c.Error, "#1 is open") {
		t.Fatalf("%d closed, the card is %+v %+v", ops.repo.closed, c, c.Issue)
	}
}

func TestAnIssueIsOpenedFromACardOnce(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	add := func(title string) protocol.BoardCard {
		t.Helper()
		c, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: title, Prompt: "Find it."})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	// The board follows a repository without issues, so its first sync takes the time from the daemon's clock.
	ops.repo.clock = time.Now()
	one := add("Leak")
	if _, err := d.OpenIssue(t.Context(), one.ID); err == nil || ops.repo.opened != 0 {
		t.Fatal("a board that follows no issues opened one")
	}
	followNow(t, d, protocol.BoardIssuesSetRequest{BoardID: b.ID, Label: "kaji"})
	if _, err := d.OpenIssue(t.Context(), one.ID); err == nil || ops.repo.opened != 0 {
		t.Fatal("a board that only follows opened an issue")
	}
	followNow(t, d, protocol.BoardIssuesSetRequest{BoardID: b.ID, Label: "kaji", Write: true})
	got, err := d.OpenIssue(t.Context(), one.ID)
	if err != nil || got.Issue == nil || got.Issue.Number != 1 || got.Issue.State != "open" || got.OpeningIssue {
		t.Fatalf("the card is %+v %+v, %v", got, got.Issue, err)
	}
	if i := ops.repo.issues[0]; i.Title != "Leak" || !strings.HasPrefix(i.Body, "Find it.") || !slices.Equal(i.Labels, []string{"kaji"}) {
		t.Fatalf("the issue is %+v", i)
	}
	if _, err := d.OpenIssue(t.Context(), one.ID); err == nil {
		t.Fatal("a second issue was opened for the card")
	}

	// The answer gets lost and the daemon starts again: asking once more finds the issue, and so does the next sync.
	for i, again := range []func(protocol.BoardCard){
		func(c protocol.BoardCard) {
			if _, err := d.OpenIssue(t.Context(), c.ID); err != nil {
				t.Fatal(err)
			}
		},
		func(protocol.BoardCard) { syncIssuesNow(t, d, b.ID) },
	} {
		ops.repo.sendErr, ops.repo.lost = errors.New("connection reset"), true
		c := add(fmt.Sprintf("Lost %d", i))
		if _, err := d.OpenIssue(t.Context(), c.ID); err == nil {
			t.Fatal("a lost answer reported success")
		}
		ops.repo.sendErr, ops.repo.lost = nil, false
		d = New(ops.st, ops)
		ops.repo.readErr = errors.New("offline")
		if _, err := d.OpenIssue(t.Context(), c.ID); err == nil {
			t.Fatal("an issue was opened without looking for the first one")
		}
		ops.repo.readErr = nil
		again(c)
		if c := cardOfIssue(t, d, b.ID, i+2); c.Title != fmt.Sprintf("Lost %d", i) || c.OpeningIssue {
			t.Fatalf("the card is %+v", c)
		}
	}
	syncIssuesNow(t, d, b.ID)
	if n := cardCount(t, d, b.ID); ops.repo.opened != 3 || n != 3 {
		t.Fatalf("%d issues opened, %d cards", ops.repo.opened, n)
	}
}

func TestABoardThatStopsFollowing(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	ops.repo.add("Leak")
	ops.repo.readErr = errors.New("no login")
	if _, err := d.SetIssues(t.Context(), protocol.BoardIssuesSetRequest{BoardID: b.ID, Follow: true}); err == nil {
		t.Fatal("a board follows issues it cannot read")
	}
	ops.repo.readErr = nil
	b = followNow(t, d, protocol.BoardIssuesSetRequest{BoardID: b.ID, Write: true})
	ops.repo.readErr = errors.New("no login")
	if _, err := d.SyncIssues(t.Context(), b.ID); err == nil {
		t.Fatal("a failed sync reported success")
	}
	if got, _, _ := d.Cards(b.ID); got.Issues == nil || got.Issues.Error != "no login" {
		t.Fatalf("the board says %+v", got.Issues)
	}
	ops.repo.readErr = nil
	syncIssuesNow(t, d, b.ID)
	// An edit of the board leaves the issues alone.
	if saved, _ := d.UpsertBoard(protocol.Board{ID: b.ID, Name: "Next"}); saved.Issues == nil || saved.Issues.Error != "" {
		t.Fatalf("after an edit: %+v", saved.Issues)
	}
	accept(t, d, cardOfIssue(t, d, b.ID, 1).ID)
	if b, err := d.SetIssues(t.Context(), protocol.BoardIssuesSetRequest{BoardID: b.ID}); err != nil || b.Issues != nil {
		t.Fatalf("%+v, %v", b.Issues, err)
	}
	if c := cardOfIssue(t, d, b.ID, 1); c.Issue.State != "" || c.Issue.Closing || ops.repo.closed != 0 {
		t.Fatalf("the card keeps %+v", c.Issue)
	}
}
