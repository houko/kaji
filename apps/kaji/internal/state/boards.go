package state

import (
	"cmp"
	"context"
	"encoding/base64"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BoardsState holds the Kanban boards that dispatch work (Alma's boards with session chats) as the daemon keeps them: each project's boards, each board's cards, and the board the Fleet screen shows.
type BoardsState struct {
	app *AppState
	// byProject maps project ID to its boards; byBoard maps board ID to its cards.
	byProject *core.Signal[map[string][]protocol.Board]
	byBoard   *core.Signal[map[string][]protocol.BoardCard]
	cardByID  *core.Memo[map[string]protocol.BoardCard]
	// ProjectID and BoardID pick the board the Fleet screen's Kanban view shows; empty follows the selected workspace's project and its first board.
	ProjectID *core.Signal[string]
	BoardID   *core.Signal[string]
	// Column is the one column a compact window shows.
	Column *core.Signal[protocol.WorkspaceBoardStatus]
}

func newBoardsState(cx *core.Scope, s *AppState) *BoardsState {
	b := &BoardsState{
		app:       s,
		byProject: core.NewSignalFunc(cx, map[string][]protocol.Board(nil), nil),
		byBoard:   core.NewSignalFunc(cx, map[string][]protocol.BoardCard(nil), nil),
		ProjectID: core.NewSignal(cx, ""),
		BoardID:   core.NewSignal(cx, ""),
		Column:    core.NewSignal(cx, protocol.BoardTodo),
	}
	b.cardByID = core.NewMemoFunc(cx, func() map[string]protocol.BoardCard {
		byBoard := b.byBoard.Get()
		if len(byBoard) == 0 {
			return nil
		}
		total := 0
		for _, cards := range byBoard {
			total += len(cards)
		}
		if total == 0 {
			return nil
		}
		out := make(map[string]protocol.BoardCard, total)
		for _, cards := range byBoard {
			for i := range cards {
				out[cards[i].ID] = cards[i]
			}
		}
		return out
	}, nil)
	return b
}

// CurrentProjectID is the project whose board the Fleet screen shows: the picked one, else the selected workspace's, else the first project (tracked).
func (b *BoardsState) CurrentProjectID() string {
	if id := b.ProjectID.Get(); id != "" {
		return id
	}
	if ws := b.app.SelectedWorkspace(); ws != nil && ws.ProjectID != "" {
		return ws.ProjectID
	}
	if projects := b.app.Projects.Get(); len(projects) > 0 {
		return projects[0].ID
	}
	return ""
}

// Boards returns a project's boards as last loaded (tracked).
func (b *BoardsState) Boards(projectID string) []protocol.Board {
	return b.byProject.Get()[projectID]
}

// Current returns the board the Fleet screen shows, if its project's boards are loaded (tracked).
func (b *BoardsState) Current() (protocol.Board, bool) {
	list := b.Boards(b.CurrentProjectID())
	if len(list) == 0 {
		return protocol.Board{}, false
	}
	if id := b.BoardID.Get(); id != "" {
		for _, bd := range list {
			if bd.ID == id {
				return bd, true
			}
		}
	}
	return list[0], true
}

func (b *BoardsState) currentUntracked() (bd protocol.Board, ok bool) {
	b.app.Scope.Untrack(func() { bd, ok = b.Current() })
	return bd, ok
}

// Cards returns a board's cards in column order (tracked).
func (b *BoardsState) Cards(boardID string) []protocol.BoardCard {
	return b.byBoard.Get()[boardID]
}

// ColumnCards returns the current board's cards in one column, by order (tracked).
func (b *BoardsState) ColumnCards(status protocol.WorkspaceBoardStatus) []protocol.BoardCard {
	bd, ok := b.Current()
	if !ok {
		return nil
	}
	var out []protocol.BoardCard
	for _, c := range b.Cards(bd.ID) {
		if c.Status == status {
			out = append(out, c)
		}
	}
	return out
}

// CardForWorkspace returns the loaded card a workspace was started for (tracked).
func (b *BoardsState) CardForWorkspace(ws protocol.Workspace) (protocol.BoardCard, bool) {
	if ws.BoardCardID == "" {
		return protocol.BoardCard{}, false
	}
	if b.cardByID != nil {
		c, ok := b.cardByID.Get()[ws.BoardCardID]
		return c, ok
	}
	for _, cards := range b.byBoard.Get() {
		for _, c := range cards {
			if c.ID == ws.BoardCardID {
				return c, true
			}
		}
	}
	return protocol.BoardCard{}, false
}

// TodoCardsForComposer lists the To do cards of the selected workspace's project, for the composer's Boards menu (tracked).
func (b *BoardsState) TodoCardsForComposer() []protocol.BoardCard {
	ws := b.app.SelectedWorkspace()
	if ws == nil || ws.ProjectID == "" {
		return nil
	}
	var out []protocol.BoardCard
	for _, bd := range b.Boards(ws.ProjectID) {
		for _, c := range b.Cards(bd.ID) {
			if c.Status == protocol.BoardTodo && !c.Started() {
				out = append(out, c)
			}
		}
	}
	return out
}

// Refresh loads the Fleet screen's project boards and the cards of each.
func (b *BoardsState) Refresh() {
	b.Load(core.Untracked(b.app.Scope, b.CurrentProjectID))
}

// Load fetches a project's boards, the daemon creating its default board on first use, and the cards of each.
func (b *BoardsState) Load(projectID string) {
	cl := b.app.Client()
	if cl == nil || projectID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		boards, err := cl.ListBoards(ctx, projectID)
		if err != nil {
			b.app.Scope.Post(func() { b.app.NotifyError(err.Error()) })
			return
		}
		cards := make(map[string][]protocol.BoardCard, len(boards))
		for _, bd := range boards {
			res, err := cl.ListBoardCards(ctx, bd.ID)
			if err != nil {
				b.app.Scope.Post(func() { b.app.NotifyError(err.Error()) })
				return
			}
			cards[bd.ID] = res.Cards
		}
		b.app.Scope.Post(func() {
			b.app.Scope.Batch(func() {
				b.setBoards(projectID, boards)
				for id, list := range cards {
					b.setCards(id, list)
				}
			})
		})
	}()
}

// apply shows a board.changed event: the board's new settings, its changed and deleted cards, or the board gone.
func (b *BoardsState) apply(ev protocol.BoardChanged) {
	if ev.BoardID == "" {
		return
	}
	if ev.Deleted {
		for projectID, list := range b.byProject.GetUntracked() {
			if i := slices.IndexFunc(list, func(bd protocol.Board) bool { return bd.ID == ev.BoardID }); i >= 0 {
				b.setBoards(projectID, slices.Delete(slices.Clone(list), i, i+1))
			}
		}
		b.setCards(ev.BoardID, nil)
		return
	}
	if ev.Board != nil {
		list := slices.Clone(b.byProject.GetUntracked()[ev.Board.ProjectID])
		if i := slices.IndexFunc(list, func(bd protocol.Board) bool { return bd.ID == ev.BoardID }); i >= 0 {
			list[i] = *ev.Board
		} else {
			list = append(list, *ev.Board)
		}
		b.setBoards(ev.Board.ProjectID, list)
	}
	if len(ev.Cards) == 0 && len(ev.DeletedCardIDs) == 0 {
		return
	}
	cards := slices.Clone(b.byBoard.GetUntracked()[ev.BoardID])
	if len(ev.DeletedCardIDs) > 4 {
		delSet := make(map[string]struct{}, len(ev.DeletedCardIDs))
		for _, id := range ev.DeletedCardIDs {
			delSet[id] = struct{}{}
		}
		cards = slices.DeleteFunc(cards, func(c protocol.BoardCard) bool { _, ok := delSet[c.ID]; return ok })
	} else if len(ev.DeletedCardIDs) > 0 {
		cards = slices.DeleteFunc(cards, func(c protocol.BoardCard) bool { return slices.Contains(ev.DeletedCardIDs, c.ID) })
	}
	if len(ev.Cards) > 4 && len(cards) > 8 {
		byID := make(map[string]int, len(cards))
		for i := range cards {
			byID[cards[i].ID] = i
		}
		for i := range ev.Cards {
			c := ev.Cards[i]
			if idx, ok := byID[c.ID]; ok {
				cards[idx] = c
			} else {
				byID[c.ID] = len(cards)
				cards = append(cards, c)
			}
		}
	} else {
		for i := range ev.Cards {
			c := ev.Cards[i]
			found := false
			for j := range cards {
				if cards[j].ID == c.ID {
					cards[j] = c
					found = true
					break
				}
			}
			if !found {
				cards = append(cards, c)
			}
		}
	}
	b.setCards(ev.BoardID, cards)
}

func (b *BoardsState) setBoards(projectID string, list []protocol.Board) {
	next := make(map[string][]protocol.Board, len(b.byProject.GetUntracked())+1)
	for id, l := range b.byProject.GetUntracked() {
		next[id] = l
	}
	next[projectID] = list
	b.byProject.Set(next)
}

// setCards keeps a board's cards sorted by column and order, as the daemon lists them.
func (b *BoardsState) setCards(boardID string, cards []protocol.BoardCard) {
	slices.SortStableFunc(cards, func(x, y protocol.BoardCard) int {
		return cmp.Or(cmp.Compare(boardColumnRank(x.Status), boardColumnRank(y.Status)), cmp.Compare(x.Order, y.Order), x.CreatedAt.Compare(y.CreatedAt))
	})
	next := make(map[string][]protocol.BoardCard, len(b.byBoard.GetUntracked())+1)
	for id, l := range b.byBoard.GetUntracked() {
		next[id] = l
	}
	next[boardID] = cards
	b.byBoard.Set(next)
}

func boardColumnRank(st protocol.WorkspaceBoardStatus) int {
	switch st {
	case protocol.BoardInProgress:
		return 1
	case protocol.BoardInReview:
		return 2
	case protocol.BoardDone:
		return 3
	}
	return 0
}

// do runs a board request in the background; the board.changed event it causes updates every client, so only errors are shown here.
func (b *BoardsState) do(timeout time.Duration, op func(ctx context.Context, cl *client.Client) error) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := op(ctx, cl); err != nil {
			b.app.Scope.Post(func() { b.app.NotifyError(err.Error()) })
		}
	}()
}

