//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// taskEventDelay gathers the events of one change, such as a failed turn and the state after it, into one write.
	taskEventDelay = 200 * time.Millisecond
	// taskDetailDelay gathers what changes all the time while a session works, such as its phase.
	taskDetailDelay = 3 * time.Second
	// taskRolloutInterval is how often merged pull requests that this build did not carry yet are looked at again, besides the start of the daemon and each merge.
	taskRolloutInterval = 30 * time.Minute
)

// taskLedger keeps the records of the tasks of this daemon's sessions, and copies those of its connected hosts (task_ledger_sync.go). The events of eventHooks write into it, and the session they are about supplies the rest. Its queue takes changes under any lock of the daemon; a goroutine of its own writes them.
//
// Note: why each daemon records its own tasks, see .agents/notes/implemented/architecture/2026-12-26-task-ledger.md.
type taskLedger struct {
	d        *Daemon
	serverID string
	name     string
	started  time.Time
	stopped  context.Context
	stop     context.CancelFunc

	// mu serializes the changes of this daemon's own records.
	mu sync.Mutex
	// rolloutMu lets one search for carried merges run at a time.
	rolloutMu sync.Mutex

	// flushMu has close wait for a flush that is under way.
	flushMu sync.Mutex
	queueMu sync.Mutex
	queue   map[string]*taskChange
	timer   *time.Timer
	due     time.Time
	closed  bool

	syncMu   sync.Mutex
	watchers map[*wsClient]struct{}
	hosts    map[string]*taskLedgerHost // by connected host ID
}

// taskChange is what the queue holds for one session.
type taskChange struct {
	events []protocol.HookEvent
	todos  []protocol.TodoItem
	by     *protocol.TaskDispatcher
}

func newTaskLedger(d *Daemon) *taskLedger {
	name, _ := os.Hostname() // the name placement gives this host
	l := &taskLedger{
		d: d, serverID: d.cfgMgr.ServerID(), name: cmp.Or(name, "this daemon"), started: time.Now(),
		queue: map[string]*taskChange{}, watchers: map[*wsClient]struct{}{}, hosts: map[string]*taskLedgerHost{},
	}
	l.stopped, l.stop = context.WithCancel(context.Background())
	return l
}

