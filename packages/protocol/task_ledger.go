package protocol

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Task ledger: every daemon keeps a durable record of each task that one of its sessions works on, or that it still looks for a host for, and copies those of its connected hosts. Any of them can therefore answer for the whole fleet, also about a host that is away, a session that was archived or deleted, and a time before a restart.

const (
	// MsgTaskListReq lists the records of all hosts.
	MsgTaskListReq  = "task.list.request"
	MsgTaskListResp = "task.list.response"
	// MsgTaskGetReq reads one record with its history.
	MsgTaskGetReq  = "task.get.request"
	MsgTaskGetResp = "task.get.response"
	// MsgTaskAcceptReq records the outcome of an acceptance check.
	MsgTaskAcceptReq  = "task.accept.request"
	MsgTaskAcceptResp = "task.accept.response"
	// MsgTaskSyncReq reads what changed in the daemon's own records since a revision, and has the caller told of later changes (MsgTasksChangedEvent).
	MsgTaskSyncReq       = "task.sync.request"
	MsgTaskSyncResp      = "task.sync.response"
	MsgTasksChangedEvent = "task.changed"
)

// Labels that a session carries from the daemon that dispatched its task to the one it runs on.
const (
	// LabelTaskID is the TaskRecord.ID the session continues, so that the record keeps its ID on another host.
	LabelTaskID = "kaji.task-id"
	// LabelTaskKey is the key the task is registered under at the control center.
	LabelTaskKey = "kaji.task-key"
	// LabelDispatchedBy says who dispatched the task, as TaskDispatcher.Label writes it.
	LabelDispatchedBy = "kaji.dispatched-by"
)

// Statuses of a task.
const (
	TaskQueued     = "queued"      // no turn has started yet, or no host was found yet
	TaskRunning    = "running"     // it works, or goes on by itself once something else ends
	TaskNeedsInput = "needs-input" // a permission or question waits for an answer, or it came to a stop and goes on only when someone says so
	TaskDone       = "done"
	TaskFailed     = "failed"
	TaskArchived   = "archived" // the session was archived or deleted; Outcome says how the task had ended
)

// TaskStatuses lists every status in the order of the lifecycle.
var TaskStatuses = []string{TaskQueued, TaskRunning, TaskNeedsInput, TaskDone, TaskFailed, TaskArchived}

// ParseTaskStatus reads a status as a person types it.
func ParseTaskStatus(s string) (string, error) {
	status := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "_", "-")
	if !slices.Contains(TaskStatuses, status) {
		return "", fmt.Errorf("unknown task status %q (expected %s)", s, strings.Join(TaskStatuses, ", "))
	}
	return status, nil
}

// TaskStatusOf is the task status of a session state, one of the HookState constants.
func TaskStatusOf(state string) string {
	switch state {
	case HookStateNeedsInput, HookStateWaitingInput:
		return TaskNeedsInput
	case HookStateFailed:
		return TaskFailed
	case HookStateArchived:
		return TaskArchived
	case HookStateDone, HookStateClosed:
		return TaskDone
	}
	return TaskRunning
}

// Results of an acceptance check. A record without one is not checked yet.
const (
	TaskAccepted = "accepted"
	TaskRejected = "rejected"
)

// Kinds of TaskDispatcher besides the WorkspaceProvenance values.
const (
	// TaskBySession is a task that another session gave out.
	TaskBySession = "session"
	// TaskByBoard is a task a board card started.
	TaskByBoard = "board"
)

// TaskDispatcher is who gave a task out.
type TaskDispatcher struct {
	// Kind is TaskBySession, TaskByBoard or a WorkspaceProvenance; empty when it is not known.
	Kind string `json:"kind,omitempty"`
	// SessionID is the session that gave the task out.
	SessionID string `json:"sessionId,omitempty"`
	// HostName is the host it was given out on, when that is another than the one the task runs on.
	HostName string `json:"hostName,omitempty"`
}

// Label writes the dispatcher as a session label.
func (d TaskDispatcher) Label() string { return d.Kind + "|" + d.SessionID + "|" + d.HostName }

// TaskIDOf is the ID a session's task has in the ledger: the one its labels carry over from another daemon, else one made from the session's.
func TaskIDOf(a SessionSnapshot) string {
	if id := a.Labels[LabelTaskID]; id != "" {
		return id
	}
	return "tk-" + strings.TrimPrefix(a.ID, "se-")
}

// ParseTaskDispatcher reads what Label wrote.
func ParseTaskDispatcher(label string) TaskDispatcher {
	kind, rest, _ := strings.Cut(label, "|")
	session, host, _ := strings.Cut(rest, "|")
	return TaskDispatcher{Kind: kind, SessionID: session, HostName: host}
}

// String is the dispatcher in a few words.
func (d TaskDispatcher) String() string {
	who := cmp.Or(d.Kind, "unknown")
	if d.SessionID != "" {
		who += " " + d.SessionID
	}
	if d.HostName != "" {
		who += " on " + d.HostName
	}
	return who
}

