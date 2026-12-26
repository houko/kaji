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

// fakeProject is a GitHub project that takes the changes a board makes to it.
type fakeProject struct {
	git.GitHubProject
	err error
	// sets and adds are what the board asked for.
	sets, adds []string
	// onRead runs while the project is read.
	onRead func()
}

func (o *recordingOps) ParseProject(_ context.Context, _ protocol.Board, ref string) (protocol.BoardProject, error) {
	if ref == "acme/8" {
		return protocol.BoardProject{Host: "github.com", Owner: "acme", Number: 8}, nil
	}
	return protocol.BoardProject{Host: "github.com", Owner: "acme", Number: 7}, nil
}

func (o *recordingOps) ReadProject(context.Context, protocol.Board, protocol.BoardProject) (git.GitHubProject, error) {
	if o.project.onRead != nil {
		o.project.onRead()
	}
	p := o.project.GitHubProject
	p.Items = slices.Clone(p.Items)
	return p, o.project.err
}

func (o *recordingOps) SetItemStatus(_ context.Context, _ protocol.Board, p git.GitHubProject, itemID, optionID string) error {
	i := slices.IndexFunc(p.Options, func(opt git.GitHubProjectOption) bool { return opt.ID == optionID })
	if i < 0 {
		return fmt.Errorf("no option %s", optionID)
	}
	o.project.sets = append(o.project.sets, itemID+"="+p.Options[i].Name)
	o.move(itemID, p.Options[i].Name, time.Now())
	return nil
}

func (o *recordingOps) AddItem(_ context.Context, _ protocol.Board, _ git.GitHubProject, c protocol.BoardCard) (string, error) {
	id := fmt.Sprintf("added-%d", len(o.project.adds)+1)
	o.project.adds = append(o.project.adds, c.Title)
	o.project.Items = append(o.project.Items, git.GitHubProjectItem{ID: id, Title: c.Title, Body: c.Prompt})
	return id, nil
}

// move sets the status of an item as somebody on GitHub does.
func (o *recordingOps) move(itemID, status string, at time.Time) {
	for i := range o.project.Items {
		if o.project.Items[i].ID == itemID {
			o.project.Items[i].Status, o.project.Items[i].StatusAt = status, at
		}
	}
}

func githubIssue(number int, title string) *protocol.ForgeIssue {
	return &protocol.ForgeIssue{Provider: "github", Number: number, Title: title, Body: "Because.", State: "open", URL: fmt.Sprintf("https://github.com/acme/rocket/issues/%d", number)}
}

// newProjectBoard is a board in step with a project of one item for every place an item can be in.
func newProjectBoard(t *testing.T) (*Dispatcher, *recordingOps, protocol.Board) {
	t.Helper()
	d, ops, b := newTestDispatcher(t)
	closed := githubIssue(6, "Closed")
	closed.State = "closed"
	ops.project.GitHubProject = git.GitHubProject{ID: "P", Title: "Roadmap", URL: "https://github.com/orgs/acme/projects/7", FieldID: "F", Complete: true,
		Options: []git.GitHubProjectOption{{ID: "o0", Name: "Backlog"}, {ID: "o1", Name: "Todo"}, {ID: "o2", Name: "In Progress"}, {ID: "o3", Name: "In review"}, {ID: "o4", Name: "Done"}},
		Items: []git.GitHubProjectItem{
			{ID: "todo", Status: "Todo", Title: "Leak", Issue: githubIssue(1, "Leak")},
			{ID: "draft", Status: "In Progress", Title: "Paint it", Body: "Red."},
			{ID: "outside", Status: "Todo", Title: "From a stranger", Issue: githubIssue(2, "From a stranger"), Outside: true},
			{ID: "backlog", Status: "Backlog", Title: "Someday", Issue: githubIssue(3, "Someday")},
			{ID: "none", Title: "No status", Issue: githubIssue(4, "No status")},
			{ID: "done", Status: "Done", Title: "Over", Issue: githubIssue(5, "Over")},
			{ID: "closed", Status: "Todo", Title: "Closed", Issue: closed},
		}}
	b, err := d.SetProject(context.Background(), protocol.BoardProjectSetRequest{BoardID: b.ID, Project: "acme/7"})
	if err != nil {
		t.Fatal(err)
	}
	return d, ops, b
}

func syncNow(t *testing.T, d *Dispatcher, boardID string) {
	t.Helper()
	if _, err := d.SyncProject(context.Background(), boardID); err != nil {
		t.Fatal(err)
	}
}

