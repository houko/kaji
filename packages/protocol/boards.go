package protocol

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Kanban boards that dispatch work (Alma's boards with session chats): a project's board holds cards in the Fleet board's columns; starting a card creates its own worktree workspace and session, the session's finished turn puts the card in review with its last words, and auto-run keeps a fixed number of cards in progress.
const (
	MsgBoardListReq          = "board.list.request"
	MsgBoardListResp         = "board.list.response"
	MsgBoardUpsertReq        = "board.upsert.request"
	MsgBoardUpsertResp       = "board.upsert.response"
	MsgBoardDeleteReq        = "board.delete.request"
	MsgBoardDeleteResp       = "board.delete.response"
	MsgBoardCardListReq      = "board.card.list.request"
	MsgBoardCardListResp     = "board.card.list.response"
	MsgBoardCardUpsertReq    = "board.card.upsert.request"
	MsgBoardCardUpsertResp   = "board.card.upsert.response"
	MsgBoardCardDeleteReq    = "board.card.delete.request"
	MsgBoardCardDeleteResp   = "board.card.delete.response"
	MsgBoardCardMoveReq      = "board.card.move.request"
	MsgBoardCardMoveResp     = "board.card.move.response"
	MsgBoardCardStartReq     = "board.card.start.request"
	MsgBoardCardStartResp    = "board.card.start.response"
	MsgBoardCardSendBackReq  = "board.card.send_back.request"
	MsgBoardCardSendBackResp = "board.card.send_back.response"
	MsgBoardCardAcceptReq    = "board.card.accept.request"
	MsgBoardCardAcceptResp   = "board.card.accept.response"
	MsgBoardAutoRunSetReq    = "board.autorun.set.request"
	MsgBoardAutoRunSetResp   = "board.autorun.set.response"
	MsgBoardProjectListReq   = "board.project.list.request"
	MsgBoardProjectListResp  = "board.project.list.response"
	MsgBoardProjectSetReq    = "board.project.set.request"
	MsgBoardProjectSetResp   = "board.project.set.response"
	MsgBoardProjectSyncReq   = "board.project.sync.request"
	MsgBoardProjectSyncResp  = "board.project.sync.response"
	MsgBoardProjectAddReq    = "board.project.add.request"
	MsgBoardProjectAddResp   = "board.project.add.response"
	MsgBoardIssuesSetReq     = "board.issues.set.request"
	MsgBoardIssuesSetResp    = "board.issues.set.response"
	MsgBoardIssuesSyncReq    = "board.issues.sync.request"
	MsgBoardIssuesSyncResp   = "board.issues.sync.response"
	MsgBoardIssueOpenReq     = "board.issue.open.request"
	MsgBoardIssueOpenResp    = "board.issue.open.response"
	// MsgBoardChangedEvent carries a BoardChanged whenever a board or some of its cards change.
	MsgBoardChangedEvent = "board.changed"
)

// Board limits.
const (
	// MaxBoardCardPromptRunes bounds the prompt a card starts its session with.
	MaxBoardCardPromptRunes = 20000
	// MaxBoardCardLastMessageRunes bounds the session's last words kept on a card in review.
	MaxBoardCardLastMessageRunes = 2000
	// MinBoardAutoRunConcurrency, MaxBoardAutoRunConcurrency and DefaultBoardAutoRunConcurrency bound how many cards auto-run keeps in progress.
	MinBoardAutoRunConcurrency     = 1
	MaxBoardAutoRunConcurrency     = 20
	DefaultBoardAutoRunConcurrency = 5
	// DefaultBoardName names the board a project gets on first use.
	DefaultBoardName = "Board"
)

// BoardAutoRun keeps up to Concurrency cards in progress, starting the top To do cards as others finish.
type BoardAutoRun struct {
	Enabled     bool `json:"enabled,omitempty"`
	Concurrency int  `json:"concurrency,omitempty"`
	// Pause holds the hours of the day, on the clock of the daemon's computer, in which auto-run starts nothing, as NormalizePauseHours writes them. Cards that run go on, and one can be started by hand.
	Pause string `json:"pause,omitempty"`
	// PausedUntil is when the pause hours that auto-run is in now end. The daemon derives it as it sends the board.
	PausedUntil *time.Time `json:"pausedUntil,omitempty"`
}

// EffectiveConcurrency is Concurrency within its bounds, DefaultBoardAutoRunConcurrency when unset.
func (a BoardAutoRun) EffectiveConcurrency() int {
	if a.Concurrency <= 0 {
		return DefaultBoardAutoRunConcurrency
	}
	return min(max(a.Concurrency, MinBoardAutoRunConcurrency), MaxBoardAutoRunConcurrency)
}

// Board is a project's Kanban board. Provider, Model, ModeID and ThinkingOptionID configure the sessions its cards start unless a card overrides them; BaseBranch is the branch card worktrees branch off (empty: the project's default branch). ArchiveOnAccept archives a card's workspace when the card is accepted.
type Board struct {
	ID               string       `json:"id"`
	ProjectID        string       `json:"projectId"`
	Name             string       `json:"name"`
	Provider         string       `json:"provider,omitempty"`
	Model            string       `json:"model,omitempty"`
	ModeID           string       `json:"modeId,omitempty"`
	ThinkingOptionID string       `json:"thinkingOptionId,omitempty"`
	AutoRun          BoardAutoRun `json:"autoRun"`
	BaseBranch       string       `json:"baseBranch,omitempty"`
	ArchiveOnAccept  bool         `json:"archiveOnAccept,omitempty"`
	CreatedAt        time.Time    `json:"createdAt,omitzero"`
	// Project is the GitHub project the board is in step with. Only BoardProjectSetRequest changes it.
	Project *BoardProject `json:"project,omitempty"`
	// Issues is how the board follows the issues of its project's repository, nil when it does not. Only BoardIssuesSetRequest changes it.
	Issues *BoardIssues `json:"issues,omitempty"`
}

// ClosesIssue reports whether the issue of c is closed when the user moves c to done.
func (b Board) ClosesIssue(c BoardCard) bool {
	return b.Issues != nil && b.Issues.Write && c.Issue != nil && c.Issue.State == "open"
}

// BoardIssues makes the open issues of a repository cards of a board. A card is done when its issue is closed, and comes back when the issue is reopened.
type BoardIssues struct {
	// Label takes only issues with it, empty all of them.
	Label string `json:"label,omitempty"`
	// Write lets the board change the repository: it closes the issue of a card that the user moves to done, and opens an issue from a card on request.
	Write bool `json:"write,omitempty"`
	// Since is the time, on the forge's clock, up to which the board knows the issues.
	Since time.Time `json:"since,omitzero"`
	// Reread asks the next sync for all open issues, as after a change of Label.
	Reread bool `json:"reread,omitempty"`
	// More means that there were more open issues than a board takes at once.
	More bool `json:"more,omitempty"`
	// Skip holds the addresses of the issues whose cards were deleted, which do not come back.
	Skip []string `json:"skip,omitempty"`
	// Error is why the last sync failed.
	Error string `json:"error,omitempty"`
}

// Follows reports whether an open issue belongs on the board.
func (i BoardIssues) Follows(issue ForgeIssue) bool {
	if i.Label != "" && !slices.ContainsFunc(issue.Labels, func(l string) bool { return strings.EqualFold(l, i.Label) }) {
		return false
	}
	return !slices.ContainsFunc(i.Skip, func(u string) bool {
		return strings.EqualFold(strings.TrimRight(u, "/"), strings.TrimRight(issue.URL, "/"))
	})
}

// BoardProject is a GitHub project whose items are cards of a board. A column stands for an option of the project's Status field; whichever side a card was moved on last decides.
type BoardProject struct {
	Host   string `json:"host"`
	Owner  string `json:"owner"`
	Number int    `json:"number"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url,omitempty"`
	// Statuses names the option of a column whose name in the project is another than the usual one.
	Statuses map[WorkspaceBoardStatus]string `json:"statuses,omitempty"`
	// Skip holds the items whose cards were deleted, which do not come back.
	Skip []string `json:"skip,omitempty"`
	// Error is why the last sync failed.
	Error string `json:"error,omitempty"`
}

// Ref names the project as BoardProjectSetRequest takes it.
func (p BoardProject) Ref() string { return p.Owner + "/" + strconv.Itoa(p.Number) }

// BoardCardItem is the project item a card stands for, and where both were when they last agreed: whichever is elsewhere now has moved since.
type BoardCardItem struct {
	ID     string               `json:"id"`
	Status string               `json:"status,omitempty"`
	Column WorkspaceBoardStatus `json:"column,omitempty"`
}

// BoardCard is one planned piece of work. Status is a Fleet board column (todo, in_progress, in_review or done); Order sorts cards within their column, lowest first, and is fractional so a card can go between two others. Provider, Model and ModeID override the board's (empty: the board's). WorkspaceID and SessionID are set once the card started, LastMessage holds the session's last words when the card went to review, and Error the reason the card failed to start or its session's last turn failed. NeedsYou is derived when the card is read: its session waits on a permission or a question.
type BoardCard struct {
	ID          string               `json:"id"`
	BoardID     string               `json:"boardId"`
	Title       string               `json:"title"`
	Prompt      string               `json:"prompt,omitempty"`
	Attachments []SessionAttachment  `json:"attachments,omitempty"`
	Status      WorkspaceBoardStatus `json:"status"`
	Order       float64              `json:"order"`
	Provider    string               `json:"provider,omitempty"`
	Model       string               `json:"model,omitempty"`
	ModeID      string               `json:"modeId,omitempty"`
	WorkspaceID string               `json:"workspaceId,omitempty"`
	SessionID   string               `json:"sessionId,omitempty"`
	LastMessage string               `json:"lastMessage,omitempty"`
	Error       string               `json:"error,omitempty"`
	NeedsYou    bool                 `json:"needsYou,omitempty"`
	CreatedAt   time.Time            `json:"createdAt,omitzero"`
	UpdatedAt   time.Time            `json:"updatedAt,omitzero"`
	StartedAt   *time.Time           `json:"startedAt,omitempty"`
	FinishedAt  *time.Time           `json:"finishedAt,omitempty"`
	// Issue is the issue the card was made from.
	Issue *BoardCardIssue `json:"issue,omitempty"`
	// Item is the card's item in the project of its board.
	Item *BoardCardItem `json:"item,omitempty"`
	// ByHand means that auto-run leaves the card to the user: somebody outside the repository wrote its issue, or the project has it in none of the board's columns.
	ByHand bool `json:"byHand,omitempty"`
	// OpeningIssue means that the request to open an issue from the card was sent, and which one it opened is not known yet.
	OpeningIssue bool `json:"openingIssue,omitempty"`
}

// BoardCardIssue names the issue of a forge or tracker that a card stands for.
type BoardCardIssue struct {
	Provider   string `json:"provider,omitempty"`
	Identifier string `json:"identifier,omitempty"` // a tracker's key, such as ENG-42
	Number     int    `json:"number,omitempty"`
	URL        string `json:"url,omitempty"`
	// State is open or closed as of the last sync of a board that follows the issue, empty when none does.
	State string `json:"state,omitempty"`
	// Closing means that the card was moved to done and the issue is about to be closed.
	Closing bool `json:"closing,omitempty"`
	// ClosingSince is when the request to close it was sent, until the answer.
	ClosingSince *time.Time `json:"closingSince,omitempty"`
}

// BoardCardIssueOf names issue.
func BoardCardIssueOf(issue ForgeIssue) BoardCardIssue {
	return BoardCardIssue{Provider: issue.Provider, Identifier: issue.Identifier, Number: issue.Number, URL: issue.URL}
}

// Ref is how the issue is referred to: its key, or #number.
func (i BoardCardIssue) Ref() string {
	if i.Identifier != "" {
		return i.Identifier
	}
	return "#" + strconv.Itoa(i.Number)
}

// Same reports whether both name one issue. The address tells, since numbers repeat from repository to repository; an issue without one is told by its tracker and reference.
func (i BoardCardIssue) Same(o BoardCardIssue) bool {
	if i.URL != "" && o.URL != "" {
		return strings.EqualFold(strings.TrimRight(i.URL, "/"), strings.TrimRight(o.URL, "/"))
	}
	return i.Provider == o.Provider && strings.EqualFold(i.Ref(), o.Ref())
}

// Started reports whether the card has its session, or is getting one.
func (c BoardCard) Started() bool { return c.StartedAt != nil }

// BoardChanged is the MsgBoardChangedEvent payload: the board as it now is, the cards that changed and the IDs of cards deleted. Deleted is set when the whole board was deleted.
type BoardChanged struct {
	BoardID        string      `json:"boardId"`
	Board          *Board      `json:"board,omitempty"`
	Cards          []BoardCard `json:"cards,omitempty"`
	DeletedCardIDs []string    `json:"deletedCardIds,omitempty"`
	Deleted        bool        `json:"deleted,omitempty"`
}

// BoardListRequest lists a project's boards; the project gets its default board when it has none.
type BoardListRequest struct {
	ProjectID string `json:"projectId"`
}

type BoardListResponse struct {
	Boards []Board `json:"boards"`
}

// BoardUpsertRequest creates a board (no ID) or replaces a board's settings. Auto-run is left out: a new board starts with it off at the given concurrency, and BoardAutoRunSetRequest changes it.
type BoardUpsertRequest struct {
	Board Board `json:"board"`
}

type BoardDeleteRequest struct {
	BoardID string `json:"boardId"`
}

type BoardCardListRequest struct {
	BoardID string `json:"boardId"`
}

type BoardCardListResponse struct {
	Board Board       `json:"board"`
	Cards []BoardCard `json:"cards"`
}

// BoardCardUpsertRequest adds a card to To do (no ID) or edits a card's title, prompt, attachments and session overrides; status, order and run state change only through their own requests.
type BoardCardUpsertRequest struct {
	Card BoardCard `json:"card"`
	// Issue makes the new card from an issue: an empty title is the issue's, and an empty prompt the project's issue prompt filled with it. When a board of the project already has a card for the issue, that card is the answer and none is added.
	Issue *ForgeIssue `json:"issue,omitempty"`
}

type BoardCardDeleteRequest struct {
	CardID string `json:"cardId"`
}

// BoardCardMoveRequest moves a card to Status at Order; a nil Order puts it last in that column. A card that has not started cannot be moved to in progress: starting it is BoardCardStartRequest, which needs more permission.
type BoardCardMoveRequest struct {
	CardID string               `json:"cardId"`
	Status WorkspaceBoardStatus `json:"status"`
	Order  *float64             `json:"order,omitempty"`
}

// BoardCardStartRequest starts a To do card in its own worktree workspace and session. With SessionID the card runs in that existing session's chat instead: Send sends it the card's prompt, otherwise the caller puts the prompt in the session's composer itself and the card only follows the session.
type BoardCardStartRequest struct {
	CardID    string `json:"cardId"`
	SessionID string `json:"sessionId,omitempty"`
	Send      bool   `json:"send,omitempty"`
	// Mode is set by the daemon, never the client: the mode a supervised caller's ceiling pins the new session to, over the card's and board's.
	Mode string `json:"-"`
}

// BoardCardSendBackRequest sends a card in review back to its session with Message and returns it to in progress.
type BoardCardSendBackRequest struct {
	CardID  string `json:"cardId"`
	Message string `json:"message"`
}

// BoardCardAcceptRequest moves a card to done, archiving its workspace when the board says so.
type BoardCardAcceptRequest struct {
	CardID string `json:"cardId"`
}

// BoardAutoRunSetRequest turns a board's auto-run on or off and sets how many cards it keeps in progress (0 keeps the current number) and the hours in which it starts nothing (nil keeps them, empty clears them).
type BoardAutoRunSetRequest struct {
	BoardID     string `json:"boardId"`
	Enabled     bool   `json:"enabled"`
	Concurrency int    `json:"concurrency,omitempty"`
	// Pause needs a daemon with ServerFeatures.BoardPause.
	Pause *string `json:"pause,omitempty"`
}

// BoardProjectListRequest lists the open GitHub projects of Owner, or of the owner of the board's repository when that is empty.
type BoardProjectListRequest struct {
	BoardID string `json:"boardId"`
	Owner   string `json:"owner,omitempty"`
}

type BoardProjectListResponse struct {
	Projects []BoardProject `json:"projects"`
}

// BoardProjectSetRequest puts a board in step with a GitHub project and syncs it: its number for one of the owner of the board's repository, owner/number, or the address of its page. An empty Project ends that, and the cards stay.
type BoardProjectSetRequest struct {
	BoardID  string                          `json:"boardId"`
	Project  string                          `json:"project"`
	Statuses map[WorkspaceBoardStatus]string `json:"statuses,omitempty"`
}

// BoardProjectSyncRequest syncs a board with its project now, which also happens every few minutes and after a card moved.
type BoardProjectSyncRequest struct {
	BoardID string `json:"boardId"`
}

// BoardProjectAddRequest adds a card to the project of its board: its issue on GitHub, or a draft.
type BoardProjectAddRequest struct {
	CardID string `json:"cardId"`
}

// BoardIssuesSetRequest makes a board follow the issues of its project's repository and syncs it, or ends that without Follow. Following only reads; with Write the board also closes and opens issues, which everybody sees who sees the repository.
type BoardIssuesSetRequest struct {
	BoardID string `json:"boardId"`
	Follow  bool   `json:"follow"`
	Label   string `json:"label,omitempty"`
	Write   bool   `json:"write,omitempty"`
}

// BoardIssuesSyncRequest syncs a board with the issues it follows now, which also happens every few minutes.
type BoardIssuesSyncRequest struct {
	BoardID string `json:"boardId"`
}

// BoardIssueOpenRequest opens an issue with the title and prompt of a card, which then stands for it.
type BoardIssueOpenRequest struct {
	CardID string `json:"cardId"`
}

// ParseBoardCardStatus reads a column name as the CLI and MCP tools take it: todo, in_progress (in-progress, progress), review (in_review) or done.
func ParseBoardCardStatus(s string) (WorkspaceBoardStatus, error) {
	switch strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "-", "_") {
	case "todo", "to_do":
		return BoardTodo, nil
	case "in_progress", "progress", "doing":
		return BoardInProgress, nil
	case "review", "in_review":
		return BoardInReview, nil
	case "done":
		return BoardDone, nil
	}
	return "", fmt.Errorf("unknown board column %q (want todo, in_progress, review or done)", s)
}