// TaskProgress is how far a task is, by the last to-do list of its session or else by the turns of its goal.
type TaskProgress struct {
	Done int `json:"done"`
	// Total is 0 for a goal without a turn limit.
	Total int `json:"total,omitempty"`
	// Step is the to-do item being worked on, or "goal turn".
	Step string `json:"step,omitempty"`
}

// TaskNeed is one request that waits for an answer.
type TaskNeed struct {
	Kind  string    `json:"kind"` // "permission", "question" or "plan"
	Text  string    `json:"text,omitempty"`
	Since time.Time `json:"since"`
	// AgeSeconds is filled in when the record is read.
	AgeSeconds int64 `json:"ageSeconds,omitempty"`
}

// TaskPullRequest is a pull or merge request the session opened.
type TaskPullRequest struct {
	URL    string `json:"url"`
	Number int    `json:"number"`
	Title  string `json:"title,omitempty"`
	// State is open, closed or merged, and empty until it was read once.
	State string `json:"state,omitempty"`
	// Checks is the state of its checks: pending, passed, failed or neutral.
	Checks      string `json:"checks,omitempty"`
	MergeCommit string `json:"mergeCommit,omitempty"`
	// Rollout is the first Kaji version with the merge commit that reached the task's host. Only pull requests of Kaji's own repository have one.
	Rollout *TaskRollout `json:"rollout,omitempty"`
}

// TaskRollout is a version that carries a merge commit.
type TaskRollout struct {
	Version string `json:"version"`
	// SeenAt is when the daemon of the task's host found that it runs the commit.
	SeenAt time.Time `json:"seenAt"`
}

// TaskAcceptance is the outcome of the last acceptance check.
type TaskAcceptance struct {
	Status string    `json:"status"` // TaskAccepted or TaskRejected
	By     string    `json:"by"`
	Note   string    `json:"note,omitempty"`
	At     time.Time `json:"at"`
}

