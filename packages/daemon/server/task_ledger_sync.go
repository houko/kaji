//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	taskSyncPage    = 200
	taskSyncTimeout = 30 * time.Second
	// taskSyncInterval is how often the records of a host are read without a word from it.
	taskSyncInterval = 5 * time.Minute
	taskSyncRetry    = 10 * time.Second
	// taskSyncPause gathers the changes of a busy host into one read.
	taskSyncPause = time.Second
)

// taskLedgerHost is a connected host whose records are copied.
type taskLedgerHost struct {
	protocol.TaskHost
	// cli is the link being followed, nil while the host is offline; cancel ends that.
	cli    *client.Client
	cancel context.CancelFunc
	poke   chan struct{}
}

func (l *taskLedger) closeSync() {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	for _, h := range l.hosts {
		if h.cancel != nil {
			h.cancel()
		}
	}
}

// hostsChanged follows the host links: the records of a host whose link came up are read.
func (l *taskLedger) hostsChanged() {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	if l.stopped.Err() != nil {
		return
	}
	list, err := l.d.listHosts()
	if err != nil {
		l.d.logger().Warn("task ledger: list hosts", "error", err)
		return
	}
	// The same daemon may be saved under several addresses; the one that is connected counts.
	slices.SortStableFunc(list, func(a, b protocol.ConnectedHost) int { return cmp.Compare(offlineRank(a), offlineRank(b)) })
	seen, kept := map[string]bool{l.serverID: true}, map[string]bool{}
	for _, ch := range list {
		if ch.Disabled || ch.ServerID != "" && seen[ch.ServerID] {
			continue
		}
		seen[ch.ServerID], kept[ch.ID] = true, true
		h := l.hosts[ch.ID]
		if h == nil {
			h = &taskLedgerHost{poke: make(chan struct{}, 1)}
			l.hosts[ch.ID] = h
		}
		h.HostID, h.ServerID, h.Name = ch.ID, ch.ServerID, cmp.Or(ch.Name, ch.ID)
		cli, _, err := l.d.conn.links.Client(ch.ID)
		if err != nil {
			cli = nil
		}
		h.Online = cli != nil
		if ch.ServerID == "" {
			cli = nil
		}
		if cli == h.cli {
			if cli == nil {
				h.Error = cmp.Or(ch.Error, h.Error)
			}
			continue
		}
		if h.cancel != nil {
			h.cancel()
			h.cancel = nil
		}
		h.cli, h.Error = cli, ch.Error
		if cli != nil {
			var ctx context.Context
			ctx, h.cancel = context.WithCancel(l.stopped)
			go l.copyFrom(ctx, h, cli, ch.ServerID)
		}
	}
	for id, h := range l.hosts {
		if !kept[id] {
			if h.cancel != nil {
				h.cancel()
			}
			delete(l.hosts, id)
		}
	}
}

// hostTasksChanged hears that a connected host has news.
func (l *taskLedger) hostTasksChanged(hostID string) {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	if h := l.hosts[hostID]; h != nil {
		select {
		case h.poke <- struct{}{}:
		default:
		}
	}
}

// copyFrom keeps the copies of a host's records up to date until its link is lost.
func (l *taskLedger) copyFrom(ctx context.Context, h *taskLedgerHost, cli *client.Client, serverID string) {
	for {
		err := l.pull(ctx, cli, serverID)
		if ctx.Err() != nil {
			return
		}
		old := protocol.IsUnsupportedRPCError(err)
		l.syncMu.Lock()
		if h.cli == cli {
			switch {
			case old:
				h.Error = "runs an older Kaji that keeps no task records; update it"
			case err != nil:
				h.Error = "its task records cannot be read: " + err.Error()
			default:
				now := time.Now().UTC()
				h.SyncedAt, h.Error = &now, ""
			}
		}
		l.syncMu.Unlock()
		if old {
			return
		}
		wait := taskSyncInterval
		if err != nil {
			wait = taskSyncRetry
		}
		select {
		case <-ctx.Done():
			return
		case <-h.poke:
			select {
			case <-ctx.Done():
				return
			case <-time.After(taskSyncPause):
			}
		case <-time.After(wait):
		}
	}
}