// start takes up what changed while the daemon was off, records the sessions that are older than the ledger, and looks for merges that this build carries.
func (l *taskLedger) start() {
	go func() {
		l.reconcile()
		t := time.NewTicker(taskRolloutInterval)
		defer t.Stop()
		for {
			l.findRollouts()
			select {
			case <-l.stopped.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// close writes what is queued. The store has to be open still.
func (l *taskLedger) close() {
	l.stop()
	l.queueMu.Lock()
	l.closed = true
	if l.timer != nil {
		l.timer.Stop()
	}
	l.queueMu.Unlock()
	l.flush()
	l.closeSync()
}

// change queues a change of a session's record; fn may be nil when only the session has to be read again.
func (l *taskLedger) change(sessionID string, delay time.Duration, fn func(*taskChange)) {
	if sessionID == "" {
		return
	}
	l.queueMu.Lock()
	defer l.queueMu.Unlock()
	if l.closed {
		return
	}
	c := l.queue[sessionID]
	if c == nil {
		c = &taskChange{}
		l.queue[sessionID] = c
	}
	if fn != nil {
		fn(c)
	}
	due := time.Now().Add(delay)
	switch {
	case l.timer == nil:
		l.timer, l.due = time.AfterFunc(delay, l.flush), due
	case due.Before(l.due):
		l.timer.Reset(delay)
		l.due = due
	}
}

// event takes an event of eventHooks.
func (l *taskLedger) event(ev protocol.HookEvent) {
	if ev.Session != nil {
		l.change(ev.Session.ID, taskEventDelay, func(c *taskChange) { c.events = append(c.events, ev) })
	}
}

// touch has the record of a session follow a detail of it.
func (l *taskLedger) touch(sessionID string) { l.change(sessionID, taskDetailDelay, nil) }

func (l *taskLedger) streamed(ev protocol.SessionStreamEvent) {
	if ev.Type == protocol.StreamTimeline && ev.Row != nil && ev.Row.Item.Type == protocol.TimelineTodo {
		todos := ev.Row.Item.Todos
		l.change(ev.SessionID, taskDetailDelay, func(c *taskChange) { c.todos = todos })
	}
}

// createdBy notes who created a session, which the session itself does not say.
func (l *taskLedger) createdBy(sessionID string, by protocol.TaskDispatcher) {
	l.change(sessionID, taskEventDelay, func(c *taskChange) { c.by = &by })
}

// flush writes the queued changes.
func (l *taskLedger) flush() {
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	l.queueMu.Lock()
	queue := l.queue
	l.queue, l.timer = map[string]*taskChange{}, nil
	l.queueMu.Unlock()
	merged := false
	for sessionID, c := range queue {
		l.record(sessionID, *c, false)
		merged = merged || slices.ContainsFunc(c.events, func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookPRMerged })
	}
	if merged && l.stopped.Err() == nil {
		go l.findRollouts()
	}
}

// reconcile compares the records with the sessions as they are after a start.
func (l *taskLedger) reconcile() {
	records, err := l.d.store.OwnTaskRecords(l.serverID)
	if err != nil {
		l.d.logger().Error("task ledger: read records", "error", err)
		return
	}
	known := make(map[string]protocol.TaskRecord, len(records))
	for _, r := range records {
		known[r.SessionID] = r
	}
	for _, snap := range l.d.sessions.List("", true) {
		if l.stopped.Err() != nil {
			return
		}
		r, ok := known[snap.ID]
		delete(known, snap.ID)
		if !ok || !snap.Archived || r.Status != protocol.TaskArchived {
			l.record(snap.ID, taskChange{}, !ok && snap.CreatedAt.Before(l.started))
		}
	}
	// Those that got their session shortly before the daemon stopped have it by now.
	for _, r := range records {
		if r.Status == protocol.TaskQueued && r.SessionID == "" && r.UpdatedAt.Before(l.started) {
			l.settle(r.ID, protocol.CreateWorkspaceResponse{}, errors.New("the daemon stopped before the task had a session"))
		}
	}
	// What is left had its session deleted, or runs on another host.
	for id, r := range known {
		if id != "" && r.ContinuedOn == "" && r.Status != protocol.TaskArchived {
			l.record(id, taskChange{events: []protocol.HookEvent{{Type: protocol.HookSessionState, State: protocol.HookStateArchived, Time: time.Now().UTC()}}}, false)
		}
	}
}

// record brings the record of a session up to date. A session without a message is no task yet, unless it was dispatched as one.
func (l *taskLedger) record(sessionID string, c taskChange, backfill bool) {
	// These take locks under which the queue is written, so they come before mu, which the queue does not need.
	key := l.d.control.taskKeyOf(l.serverID, sessionID)
	state := l.d.eventHooks.stateOf(sessionID)
	snap, live := l.d.sessions.Get(sessionID)

	l.mu.Lock()
	defer l.mu.Unlock()
	r, known, err := l.d.store.TaskRecordOfSession(l.serverID, sessionID)
	if err != nil {
		l.d.logger().Warn("task ledger: read record", "session", sessionID, "error", err)
		return
	}
	switch {
	case !known && (!live || !isTask(snap, key)):
		return
	case !known:
		r = l.recordFor(snap)
	}
	before, _ := json.Marshal(r)
	now := time.Now().UTC()
	if backfill {
		now = snap.UpdatedAt.UTC()
		r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.TaskEventBackfilled})
	}
	if live {
		l.describe(&r, snap, key, c, now, backfill)
	}
	for _, ev := range c.events {
		l.apply(&r, ev)
	}
	if live {
		l.follow(&r, snap, cmp.Or(state, protocol.SessionHookState(snap)), now)
	}
	if after, _ := json.Marshal(r); known && string(before) == string(after) {
		return
	}
	r.UpdatedAt = now
	l.save(r)
}

func (l *taskLedger) save(r protocol.TaskRecord) {
	r.ServerID, r.HostName = l.serverID, l.name
	if err := l.d.store.SaveTaskRecord(r); err != nil {
		l.d.logger().Warn("task ledger: save record", "task", r.ID, "error", err)
		return
	}
	l.announce()
}

func isTask(snap protocol.SessionSnapshot, key string) bool {
	return snap.SideChatOf == "" && (snap.LastSequence > 0 || len(snap.QueuedMessages) > 0 || key != "" || snap.Labels[protocol.LabelTaskID] != "")
}

// recordFor is the record a session starts with: that of its dispatch when it came through this daemon, else a new one.
func (l *taskLedger) recordFor(snap protocol.SessionSnapshot) protocol.TaskRecord {
	id := protocol.TaskIDOf(snap)
	if r, ok, err := l.d.store.TaskRecord(l.serverID, id); err == nil && ok {
		if r.SessionID == "" {
			return r
		}
		// The label was copied from another session.
		id = protocol.TaskIDOf(protocol.SessionSnapshot{ID: snap.ID})
	}
	return protocol.TaskRecord{ID: id, ServerID: l.serverID, CreatedAt: snap.CreatedAt.UTC()}
}

// describe takes over what the session, its workspace and its pull requests say now, and notes what is new about the latter.
func (l *taskLedger) describe(r *protocol.TaskRecord, snap protocol.SessionSnapshot, key string, c taskChange, now time.Time, backfill bool) {
	r.SessionID, r.WorkspaceID = snap.ID, snap.WorkspaceID
	r.Provider, r.Model = snap.Provider, snap.Model
	r.Key = cmp.Or(key, snap.Labels[protocol.LabelTaskKey], r.Key)
	r.Title = cmp.Or(snap.Title, r.Title)
	if r.Prompt == "" {
		if rows, err := l.d.store.ListTimelinePrompts(snap.ID); err == nil && len(rows) > 0 {
			r.Prompt = protocol.TaskSummary(rows[0].Item.Text)
		}
		r.Prompt = cmp.Or(r.Prompt, protocol.TaskSummary(snap.LastUserText))
	}
	r.Worktree = snap.Cwd
	ws, ok, err := l.d.store.GetWorkspace(snap.WorkspaceID)
	if ok = ok && err == nil; ok {
		r.Worktree = cmp.Or(ws.Cwd, r.Worktree)
		branch := ws.Branch
		if st := ws.CheckoutStatus; st != nil {
			branch = cmp.Or(st.Branch, branch)
		}
		// "(detached)" is no branch.
		if !strings.HasPrefix(branch, "(") {
			r.Branch = cmp.Or(branch, r.Branch)
		}
		r.Checkpoint = ws.Comment
	}
	if r.DispatchedBy.Kind == "" || c.by != nil {
		r.DispatchedBy = l.dispatcher(snap, ws, c.by)
	}
	if n := len(c.todos); n > 0 {
		p := &protocol.TaskProgress{Total: n}
		for _, t := range c.todos {
			switch t.Status {
			case "completed":
				p.Done++
			case "in_progress":
				p.Step = protocol.TaskSummary(t.Content)
			}
		}
		r.Progress = p
	} else if g := snap.Goal; g != nil && (r.Progress == nil || r.Progress.Step == taskGoalStep) {
		r.Progress = &protocol.TaskProgress{Done: g.Turns, Total: g.MaxTurns, Step: taskGoalStep}
	}
	// A deleted session has no links any more, so the record keeps those it had.
	refs, err := l.d.store.ListSessionPRRefs(snap.ID)
	if err != nil {
		return
	}
	for _, ref := range refs {
		if ref.Origin != protocol.SessionPRRefCreated {
			continue
		}
		i := slices.IndexFunc(r.PullRequests, func(p protocol.TaskPullRequest) bool { return p.URL == ref.URL })
		if i < 0 {
			i = len(r.PullRequests)
			r.PullRequests = append(r.PullRequests, protocol.TaskPullRequest{URL: ref.URL, Number: ref.Number})
			if !backfill {
				r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.HookPROpened, Detail: ref.Label()})
			}
		}
		if st := ref.Status; st != nil {
			p := &r.PullRequests[i]
			if st.State == "closed" && p.State != st.State && !backfill {
				r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.HookPRClosed, Detail: ref.Label()})
			}
			if st.ChecksState == "failed" && p.Checks != st.ChecksState && !backfill {
				r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.HookPRChecksFailed, Detail: ref.Label()})
			}
			p.Checks = cmp.Or(st.ChecksState, p.Checks)
			p.State = cmp.Or(st.State, p.State)
			p.Title = cmp.Or(st.Title, p.Title)
			p.MergeCommit = cmp.Or(st.MergeCommit, p.MergeCommit)
		}
	}
}