// TaskEvent is an entry of a task's history: a change of its status, or an event of the event webhook that is about its result.
type TaskEvent struct {
	At time.Time `json:"at"`
	// Type is the event type, such as session.state or pr.merged, or one of the TaskEvent constants.
	Type   string `json:"type"`
	Status string `json:"status,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Types of TaskEvent that no webhook has.
const (
	TaskEventDispatched = "task.dispatched"
	TaskEventBackfilled = "task.backfilled" // the record was made from a session that is older than the ledger
	TaskEventForwarded  = "task.forwarded"  // the task runs on another host
	TaskEventRolledOut  = "task.rolled_out"
	TaskEventAccepted   = "task.accepted"
	TaskEventRejected   = "task.rejected"
)

// MaxTaskEvents bounds the history of a record; the first entry and the newest ones stay.
const MaxTaskEvents = 50

// TaskRecord is what the ledger knows about one task.
type TaskRecord struct {
	ID string `json:"id"`
	// Key is the key the task is registered under at the control center, if any.
	Key   string `json:"key,omitempty"`
	Title string `json:"title,omitempty"`
	// Prompt is the beginning of the first prompt, on one line.
	Prompt       string         `json:"prompt,omitempty"`
	DispatchedBy TaskDispatcher `json:"dispatchedBy"`
	// ServerID and HostName are the daemon the record is from. HostName is its name on the daemon that answers.
	ServerID string `json:"serverId"`
	HostName string `json:"hostName,omitempty"`
	// HostOffline says that the record is the last known one of a host that is out of reach, or no longer connected.
	HostOffline bool   `json:"hostOffline,omitempty"`
	Provider    string `json:"provider,omitempty"`
	Model       string `json:"model,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Branch      string `json:"branch,omitempty"`
	Worktree    string `json:"worktree,omitempty"`
	Status      string `json:"status"`
	// Outcome is TaskDone or TaskFailed once the task ended, and stays when it is archived.
	Outcome string `json:"outcome,omitempty"`
	// Phase is what a running task does at the moment: an ActivityKind, or what it waits for.
	Phase    string        `json:"phase,omitempty"`
	Progress *TaskProgress `json:"progress,omitempty"`
	// Checkpoint is the status note of the task's workspace.
	Checkpoint   string            `json:"checkpoint,omitempty"`
	Needs        []TaskNeed        `json:"needs,omitempty"`
	PullRequests []TaskPullRequest `json:"pullRequests,omitempty"`
	Acceptance   *TaskAcceptance   `json:"acceptance,omitempty"`
	// Failure is why the task failed.
	Failure string `json:"failure,omitempty"`
	// ContinuedOn is the serverId of the daemon that has the task now, on the record of the one it was sent or moved from.
	ContinuedOn string     `json:"continuedOn,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
	// History is left out of lists.
	History []TaskEvent `json:"history,omitempty"`
}

// SetStatus moves the record to status and reports whether that is another one. A task that goes on is no longer finished.
func (r *TaskRecord) SetStatus(status, eventType, detail string, at time.Time) bool {
	if r.Status == status {
		return false
	}
	r.Status = status
	switch status {
	case TaskDone, TaskFailed:
		// A session that is taken out of the archive did not finish again.
		if r.Outcome != status || r.FinishedAt == nil {
			r.Outcome, r.FinishedAt = status, &at
		}
	case TaskArchived:
		if r.FinishedAt == nil {
			r.FinishedAt = &at
		}
	default:
		r.Outcome, r.FinishedAt = "", nil
	}
	if status != TaskFailed && status != TaskArchived {
		r.Failure = ""
	}
	if status != TaskNeedsInput {
		r.Needs = nil
	}
	if status != TaskRunning {
		r.Phase = ""
	}
	r.AddEvent(TaskEvent{At: at, Type: eventType, Status: status, Detail: detail})
	return true
}

// AddEvent appends to the history.
func (r *TaskRecord) AddEvent(ev TaskEvent) {
	r.History = append(slices.Clip(r.History), ev)
	if n := len(r.History); n > MaxTaskEvents {
		r.History = slices.Delete(r.History, 1, 1+n-MaxTaskEvents)
	}
}

// PullRequest is the newest pull request of the task, nil without one.
func (r *TaskRecord) PullRequest() *TaskPullRequest {
	if len(r.PullRequests) == 0 {
		return nil
	}
	return &r.PullRequests[len(r.PullRequests)-1]
}

const (
	// maxTaskSummary bounds the prompt, a need and a failure reason in a record, in characters.
	maxTaskSummary = 280
	// maxTaskNote bounds who checked a task and what they noted.
	maxTaskNote = 1000
)

// TaskSummary is the beginning of text on one line.
func TaskSummary(text string) string { return clipLine(text, maxTaskSummary) }

func clipLine(text string, limit int) string {
	// Only the beginning counts, and a prompt can be megabytes long.
	if len(text) > limit*16 {
		text = strings.ToValidUTF8(text[:limit*16], "")
	}
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:limit-1])) + "…"
}

// TaskListRequest filters the ledger; empty fields do not.
type TaskListRequest struct {
	Statuses []string `json:"statuses,omitempty"`
	// Hosts are names, connected host IDs or serverIds.
	Hosts []string `json:"hosts,omitempty"`
	// Since leaves out tasks that did not change after it.
	Since *time.Time `json:"since,omitempty"`
	// Limit is how many records are returned, DefaultTaskListLimit when it is 0 and at most MaxTaskListLimit.
	Limit int `json:"limit,omitempty"`
}

const (
	DefaultTaskListLimit = 200
	MaxTaskListLimit     = 2000
)

// TaskListResponse holds the matching records, the last changed first.
type TaskListResponse struct {
	Tasks []TaskRecord `json:"tasks"`
	// Total counts the matching records, also those over the limit.
	Total int `json:"total"`
	// Hosts says how current the records of each connected host are.
	Hosts []TaskHost `json:"hosts"`
}

// TaskHost is a daemon whose records the answering daemon has or should have.
type TaskHost struct {
	HostID   string `json:"hostId,omitempty"`
	ServerID string `json:"serverId,omitempty"`
	Name     string `json:"name"`
	Online   bool   `json:"online"`
	// SyncedAt is when its records were last known to be complete; nil when they never were since the answering daemon started.
	SyncedAt *time.Time `json:"syncedAt,omitempty"`
	// Error says why its records may be missing or out of date.
	Error string `json:"error,omitempty"`
}

// TaskGetRequest names a task by its ID, its key, its session or the beginning of its ID.
type TaskGetRequest struct {
	ID string `json:"id"`
}

// TaskAcceptRequest records that somebody checked a task.
type TaskAcceptRequest struct {
	ID     string `json:"id"`
	Status string `json:"status"` // TaskAccepted or TaskRejected
	By     string `json:"by"`
	Note   string `json:"note,omitempty"`
	// ServerID is set between daemons: the record of that daemon is meant, and the request is not passed on.
	ServerID string `json:"serverId,omitempty"`
}

// Normalize trims the request and rejects one that does not say what was found, or by whom.
func (r *TaskAcceptRequest) Normalize() error {
	r.ID, r.By, r.Note = strings.TrimSpace(r.ID), clipLine(r.By, maxTaskNote), clipLine(r.Note, maxTaskNote)
	switch {
	case r.ID == "":
		return errors.New("a task ID is required")
	case r.Status != TaskAccepted && r.Status != TaskRejected:
		return fmt.Errorf("the result of an acceptance check is %s or %s", TaskAccepted, TaskRejected)
	case r.By == "":
		return errors.New("an acceptance check needs the name of who did it")
	}
	return nil
}

// TaskSyncRequest asks for the records that changed after a revision; 0 asks for all.
type TaskSyncRequest struct {
	After int64 `json:"after,omitempty"`
}

// TaskSyncResponse is a page of the daemon's own records in the order they changed.
type TaskSyncResponse struct {
	Records []TaskRecord `json:"records"`
	// Revisions holds the revision of each record.
	Revisions []int64 `json:"revisions"`
	// More says that there are more records after the last one.
	More bool `json:"more,omitempty"`
}