// AddCard adds a card to the bottom of the current board's To do column.
func (b *BoardsState) AddCard(card protocol.BoardCard) {
	bd, ok := b.currentUntracked()
	if !ok {
		return
	}
	card.BoardID = bd.ID
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.UpsertBoardCard(ctx, card)
		return err
	})
}

// TakesIssues reports whether the selected workspace belongs to a project whose boards can hold issues (tracked).
func (b *BoardsState) TakesIssues() bool {
	ws := b.app.SelectedWorkspace()
	return ws != nil && ws.ProjectID != "" && b.app.ServerInfo.Get().Features.IssueCards
}

// IssueCard returns the card that the selected workspace's project has for issue (tracked).
func (b *BoardsState) IssueCard(issue protocol.ForgeIssue) (protocol.BoardCard, bool) {
	ws := b.app.SelectedWorkspace()
	if ws == nil || ws.ProjectID == "" {
		return protocol.BoardCard{}, false
	}
	ref := protocol.BoardCardIssueOf(issue)
	for _, bd := range b.Boards(ws.ProjectID) {
		for _, c := range b.Cards(bd.ID) {
			if c.Issue != nil && c.Issue.Same(ref) {
				return c, true
			}
		}
	}
	return protocol.BoardCard{}, false
}

// AddIssue puts issue in To do of the selected workspace's project: on the board the Fleet screen shows when that is one of the project's, else on its first.
func (b *BoardsState) AddIssue(issue protocol.ForgeIssue) {
	var projectID string
	b.app.Scope.Untrack(func() {
		if b.TakesIssues() {
			projectID = b.app.SelectedWorkspace().ProjectID
		}
	})
	if projectID == "" {
		return
	}
	shown, _ := b.currentUntracked()
	b.do(20*time.Second, func(ctx context.Context, cl *client.Client) error {
		boardID := shown.ID
		if shown.ProjectID != projectID {
			list, err := cl.ListBoards(ctx, projectID)
			if err != nil {
				return err
			}
			boardID = list[0].ID
		}
		_, err := cl.AddIssueCard(ctx, protocol.BoardCard{BoardID: boardID}, issue)
		return err
	})
}