// taskGoalStep is TaskProgress.Step of a goal.
const taskGoalStep = "goal turn"

// dispatcher works out who gave the task out: what the dispatching daemon wrote on the session, the session above it, or what created its workspace. created says who created the session itself.
func (l *taskLedger) dispatcher(snap protocol.SessionSnapshot, ws protocol.Workspace, created *protocol.TaskDispatcher) protocol.TaskDispatcher {
	switch {
	case snap.Labels[protocol.LabelDispatchedBy] != "":
		by := protocol.ParseTaskDispatcher(snap.Labels[protocol.LabelDispatchedBy])
		if by.HostName == l.name {
			by.HostName = ""
		}
		return by
	case snap.ParentSessionID != "":
		return protocol.TaskDispatcher{Kind: protocol.TaskBySession, SessionID: snap.ParentSessionID}
	case snap.Labels[protocol.LabelScheduleID] != "" || snap.Labels[protocol.LabelScheduleRun] != "":
		return protocol.TaskDispatcher{Kind: string(protocol.ProvenanceSchedule)}
	case ws.BoardCardID != "":
		return protocol.TaskDispatcher{Kind: protocol.TaskByBoard}
	case ws.CreatorSessionID != "":
		return protocol.TaskDispatcher{Kind: protocol.TaskBySession, SessionID: ws.CreatorSessionID}
	case created != nil:
		return *created
	case ws.ArenaGroupID != "" || ws.CreatedBy != "":
		return protocol.TaskDispatcher{Kind: string(ws.Provenance(nil))}
	}
	return protocol.TaskDispatcher{}
}

