//go:build !js

package boards

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// projectTick is how often boards are synced with their GitHub projects.
	projectTick = 3 * time.Minute
	// projectDelay gathers the moves of a moment into one sync.
	projectDelay = 3 * time.Second
	// projectTimeout is how long the sync of one board may take.
	projectTimeout = 2 * time.Minute
	// maxSkippedItems bounds how many deleted cards a board remembers.
	maxSkippedItems = 500
)

var projectColumns = []protocol.WorkspaceBoardStatus{protocol.BoardTodo, protocol.BoardInProgress, protocol.BoardInReview, protocol.BoardDone}

// usualStatuses are the names that the options of a project's Status field have in GitHub's templates, and close to them.
var usualStatuses = map[protocol.WorkspaceBoardStatus][]string{
	protocol.BoardTodo:       {"todo", "to do", "ready"},
	protocol.BoardInProgress: {"in progress", "doing"},
	protocol.BoardInReview:   {"in review", "review"},
	protocol.BoardDone:       {"done"},
}

// statusName is a name as names are compared: capitals, spaces, dashes and underscores aside.
func statusName(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ' ' || r == '-' || r == '_' }), " ")
}

// projectStatuses are the options of a project that a board's columns stand for.
type projectStatuses map[protocol.WorkspaceBoardStatus]git.GitHubProjectOption