// pull copies the records that changed since the newest one that is here.
func (l *taskLedger) pull(ctx context.Context, cli *client.Client, serverID string) error {
	after, err := l.d.store.TaskRevision(serverID)
	if err != nil {
		return err
	}
	for {
		call, cancel := context.WithTimeout(ctx, taskSyncTimeout)
		var page protocol.TaskSyncResponse
		err := cli.Call(call, protocol.MsgTaskSyncReq, protocol.TaskSyncRequest{After: after}, &page)
		cancel()
		if err != nil {
			return err
		}
		if err := l.d.store.CopyTaskRecords(serverID, page.Records, page.Revisions); err != nil {
			return err
		}
		if !page.More || len(page.Revisions) == 0 {
			return nil
		}
		next := page.Revisions[len(page.Revisions)-1]
		if next <= after {
			return errors.New("it repeats its task records")
		}
		after = next
	}
}

// syncPage answers a daemon that copies the records of this one. It is told of changes from now on, before the page is read, so that none falls in between.
func (l *taskLedger) syncPage(c *wsClient, req protocol.TaskSyncRequest) (res protocol.TaskSyncResponse, err error) {
	l.syncMu.Lock()
	l.watchers[c] = struct{}{}
	l.syncMu.Unlock()
	res.Records, res.Revisions, err = l.d.store.TaskRecordsAfter(l.serverID, req.After, taskSyncPage)
	res.More = len(res.Records) == taskSyncPage
	return res, err
}

// announce tells the daemons that copy the records of this one to read them again.
func (l *taskLedger) announce() {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	if len(l.watchers) == 0 {
		return
	}
	msg, err := marshalSessionEvent(protocol.MsgTasksChangedEvent, struct{}{})
	if err != nil {
		return
	}
	for c := range l.watchers {
		c.mu.Lock()
		gone := c.closed
		c.mu.Unlock()
		if gone {
			delete(l.watchers, c)
			continue
		}
		c.enqueue(websocket.MessageText, msg)
	}
}

func errTaskNotFound(id string) error { return fmt.Errorf("no task %q in the ledger", id) }

// hostList says how current the copies are, this daemon first.
func (l *taskLedger) hostList() []protocol.TaskHost {
	now := time.Now().UTC()
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	out := make([]protocol.TaskHost, 0, len(l.hosts)+1)
	for _, h := range l.hosts {
		out = append(out, h.TaskHost)
	}
	slices.SortFunc(out, func(a, b protocol.TaskHost) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.HostID, b.HostID))
	})
	return append([]protocol.TaskHost{{ServerID: l.serverID, Name: l.name, Online: true, SyncedAt: &now}}, out...)
}

// all returns the records of the fleet, one for each task, the last changed first.
func (l *taskLedger) all() ([]protocol.TaskRecord, []protocol.TaskHost, error) {
	records, err := l.d.store.TaskRecords()
	if err != nil {
		return nil, nil, err
	}
	hosts := l.hostList()
	byServer := make(map[string]protocol.TaskHost, len(hosts))
	for _, h := range hosts {
		if h.ServerID != "" {
			byServer[h.ServerID] = h
		}
	}
	now := time.Now()
	records = mergeTaskRecords(records)
	for i := range records {
		r := &records[i]
		at := r.ServerID
		if r.ContinuedOn != "" {
			at = r.ContinuedOn
		}
		h, known := byServer[at]
		if known {
			r.HostName = h.Name
		}
		r.HostOffline = !known || !h.Online
		if r.Key == "" {
			r.Key = l.d.control.taskKeyOf(r.ServerID, r.SessionID)
		}
		for n := range r.Needs {
			// The clock of a host can be ahead.
			r.Needs[n].AgeSeconds = int64(max(0, now.Sub(r.Needs[n].Since)) / time.Second)
		}
	}
	slices.SortFunc(records, func(a, b protocol.TaskRecord) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.ID, b.ID))
	})
	return records, hosts, nil
}