// apply writes an event into the history. The states of a session that has not begun are left to follow: until its first turn it reads as waiting for input.
func (l *taskLedger) apply(r *protocol.TaskRecord, ev protocol.HookEvent) {
	switch ev.Type {
	case protocol.HookSessionState:
		status := protocol.TaskStatusOf(ev.State)
		if (status == protocol.TaskDone || ev.State == protocol.HookStateWaitingInput) && (r.Status == "" || r.Status == protocol.TaskQueued) {
			return
		}
		r.SetStatus(status, ev.Type, "", ev.Time)
	case protocol.HookSessionFailed:
		if ev.Turn != nil && ev.Turn.Continues {
			return
		}
		why := ""
		if ev.Turn != nil {
			why = protocol.TaskSummary(ev.Turn.Error)
		}
		if r.Status == protocol.TaskFailed {
			r.Failure = cmp.Or(why, r.Failure)
		}
		r.AddEvent(protocol.TaskEvent{At: ev.Time, Type: ev.Type, Detail: why})
	case protocol.HookPRMerged, protocol.HookPRReviewRequested:
		if ev.PullRequest != nil {
			r.AddEvent(protocol.TaskEvent{At: ev.Time, Type: ev.Type, Detail: strings.TrimSpace(ev.PullRequest.Label() + " " + strings.Join(ev.PullRequest.Reviewers, ", "))})
		}
	}
}

// follow settles the status by the state that eventHooks reported last, which does not flicker between two turns as the session itself does.
func (l *taskLedger) follow(r *protocol.TaskRecord, snap protocol.SessionSnapshot, state string, now time.Time) {
	if snap.Archived {
		if r.Outcome == "" && r.Status != protocol.TaskArchived {
			// How it ended shows in what the session was before.
			was := snap
			was.Archived = false
			if s := protocol.TaskStatusOf(protocol.SessionHookState(was)); (s == protocol.TaskDone || s == protocol.TaskFailed) && snap.LastSequence > 0 {
				r.SetStatus(s, protocol.HookSessionState, "", now)
				l.fail(r, snap)
			}
		}
		r.SetStatus(protocol.TaskArchived, protocol.HookSessionState, "", now)
	} else {
		status := protocol.TaskStatusOf(state)
		if (status == protocol.TaskDone || state == protocol.HookStateWaitingInput) && snap.LastSequence == 0 {
			status = protocol.TaskQueued
		}
		r.SetStatus(status, protocol.HookSessionState, "", now)
		l.fail(r, snap)
	}
	if r.Status == protocol.TaskRunning {
		r.Phase = taskPhase(snap, state)
	}
	if r.Status == protocol.TaskNeedsInput {
		r.Needs = taskNeeds(snap)
	}
	if serverID, _, host, moved := protocol.SessionMovedTo(snap); moved && r.ContinuedOn == "" {
		r.ContinuedOn = serverID
		r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.TaskEventForwarded, Detail: host})
	}
}

func (l *taskLedger) fail(r *protocol.TaskRecord, snap protocol.SessionSnapshot) {
	if r.Status == protocol.TaskFailed {
		r.Failure = cmp.Or(protocol.TaskSummary(snap.LastError), r.Failure)
	}
}