// Show opens the board that card is on.
func (b *BoardsState) Show(card protocol.BoardCard) {
	b.app.Scope.Batch(func() {
		for projectID, list := range b.byProject.GetUntracked() {
			if slices.ContainsFunc(list, func(bd protocol.Board) bool { return bd.ID == card.BoardID }) {
				b.ProjectID.Set(projectID)
			}
		}
		b.BoardID.Set(card.BoardID)
		b.Column.Set(card.Status)
		b.app.FleetViewMode.Set("kanban")
		b.app.ActiveNav.Set(NavFleet)
	})
}

// EditCard saves a card's title, prompt, attachments and session overrides.
func (b *BoardsState) EditCard(card protocol.BoardCard) {
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.UpsertBoardCard(ctx, card)
		return err
	})
}

// DeleteCard deletes a card; its workspace and session stay.
func (b *BoardsState) DeleteCard(cardID string) {
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error { return cl.DeleteBoardCard(ctx, cardID) })
}

// Start starts a To do card in its own worktree workspace and session.
func (b *BoardsState) Start(cardID string) {
	b.do(protocol.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.StartBoardCard(ctx, protocol.BoardCardStartRequest{CardID: cardID})
		return err
	})
}

// Move moves a card to a column, last in it; a To do card dropped on In progress starts instead.
func (b *BoardsState) Move(card protocol.BoardCard, status protocol.WorkspaceBoardStatus) {
	if card.Status == status {
		return
	}
	if status == protocol.BoardInProgress && !card.Started() {
		b.Start(card.ID)
		return
	}
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.MoveBoardCard(ctx, protocol.BoardCardMoveRequest{CardID: card.ID, Status: status})
		return err
	})
}