// mergeTaskRecords leaves out the records of daemons that sent a task on, once the one that has it now has a record of its own, which takes over what only the first one knows.
func mergeTaskRecords(records []protocol.TaskRecord) []protocol.TaskRecord {
	rank := func(r *protocol.TaskRecord) int {
		switch {
		case r.ContinuedOn != "":
			return 1
		case r.SessionID == "":
			return 0
		}
		return 2
	}
	best := make(map[string]int, len(records))
	for i := range records {
		r := &records[i]
		j, ok := best[r.ID]
		if !ok || cmp.Or(cmp.Compare(rank(r), rank(&records[j])), r.UpdatedAt.Compare(records[j].UpdatedAt)) > 0 {
			best[r.ID] = i
		}
	}
	out := make([]protocol.TaskRecord, 0, len(best))
	for i := range records {
		r := &records[i]
		w := &records[best[r.ID]]
		if r == w || rank(r) == 2 {
			continue
		}
		w.Key = cmp.Or(w.Key, r.Key)
		if w.DispatchedBy.Kind == "" {
			w.DispatchedBy = r.DispatchedBy
		}
		if w.Acceptance == nil {
			w.Acceptance = r.Acceptance
		}
		if r.CreatedAt.Before(w.CreatedAt) {
			w.CreatedAt = r.CreatedAt
		}
	}
	for i := range records {
		// Two sessions with an ID of their own are two tasks, whatever the ID.
		if best[records[i].ID] == i || rank(&records[i]) == 2 {
			out = append(out, records[i])
		}
	}
	return out
}

func (l *taskLedger) list(req protocol.TaskListRequest) (protocol.TaskListResponse, error) {
	res := protocol.TaskListResponse{Tasks: []protocol.TaskRecord{}}
	for i, s := range req.Statuses {
		status, err := protocol.ParseTaskStatus(s)
		if err != nil {
			return res, err
		}
		req.Statuses[i] = status
	}
	if req.Limit < 0 {
		return res, errors.New("the limit must not be negative")
	}
	limit := min(cmp.Or(req.Limit, protocol.DefaultTaskListLimit), protocol.MaxTaskListLimit)
	records, hosts, err := l.all()
	if err != nil {
		return res, err
	}
	res.Hosts = hosts
	servers := map[string]bool{}
	for _, want := range req.Hosts {
		known := false
		for _, h := range hosts {
			if strings.EqualFold(h.Name, want) || h.ServerID != "" && h.ServerID == want || h.HostID != "" && h.HostID == want {
				known, servers[h.ServerID] = true, true
			}
		}
		// Records outlive the connection to their host.
		for _, r := range records {
			if r.ServerID == want || strings.EqualFold(r.HostName, want) {
				known, servers[cmp.Or(r.ContinuedOn, r.ServerID)] = true, true
			}
		}
		if !known {
			return res, fmt.Errorf("no host %q is connected or has a task in the ledger", want)
		}
	}
	for _, r := range records {
		if len(req.Statuses) > 0 && !slices.Contains(req.Statuses, r.Status) ||
			len(req.Hosts) > 0 && !servers[cmp.Or(r.ContinuedOn, r.ServerID)] ||
			req.Since != nil && r.UpdatedAt.Before(*req.Since) {
			continue
		}
		res.Total++
		if len(res.Tasks) < limit {
			r.History = nil
			res.Tasks = append(res.Tasks, r)
		}
	}
	return res, nil
}

// get finds a task by its ID, its key, its session or the beginning of its ID.
func (l *taskLedger) get(ref string) (protocol.TaskRecord, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return protocol.TaskRecord{}, errors.New("a task ID is required")
	}
	records, _, err := l.all()
	if err != nil {
		return protocol.TaskRecord{}, err
	}
	for _, match := range []func(r protocol.TaskRecord) bool{
		func(r protocol.TaskRecord) bool { return r.ID == ref || r.SessionID == ref },
		func(r protocol.TaskRecord) bool { return r.Key == ref },
		func(r protocol.TaskRecord) bool { return strings.HasPrefix(r.ID, ref) },
	} {
		var found []protocol.TaskRecord
		for _, r := range records {
			if match(r) {
				found = append(found, r)
			}
		}
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0], nil
		}
		var names []string
		for _, r := range found[:min(len(found), 10)] {
			names = append(names, fmt.Sprintf("%s (session %s on %s)", r.ID, cmp.Or(r.SessionID, "none"), r.HostName))
		}
		return protocol.TaskRecord{}, fmt.Errorf("%q means %d tasks: %s", ref, len(found), strings.Join(names, ", "))
	}
	return protocol.TaskRecord{}, errTaskNotFound(ref)
}

