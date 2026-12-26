//go:build !js

package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// lockTask waits until nothing else is done to the task key.
func (c *controlCenter) lockTask(ctx context.Context, key string) (unlock func(), err error) {
	l := c.taskLock(key)
	select {
	case l <- struct{}{}:
		return func() { <-l }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *controlCenter) taskLock(key string) chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.keys[key]
	if l == nil {
		l = make(chan struct{}, 1)
		c.keys[key] = l
	}
	return l
}

func (c *controlCenter) task(key string) (store.ControlTask, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.tasks[key]
	return t, ok
}

func (c *controlCenter) setTaskLocked(t store.ControlTask) {
	if prev, ok := c.tasks[t.Key]; ok && prev.SessionID != "" {
		k := [2]string{prev.ServerID, prev.SessionID}
		if c.taskBySession[k] == t.Key {
			delete(c.taskBySession, k)
		}
	}
	c.tasks[t.Key] = t
	if t.SessionID != "" {
		c.taskBySession[[2]string{t.ServerID, t.SessionID}] = t.Key
	}
	c.taskOrderValid = false
}

func (c *controlCenter) deleteTaskLocked(key string) {
	if prev, ok := c.tasks[key]; ok && prev.SessionID != "" {
		k := [2]string{prev.ServerID, prev.SessionID}
		if c.taskBySession[k] == key {
			delete(c.taskBySession, k)
		}
	}
	delete(c.tasks, key)
	c.taskOrderValid = false
}

func (c *controlCenter) rebuildHostServerIndexLocked() {
	clear(c.hostByServerID)
	for _, h := range c.hosts {
		if h.serverID != "" {
			c.hostByServerID[h.serverID] = h
		}
	}
}

// taskOfLocked is the key of the task a session is bound to, or empty.
func (c *controlCenter) taskOfLocked(serverID, sessionID string) string {
	if sessionID == "" {
		return ""
	}
	if key, ok := c.taskBySession[[2]string{serverID, sessionID}]; ok {
		return key
	}
	// Fallback if tasks were populated directly in tests without setTaskLocked.
	if len(c.taskBySession) == 0 && len(c.tasks) > 0 {
		for key, t := range c.tasks {
			if t.SessionID != "" {
				c.taskBySession[[2]string{t.ServerID, t.SessionID}] = key
			}
		}
		return c.taskBySession[[2]string{serverID, sessionID}]
	}
	return ""
}

func (c *controlCenter) taskKeyOf(serverID, sessionID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.taskOfLocked(serverID, sessionID)
}

func (c *controlCenter) hostOfLocked(serverID string) *controlHost {
	if serverID == c.local.serverID {
		return c.local
	}
	if serverID == "" {
		return nil
	}
	if h, ok := c.hostByServerID[serverID]; ok {
		return h
	}
	// Fallback if hosts were populated directly in tests without hostsChanged.
	if len(c.hostByServerID) == 0 && len(c.hosts) > 0 {
		c.rebuildHostServerIndexLocked()
		return c.hostByServerID[serverID]
	}
	return nil
}

// saveTask stores t. The events of its session may be ahead of the snapshot t was made from, so they decide its state.
func (c *controlCenter) saveTask(t store.ControlTask) (protocol.ControlTask, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if h := c.hostOfLocked(t.ServerID); h != nil {
		t.HostName = h.name
		if s, ok := h.sessions[t.SessionID]; ok {
			t.State = s.State
		}
	}
	if err := c.d.store.SaveControlTask(t); err != nil {
		return protocol.ControlTask{}, err
	}
	c.setTaskLocked(t)
	if t.ServerID == c.local.serverID {
		c.d.tasks.touch(t.SessionID)
	}
	return c.taskViewLocked(t, time.Now()), nil
}

func (c *controlCenter) setTaskStateLocked(key, state string) {
	t := c.tasks[key]
	if t.State == state {
		return
	}
	t.State = state
	c.setTaskLocked(t)
	if err := c.d.store.SaveControlTask(t); err != nil {
		c.d.logger().Warn("control center: save task", "task", key, "error", err)
	}
	if state == protocol.HookStateArchived {
		// The session may have moved to another host.
		go c.refreshTask(c.stopped, key)
	}
}

// syncTasksLocked takes the states of the tasks on h from its sessions, which are complete.
func (c *controlCenter) syncTasksLocked(h *controlHost) {
	for key, t := range c.tasks {
		if t.SessionID != "" && t.ServerID == h.serverID {
			c.setTaskStateLocked(key, cmp.Or(h.sessions[t.SessionID].State, protocol.HookStateArchived))
		}
	}
}

