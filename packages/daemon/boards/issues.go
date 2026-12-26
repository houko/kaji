//go:build !js

package boards

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxIssueTitle is how long a title may be on GitHub, in characters, with some room.
const maxIssueTitle = 250

// issueMark is written, unseen, into an issue that is opened from a card, so that the issue can be found when the answer to the request got lost.
func issueMark(cardID string) string { return "<!-- kaji:" + cardID + " -->" }

// SetIssues makes a board follow the issues of its project's repository, or ends that.
func (d *Dispatcher) SetIssues(ctx context.Context, req protocol.BoardIssuesSetRequest) (protocol.Board, error) {
	b, err := d.board(req.BoardID)
	if err != nil {
		return protocol.Board{}, err
	}
	label := strings.TrimSpace(req.Label)
	if req.Follow {
		// What cannot be read is nothing to follow.
		if _, err := d.ops.ReadIssues(ctx, b, label, time.Time{}); err != nil {
			return protocol.Board{}, err
		}
	}
	d.issueMu.Lock()
	defer d.issueMu.Unlock()
	d.mu.Lock()
	b, cards, err := d.followIssues(req.BoardID, req.Follow, label, req.Write)
	d.mu.Unlock()
	if err != nil {
		return protocol.Board{}, err
	}
	d.changed(protocol.BoardChanged{BoardID: b.ID, Board: &b, Cards: cards})
	if b.Issues == nil {
		return d.timed(b), nil
	}
	b, err = d.syncIssues(ctx, b.ID)
	return d.timed(b), err
}

// followIssues saves whether and how a board follows issues. When it ends, what its cards know of their issues goes, as it gets old; it returns those cards. The caller holds d.mu.
func (d *Dispatcher) followIssues(boardID string, follow bool, label string, write bool) (protocol.Board, []protocol.BoardCard, error) {
	b, err := d.board(boardID)
	if err != nil {
		return b, nil, err
	}
	var changed []protocol.BoardCard
	switch {
	case follow:
		next := protocol.BoardIssues{}
		if b.Issues != nil {
			next = *b.Issues
		}
		next.Reread = next.Reread || b.Issues == nil || !strings.EqualFold(next.Label, label)
		next.Label, next.Write = label, write
		b.Issues = &next
	case b.Issues != nil:
		cards, err := d.store.ListBoardCards(boardID)
		if err != nil {
			return b, nil, err
		}
		for _, c := range cards {
			if c.Issue == nil || c.Issue.State == "" {
				continue
			}
			c.Issue = &protocol.BoardCardIssue{Provider: c.Issue.Provider, Identifier: c.Issue.Identifier, Number: c.Issue.Number, URL: c.Issue.URL}
			saved, err := d.store.SaveBoardCard(c)
			if err != nil {
				return b, changed, err
			}
			changed = append(changed, saved)
		}
		b.Issues = nil
	}
	b, err = d.store.SaveBoard(b)
	return b, changed, err
}

// SyncIssues brings a board and the issues it follows together now.
func (d *Dispatcher) SyncIssues(ctx context.Context, boardID string) (protocol.Board, error) {
	d.issueMu.Lock()
	defer d.issueMu.Unlock()
	b, err := d.syncIssues(ctx, boardID)
	return d.timed(b), err
}

// syncIssues is SyncIssues for a caller that holds d.issueMu. What went wrong is kept on the board as well, since most syncs have nobody waiting for them.
func (d *Dispatcher) syncIssues(ctx context.Context, boardID string) (protocol.Board, error) {
	b, err := d.board(boardID)
	if err != nil {
		return protocol.Board{}, err
	}
	if b.Issues == nil {
		return protocol.Board{}, errors.New("the board follows no issues")
	}
	read, syncErr := d.readIssues(ctx, b)
	if syncErr == nil {
		syncErr = d.takeIssues(ctx, b, read.Issues)
	}
	if syncErr == nil {
		syncErr = d.closeIssues(ctx, b)
	}
	if ctx.Err() != nil && syncErr != nil {
		return b, syncErr
	}
	d.mu.Lock()
	cur, err := d.board(boardID)
	if err != nil || cur.Issues == nil {
		d.mu.Unlock()
		return cur, errors.Join(err, syncErr)
	}
	next := *cur.Issues
	next.Error = ""
	if syncErr != nil {
		next.Error = syncErr.Error()
	} else if next.Label == b.Issues.Label {
		next.Since = read.Next
		if next.Reread {
			next.Reread, next.More = false, !read.Complete
		}
	}
	tell := next.Error != cur.Issues.Error || next.More != cur.Issues.More
	if tell || !next.Since.Equal(cur.Issues.Since) || next.Reread != cur.Issues.Reread {
		cur.Issues = &next
		cur, err = d.store.SaveBoard(cur)
	}
	d.mu.Unlock()
	if tell && err == nil {
		d.changed(protocol.BoardChanged{BoardID: cur.ID, Board: &cur})
	}
	return cur, errors.Join(err, syncErr)
}