// statusesOf finds the option of every column, by the name the board has for it or else by the usual ones. A project without one for the review has those cards in progress.
func statusesOf(options []git.GitHubProjectOption, named map[protocol.WorkspaceBoardStatus]string) (projectStatuses, error) {
	find := func(name string) (git.GitHubProjectOption, bool) {
		i := slices.IndexFunc(options, func(o git.GitHubProjectOption) bool { return statusName(o.Name) == statusName(name) })
		if i < 0 {
			return git.GitHubProjectOption{}, false
		}
		return options[i], true
	}
	var has []string
	for _, o := range options {
		has = append(has, o.Name)
	}
	out := projectStatuses{}
	for _, column := range projectColumns {
		if name := named[column]; name != "" {
			o, ok := find(name)
			if !ok {
				return nil, fmt.Errorf("the project has no status %q; it has %s", name, strings.Join(has, ", "))
			}
			out[column] = o
			continue
		}
		for _, name := range usualStatuses[column] {
			if o, ok := find(name); ok {
				out[column] = o
				break
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("none of the project's statuses is one of the board's columns; it has %s. Name them with kaji board project set --todo and its other flags", strings.Join(has, ", "))
	}
	if _, ok := out[protocol.BoardInReview]; !ok {
		if o, ok := out[protocol.BoardInProgress]; ok {
			out[protocol.BoardInReview] = o
		}
	}
	return out, nil
}

// column is the board's column for a status, empty when it has none.
func (s projectStatuses) column(status string) protocol.WorkspaceBoardStatus {
	for _, column := range projectColumns {
		if o, ok := s[column]; ok && status != "" && statusName(o.Name) == statusName(status) {
			return column
		}
	}
	return ""
}

// projectMove is what a sync does with a card and its item.
type projectMove int

const (
	moveNone projectMove = iota
	// moveCard moves the card to where the item is, moveItem the item to where the card is.
	moveCard
	moveItem
)

// whoMoved decides between a card and its item that are in different places. The one that is no longer where both agreed moved; when both are not, the later one counts. A card that has just been matched with an item agreed on nothing yet: it follows the item unless a session works on it.
func (s projectStatuses) whoMoved(c protocol.BoardCard, item git.GitHubProjectItem) projectMove {
	mine, known := s[c.Status]
	if known && statusName(mine.Name) == statusName(item.Status) {
		return moveNone
	}
	theirs := moveCard
	if s.column(item.Status) == "" {
		// The project has the item where the board has no column, so the card stays.
		theirs = moveNone
	}
	if c.Item.Column == "" {
		if known && c.Started() {
			return moveItem
		}
		return theirs
	}
	cardMoved, itemMoved := known && c.Status != c.Item.Column, statusName(item.Status) != statusName(c.Item.Status)
	switch {
	case cardMoved && (!itemMoved || c.UpdatedAt.After(item.StatusAt)):
		return moveItem
	case itemMoved:
		return theirs
	}
	return moveNone
}

// SetProject puts a board in step with a GitHub project and syncs it, or ends that when req names none.
func (d *Dispatcher) SetProject(ctx context.Context, req protocol.BoardProjectSetRequest) (protocol.Board, error) {
	b, err := d.board(req.BoardID)
	if err != nil {
		return protocol.Board{}, err
	}
	for column := range req.Statuses {
		if !slices.Contains(projectColumns, column) {
			return protocol.Board{}, fmt.Errorf("unknown board column %q", column)
		}
	}
	var link *protocol.BoardProject
	if strings.TrimSpace(req.Project) != "" {
		p, err := d.ops.ParseProject(ctx, b, req.Project)
		if err != nil {
			return protocol.Board{}, err
		}
		p.Statuses = maps.Clone(req.Statuses)
		if old := b.Project; old != nil && sameProject(*old, p) {
			p.Skip = old.Skip
		}
		// What cannot be read is no project to follow.
		read, err := d.ops.ReadProject(ctx, b, p)
		if err != nil {
			return protocol.Board{}, err
		}
		if _, err := statusesOf(read.Options, p.Statuses); err != nil {
			return protocol.Board{}, err
		}
		p.Title, p.URL = read.Title, read.URL
		link = &p
	}
	d.projectMu.Lock()
	defer d.projectMu.Unlock()
	d.mu.Lock()
	b, cards, err := d.linkProject(req.BoardID, link)
	d.mu.Unlock()
	if err != nil {
		return protocol.Board{}, err
	}
	d.ops.Changed(protocol.BoardChanged{BoardID: b.ID, Board: &b, Cards: cards})
	if link == nil {
		return b, nil
	}
	return d.syncProject(ctx, b.ID)
}

func sameProject(a, b protocol.BoardProject) bool {
	return strings.EqualFold(a.Host, b.Host) && strings.EqualFold(a.Owner, b.Owner) && a.Number == b.Number
}

// linkProject saves the project of a board. The cards of another one lose their items, which it returns. The caller holds d.mu.
func (d *Dispatcher) linkProject(boardID string, link *protocol.BoardProject) (protocol.Board, []protocol.BoardCard, error) {
	b, err := d.board(boardID)
	if err != nil {
		return b, nil, err
	}
	var changed []protocol.BoardCard
	if b.Project != nil && (link == nil || !sameProject(*b.Project, *link)) {
		cards, err := d.store.ListBoardCards(boardID)
		if err != nil {
			return b, nil, err
		}
		for _, c := range cards {
			if c.Item == nil {
				continue
			}
			c.Item = nil
			saved, err := d.store.SaveBoardCard(c)
			if err != nil {
				return b, changed, err
			}
			changed = append(changed, saved)
		}
	}
	b.Project = link
	b, err = d.store.SaveBoard(b)
	return b, changed, err
}

// SyncProject syncs a board with its GitHub project now.
func (d *Dispatcher) SyncProject(ctx context.Context, boardID string) (protocol.Board, error) {
	d.projectMu.Lock()
	defer d.projectMu.Unlock()
	return d.syncProject(ctx, boardID)
}

// syncProject is SyncProject for a caller that holds d.projectMu. What went wrong is kept on the board as well, since most syncs have nobody waiting for them.
func (d *Dispatcher) syncProject(ctx context.Context, boardID string) (protocol.Board, error) {
	b, err := d.board(boardID)
	if err != nil {
		return protocol.Board{}, err
	}
	if b.Project == nil {
		return protocol.Board{}, errors.New("the board is in step with no project")
	}
	read, syncErr := d.ops.ReadProject(ctx, b, *b.Project)
	if syncErr == nil {
		syncErr = d.applyProject(ctx, b, read)
	}
	if ctx.Err() != nil && syncErr != nil {
		// The daemon is closing, or nobody waited long enough; that says nothing about the project.
		return b, syncErr
	}
	d.mu.Lock()
	cur, err := d.board(boardID)
	if err != nil || cur.Project == nil || !sameProject(*cur.Project, *b.Project) {
		d.mu.Unlock()
		return cur, errors.Join(err, syncErr)
	}
	next := *cur.Project
	next.Error = ""
	if syncErr != nil {
		next.Error = syncErr.Error()
	} else {
		next.Title, next.URL = read.Title, read.URL
	}
	changed := next.Error != cur.Project.Error || next.Title != cur.Project.Title || next.URL != cur.Project.URL
	if changed {
		cur.Project = &next
		cur, err = d.store.SaveBoard(cur)
	}
	d.mu.Unlock()
	if changed && err == nil {
		d.ops.Changed(protocol.BoardChanged{BoardID: cur.ID, Board: &cur})
	}
	return cur, errors.Join(err, syncErr)
}

// applyProject brings the cards of b and the items of p together. The caller holds d.projectMu.
func (d *Dispatcher) applyProject(ctx context.Context, b protocol.Board, p git.GitHubProject) error {
	statuses, err := statusesOf(p.Options, b.Project.Statuses)
	if err != nil {
		return err
	}
	cards, err := d.store.ListBoardCards(b.ID)
	if err != nil {
		return err
	}
	byItem := map[string]protocol.BoardCard{}
	for _, c := range cards {
		if c.Item != nil {
			byItem[c.Item.ID] = c
		}
	}
	var failed error
	there := map[string]bool{}
	for _, item := range p.Items {
		there[item.ID] = true
		c, ok := byItem[item.ID]
		if !ok && item.Issue != nil {
			i := slices.IndexFunc(cards, func(c protocol.BoardCard) bool {
				return c.Item == nil && c.Issue != nil && c.Issue.Same(protocol.BoardCardIssueOf(*item.Issue))
			})
			if ok = i >= 0; ok {
				c = cards[i]
				c.Item = &protocol.BoardCardItem{ID: item.ID}
			}
		}
		if !ok {
			err = d.addItemCard(ctx, b, statuses, item)
		} else {
			err = d.reconcile(ctx, b, p, statuses, c, item)
		}
		// One item that fails does not hold up the others.
		if failed == nil {
			failed = err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if !p.Complete {
		return failed
	}
	for id, c := range byItem {
		if there[id] {
			continue
		}
		// The item is gone or archived. The card stays, and what the project no longer plans does not start by itself.
		if err := d.changeCard(c.ID, func(c *protocol.BoardCard) bool {
			if c.Item == nil || c.Item.ID != id {
				return false
			}
			c.Item, c.ByHand = nil, !c.Started()
			return true
		}); err != nil && failed == nil {
			failed = err
		}
	}
	return failed
}

// addItemCard makes a card of an item that is in one of the board's columns and not done. Issues that another board of the project has a card for get none.
func (d *Dispatcher) addItemCard(ctx context.Context, b protocol.Board, statuses projectStatuses, item git.GitHubProjectItem) error {
	column := statuses.column(item.Status)
	if column == "" || column == protocol.BoardDone || slices.Contains(b.Project.Skip, item.ID) || item.Issue != nil && item.Issue.State == "closed" {
		return nil
	}
	c := protocol.BoardCard{BoardID: b.ID, Title: item.Title, Prompt: item.Body, ByHand: item.Outside}
	if item.Issue != nil {
		ref := protocol.BoardCardIssueOf(*item.Issue)
		c.Issue, c.Prompt = &ref, d.ops.IssuePrompt(ctx, b, *item.Issue)
	}
	c.Prompt = shortCardPrompt(c.Prompt, b.Project.URL, item.Issue)
	c, err := protocol.NormalizeBoardCard(c)
	if err != nil {
		return err
	}
	d.mu.Lock()
	cur, err := d.board(b.ID)
	if err != nil || cur.Project == nil || slices.Contains(cur.Project.Skip, item.ID) {
		d.mu.Unlock()
		return err
	}
	if c.Issue != nil {
		if _, ok, err := d.issueCard(b.ProjectID, *c.Issue); err != nil || ok {
			d.mu.Unlock()
			return err
		}
	}
	c.ID, c.Status = newCardID(), column
	c.Item = &protocol.BoardCardItem{ID: item.ID, Status: item.Status, Column: column}
	if c.Order, err = d.lastOrder(b.ID, column, ""); err == nil {
		c, err = d.store.SaveBoardCard(c)
	}
	d.mu.Unlock()
	if err == nil {
		d.synced(c)
	}
	return err
}

// shortCardPrompt cuts the text of an item to what a card holds, and says where the rest is.
func shortCardPrompt(prompt, projectURL string, issue *protocol.ForgeIssue) string {
	if issue == nil {
		issue = &protocol.ForgeIssue{URL: projectURL}
	}
	return shortIssuePrompt(prompt, *issue)
}

// reconcile brings a card and its item to the same place. c was read before the sync, with the item it stands for.
func (d *Dispatcher) reconcile(ctx context.Context, b protocol.Board, p git.GitHubProject, statuses projectStatuses, c protocol.BoardCard, item git.GitHubProjectItem) error {
	column := statuses.column(item.Status)
	move := statuses.whoMoved(c, item)
	agreed := protocol.BoardCardItem{ID: item.ID, Status: item.Status, Column: c.Status}
	switch move {
	case moveItem:
		option := statuses[c.Status]
		if err := d.ops.SetItemStatus(ctx, b, p, item.ID, option.ID); err != nil {
			return err
		}
		agreed.Status = option.Name
		column = c.Status
	case moveCard:
		agreed.Column = column
	}
	// A card that the user made of an outsider's issue is one that the user chose.
	byHand := !c.Started() && (column == "" || item.Outside && c.ByHand)
	if move == moveNone && c.ByHand == byHand && *c.Item == agreed && !d.unmatched(c) {
		return nil
	}
	return d.changeCard(c.ID, func(cur *protocol.BoardCard) bool {
		if cur.Item != nil && cur.Item.ID != item.ID || move == moveCard && cur.Status != c.Status {
			// It moved while the project was read, so the next sync decides.
			return false
		}
		cur.Item, cur.ByHand = &agreed, byHand && !cur.Started()
		if move == moveCard {
			if err := d.place(cur, column, nil); err != nil {
				return false
			}
		}
		return true
	})
}

// unmatched reports whether the stored card has no item yet.
func (d *Dispatcher) unmatched(c protocol.BoardCard) bool {
	cur, err := d.card(c.ID)
	return err == nil && cur.Item == nil
}

// AddToProject adds a card to the project of its board, at the status of its column.
func (d *Dispatcher) AddToProject(ctx context.Context, cardID string) (protocol.BoardCard, error) {
	d.projectMu.Lock()
	defer d.projectMu.Unlock()
	c, err := d.card(cardID)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	b, err := d.board(c.BoardID)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	switch {
	case b.Project == nil:
		return protocol.BoardCard{}, errors.New("the board is in step with no project")
	case c.Item != nil:
		return protocol.BoardCard{}, errors.New("the card is in the project already")
	}
	p, err := d.ops.ReadProject(ctx, b, *b.Project)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	statuses, err := statusesOf(p.Options, b.Project.Statuses)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	id, err := d.ops.AddItem(ctx, b, p, c)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	item := protocol.BoardCardItem{ID: id}
	if option, ok := statuses[c.Status]; ok {
		if err := d.ops.SetItemStatus(ctx, b, p, id, option.ID); err != nil {
			return protocol.BoardCard{}, fmt.Errorf("the card is in the project, but without a status: %w", err)
		}
		item.Status, item.Column = option.Name, c.Status
	}
	if err := d.changeCard(cardID, func(cur *protocol.BoardCard) bool {
		cur.Item = &item
		return true
	}); err != nil {
		return protocol.BoardCard{}, err
	}
	return d.Card(cardID)
}

// changeCard saves what change makes of a card as it is now, unless change reports that there is nothing to save. A card that is gone needs no change.
func (d *Dispatcher) changeCard(cardID string, change func(*protocol.BoardCard) bool) error {
	d.mu.Lock()
	c, ok, err := d.store.GetBoardCard(cardID)
	if err != nil || !ok || !change(&c) {
		d.mu.Unlock()
		return err
	}
	saved, err := d.store.SaveBoardCard(c)
	d.mu.Unlock()
	if err == nil {
		d.synced(saved)
	}
	return err
}

// synced tells the clients and auto-run of a card that a sync changed. Unlike cardsChanged it asks for no other sync.
func (d *Dispatcher) synced(c protocol.BoardCard) {
	d.mirror(c)
	d.ops.Changed(protocol.BoardChanged{BoardID: c.BoardID, Cards: []protocol.BoardCard{d.withNeedsYou(c)}})
	d.Kick()
}

// skipItem remembers the item of a deleted card, so that it does not come back. The caller holds d.mu.
func (d *Dispatcher) skipItem(c protocol.BoardCard) (*protocol.Board, error) {
	if c.Item == nil {
		return nil, nil
	}
	b, err := d.board(c.BoardID)
	if err != nil || b.Project == nil {
		return nil, err
	}
	next := *b.Project
	next.Skip = append(slices.Clone(next.Skip), c.Item.ID)
	next.Skip = next.Skip[max(0, len(next.Skip)-maxSkippedItems):]
	b.Project = &next
	saved, err := d.store.SaveBoard(b)
	return &saved, err
}

// kickProject asks for a sync of a board after one of its cards changed.
func (d *Dispatcher) kickProject(boardID string) {
	select {
	case d.projectKick <- boardID:
	default:
		// The next regular sync finds the change.
	}
}

// projectLoop syncs the boards that are in step with a project: all of them now and then, and one soon after its cards changed.
func (d *Dispatcher) projectLoop() {
	defer close(d.projectsDone)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-d.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	tick := time.NewTicker(projectTick)
	defer tick.Stop()
	d.syncProjects(ctx, nil)
	changed := map[string]bool{}
	var soon <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-d.projectKick:
			changed[id] = true
			if soon == nil {
				soon = time.After(projectDelay)
			}
		case <-soon:
			d.syncProjects(ctx, changed)
			changed, soon = map[string]bool{}, nil
		case <-tick.C:
			d.syncProjects(ctx, nil)
		}
	}
}

// syncProjects syncs the boards in only that are in step with a project, or all of them when only is nil.
func (d *Dispatcher) syncProjects(ctx context.Context, only map[string]bool) {
	list, err := d.store.ListBoards("")
	if err != nil {
		return
	}
	for _, b := range list {
		if ctx.Err() != nil {
			return
		}
		if b.Project == nil || only != nil && !only[b.ID] {
			continue
		}
		one, cancel := context.WithTimeout(ctx, projectTimeout)
		// The board keeps the error.
		_, _ = d.SyncProject(one, b.ID)
		cancel()
	}
}