func (c *controlCenter) rebuildTaskOrderLocked() {
	type orderEntry struct {
		key string
		at  time.Time
	}
	entries := make([]orderEntry, 0, len(c.tasks))
	for key, t := range c.tasks {
		entries = append(entries, orderEntry{key: key, at: t.RegisteredAt})
	}
	slices.SortFunc(entries, func(a, b orderEntry) int {
		return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.key, b.key))
	})
	if cap(c.taskOrder) < len(entries) {
		c.taskOrder = make([]string, len(entries))
	} else {
		c.taskOrder = c.taskOrder[:len(entries)]
	}
	for i, e := range entries {
		c.taskOrder[i] = e.key
	}
	c.taskOrderValid = true
	c.taskOrderCount = len(c.tasks)
}

// taskListLocked lists the tasks that are not archived, oldest first.
func (c *controlCenter) taskListLocked() []protocol.ControlTask {
	n := len(c.tasks)
	if n == 0 {
		return []protocol.ControlTask{}
	}
	if !c.taskOrderValid || c.taskOrderCount != n {
		c.rebuildTaskOrderLocked()
	}
	out := make([]protocol.ControlTask, 0, n)
	var now time.Time
	hasNow := false
	needFallback := false
	var prevAt time.Time
	var prevKey string
	hasPrev := false

	for _, key := range c.taskOrder {
		t, ok := c.tasks[key]
		if !ok {
			needFallback = true
			break
		}
		if hasPrev {
			if cmp.Or(prevAt.Compare(t.RegisteredAt), cmp.Compare(prevKey, t.Key)) > 0 {
				needFallback = true
				break
			}
		}
		prevAt, prevKey, hasPrev = t.RegisteredAt, t.Key, true
		if t.Pending != nil || t.State != protocol.HookStateArchived {
			if !hasNow && (t.ETA != nil || (t.Pending != nil && t.Pending.ETA != nil)) {
				now = time.Now()
				hasNow = true
			}
			out = append(out, c.taskViewLocked(t, now))
		}
	}
	if needFallback {
		c.rebuildTaskOrderLocked()
		out = out[:0]
		for _, key := range c.taskOrder {
			t := c.tasks[key]
			if t.Pending != nil || t.State != protocol.HookStateArchived {
				if !hasNow && (t.ETA != nil || (t.Pending != nil && t.Pending.ETA != nil)) {
					now = time.Now()
					hasNow = true
				}
				out = append(out, c.taskViewLocked(t, now))
			}
		}
	}
	return out
}

func (c *controlCenter) taskViewLocked(t store.ControlTask, now time.Time) protocol.ControlTask {
	out := protocol.ControlTask{
		Key: t.Key, Title: t.Title, ServerID: t.ServerID, HostName: t.HostName, SessionID: t.SessionID,
		State: t.State, RegisteredAt: t.RegisteredAt, ETA: t.ETA,
	}
	if t.Pending != nil {
		out.Pending, out.Title, out.ETA = true, cmp.Or(t.Pending.Title, t.Title), cmp.Or(t.Pending.ETA, t.ETA)
	}
	if t.SessionID != "" {
		h := c.hostOfLocked(t.ServerID)
		out.HostOffline = h == nil || !h.online
		if h != nil {
			out.HostID, out.HostName = h.id, h.name
		}
	}
	done := protocol.SessionStateFinished(t.State)
	out.Overdue = out.ETA != nil && now.After(*out.ETA) && (out.Pending || !done)
	return out
}

// refreshTasks asks the hosts about the tasks that are done: a session that moved to another host stays behind as done, without an event that says so.
func (c *controlCenter) refreshTasks(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, controlRefreshTimeout)
	defer cancel()
	c.mu.Lock()
	var keys []string
	for key, t := range c.tasks {
		if h := c.hostOfLocked(t.ServerID); t.State == protocol.HookStateDone && h != nil && h.online {
			keys = append(keys, key)
		}
	}
	c.mu.Unlock()
	var g errgroup.Group
	g.SetLimit(8)
	for _, key := range keys {
		g.Go(func() error { c.refreshTask(ctx, key); return nil })
	}
	_ = g.Wait()
}