// taskPhase is what a running task does at the moment, or what it waits for.
func taskPhase(snap protocol.SessionSnapshot, state string) string {
	switch state {
	case protocol.HookStateWaitingReset:
		return "waiting for the usage limit to reset"
	case protocol.HookStateWaiting:
		w := snap.WaitingOn
		switch {
		case w == nil:
		case w.Lock != "":
			return "waiting for the lock " + w.Lock
		case len(w.SessionIDs) > 0:
			return "waiting for " + strings.Join(w.SessionIDs, ", ")
		case w.Subagents > 0:
			return "waiting for its subagents"
		}
		return string(protocol.ActivityWaiting)
	}
	return string(protocol.SessionActivity(snap))
}

func taskNeeds(snap protocol.SessionSnapshot) []protocol.TaskNeed {
	var out []protocol.TaskNeed
	for _, p := range snap.PendingPermissions {
		out = append(out, protocol.TaskNeed{Kind: "permission", Text: protocol.TaskSummary(cmp.Or(p.Title, p.Command, p.Description, p.ToolName)), Since: p.CreatedAt.UTC()})
	}
	for _, q := range snap.PendingQuestions {
		text := q.Title
		if len(q.Questions) > 0 {
			text = cmp.Or(q.Questions[0].Question, text)
		}
		out = append(out, protocol.TaskNeed{Kind: cmp.Or(q.Kind, "question"), Text: protocol.TaskSummary(text), Since: q.CreatedAt.UTC()})
	}
	slices.SortStableFunc(out, func(a, b protocol.TaskNeed) int { return a.Since.Compare(b.Since) })
	return out
}

// taskLabels are the labels that tie a session to the record of its dispatch, on whatever host it starts. A request with a key gets the same ID each time, so that one sent again after a restart of the daemon goes on with its record.
func (l *taskLedger) taskLabels(req protocol.CreateWorkspaceRequest) map[string]string {
	by := protocol.TaskDispatcher{Kind: string(req.CreatedBy), HostName: l.name}
	if req.CallerSessionID != "" {
		by.Kind, by.SessionID = protocol.TaskBySession, req.CallerSessionID
	}
	if s := req.InitialSession; s != nil && s.Labels[protocol.LabelDispatchedBy] != "" {
		by = protocol.ParseTaskDispatcher(s.Labels[protocol.LabelDispatchedBy])
	}
	id := uuid.New()
	if key := strings.TrimSpace(req.IdempotencyKey); key != "" {
		id = uuid.NewSHA1(uuid.NameSpaceOID, []byte(l.serverID+"\x00"+key))
	}
	return map[string]string{protocol.LabelTaskID: "tk-" + strings.ReplaceAll(id.String(), "-", "")[:16], protocol.LabelDispatchedBy: by.Label()}
}

// labelTask adds labels to the session req asks for.
func labelTask(req *protocol.CreateWorkspaceRequest, labels map[string]string) {
	if req.InitialSession == nil || len(labels) == 0 {
		return
	}
	cfg := *req.InitialSession
	cfg.Labels = maps.Clone(cfg.Labels)
	if cfg.Labels == nil {
		cfg.Labels = map[string]string{}
	}
	maps.Copy(cfg.Labels, labels)
	req.InitialSession = &cfg
}

// dispatch records work before it has a session, by the labels that taskLabels made. It returns the ID, or "" for work without them.
func (l *taskLedger) dispatch(req protocol.CreateWorkspaceRequest) string {
	if req.InitialSession == nil || req.InitialSession.Labels[protocol.LabelTaskID] == "" {
		return ""
	}
	cfg, labels := req.InitialSession, req.InitialSession.Labels
	id := labels[protocol.LabelTaskID]
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok, err := l.d.store.TaskRecord(l.serverID, id)
	if err != nil || ok && r.SessionID != "" {
		return id
	}
	now := time.Now().UTC()
	if !ok {
		r = protocol.TaskRecord{ID: id, CreatedAt: now}
	}
	r.DispatchedBy = protocol.ParseTaskDispatcher(labels[protocol.LabelDispatchedBy])
	r.DispatchedBy.HostName = ""
	r.Key = labels[protocol.LabelTaskKey]
	r.Title, r.Prompt = cmp.Or(cfg.Title, req.Title, protocol.DeriveSessionTitle(req.InitialPrompt)), protocol.TaskSummary(req.InitialPrompt)
	r.Provider, r.Model, r.Branch = cfg.Provider, cfg.Model, req.BranchName
	r.SetStatus(protocol.TaskQueued, protocol.TaskEventDispatched, "", now)
	r.UpdatedAt = now
	l.save(r)
	return id
}