// readIssues reads what changed since the last sync of b, and the open issues when the board has yet to take them. Complete says so of the latter.
func (d *Dispatcher) readIssues(ctx context.Context, b protocol.Board) (git.IssueFeed, error) {
	follow := *b.Issues
	out := git.IssueFeed{Complete: true}
	if !follow.Since.IsZero() {
		var err error
		if out, err = d.ops.ReadIssues(ctx, b, follow.Label, follow.Since); err != nil {
			return out, err
		}
	}
	if !follow.Reread && !follow.Since.IsZero() {
		return out, nil
	}
	open, err := d.ops.ReadIssues(ctx, b, follow.Label, time.Time{})
	if err != nil {
		return out, err
	}
	out.Complete = open.Complete
	out.Issues = append(out.Issues, open.Issues...)
	if follow.Since.IsZero() {
		// An hour covers a clock that differs from the forge's when there is no issue yet to tell its time.
		out.Next = open.Next
		if out.Next.IsZero() {
			out.Next = d.now().Add(-time.Hour)
		}
	}
	return out, nil
}

// takeIssues brings the cards of b to where their issues are, and makes cards of the open ones that have none, the oldest first. The caller holds d.issueMu.
func (d *Dispatcher) takeIssues(ctx context.Context, b protocol.Board, issues []git.FeedIssue) error {
	if len(issues) == 0 {
		return nil
	}
	boards, err := d.store.ListBoards(b.ProjectID)
	if err != nil {
		return err
	}
	known := map[string]protocol.BoardCard{}
	opening := map[string]protocol.BoardCard{}
	for _, one := range boards {
		cards, err := d.store.ListBoardCards(one.ID)
		if err != nil {
			return err
		}
		for _, c := range cards {
			switch {
			case c.Issue != nil && c.Issue.URL != "":
				known[normIssueURL(c.Issue.URL)] = c
			case c.Issue == nil && c.OpeningIssue && c.BoardID == b.ID:
				opening[c.ID] = c
			}
		}
	}
	slices.SortStableFunc(issues, func(x, y git.FeedIssue) int { return cmp.Compare(x.Number, y.Number) })
	var failed error
	for _, issue := range issues {
		if c, ok := openedFrom(opening, issue); ok {
			delete(opening, c.ID)
			err = d.linkIssue(c.ID, issue.ForgeIssue)
		} else if c, ok := known[normIssueURL(issue.URL)]; !ok {
			err = d.addFollowedCard(ctx, b, issue)
		} else if c.BoardID == b.ID {
			err = d.followIssue(c.ID, issue.ForgeIssue)
		} else {
			err = nil
		}
		// One issue that fails does not hold up the others.
		if failed == nil {
			failed = err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return failed
}

// openedFrom finds the card that issue was opened from, among those whose request to open one was not answered.
func openedFrom(opening map[string]protocol.BoardCard, issue git.FeedIssue) (protocol.BoardCard, bool) {
	for id, c := range opening {
		if strings.Contains(issue.Body, issueMark(id)) {
			return c, true
		}
	}
	return protocol.BoardCard{}, false
}

// addFollowedCard makes a card of an open issue that the board follows and has none for yet.
func (d *Dispatcher) addFollowedCard(ctx context.Context, b protocol.Board, issue git.FeedIssue) error {
	if issue.State == "closed" || !b.Issues.Follows(issue.ForgeIssue) {
		return nil
	}
	ref := protocol.BoardCardIssueOf(issue.ForgeIssue)
	ref.State = "open"
	c, err := protocol.NormalizeBoardCard(protocol.BoardCard{
		BoardID: b.ID, Title: cmp.Or(strings.TrimSpace(issue.Title), ref.Ref()), Issue: &ref,
		Prompt: shortIssuePrompt(d.ops.IssuePrompt(ctx, b, issue.ForgeIssue), issue.ForgeIssue),
		// Anybody can open an issue in a public repository, and its text becomes a prompt.
		ByHand: issue.Outside,
	})
	if err != nil {
		return err
	}
	d.mu.Lock()
	cur, err := d.board(b.ID)
	if err != nil || cur.Issues == nil || !cur.Issues.Follows(issue.ForgeIssue) {
		d.mu.Unlock()
		return err
	}
	if _, ok, err := d.issueCard(b.ProjectID, ref); err != nil || ok {
		d.mu.Unlock()
		return err
	}
	c.ID, c.Status = newCardID(), protocol.BoardTodo
	if c.Order, err = d.lastOrder(b.ID, protocol.BoardTodo, ""); err == nil {
		c, err = d.store.SaveBoardCard(c)
	}
	d.mu.Unlock()
	if err == nil {
		d.cardsChanged(c)
	}
	return err
}

// followIssue moves a card when its issue was closed or reopened since the last sync: to done, and back to where work on it goes on. The title and text of the card stay, as the user may have read or changed them.
func (d *Dispatcher) followIssue(cardID string, issue protocol.ForgeIssue) error {
	return d.changeIssueCard(cardID, func(c *protocol.BoardCard) bool {
		before := *c.Issue
		if issue.State == "closed" {
			c.Issue.State, c.Issue.Closing, c.Issue.ClosingSince = "closed", false, nil
			if c.Status != protocol.BoardDone {
				return d.place(c, protocol.BoardDone, nil) == nil
			}
			return *c.Issue != before
		}
		c.Issue.State = "open"
		if before.State == "closed" && c.Status == protocol.BoardDone {
			column := protocol.BoardTodo
			if c.Started() {
				// Its session goes on from the review, with Send back.
				column = protocol.BoardInReview
			}
			return d.place(c, column, nil) == nil
		}
		return *c.Issue != before
	})
}

// changeIssueCard is changeCard for a card that stands for an issue, which change may alter.
func (d *Dispatcher) changeIssueCard(cardID string, change func(*protocol.BoardCard) bool) error {
	d.mu.Lock()
	c, ok, err := d.store.GetBoardCard(cardID)
	if err != nil || !ok || c.Issue == nil {
		d.mu.Unlock()
		return err
	}
	issue := *c.Issue
	c.Issue = &issue
	if !change(&c) {
		d.mu.Unlock()
		return nil
	}
	saved, err := d.store.SaveBoardCard(c)
	d.mu.Unlock()
	if err == nil {
		d.mirror(saved)
		d.cardsChanged(saved)
	}
	return err
}

// noteDone remembers that the issue of a card that the user moves to done is to be closed, which the next sync does. The caller holds d.mu and saves c.
func (d *Dispatcher) noteDone(c *protocol.BoardCard) {
	b, err := d.board(c.BoardID)
	if err != nil || !b.ClosesIssue(*c) {
		return
	}
	issue := *c.Issue
	issue.Closing = true
	c.Issue = &issue
}

// closeIssues closes the issues of the cards that the user moved to done. An issue is only closed when it is seen open right before, and never by a second request that cannot tell whether the first one closed it and somebody opened it again. The caller holds d.issueMu.
func (d *Dispatcher) closeIssues(ctx context.Context, b protocol.Board) error {
	cards, err := d.store.ListBoardCards(b.ID)
	if err != nil {
		return err
	}
	var failed error
	for _, c := range cards {
		if c.Issue == nil || !c.Issue.Closing {
			continue
		}
		if err := d.closeIssue(ctx, b, c); err != nil && failed == nil {
			failed = err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return failed
}

func (d *Dispatcher) closeIssue(ctx context.Context, b protocol.Board, c protocol.BoardCard) error {
	drop := func(state, why string) error {
		return d.changeIssueCard(c.ID, func(c *protocol.BoardCard) bool {
			c.Issue.State, c.Issue.Closing, c.Issue.ClosingSince, c.Error = state, false, nil, why
			return true
		})
	}
	if cur, err := d.board(b.ID); err != nil || cur.Issues == nil || !cur.Issues.Write || c.Status != protocol.BoardDone {
		return errors.Join(err, drop(c.Issue.State, c.Error))
	}
	issue, err := d.ops.ReadIssue(ctx, b, c.Issue.Number)
	if err != nil {
		return err
	}
	switch {
	case !c.Issue.Same(protocol.BoardCardIssueOf(issue)):
		return drop("", fmt.Sprintf("%s is not an issue of the board's repository, so it was not closed", c.Issue.Ref()))
	case issue.State == "closed":
		return drop("closed", "")
	case c.Issue.ClosingSince != nil:
		return drop("open", fmt.Sprintf("%s is open. An earlier request to close it got no answer, so somebody may have opened it again; close it yourself if it is done", c.Issue.Ref()))
	}
	asked := false
	if err := d.changeIssueCard(c.ID, func(c *protocol.BoardCard) bool {
		// It may have moved on while the issue was read.
		if asked = c.Issue.Closing && c.Status == protocol.BoardDone; asked {
			now := d.now()
			c.Issue.ClosingSince = &now
		}
		return asked
	}); err != nil || !asked {
		return err
	}
	if err := d.ops.CloseIssue(ctx, b, c.Issue.Number); err != nil {
		if ctx.Err() != nil {
			// Nobody knows whether the request arrived.
			return err
		}
		// Only an issue that is still open now may get another request.
		now, readErr := d.ops.ReadIssue(ctx, b, c.Issue.Number)
		if readErr == nil && now.State == "closed" {
			return drop("closed", "")
		}
		return errors.Join(err, d.changeIssueCard(c.ID, func(c *protocol.BoardCard) bool {
			if readErr == nil {
				c.Issue.ClosingSince = nil
			}
			c.Error = fmt.Sprintf("%s was not closed: %v", c.Issue.Ref(), err)
			return true
		}))
	}
	return drop("closed", "")
}

// OpenIssue opens an issue with the title and prompt of a card, which then stands for it. A second call after one without an answer looks for the issue first.
func (d *Dispatcher) OpenIssue(ctx context.Context, cardID string) (protocol.BoardCard, error) {
	d.issueMu.Lock()
	defer d.issueMu.Unlock()
	c, err := d.card(cardID)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	b, err := d.board(c.BoardID)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	switch {
	case c.Issue != nil:
		return protocol.BoardCard{}, fmt.Errorf("the card stands for %s already", c.Issue.Ref())
	case b.Issues == nil || !b.Issues.Write:
		return protocol.BoardCard{}, errors.New("the board may not open issues; allow it in the board's settings or with kaji board issues on --write")
	}
	if c.OpeningIssue {
		list, err := d.ops.NewestIssues(ctx, b)
		if err != nil {
			return protocol.BoardCard{}, fmt.Errorf("an earlier attempt may have opened the issue, and looking for it failed: %w", err)
		}
		for _, issue := range list {
			if strings.Contains(issue.Body, issueMark(c.ID)) {
				if err := d.linkIssue(c.ID, issue.ForgeIssue); err != nil {
					return protocol.BoardCard{}, err
				}
				return d.Card(c.ID)
			}
		}
	} else if err := d.changeCard(c.ID, func(c *protocol.BoardCard) bool {
		c.OpeningIssue = true
		return true
	}); err != nil {
		return protocol.BoardCard{}, err
	}
	title := []rune(c.Title)
	if len(title) > maxIssueTitle {
		title = append(title[:maxIssueTitle-1], '…')
	}
	issue, err := d.ops.OpenIssue(ctx, b, string(title), strings.TrimSpace(c.Prompt+"\n\n"+issueMark(c.ID)), b.Issues.Label)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	if err := d.linkIssue(c.ID, issue); err != nil {
		return protocol.BoardCard{}, err
	}
	return d.Card(c.ID)
}

// linkIssue makes a card stand for the issue that was opened from it.
func (d *Dispatcher) linkIssue(cardID string, issue protocol.ForgeIssue) error {
	return d.changeCard(cardID, func(c *protocol.BoardCard) bool {
		if c.Issue != nil {
			return false
		}
		ref := protocol.BoardCardIssueOf(issue)
		ref.State = cmp.Or(issue.State, "open")
		c.Issue, c.OpeningIssue = &ref, false
		return true
	})
}

// skipIssue remembers the open issue of a deleted card, so that it does not come back.
func skipIssue(b *protocol.Board, c protocol.BoardCard) bool {
	if b.Issues == nil || c.Issue == nil || c.Issue.URL == "" || c.Issue.State == "closed" {
		return false
	}
	next := *b.Issues
	next.Skip = append(slices.Clone(next.Skip), c.Issue.URL)
	next.Skip = next.Skip[max(0, len(next.Skip)-maxSkippedItems):]
	b.Issues = &next
	return true
}

// syncAllIssues syncs the boards that follow issues, or with only those of them that have an issue to close.
func (d *Dispatcher) syncAllIssues(ctx context.Context, only map[string]bool) {
	list, err := d.store.ListBoards("")
	if err != nil {
		return
	}
	for _, b := range list {
		if ctx.Err() != nil {
			return
		}
		if b.Issues == nil || only != nil && !(only[b.ID] && d.hasClosing(b.ID)) {
			continue
		}
		one, cancel := context.WithTimeout(ctx, projectTimeout)
		// The board keeps the error.
		_, _ = d.SyncIssues(one, b.ID)
		cancel()
	}
}

func (d *Dispatcher) hasClosing(boardID string) bool {
	cards, err := d.store.ListBoardCards(boardID)
	return err == nil && slices.ContainsFunc(cards, func(c protocol.BoardCard) bool { return c.Issue != nil && c.Issue.Closing })
}