// NormalizeBoardCard trims a card's title and prompt and checks them against the board limits.
func NormalizeBoardCard(c BoardCard) (BoardCard, error) {
	c.Title = strings.TrimSpace(c.Title)
	c.Prompt = strings.TrimSpace(c.Prompt)
	if c.Title == "" {
		return c, errors.New("a card needs a title")
	}
	if utf8.RuneCountInString(c.Prompt) > MaxBoardCardPromptRunes {
		return c, fmt.Errorf("card prompt exceeds %d characters", MaxBoardCardPromptRunes)
	}
	return c, nil
}

// BoardCardRunPrompt is what a card's session is asked: the prompt, or the title for a card without one.
func BoardCardRunPrompt(c BoardCard) string {
	if p := strings.TrimSpace(c.Prompt); p != "" {
		return p
	}
	return c.Title
}

// BoardCardSessionConfig is the session a card starts: the card's provider, model and mode over the board's, else defaultProvider. The board's model, mode and thinking settings belong to the board's provider, so a card on another provider does not inherit them.
func BoardCardSessionConfig(b Board, c BoardCard, defaultProvider string) SessionConfig {
	provider := c.Provider
	if provider == "" {
		provider = b.Provider
	}
	if provider == "" {
		provider = defaultProvider
	}
	cfg := SessionConfig{Provider: provider, Model: c.Model, Mode: c.ModeID, Title: c.Title}
	if c.Provider == "" || c.Provider == b.Provider {
		if cfg.Model == "" {
			cfg.Model = b.Model
		}
		if cfg.Mode == "" {
			cfg.Mode = b.ModeID
		}
		cfg.ThinkingOption = b.ThinkingOptionID
	}
	return cfg
}

// BoardCardLastMessage cuts a session's reply to MaxBoardCardLastMessageRunes, keeping its end, where sessions put their conclusion.
func BoardCardLastMessage(s string) string {
	s = strings.TrimSpace(s)
	if n := utf8.RuneCountInString(s); n > MaxBoardCardLastMessageRunes {
		r := []rune(s)
		s = "…" + strings.TrimSpace(string(r[n-MaxBoardCardLastMessageRunes+1:]))
	}
	return s
}

// BoardOrderBetween is an Order between prev and next (nil: no card on that side), so a card dropped between two keeps both in place.
func BoardOrderBetween(prev, next *float64) float64 {
	switch {
	case prev == nil && next == nil:
		return 1
	case prev == nil:
		return *next - 1
	case next == nil:
		return *prev + 1
	}
	return (*prev + *next) / 2
}