// settle records how the dispatch of a task ended. The record of a session here is then kept by record, and that of one on another host by that host.
func (l *taskLedger) settle(id string, res protocol.CreateWorkspaceResponse, err error) {
	if id == "" {
		return
	}
	if err == nil && res.Session != nil && res.Host == nil {
		l.change(res.Session.ID, taskEventDelay, nil)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok, rerr := l.d.store.TaskRecord(l.serverID, id)
	if rerr != nil || !ok || r.SessionID != "" {
		return
	}
	now := time.Now().UTC()
	switch {
	case err != nil:
		r.Failure = protocol.TaskSummary(err.Error())
		r.SetStatus(protocol.TaskFailed, protocol.TaskEventDispatched, r.Failure, now)
	case res.Session == nil:
		r.Failure = "the workspace was created without a session"
		r.SetStatus(protocol.TaskFailed, protocol.TaskEventDispatched, r.Failure, now)
	default:
		r.SessionID, r.WorkspaceID, r.ContinuedOn = res.Session.ID, res.Workspace.ID, res.Host.ServerID
		r.SetStatus(protocol.TaskRunning, protocol.TaskEventForwarded, res.Host.Name, now)
	}
	r.UpdatedAt = now
	l.save(r)
}

// findRollouts looks which merged pull requests of Kaji's own repository the running build carries.
func (l *taskLedger) findRollouts() {
	if build := BuildCommit(); build != "" && !strings.HasSuffix(build, "-dirty") {
		l.findRolloutsIn(build, Version, "https://github.com/"+backendrelease.Repository+"/")
	}
}

func (l *taskLedger) findRolloutsIn(build, version, repository string) {
	l.rolloutMu.Lock()
	defer l.rolloutMu.Unlock()
	records, err := l.d.store.OwnTaskRecords(l.serverID)
	if err != nil {
		l.d.logger().Warn("task ledger: read records", "error", err)
		return
	}
	waits := func(p protocol.TaskPullRequest) bool {
		return p.Rollout == nil && p.MergeCommit != "" && strings.HasPrefix(p.URL, repository)
	}
	fetched := map[string]bool{}
	for _, r := range records {
		if l.stopped.Err() != nil {
			return
		}
		if !slices.ContainsFunc(r.PullRequests, waits) {
			continue
		}
		dir := l.checkoutOf(r)
		if dir == "" {
			continue
		}
		if root, _ := l.d.git.MainRepoRoot(l.stopped, dir); !fetched[root] {
			fetched[root] = true
			if err := l.d.git.FetchReleases(l.stopped, dir); err != nil {
				l.d.logger().Info("task ledger: releases could not be fetched", "error", err)
			}
		}
		carried := map[string]string{}
		for _, p := range r.PullRequests {
			if waits(p) {
				if tag, ok := l.d.git.ReleaseWith(l.stopped, dir, p.MergeCommit, build); ok {
					carried[p.URL] = cmp.Or(strings.TrimPrefix(tag, "v"), version)
				}
			}
		}
		if len(carried) > 0 {
			l.update(r.ID, func(r *protocol.TaskRecord, now time.Time) {
				for i := range r.PullRequests {
					p := &r.PullRequests[i]
					if v := carried[p.URL]; v != "" && p.Rollout == nil {
						p.Rollout = &protocol.TaskRollout{Version: v, SeenAt: now}
						r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.TaskEventRolledOut, Detail: v})
					}
				}
			})
		}
	}
}

// checkoutOf is a folder of the task's repository that is still there: its worktree can be gone.
func (l *taskLedger) checkoutOf(r protocol.TaskRecord) string {
	dirs := []string{r.Worktree}
	if ws, ok, err := l.d.store.GetWorkspace(r.WorkspaceID); err == nil && ok {
		dirs = append(dirs, ws.OriginalWorkDir)
		if p, ok, err := l.d.store.GetProject(ws.ProjectID); err == nil && ok {
			dirs = append(dirs, p.Path)
		}
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	return ""
}

// update changes one of the daemon's own records.
func (l *taskLedger) update(id string, fn func(r *protocol.TaskRecord, now time.Time)) (protocol.TaskRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok, err := l.d.store.TaskRecord(l.serverID, id)
	if err != nil {
		return r, err
	}
	if !ok {
		return r, errTaskNotFound(id)
	}
	now := time.Now().UTC()
	fn(&r, now)
	r.UpdatedAt = now
	l.save(r)
	return r, nil
}