func cardOfItem(t *testing.T, d *Dispatcher, boardID, itemID string) protocol.BoardCard {
	t.Helper()
	_, cards, err := d.Cards(boardID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cards {
		if c.Item != nil && c.Item.ID == itemID {
			return c
		}
	}
	t.Fatalf("no card for the item %s", itemID)
	return protocol.BoardCard{}
}

func TestPlannedItemsBecomeCards(t *testing.T) {
	d, ops, b := newProjectBoard(t)
	if b.Project == nil || b.Project.Title != "Roadmap" || b.Project.Ref() != "acme/7" || b.Project.Error != "" {
		t.Fatalf("the board follows %+v", b.Project)
	}
	_, cards, err := d.Cards(b.ID)
	if err != nil || len(cards) != 3 {
		t.Fatalf("%d cards, want the three items that are planned: %+v %v", len(cards), cards, err)
	}
	leak, draft, stranger := cardOfItem(t, d, b.ID, "todo"), cardOfItem(t, d, b.ID, "draft"), cardOfItem(t, d, b.ID, "outside")
	if leak.Status != protocol.BoardTodo || leak.Issue == nil || leak.Issue.Number != 1 || leak.Prompt != "Resolve: Leak\n\nBecause." || leak.ByHand {
		t.Errorf("card of an issue: %+v", leak)
	}
	if draft.Status != protocol.BoardInProgress || draft.Issue != nil || draft.Prompt != "Red." || draft.Started() {
		t.Errorf("card of a draft: %+v", draft)
	}
	if !stranger.ByHand {
		t.Error("auto-run may start what somebody outside the repository wrote")
	}
	if next, ok := PickAutoRun(cards, 1); !ok || next.ID != leak.ID {
		t.Errorf("auto-run starts %+v, want the leak: the draft has no session that takes its place", next)
	}
	if next, ok := PickAutoRun([]protocol.BoardCard{stranger}, 1); ok {
		t.Errorf("auto-run starts %q", next.Title)
	}
	syncNow(t, d, b.ID)
	if _, again, _ := d.Cards(b.ID); len(again) != 3 || len(ops.project.sets) != 0 {
		t.Errorf("a second sync made %d cards and set %v", len(again), ops.project.sets)
	}
}

func TestTheLaterMoveCounts(t *testing.T) {
	d, ops, b := newProjectBoard(t)
	ctx := context.Background()
	leak := cardOfItem(t, d, b.ID, "todo")
	if _, err := d.StartCard(ctx, protocol.BoardCardStartRequest{CardID: leak.ID}); err != nil {
		t.Fatal(err)
	}
	syncNow(t, d, b.ID)
	if !slices.Equal(ops.project.sets, []string{"todo=In Progress"}) {
		t.Fatalf("a started card set %v", ops.project.sets)
	}
	ops.move("todo", "in-review", time.Now())
	syncNow(t, d, b.ID)
	if c := cardOfItem(t, d, b.ID, "todo"); c.Status != protocol.BoardInReview {
		t.Errorf("the item went to review, its card is in %s", c.Status)
	}
	// Both moved: here before there, and then the other way round.
	move := func(status protocol.WorkspaceBoardStatus) {
		t.Helper()
		if _, err := d.MoveCard(protocol.BoardCardMoveRequest{CardID: leak.ID, Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	move(protocol.BoardInProgress)
	ops.move("todo", "Done", time.Now().Add(time.Minute))
	syncNow(t, d, b.ID)
	if c := cardOfItem(t, d, b.ID, "todo"); c.Status != protocol.BoardDone || c.FinishedAt == nil {
		t.Errorf("the item was done last, its card is in %s", c.Status)
	}
	ops.move("todo", "Todo", time.Now().Add(-time.Hour))
	move(protocol.BoardInReview)
	syncNow(t, d, b.ID)
	if c := cardOfItem(t, d, b.ID, "todo"); c.Status != protocol.BoardInReview || ops.project.sets[len(ops.project.sets)-1] != "todo=In review" {
		t.Errorf("the card moved last, it is in %s and the project was told %v", c.Status, ops.project.sets)
	}
}

func TestCardThatMovesDuringASyncKeepsItsPlace(t *testing.T) {
	d, ops, b := newProjectBoard(t)
	draft := cardOfItem(t, d, b.ID, "draft")
	ops.move("draft", "Todo", time.Now().Add(-time.Minute))
	ops.project.onRead = func() {
		ops.project.onRead = nil
		if _, err := d.MoveCard(protocol.BoardCardMoveRequest{CardID: draft.ID, Status: protocol.BoardDone}); err != nil {
			t.Error(err)
		}
	}
	syncNow(t, d, b.ID)
	syncNow(t, d, b.ID)
	if c := cardOfItem(t, d, b.ID, "draft"); c.Status != protocol.BoardDone || !slices.Equal(ops.project.sets, []string{"draft=Done"}) {
		t.Errorf("the card is in %s and the project was told %v", c.Status, ops.project.sets)
	}
}

func TestItemsOutsideTheColumnsWait(t *testing.T) {
	d, ops, b := newProjectBoard(t)
	ops.move("todo", "Backlog", time.Now())
	syncNow(t, d, b.ID)
	c := cardOfItem(t, d, b.ID, "todo")
	if c.Status != protocol.BoardTodo || !c.ByHand {
		t.Fatalf("the card of an item in the backlog: %+v", c)
	}
	ops.move("todo", "Todo", time.Now())
	ops.move("backlog", "Todo", time.Now())
	syncNow(t, d, b.ID)
	if cardOfItem(t, d, b.ID, "todo").ByHand || cardOfItem(t, d, b.ID, "backlog").Status != protocol.BoardTodo {
		t.Error("an item that is planned again is not started, or has no card")
	}
	// Archived there: the card stays, on its own.
	ops.project.Items = slices.DeleteFunc(ops.project.Items, func(i git.GitHubProjectItem) bool { return i.ID == "todo" })
	ops.project.Complete = false
	syncNow(t, d, b.ID)
	if cardOfItem(t, d, b.ID, "todo").ByHand {
		t.Error("an item beyond the ones that were read counts as gone")
	}
	ops.project.Complete = true
	syncNow(t, d, b.ID)
	if got, err := d.Card(c.ID); err != nil || got.Item != nil || !got.ByHand {
		t.Errorf("the card of an item that is gone: %+v %v", got, err)
	}
}

func TestDeletedCardsStayDeleted(t *testing.T) {
	d, _, b := newProjectBoard(t)
	if err := d.DeleteCard(cardOfItem(t, d, b.ID, "todo").ID); err != nil {
		t.Fatal(err)
	}
	syncNow(t, d, b.ID)
	// Settings are saved without the project, which they do not change.
	b.Project = nil
	if _, err := d.UpsertBoard(b); err != nil {
		t.Fatal(err)
	}
	// The same project under another name for a column keeps what was deleted.
	if _, err := d.SetProject(context.Background(), protocol.BoardProjectSetRequest{BoardID: b.ID, Project: "acme/7", Statuses: map[protocol.WorkspaceBoardStatus]string{protocol.BoardDone: "Done"}}); err != nil {
		t.Fatal(err)
	}
	if _, cards, _ := d.Cards(b.ID); len(cards) != 2 {
		t.Errorf("%d cards, want 2: %+v", len(cards), cards)
	}
}

func TestCardsAndItemsOfOneIssueMeet(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	ops.project.GitHubProject = git.GitHubProject{Title: "Roadmap", Complete: true, Options: []git.GitHubProjectOption{{ID: "o1", Name: "To do"}, {ID: "o2", Name: "Doing"}, {ID: "o4", Name: "Done"}},
		Items: []git.GitHubProjectItem{
			{ID: "idle", Status: "Done", Title: "Leak", Issue: githubIssue(1, "Leak"), Outside: true},
			{ID: "busy", Status: "To do", Title: "Fuel", Issue: githubIssue(2, "Fuel")},
			{ID: "chosen", Status: "To do", Title: "Chosen", Issue: githubIssue(3, "Chosen"), Outside: true},
		}}
	var ids []string
	for i, title := range []string{"Leak", "Fuel", "Chosen"} {
		ref := protocol.BoardCardIssueOf(*githubIssue(i+1, title))
		c, err := d.saveCard(protocol.BoardCard{BoardID: b.ID, Title: title, Issue: &ref}, b.ProjectID)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	if _, err := d.StartCard(context.Background(), protocol.BoardCardStartRequest{CardID: ids[1]}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SetProject(context.Background(), protocol.BoardProjectSetRequest{BoardID: b.ID, Project: "7"}); err != nil {
		t.Fatal(err)
	}
	idle, busy, chosen := cardOfItem(t, d, b.ID, "idle"), cardOfItem(t, d, b.ID, "busy"), cardOfItem(t, d, b.ID, "chosen")
	if idle.ID != ids[0] || idle.Status != protocol.BoardDone {
		t.Errorf("a card nobody works on did not go where its item is: %+v", idle)
	}
	if busy.ID != ids[1] || busy.Status != protocol.BoardInProgress || !slices.Equal(ops.project.sets, []string{"busy=Doing"}) {
		t.Errorf("a card with a session went to %s, and the project was told %v", busy.Status, ops.project.sets)
	}
	if chosen.ByHand {
		t.Error("the card that the user made of an outsider's issue is no longer the user's choice")
	}
	if _, cards, _ := d.Cards(b.ID); len(cards) != 3 {
		t.Errorf("%d cards for 3 issues", len(cards))
	}
	// A project without a column for the review has those cards in progress, where they stay.
	if _, err := d.MoveCard(protocol.BoardCardMoveRequest{CardID: ids[1], Status: protocol.BoardInReview}); err != nil {
		t.Fatal(err)
	}
	syncNow(t, d, b.ID)
	syncNow(t, d, b.ID)
	if c := cardOfItem(t, d, b.ID, "busy"); c.Status != protocol.BoardInReview || len(ops.project.sets) != 1 {
		t.Errorf("the card in review went to %s, and the project was told %v", c.Status, ops.project.sets)
	}
}

func TestAddACardToTheProject(t *testing.T) {
	d, ops, b := newProjectBoard(t)
	c, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: "Refuel"})
	if err != nil {
		t.Fatal(err)
	}
	syncNow(t, d, b.ID)
	if len(ops.project.adds) != 0 {
		t.Fatalf("a sync put %v into the project", ops.project.adds)
	}
	if c, err = d.AddToProject(context.Background(), c.ID); err != nil || c.Item == nil || c.Item.Status != "Todo" || !slices.Equal(ops.project.sets, []string{"added-1=Todo"}) {
		t.Fatalf("added card: %+v %v, sets %v", c.Item, err, ops.project.sets)
	}
	if _, err := d.AddToProject(context.Background(), c.ID); err == nil {
		t.Error("a card was added twice")
	}
	syncNow(t, d, b.ID)
	if _, cards, _ := d.Cards(b.ID); len(cards) != 4 || len(ops.project.adds) != 1 {
		t.Errorf("%d cards and %v after the next sync", len(cards), ops.project.adds)
	}
}

func TestProjectErrorsShowOnTheBoard(t *testing.T) {
	d, ops, b := newProjectBoard(t)
	ops.project.err = errors.New("gh is signed out")
	if _, err := d.SyncProject(context.Background(), b.ID); err == nil {
		t.Error("a sync that failed reports nothing")
	}
	stored := func() protocol.Board {
		t.Helper()
		cur, _, err := d.Cards(b.ID)
		if err != nil || cur.Project == nil {
			t.Fatalf("board: %+v %v", cur, err)
		}
		return cur
	}
	if got := stored().Project.Error; got != "gh is signed out" {
		t.Errorf("the board says %q", got)
	}
	// A project that cannot be read is not followed, and the one before stays.
	if _, err := d.SetProject(context.Background(), protocol.BoardProjectSetRequest{BoardID: b.ID, Project: "acme/8"}); err == nil || stored().Project.Number != 7 {
		t.Errorf("the board follows %+v, %v", stored().Project, err)
	}
	ops.project.err = nil
	syncNow(t, d, b.ID)
	if got := stored().Project.Error; got != "" {
		t.Errorf("the board still says %q", got)
	}
	for want, statuses := range map[string]map[protocol.WorkspaceBoardStatus]string{
		`no status "Later"`:    {protocol.BoardTodo: "Later"},
		"unknown board column": {"later": "Todo"},
	} {
		if _, err := d.SetProject(context.Background(), protocol.BoardProjectSetRequest{BoardID: b.ID, Project: "acme/7", Statuses: statuses}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("statuses %v: %v, want %s", statuses, err, want)
		}
	}
	// Without a project the cards stay, as cards of their own.
	got, err := d.SetProject(context.Background(), protocol.BoardProjectSetRequest{BoardID: b.ID})
	if err != nil || got.Project != nil {
		t.Fatalf("ending it: %+v %v", got, err)
	}
	_, cards, _ := d.Cards(b.ID)
	if len(cards) != 3 || slices.ContainsFunc(cards, func(c protocol.BoardCard) bool { return c.Item != nil }) {
		t.Errorf("the cards after that: %+v", cards)
	}
	if _, err := d.SyncProject(context.Background(), b.ID); err == nil {
		t.Error("a board without a project was synced")
	}
}