// refreshTask rebinds a task whose session moved. It leaves a task alone that is being registered.
func (c *controlCenter) refreshTask(ctx context.Context, key string) {
	l := c.taskLock(key)
	select {
	case l <- struct{}{}:
	default:
		return
	}
	defer func() { <-l }()
	last, ok := c.task(key)
	if !ok || last.SessionID == "" {
		return
	}
	t, _, err := c.follow(ctx, last)
	if err != nil || t.SessionID == last.SessionID && t.State == last.State {
		return
	}
	if _, err := c.saveTask(t); err != nil {
		c.d.logger().Warn("control center: save task", "task", key, "error", err)
	}
}

// follow asks the host of t's session about it, and the host it moved to if it did. It reports whether there still is a session to work on the task; with an error that is unknown.
func (c *controlCenter) follow(ctx context.Context, t store.ControlTask) (_ store.ControlTask, exists bool, err error) {
	// A session can have moved more than once, and back.
	for range 8 {
		snap, found, err := c.fetchSession(ctx, t.ServerID, t.SessionID)
		if err != nil {
			return t, true, err
		}
		if !found {
			t.State = protocol.HookStateArchived
			return t, false, nil
		}
		serverID, sessionID, hostName, moved := protocol.SessionMovedTo(snap)
		if !moved {
			t.State = protocol.SessionHookState(snap)
			// A session the daemon archived because it was finished still is the one that did the work.
			return t, !snap.Archived || snap.Finish != nil && snap.Finish.AutoArchived, nil
		}
		t.ServerID, t.SessionID, t.HostName, t.State = serverID, sessionID, hostName, ""
	}
	return t, true, errors.New("the session moved too often to follow it")
}

func (c *controlCenter) fetchSession(ctx context.Context, serverID, sessionID string) (snap protocol.SessionSnapshot, found bool, err error) {
	if serverID == c.local.serverID {
		snap, found = c.d.sessions.Get(sessionID)
		return snap, found, nil
	}
	ctx, cancel := context.WithTimeout(ctx, controlWatchTimeout)
	defer cancel()
	err = c.d.conn.links.Call(ctx, serverID, protocol.MsgFetchSessionReq, map[string]string{"sessionId": sessionID}, &snap)
	if err != nil && strings.Contains(err.Error(), "session not found") {
		return snap, false, nil
	}
	return snap, err == nil, err
}

// register registers a task. While its key has a session that nobody archived, that one is the answer and nothing starts, whatever its state; so it is too while the host of the session cannot be asked.
func (c *controlCenter) register(ctx context.Context, client *wsClient, req protocol.ControlTaskRegisterRequest) (res protocol.ControlTaskRegisterResponse, err error) {
	key, err := protocol.NormalizeControlTaskKey(req.Key)
	if err != nil {
		return res, err
	}
	req.Title = strings.TrimSpace(req.Title)
	switch {
	case req.SessionID != "" && req.Workspace != nil:
		return res, errors.New("name either the session of the task or the workspace to create for it")
	case req.Workspace != nil && req.Workspace.InitialSession == nil:
		return res, errors.New("the workspace of a task needs an initial session")
	}
	unlock, err := c.lockTask(ctx, key)
	if err != nil {
		return res, err
	}
	defer unlock()
	t, known := c.task(key)
	if known && !req.Override {
		if t.Pending != nil {
			if req.SessionID != "" {
				return res, fmt.Errorf("an earlier start of task %q did not finish; override it to bind a session", key)
			}
			p := *t.Pending
			p.Title, p.ETA = cmp.Or(req.Title, p.Title), cmp.Or(req.ETA, p.ETA)
			t.Pending = &p
			res.Task, err = c.startTask(ctx, client, t)
			return res, err
		}
		next, exists, ferr := c.follow(ctx, t)
		if ferr != nil {
			c.d.logger().Warn("control center: the session of a task could not be checked", "task", key, "error", ferr)
		}
		if exists {
			next.Title, next.ETA = cmp.Or(req.Title, next.Title), cmp.Or(req.ETA, next.ETA)
			res.Existing = true
			res.Task, err = c.saveTask(next)
			return res, err
		}
	}
	switch {
	case req.SessionID != "":
		// Like placement, a client that may not manage this daemon may not use its links.
		res.Task, err = c.bindTask(ctx, key, req, client.permissions().has(protocol.PermDaemonManage))
	case req.Workspace != nil:
		if !known {
			t = store.ControlTask{Key: key, RegisteredAt: time.Now().UTC()}
		}
		ws := *req.Workspace
		ws.Title = cmp.Or(ws.Title, req.Title)
		ws.Subscribe, ws.Reservation = false, ""
		ws = c.d.applyIssuePrompt(ctx, ws)
		ws.IdempotencyKey = "control-" + uuid.NewString()
		ws.CreatedBy = workspaceCreator(client)
		labels := c.d.tasks.taskLabels(ws)
		labels[protocol.LabelTaskKey] = key
		labelTask(&ws, labels)
		t.Pending = &store.ControlTaskCreation{Request: ws, CreatedBy: ws.CreatedBy, Title: req.Title, ETA: req.ETA}
		res.Task, err = c.startTask(ctx, client, t)
	default:
		err = fmt.Errorf("task %q has no session yet; name one or the workspace to create", key)
	}
	return res, err
}