// SendBack sends a card's session a message and returns the card to in progress.
func (b *BoardsState) SendBack(cardID, message string) {
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.SendBackBoardCard(ctx, cardID, message)
		return err
	})
}

// Accept moves a card to done.
func (b *BoardsState) Accept(cardID string) {
	b.do(30*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.AcceptBoardCard(ctx, cardID)
		return err
	})
}

// SetAutoRun turns the current board's auto-run on or off at a concurrency. failed, when set, runs on the graph goroutine if the daemon refused it.
func (b *BoardsState) SetAutoRun(enabled bool, concurrency int, failed func()) {
	bd, ok := b.currentUntracked()
	if !ok {
		return
	}
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.SetBoardAutoRun(ctx, bd.ID, enabled, concurrency)
		if err != nil && failed != nil {
			b.app.Scope.Post(failed)
		}
		return err
	})
}

// HasPause reports whether the daemon knows hours in which a board starts nothing (tracked).
func (b *BoardsState) HasPause() bool { return b.app.ServerInfo.Get().Features.BoardPause }

// SetPause sets the hours in which the auto-run of a board starts nothing.
func (b *BoardsState) SetPause(boardID, hours string) {
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		res, err := cl.ListBoardCards(ctx, boardID)
		if err != nil {
			return err
		}
		_, err = cl.UpdateBoardAutoRun(ctx, protocol.BoardAutoRunSetRequest{BoardID: boardID, Enabled: res.Board.AutoRun.Enabled, Pause: &hours})
		return err
	})
}

// NewBoard adds a board named name to the shown project and shows it.
func (b *BoardsState) NewBoard(name string) {
	projectID := core.Untracked(b.app.Scope, b.CurrentProjectID)
	if projectID == "" {
		return
	}
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		saved, err := cl.UpsertBoard(ctx, protocol.Board{ProjectID: projectID, Name: name})
		if err == nil {
			b.app.Scope.Post(func() { b.BoardID.Set(saved.ID) })
		}
		return err
	})
}

// SaveBoard saves the current board's name and agent settings.
func (b *BoardsState) SaveBoard(bd protocol.Board) {
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.UpsertBoard(ctx, bd)
		return err
	})
}

// projectSyncTimeout is how long a sync with a GitHub project may take.
const projectSyncTimeout = 2 * time.Minute

// HasProjects reports whether the daemon keeps boards in step with GitHub projects (tracked).
func (b *BoardsState) HasProjects() bool { return b.app.ServerInfo.Get().Features.BoardProjects }

// ListProjects asks for the open GitHub projects of the owner of a board's repository. done runs on the graph goroutine.
func (b *BoardsState) ListProjects(boardID string, done func([]protocol.BoardProject, error)) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		list, err := cl.BoardProjects(ctx, boardID, "")
		b.app.Scope.Post(func() { done(list, err) })
	}()
}