// accept records an acceptance check with the daemon that has the record, so that every copy gets it. links says whether the caller may use this daemon's links.
func (l *taskLedger) accept(ctx context.Context, req protocol.TaskAcceptRequest, links bool) (protocol.TaskRecord, error) {
	if err := req.Normalize(); err != nil {
		return protocol.TaskRecord{}, err
	}
	set := func(r *protocol.TaskRecord, now time.Time) {
		r.Acceptance = &protocol.TaskAcceptance{Status: req.Status, By: req.By, Note: req.Note, At: now}
		typ := protocol.TaskEventAccepted
		if req.Status == protocol.TaskRejected {
			typ = protocol.TaskEventRejected
		}
		detail := "by " + req.By
		if req.Note != "" {
			detail += ": " + req.Note
		}
		r.AddEvent(protocol.TaskEvent{At: now, Type: typ, Detail: detail})
	}
	if req.ServerID != "" {
		if req.ServerID != l.serverID {
			return protocol.TaskRecord{}, errors.New("the task belongs to another daemon")
		}
		return l.update(req.ID, set)
	}
	r, err := l.get(req.ID)
	if err != nil {
		return r, err
	}
	if r.ServerID == l.serverID {
		return l.update(r.ID, set)
	}
	hosts := l.hostList()
	i := slices.IndexFunc(hosts, func(h protocol.TaskHost) bool { return h.ServerID == r.ServerID })
	if i < 0 {
		// Its host is no longer connected, so this copy is what is left of the task.
		now := time.Now().UTC()
		set(&r, now)
		r.UpdatedAt = now
		return r, l.d.store.ReplaceTaskCopy(r)
	}
	switch {
	case !links:
		return r, errors.New("recording a check for a task of another host needs the daemon.manage permission")
	case !hosts[i].Online:
		return r, fmt.Errorf("the task belongs to %s, which is offline; try again once it is back", hosts[i].Name)
	}
	name, offline := r.HostName, r.HostOffline
	req.ID, req.ServerID = r.ID, r.ServerID
	ctx, cancel := context.WithTimeout(ctx, taskSyncTimeout)
	defer cancel()
	if err := l.d.conn.links.Call(ctx, r.ServerID, protocol.MsgTaskAcceptReq, req, &r); err != nil {
		return r, fmt.Errorf("%s: %w", name, err)
	}
	r.HostName, r.HostOffline = name, offline
	return r, nil
}

// handleTaskRPC serves task.*. A record tells of sessions as well as of hosts, so reading those of the fleet needs both permissions; a daemon that copies them reads this daemon's sessions only.
func (d *Daemon) handleTaskRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	var err error
	if sm.Type != protocol.MsgTaskSyncReq && !client.permissions().has(protocol.PermWorkspaceRead) {
		err = errors.New("the task ledger needs the workspace.read permission")
	}
	switch sm.Type {
	case protocol.MsgTaskListReq:
		var req protocol.TaskListRequest
		var res protocol.TaskListResponse
		if err = cmp.Or(err, json.Unmarshal(sm.Data, &req)); err == nil {
			res, err = d.tasks.list(req)
		}
		d.sendSessionReply(client, protocol.MsgTaskListResp, sm.RequestID, res, err)
	case protocol.MsgTaskGetReq:
		var req protocol.TaskGetRequest
		var res protocol.TaskRecord
		if err = cmp.Or(err, json.Unmarshal(sm.Data, &req)); err == nil {
			res, err = d.tasks.get(req.ID)
		}
		d.sendSessionReply(client, protocol.MsgTaskGetResp, sm.RequestID, res, err)
	case protocol.MsgTaskAcceptReq:
		var req protocol.TaskAcceptRequest
		var res protocol.TaskRecord
		if err = cmp.Or(err, json.Unmarshal(sm.Data, &req)); err == nil {
			res, err = d.tasks.accept(ctx, req, client.permissions().has(protocol.PermDaemonManage))
		}
		d.sendSessionReply(client, protocol.MsgTaskAcceptResp, sm.RequestID, res, err)
	case protocol.MsgTaskSyncReq:
		var req protocol.TaskSyncRequest
		var res protocol.TaskSyncResponse
		if err = json.Unmarshal(sm.Data, &req); err == nil {
			res, err = d.tasks.syncPage(client, req)
		}
		d.sendSessionReply(client, protocol.MsgTaskSyncResp, sm.RequestID, res, err)
	default:
		return false
	}
	return true
}