// bindTask gives the task to a session that exists.
func (c *controlCenter) bindTask(ctx context.Context, key string, req protocol.ControlTaskRegisterRequest, links bool) (protocol.ControlTask, error) {
	t := store.ControlTask{Key: key, Title: req.Title, ETA: req.ETA, SessionID: req.SessionID, RegisteredAt: time.Now().UTC()}
	if _, ok := c.d.sessions.Get(req.SessionID); ok {
		t.ServerID = c.local.serverID
	} else if links {
		c.mu.Lock()
		for _, h := range c.hosts {
			if _, ok := h.sessions[req.SessionID]; ok {
				t.ServerID, t.HostName = h.serverID, h.name
			}
		}
		c.mu.Unlock()
	}
	if t.ServerID == "" {
		return protocol.ControlTask{}, fmt.Errorf("neither this daemon nor a connected host has a session %s", req.SessionID)
	}
	t, exists, err := c.follow(ctx, t)
	if err != nil {
		return protocol.ControlTask{}, err
	}
	if !exists {
		return protocol.ControlTask{}, fmt.Errorf("session %s is archived", req.SessionID)
	}
	c.mu.Lock()
	other := c.taskOfLocked(t.ServerID, t.SessionID)
	c.mu.Unlock()
	if other != "" && other != key {
		return protocol.ControlTask{}, fmt.Errorf("session %s already works on task %q", t.SessionID, other)
	}
	return c.saveTask(t)
}

// startTask runs the pending creation of t. It saves t first, so that a creation whose outcome was lost, to a dropped link or a restart, is taken up again instead of being started a second time.
func (c *controlCenter) startTask(ctx context.Context, client *wsClient, t store.ControlTask) (protocol.ControlTask, error) {
	if _, err := c.saveTask(t); err != nil {
		return protocol.ControlTask{}, err
	}
	p := *t.Pending
	req := p.Request
	req.CreatedBy = p.CreatedBy
	create := c.d.createWorkspaceTask
	if req.Placement != nil {
		create = c.d.placeWorkspace
	}
	// A caller that hangs up does not cut the creation off from its task.
	res, err := create(context.WithoutCancel(ctx), client, req)
	if err == nil && res.Session == nil {
		err = errors.New("the workspace was created without a session")
	}
	if err != nil {
		if !c.leftNothing(req, res) {
			return protocol.ControlTask{}, fmt.Errorf("%w; registering task %q again continues this attempt, and overriding it starts over", err, t.Key)
		}
		return protocol.ControlTask{}, errors.Join(err, c.dropCreation(t))
	}
	done := store.ControlTask{
		Key: t.Key, Title: p.Title, ETA: p.ETA, RegisteredAt: time.Now().UTC(),
		ServerID: c.local.serverID, SessionID: res.Session.ID, State: protocol.SessionHookState(*res.Session),
	}
	if res.Host != nil {
		done.ServerID, done.HostName = res.Host.ServerID, res.Host.Name
	}
	return c.saveTask(done)
}

// leftNothing reports whether a failed creation is known to have left no workspace and no session anywhere.
func (c *controlCenter) leftNothing(req protocol.CreateWorkspaceRequest, res protocol.CreateWorkspaceResponse) bool {
	if req.Placement != nil {
		// What another host did is not known here.
		if r, ok, err := c.d.store.GetPlacementReceipt(req.IdempotencyKey); err != nil || ok && r.HostID != "" {
			return false
		}
	}
	s := res.Creation
	return s == nil || !s.OutcomeUnknown && s.Workspace == nil && s.Session == nil
}

// dropCreation frees the key of a task without a session, and leaves one that was overridden with the session it had.
func (c *controlCenter) dropCreation(t store.ControlTask) error {
	if t.SessionID != "" {
		t.Pending = nil
		_, err := c.saveTask(t)
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deleteTaskLocked(t.Key)
	return c.d.store.DeleteControlTask(t.Key)
}