// SetProject puts a board in step with the GitHub project that ref names, or ends that when it is empty.
func (b *BoardsState) SetProject(boardID, ref string) {
	b.do(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.SetBoardProject(ctx, protocol.BoardProjectSetRequest{BoardID: boardID, Project: ref})
		return err
	})
}

// SyncProject syncs a board with its GitHub project now. What goes wrong shows on the board.
func (b *BoardsState) SyncProject(boardID string, done func()) {
	cl := b.app.Client()
	if cl == nil {
		done()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), projectSyncTimeout)
		defer cancel()
		_, _ = cl.SyncBoardProject(ctx, boardID)
		b.app.Scope.Post(done)
	}()
}

// HasIssues reports whether the daemon knows boards that follow issues (tracked).
func (b *BoardsState) HasIssues() bool { return b.app.ServerInfo.Get().Features.BoardIssues }

// SetIssues makes a board follow the issues of its repository, or ends that.
func (b *BoardsState) SetIssues(req protocol.BoardIssuesSetRequest) {
	b.do(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.SetBoardIssues(ctx, req)
		return err
	})
}

// SyncIssues looks at the issues a board follows now. What goes wrong shows on the board.
func (b *BoardsState) SyncIssues(boardID string, done func()) {
	cl := b.app.Client()
	if cl == nil {
		done()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), projectSyncTimeout)
		defer cancel()
		_, _ = cl.SyncBoardIssues(ctx, boardID)
		b.app.Scope.Post(done)
	}()
}

// OpenIssue opens an issue with the title and prompt of a card. done runs on the graph goroutine.
func (b *BoardsState) OpenIssue(cardID string, done func()) {
	b.do(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.OpenBoardIssue(ctx, cardID)
		b.app.Scope.Post(done)
		return err
	})
}

// AddToProject adds a card to the GitHub project of its board.
func (b *BoardsState) AddToProject(cardID string) {
	b.do(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.AddBoardCardToProject(ctx, cardID)
		return err
	})
}

// OpenChat opens a started card's session.
func (b *BoardsState) OpenChat(card protocol.BoardCard) {
	if card.SessionID != "" && b.app.OpenSession(card.SessionID) {
		return
	}
	if card.WorkspaceID != "" {
		b.app.SelectWorkspace(card.WorkspaceID)
	}
}

// RunInChat puts a To do card's prompt and attachments in the open chat's composer and links the card to that chat's session, so the session's next finished turn moves the card to review (Alma's ▶ run in the open chat).
func (b *BoardsState) RunInChat(card protocol.BoardCard) {
	sessionID := b.app.SelectedSessionID.GetUntracked()
	if sessionID == "" {
		return
	}
	draft := strings.TrimSpace(b.app.ComposerDraft.GetUntracked())
	prompt := protocol.BoardCardRunPrompt(card)
	if draft != "" {
		prompt = draft + "\n\n" + prompt
	}
	b.app.UpdateComposerDraft(prompt)
	if len(card.Attachments) > 0 {
		b.app.PendingAttachments.Set(append(slices.Clone(b.app.PendingAttachments.GetUntracked()), card.Attachments...))
	}
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.StartBoardCard(ctx, protocol.BoardCardStartRequest{CardID: card.ID, SessionID: sessionID})
		return err
	})
}

// cardImageInlineBytes bounds an image a card carries inline, as the composer's attachments do.
const cardImageInlineBytes = 512 * 1024

// CardAttachments turns picked files into card attachments: small images travel inline so the card's session sees them, other files by their path on this computer.
func CardAttachments(paths []string) []protocol.SessionAttachment {
	var out []protocol.SessionAttachment
	for _, p := range paths {
		if p == "" {
			continue
		}
		mimeType := mime.TypeByExtension(filepath.Ext(p))
		att := protocol.SessionAttachment{Type: "file", Name: filepath.Base(p), Path: p, MimeType: mimeType}
		if strings.HasPrefix(mimeType, "image/") {
			if info, err := os.Stat(p); err == nil && info.Size() <= cardImageInlineBytes {
				if data, err := os.ReadFile(p); err == nil {
					att.Type, att.Data = "image", base64.StdEncoding.EncodeToString(data)
				}
			}
		}
		out = append(out, att)
	}
	return out
}
