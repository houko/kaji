//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Mirroring a workspace of a connected host into a local checkout, once or live while its session works (Amp `amp sync`). The source host packs the workspace with the session-move packer into a staging directory, serves the parts over the host link with the binary file transfer frames, and pushes workspace.mirror.changed to the sessions that subscribed, at most once per protocol.MirrorChangeInterval, from the workspace watcher's debounced touches. The target daemon keeps its mirrors in the store, applies each package on a kaji-mirror/<branch> branch of the local checkout, and pauses instead of overwriting as soon as the checkout differs from what it last applied.

const (
	// mirrorPackageTTL is how long a packed workspace waits for its download before the staging area drops it.
	mirrorPackageTTL = 15 * time.Minute
	// mirrorSyncTimeout bounds one sync: packing, downloading and applying.
	mirrorSyncTimeout = 30 * time.Minute
	// mirrorSendStall bounds how long a part download waits for a socket that stopped draining.
	mirrorSendStall = time.Minute
)

// mirrorPackageParts are the code parts a mirror package may hold; a mirror carries no conversation.
var mirrorPackageParts = []string{protocol.SessionMovePartBundle, protocol.SessionMovePartPatch, protocol.SessionMovePartUntracked}

// --- Source: packages and change notifications ---

// mirrorSources is the source side: the sessions subscribed to each workspace's changes and the packages waiting for download.
type mirrorSources struct {
	mu       sync.Mutex
	subs     map[string]*mirrorSourceSub
	packages map[string]*mirrorPackage
}

type mirrorSourceSub struct {
	root     string
	clients  map[*wsClient]struct{}
	lastFP   string
	lastEmit time.Time
	// timer is the pending change event, nil when none is scheduled.
	timer *time.Timer
}

// mirrorPackage is one packed workspace; its directory goes away once every part was downloaded.
type mirrorPackage struct {
	dir     string
	pending map[string]bool
	created time.Time
}

func (d *Daemon) mirrorPackageDir(id string) string {
	return filepath.Join(d.sessionMoveDir(), "mirror-out", id)
}

func (d *Daemon) handleMirrorRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgWorkspaceMirrorPackageReq:
		var req protocol.WorkspaceMirrorPackageRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceMirrorPackageResp, sm.RequestID, nil, err)
			return true
		}
		pkg, err := d.packWorkspaceMirror(ctx, client, req)
		d.sendSessionReply(client, protocol.MsgWorkspaceMirrorPackageResp, sm.RequestID, pkg, err)
	case protocol.MsgWorkspaceMirrorUnsubscribeReq:
		var req protocol.WorkspaceMirrorUnsubscribeRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceMirrorUnsubscribeResp, sm.RequestID, nil, err)
			return true
		}
		d.unsubscribeWorkspaceMirror(client, req.WorkspaceID)
		d.sendSessionReply(client, protocol.MsgWorkspaceMirrorUnsubscribeResp, sm.RequestID, rawJSONUnsubscribedTrue, nil)
	case protocol.MsgMirrorStartReq:
		var req protocol.MirrorStartRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgMirrorStartResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.startMirror(ctx, req)
		d.sendSessionReply(client, protocol.MsgMirrorStartResp, sm.RequestID, snap, err)
	case protocol.MsgMirrorPauseReq:
		var req protocol.MirrorPauseRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgMirrorPauseResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.pauseMirror(ctx, req)
		d.sendSessionReply(client, protocol.MsgMirrorPauseResp, sm.RequestID, snap, err)
	case protocol.MsgMirrorStopReq:
		var req protocol.MirrorStopRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgMirrorStopResp, sm.RequestID, nil, err)
			return true
		}
		err := d.stopMirror(ctx, req)
		d.sendSessionReply(client, protocol.MsgMirrorStopResp, sm.RequestID, rawJSONStoppedTrue, err)
	case protocol.MsgMirrorListReq:
		d.sendSessionReply(client, protocol.MsgMirrorListResp, sm.RequestID, d.listMirrors(), nil)
	default:
		return false
	}
	return true
}

// mirrorSourceWorkspace resolves the workspace a package request names directly or through its session.
func (d *Daemon) mirrorSourceWorkspace(req protocol.WorkspaceMirrorPackageRequest) (protocol.Workspace, error) {
	id := req.WorkspaceID
	if id == "" && req.SessionID != "" {
		ag, ok := d.sessions.Get(req.SessionID)
		if !ok {
			return protocol.Workspace{}, fmt.Errorf("session %q not found", req.SessionID)
		}
		id = ag.WorkspaceID
	}
	if id == "" {
		return protocol.Workspace{}, errors.New("workspaceId or sessionId is required")
	}
	ws, ok, err := d.store.GetWorkspace(id)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if !ok {
		return protocol.Workspace{}, fmt.Errorf("workspace %q not found", id)
	}
	if ws.Archived {
		return protocol.Workspace{}, fmt.Errorf("workspace %q is archived", id)
	}
	return ws, nil
}

// packWorkspaceMirror answers a package request: the workspace's git state alone for InfoOnly, Unchanged when its fingerprint still matches, or a package of the parts the mirror lacks.
func (d *Daemon) packWorkspaceMirror(ctx context.Context, client *wsClient, req protocol.WorkspaceMirrorPackageRequest) (protocol.WorkspaceMirrorPackage, error) {
	ws, err := d.mirrorSourceWorkspace(req)
	if err != nil {
		return protocol.WorkspaceMirrorPackage{}, err
	}
	pkg := protocol.WorkspaceMirrorPackage{WorkspaceID: ws.ID, WorkspaceTitle: ws.Title}
	gctx, cancel := context.WithTimeout(ctx, sessionMoveGitTimeout)
	defer cancel()
	if req.InfoOnly {
		pkg.Git, err = d.git.MirrorSourceInfo(gctx, ws.Cwd)
		return pkg, err
	}
	// The fingerprint is taken before packing: an edit in between makes the next fingerprint differ, so the mirror fetches again rather than missing it.
	pkg.Fingerprint, err = d.git.WorkingStateHash(gctx, ws.Cwd)
	if err != nil {
		return pkg, err
	}
	if req.Subscribe {
		d.subscribeWorkspaceMirror(client, ws, pkg.Fingerprint)
	}
	if req.SinceFingerprint != "" && req.SinceFingerprint == pkg.Fingerprint {
		pkg.Unchanged = true
		return pkg, nil
	}
	d.sweepMirrorPackages()
	id := "mp-" + uuid.NewString()
	dir := d.mirrorPackageDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return pkg, err
	}
	snap, err := d.git.BuildMoveSnapshot(gctx, ws.Cwd, git.MoveSnapshotOptions{Dir: dir, MaxBytes: protocol.MaxSessionMoveBytes, MaxFiles: protocol.MaxSessionMoveFiles, Have: []string{req.Have}})
	if err != nil {
		_ = os.RemoveAll(dir)
		return pkg, err
	}
	pkg.Git, pkg.Files, pkg.Bytes, pkg.Blockers, pkg.Skipped = snap.Git, snap.Files, snap.Bytes, snap.Blockers, snap.Skipped
	if len(snap.Blockers) > 0 || len(snap.Parts) == 0 {
		_ = os.RemoveAll(dir)
		return pkg, nil
	}
	pkg.PackageID, pkg.Parts = id, snap.Parts
	rec := &mirrorPackage{dir: dir, pending: make(map[string]bool, len(snap.Parts)), created: time.Now()}
	for _, p := range snap.Parts {
		rec.pending[p.Name] = true
	}
	src := &d.mirrorSrc
	src.mu.Lock()
	if src.packages == nil {
		src.packages = make(map[string]*mirrorPackage)
	}
	src.packages[id] = rec
	src.mu.Unlock()
	return pkg, nil
}

// sweepMirrorPackages removes packages that were never fully downloaded, including ones a restart left behind.
func (d *Daemon) sweepMirrorPackages() {
	src := &d.mirrorSrc
	src.mu.Lock()
	for id, p := range src.packages {
		if time.Since(p.created) > mirrorPackageTTL {
			_ = os.RemoveAll(p.dir)
			delete(src.packages, id)
		}
	}
	known := make(map[string]bool, len(src.packages))
	for id := range src.packages {
		known[id] = true
	}
	src.mu.Unlock()
	root := filepath.Join(d.sessionMoveDir(), "mirror-out")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if known[e.Name()] {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > mirrorPackageTTL {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

var mirrorChunkBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, protocol.FileTransferChunkSize)
		return &b
	},
}

// sendMirrorPart streams one part of a package to the session that asked for it, waiting for its socket to drain between chunks so a large part never overflows the outbound buffer.
func (d *Daemon) sendMirrorPart(client *wsClient, streamID uint32, meta protocol.FileBeginMeta) {
	sendErr := func(msg string) {
		client.enqueue(websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpError, streamID, []byte(msg)))
	}
	if !moveIDPattern.MatchString(meta.MirrorPackage) || !slices.Contains(mirrorPackageParts, meta.Path) {
		sendErr("invalid mirror package part")
		return
	}
	src := &d.mirrorSrc
	src.mu.Lock()
	pkg := src.packages[meta.MirrorPackage]
	src.mu.Unlock()
	if pkg == nil {
		sendErr("the mirror package expired; request it again")
		return
	}
	f, err := os.Open(filepath.Join(pkg.dir, meta.Path))
	if err != nil {
		sendErr("the mirror package has no part " + meta.Path)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		sendErr(err.Error())
		return
	}
	begin, _ := json.Marshal(protocol.FileBeginMeta{Path: meta.Path, Size: info.Size(), Direction: "download", MirrorPackage: meta.MirrorPackage})
	client.enqueue(websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpBegin, streamID, begin))
	bufPtr := mirrorChunkBufPool.Get().(*[]byte)
	defer mirrorChunkBufPool.Put(bufPtr)
	buf := *bufPtr
	for {
		n, err := io.ReadFull(f, buf)
		if n > 0 {
			if !client.waitOutboundBelow(protocol.MaxOutboundBufferBytes / 2) {
				return
			}
			client.enqueue(websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpChunk, streamID, buf[:n]))
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			sendErr(err.Error())
			return
		}
	}
	client.enqueue(websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpEnd, streamID, nil))
	src.mu.Lock()
	delete(pkg.pending, meta.Path)
	done := len(pkg.pending) == 0
	if done {
		delete(src.packages, meta.MirrorPackage)
	}
	src.mu.Unlock()
	if done {
		_ = os.RemoveAll(pkg.dir)
	}
}

// waitOutboundBelow waits until the socket's queued outbound bytes drop below limit; it is false once the socket closed or stopped draining for mirrorSendStall.
func (c *wsClient) waitOutboundBelow(limit int64) bool {
	if c.closedFlag.Load() {
		return false
	}
	if c.bufBytes.Load() < limit {
		return true
	}
	deadline := time.Now().Add(mirrorSendStall)
	for {
		if c.closedFlag.Load() {
			return false
		}
		if c.bufBytes.Load() < limit {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (d *Daemon) subscribeWorkspaceMirror(client *wsClient, ws protocol.Workspace, fingerprint string) {
	src := &d.mirrorSrc
	src.mu.Lock()
	if src.subs == nil {
		src.subs = make(map[string]*mirrorSourceSub)
	}
	sub := src.subs[ws.ID]
	if sub == nil {
		sub = &mirrorSourceSub{root: absRoot(ws.Cwd), clients: make(map[*wsClient]struct{})}
		src.subs[ws.ID] = sub
	}
	sub.clients[client] = struct{}{}
	sub.lastFP = fingerprint
	src.mu.Unlock()
	if d.watcher != nil {
		d.watcher.Watch(ws.Cwd)
	}
}

func (d *Daemon) unsubscribeWorkspaceMirror(client *wsClient, workspaceID string) {
	src := &d.mirrorSrc
	src.mu.Lock()
	defer src.mu.Unlock()
	sub := src.subs[workspaceID]
	if sub == nil {
		return
	}
	delete(sub.clients, client)
	if len(sub.clients) == 0 {
		if sub.timer != nil {
			sub.timer.Stop()
		}
		delete(src.subs, workspaceID)
	}
}

// touchWorkspaceMirrors runs on every debounced change of a watched root and schedules a change event for the subscribed workspaces in or around it, no sooner than protocol.MirrorChangeInterval after the previous one.
func (d *Daemon) touchWorkspaceMirrors(root string) {
	src := &d.mirrorSrc
	src.mu.Lock()
	defer src.mu.Unlock()
	for id, sub := range src.subs {
		if sub.timer != nil || !(hasPathPrefix(sub.root, root) || hasPathPrefix(root, sub.root)) {
			continue
		}
		wait := max(protocol.MirrorChangeInterval-time.Since(sub.lastEmit), 0)
		wsID := id
		sub.timer = time.AfterFunc(wait, func() { d.emitWorkspaceMirrorChange(wsID) })
	}
}

// emitWorkspaceMirrorChange fingerprints a subscribed workspace and tells its subscribers when the fingerprint changed; subscriptions of closed sessions are dropped.
func (d *Daemon) emitWorkspaceMirrorChange(workspaceID string) {
	src := &d.mirrorSrc
	src.mu.Lock()
	sub := src.subs[workspaceID]
	if sub == nil {
		src.mu.Unlock()
		return
	}
	sub.timer = nil
	for c := range sub.clients {
		if c.closedFlag.Load() {
			delete(sub.clients, c)
		}
	}
	if len(sub.clients) == 0 {
		delete(src.subs, workspaceID)
		src.mu.Unlock()
		return
	}
	root := sub.root
	src.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), sessionMoveGitTimeout)
	fp, err := d.git.WorkingStateHash(ctx, root)
	cancel()
	if err != nil {
		d.logger().Debug("workspace mirror: fingerprint", "workspace", workspaceID, "err", err)
		return
	}
	src.mu.Lock()
	if src.subs[workspaceID] != sub || fp == sub.lastFP {
		src.mu.Unlock()
		return
	}
	sub.lastFP, sub.lastEmit = fp, time.Now()
	clients := make([]*wsClient, 0, len(sub.clients))
	for c := range sub.clients {
		clients = append(clients, c)
	}
	src.mu.Unlock()
	for _, c := range clients {
		d.sendEvent(c, protocol.MsgWorkspaceMirrorChanged, protocol.WorkspaceMirrorChangedEvent{WorkspaceID: workspaceID, Fingerprint: fp})
	}
}

// --- Target: mirrors into local checkouts ---

// mirrorRuntime is the target side: the mirrors this daemon runs, each synced by at most one goroutine at a time.
type mirrorRuntime struct {
	mu   sync.Mutex
	jobs map[string]*mirrorJob
	// online remembers each source host's link state, so a host coming back resyncs its mirrors once.
	online map[string]bool
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

type mirrorJob struct {
	rec     store.MirrorRecord
	running bool
	again   bool
	// cancelFetch cancels the running sync while it asks the source and downloads, so stopping the mirror does not wait for a large download; it is nil once the apply started, which a stop waits for instead.
	cancelFetch context.CancelFunc
	// applyMu serializes writing the checkout: a sync's apply, and a stop's restore.
	applyMu sync.Mutex
}

// startMirrors loads the stored mirrors and listens for their sources' change events. A mirror that was following its source waits paused until the host link is back.
func (d *Daemon) startMirrors() {
	rt := &d.mirrors
	rt.ctx, rt.cancel = context.WithCancel(context.Background())
	rt.jobs = make(map[string]*mirrorJob)
	rt.online = make(map[string]bool)
	recs, err := d.store.ListMirrors()
	if err != nil {
		d.logger().Warn("workspace mirror: load", "err", err)
	}
	for _, rec := range recs {
		if rec.Mirror.State == protocol.MirrorLive || rec.Mirror.State == protocol.MirrorSyncing {
			rec.Mirror.State, rec.Mirror.PauseReason = protocol.MirrorPaused, protocol.MirrorPauseSourceOffline
		}
		rt.jobs[rec.Mirror.ID] = &mirrorJob{rec: rec}
	}
	d.conn.links.SetEventHandler(d.handleLinkEvent)
}

// stopMirrors stops scheduling syncs and waits for the running ones, and drops the pending change events of this host's workspaces.
func (d *Daemon) stopMirrors() {
	src := &d.mirrorSrc
	src.mu.Lock()
	for id, sub := range src.subs {
		if sub.timer != nil {
			sub.timer.Stop()
		}
		delete(src.subs, id)
	}
	src.mu.Unlock()
	rt := &d.mirrors
	if rt.cancel == nil {
		return
	}
	// Cancelling under the lock orders it with scheduleMirrorSync, which checks the context and adds to the wait group under the same lock.
	rt.mu.Lock()
	rt.cancel()
	rt.mu.Unlock()
	rt.wg.Wait()
}

// handleLinkEvent receives a linked host's push events: those of its event log go to the control center, and a change of a mirrored workspace syncs its live mirrors.
func (d *Daemon) handleLinkEvent(hostID string, sm protocol.SessionMessage) {
	if sm.Type == protocol.MsgControlEvent {
		d.control.linkEvent(hostID, sm.Data)
		return
	}
	if sm.Type == protocol.MsgTasksChangedEvent {
		d.tasks.hostTasksChanged(hostID)
		return
	}
	if sm.Type != protocol.MsgWorkspaceMirrorChanged {
		return
	}
	var ev protocol.WorkspaceMirrorChangedEvent
	if json.Unmarshal(sm.Data, &ev) != nil {
		return
	}
	rt := &d.mirrors
	rt.mu.Lock()
	var due []string
	for id, j := range rt.jobs {
		m := j.rec.Mirror
		if m.SourceHostID == hostID && m.WorkspaceID == ev.WorkspaceID && m.Mode == protocol.MirrorModeLive && m.Fingerprint != ev.Fingerprint {
			due = append(due, id)
		}
	}
	rt.mu.Unlock()
	for _, id := range due {
		d.scheduleMirrorSync(id)
	}
}

// mirrorHostsChanged follows the host links: a source that comes back online resyncs (and so resubscribes) its mirrors, one that drops pauses the mirrors following it.
func (d *Daemon) mirrorHostsChanged() {
	rt := &d.mirrors
	if rt.ctx == nil || rt.ctx.Err() != nil {
		return
	}
	rt.mu.Lock()
	hosts := make(map[string]bool)
	for _, j := range rt.jobs {
		hosts[j.rec.Mirror.SourceHostID] = false
	}
	rt.mu.Unlock()
	for h := range hosts {
		_, _, err := d.conn.links.Client(h)
		hosts[h] = err == nil
	}
	var resync, offline []string
	rt.mu.Lock()
	for h, online := range hosts {
		was := rt.online[h]
		rt.online[h] = online
		if online == was {
			continue
		}
		for id, j := range rt.jobs {
			m := j.rec.Mirror
			if m.SourceHostID != h {
				continue
			}
			switch {
			case online && (m.Mode == protocol.MirrorModeLive || m.State != protocol.MirrorApplied):
				resync = append(resync, id)
			case !online && (m.State == protocol.MirrorLive || m.State == protocol.MirrorSyncing):
				offline = append(offline, id)
			}
		}
	}
	rt.mu.Unlock()
	for _, id := range offline {
		d.updateMirror(id, func(r *store.MirrorRecord) {
			r.Mirror.State, r.Mirror.PauseReason, r.Mirror.Error = protocol.MirrorPaused, protocol.MirrorPauseSourceOffline, ""
		})
	}
	for _, id := range resync {
		d.scheduleMirrorSync(id)
	}
}

// scheduleMirrorSync syncs a mirror in the background, or asks the running sync to go once more.
func (d *Daemon) scheduleMirrorSync(id string) {
	rt := &d.mirrors
	rt.mu.Lock()
	j := rt.jobs[id]
	if j == nil || rt.ctx.Err() != nil {
		rt.mu.Unlock()
		return
	}
	if j.running {
		j.again = true
		rt.mu.Unlock()
		return
	}
	j.running = true
	rt.wg.Add(1)
	rt.mu.Unlock()
	go func() {
		defer rt.wg.Done()
		for {
			d.syncMirror(j)
			rt.mu.Lock()
			if !j.again || rt.ctx.Err() != nil || rt.jobs[id] != j {
				j.running, j.again = false, false
				rt.mu.Unlock()
				return
			}
			j.again = false
			rt.mu.Unlock()
		}
	}()
}

func (d *Daemon) mirrorRecord(j *mirrorJob) (store.MirrorRecord, bool) {
	rt := &d.mirrors
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return j.rec, rt.jobs[j.rec.Mirror.ID] == j
}

// updateMirror changes a mirror under the lock, saves it and publishes it; false when the mirror was stopped.
func (d *Daemon) updateMirror(id string, fn func(*store.MirrorRecord)) (protocol.MirrorSnapshot, bool) {
	rt := &d.mirrors
	rt.mu.Lock()
	j := rt.jobs[id]
	if j == nil {
		rt.mu.Unlock()
		return protocol.MirrorSnapshot{}, false
	}
	fn(&j.rec)
	j.rec.Mirror.UpdatedAt = time.Now().UTC()
	if j.rec.Mirror.State != protocol.MirrorPaused {
		j.rec.Mirror.PauseReason = ""
	}
	rec := j.rec
	// Saving under the lock keeps the stored order of two quick updates.
	if err := d.store.SaveMirror(rec); err != nil {
		d.logger().Warn("workspace mirror: save", "mirror", id, "err", err)
	}
	rt.mu.Unlock()
	d.broadcastSessionEvent(protocol.MsgMirrorChanged, rec.Mirror)
	return rec.Mirror, true
}

// pauseMirrorFor pauses a mirror with reason unless the user paused it first.
func (d *Daemon) pauseMirrorFor(id, reason string, err error) {
	d.updateMirror(id, func(r *store.MirrorRecord) {
		if r.Mirror.State == protocol.MirrorPaused && r.Mirror.PauseReason == protocol.MirrorPauseUser {
			return
		}
		r.Mirror.State, r.Mirror.PauseReason, r.Mirror.Error = protocol.MirrorPaused, reason, ""
		if err != nil {
			r.Mirror.Error = err.Error()
		}
	})
}

// checkoutUnchanged reports whether the mirror's checkout is still exactly what the last apply left (or, before the first apply, what it was when the mirror started).
func (d *Daemon) checkoutUnchanged(ctx context.Context, rec store.MirrorRecord) (bool, error) {
	h, err := d.git.WorkingStateHash(ctx, rec.Mirror.TargetDir)
	if err != nil {
		return false, err
	}
	return h == rec.StatusHash, nil
}

// syncMirror brings one mirror up to date with its source: it checks that the user has not edited the checkout, asks the source for what changed since the last apply, downloads the parts and applies them. A mirror the user paused, or paused over local changes, is left alone.
func (d *Daemon) syncMirror(j *mirrorJob) {
	j.applyMu.Lock()
	defer j.applyMu.Unlock()
	rec, ok := d.mirrorRecord(j)
	m := rec.Mirror
	if !ok || (m.State == protocol.MirrorPaused && (m.PauseReason == protocol.MirrorPauseUser || m.PauseReason == protocol.MirrorPauseLocalChanges)) {
		return
	}
	if m.State == protocol.MirrorApplied && m.Mode == protocol.MirrorModeOnce {
		return
	}
	cli, _, err := d.conn.links.Client(m.SourceHostID)
	if err != nil {
		d.pauseMirrorFor(m.ID, protocol.MirrorPauseSourceOffline, nil)
		return
	}
	ctx, cancel := context.WithTimeout(d.mirrors.ctx, mirrorSyncTimeout)
	defer cancel()
	fetchCtx, cancelFetch := context.WithCancel(ctx)
	defer cancelFetch()
	d.setMirrorFetchCancel(j, cancelFetch)
	defer d.setMirrorFetchCancel(j, nil)
	if same, err := d.checkoutUnchanged(ctx, rec); err != nil || !same {
		d.pauseMirrorFor(m.ID, protocol.MirrorPauseLocalChanges, err)
		return
	}
	pkg, err := cli.WorkspaceMirrorPackage(fetchCtx, protocol.WorkspaceMirrorPackageRequest{
		WorkspaceID:      m.WorkspaceID,
		SinceFingerprint: m.Fingerprint,
		Have:             m.HeadSHA,
		Subscribe:        m.Mode == protocol.MirrorModeLive,
	})
	if err != nil {
		if fetchCtx.Err() == nil {
			d.pauseMirrorFor(m.ID, protocol.MirrorPauseFailed, err)
		}
		return
	}
	settled := protocol.MirrorLive
	if m.Mode == protocol.MirrorModeOnce {
		settled = protocol.MirrorApplied
	}
	if pkg.Unchanged {
		d.updateMirror(m.ID, func(r *store.MirrorRecord) {
			if r.Mirror.State == protocol.MirrorPaused && r.Mirror.PauseReason == protocol.MirrorPauseUser {
				return
			}
			r.Mirror.State, r.Mirror.Error = settled, ""
		})
		return
	}
	if len(pkg.Blockers) > 0 {
		b := pkg.Blockers[0]
		reason := protocol.MirrorPauseFailed
		if b.Code == protocol.SessionMoveBlockTooLarge || b.Code == protocol.SessionMoveBlockTooManyFiles {
			reason = protocol.MirrorPauseTooLarge
		}
		d.pauseMirrorFor(m.ID, reason, mirrorBlockerError(b))
		return
	}
	if !d.mirrorStateIs(j, m.State) {
		return
	}
	d.updateMirror(m.ID, func(r *store.MirrorRecord) { r.Mirror.State = protocol.MirrorSyncing })

	dir := filepath.Join(d.cfgMgr.HomeDir(), "mirrors", m.ID)
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		d.pauseMirrorFor(m.ID, protocol.MirrorPauseFailed, err)
		return
	}
	defer os.RemoveAll(dir)
	files := map[string]string{}
	for _, p := range pkg.Parts {
		file := filepath.Join(dir, p.Name)
		if err := downloadMirrorPart(fetchCtx, cli, pkg.PackageID, p, file); err != nil {
			if fetchCtx.Err() == nil {
				d.pauseMirrorFor(m.ID, protocol.MirrorPauseFailed, err)
			}
			return
		}
		files[p.Name] = file
	}
	// From here on the apply runs to its end and a stop waits for it; a stop that came first ends the sync here.
	d.setMirrorFetchCancel(j, nil)
	if fetchCtx.Err() != nil {
		return
	}
	// The user may have edited the checkout during the download.
	if same, err := d.checkoutUnchanged(ctx, rec); err != nil || !same {
		d.pauseMirrorFor(m.ID, protocol.MirrorPauseLocalChanges, err)
		return
	}
	branch, skipped, applyErr := d.git.ApplyMirror(ctx, m.TargetDir, pkg.Git, m.HeadSHA, files[protocol.SessionMovePartBundle], files[protocol.SessionMovePartPatch], files[protocol.SessionMovePartUntracked])
	// Whatever the apply wrote is the mirror's own, even when it failed halfway, so the next sync may replace it.
	hctx, hcancel := context.WithTimeout(context.WithoutCancel(ctx), sessionMoveGitTimeout)
	statusHash, hashErr := d.git.WorkingStateHash(hctx, m.TargetDir)
	hcancel()
	now := time.Now().UTC()
	d.updateMirror(m.ID, func(r *store.MirrorRecord) {
		if hashErr == nil {
			r.StatusHash = statusHash
		}
		userPaused := r.Mirror.State == protocol.MirrorPaused && r.Mirror.PauseReason == protocol.MirrorPauseUser
		if applyErr != nil {
			if !userPaused {
				r.Mirror.State, r.Mirror.PauseReason, r.Mirror.Error = protocol.MirrorPaused, protocol.MirrorPauseFailed, applyErr.Error()
			}
			// The checkout no longer holds the last applied state, so the next sync must fetch everything again.
			r.Mirror.Fingerprint = ""
			return
		}
		r.Mirror.Fingerprint, r.Mirror.HeadSHA, r.Mirror.Branch, r.Mirror.MirrorBranch = pkg.Fingerprint, pkg.Git.HeadSHA, pkg.Git.Branch, branch
		r.Mirror.Skipped, r.Mirror.AppliedAt, r.Mirror.Error = skipped, &now, ""
		if pkg.WorkspaceTitle != "" {
			r.Mirror.WorkspaceTitle = pkg.WorkspaceTitle
		}
		if !userPaused {
			r.Mirror.State = settled
		}
	})
}

// mirrorBlockerError explains why the source could not pack the workspace.
func mirrorBlockerError(b protocol.SessionMoveBlocker) error {
	msg := "the workspace cannot be mirrored (" + strings.ReplaceAll(b.Code, "_", " ")
	if b.Detail != "" {
		msg += ": " + b.Detail
	}
	msg += ")"
	if b.Code == protocol.SessionMoveBlockTooLarge || b.Code == protocol.SessionMoveBlockTooManyFiles {
		msg += "; push the branch, then resume"
	}
	return errors.New(msg)
}

// setMirrorFetchCancel records the cancel function of a sync's fetch phase, nil when it ended.
func (d *Daemon) setMirrorFetchCancel(j *mirrorJob, cancel context.CancelFunc) {
	d.mirrors.mu.Lock()
	j.cancelFetch = cancel
	d.mirrors.mu.Unlock()
}

// mirrorStateIs reports whether the mirror still has state, so a sync does not override a pause that landed while it asked the source.
func (d *Daemon) mirrorStateIs(j *mirrorJob, state string) bool {
	rec, ok := d.mirrorRecord(j)
	return ok && rec.Mirror.State == state
}

// downloadMirrorPart downloads one package part from the source into file.
func downloadMirrorPart(ctx context.Context, cli *client.Client, packageID string, p protocol.SessionMovePart, file string) error {
	if !slices.Contains(mirrorPackageParts, p.Name) {
		return fmt.Errorf("unknown mirror part %q", p.Name)
	}
	if p.Size > protocol.MaxSessionMoveBytes {
		return fmt.Errorf("mirror part %s is %d bytes, over the %d limit", p.Name, p.Size, protocol.MaxSessionMoveBytes)
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = cli.DownloadMirrorPart(ctx, packageID, p, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// resolveMirrorSource picks the connected host a mirror copies from: the one named, or the only online host when none is.
func (d *Daemon) resolveMirrorSource(ref string) (protocol.ConnectedHost, error) {
	if strings.TrimSpace(ref) != "" {
		if d.conn.links.IsLocal(ref) {
			return protocol.ConnectedHost{}, errors.New("choose a connected host; a mirror copies another host's workspace")
		}
		h, ok := d.conn.links.Resolve(ref)
		if !ok {
			return protocol.ConnectedHost{}, fmt.Errorf("connected host %q not found", ref)
		}
		return h, nil
	}
	hosts, err := d.listHosts()
	if err != nil {
		return protocol.ConnectedHost{}, err
	}
	var online []protocol.ConnectedHost
	for _, h := range hosts {
		if h.Status == "online" {
			online = append(online, h)
		}
	}
	if len(online) != 1 {
		return protocol.ConnectedHost{}, errors.New("name the connected host the workspace is on")
	}
	return online[0], nil
}

// startMirror checks the source workspace and the local checkout and starts mirroring in the background; with DryRun it returns the mirror it would start. The checkout must be a clean checkout of the same repository, by default the local project with the source's remote.
func (d *Daemon) startMirror(ctx context.Context, req protocol.MirrorStartRequest) (protocol.MirrorSnapshot, error) {
	mode := req.Mode
	if mode == "" {
		mode = protocol.MirrorModeLive
	}
	if mode != protocol.MirrorModeLive && mode != protocol.MirrorModeOnce {
		return protocol.MirrorSnapshot{}, fmt.Errorf("unknown mirror mode %q (want live or once)", mode)
	}
	host, err := d.resolveMirrorSource(req.SourceHostID)
	if err != nil {
		return protocol.MirrorSnapshot{}, err
	}
	cli, _, err := d.conn.links.Client(host.ID)
	if err != nil {
		return protocol.MirrorSnapshot{}, err
	}
	info, err := cli.WorkspaceMirrorPackage(ctx, protocol.WorkspaceMirrorPackageRequest{WorkspaceID: req.WorkspaceID, SessionID: req.SessionID, InfoOnly: true})
	if err != nil {
		return protocol.MirrorSnapshot{}, err
	}
	gctx, cancel := context.WithTimeout(ctx, sessionMoveGitTimeout)
	defer cancel()
	target := expandHome(strings.TrimSpace(req.TargetDir))
	if target == "" {
		proj, err := d.findMoveProject(gctx, info.Git.RemoteURL)
		if err != nil {
			return protocol.MirrorSnapshot{}, err
		}
		if proj == nil {
			return protocol.MirrorSnapshot{}, fmt.Errorf("no local project has the repository %s; choose a checkout of it", info.Git.RemoteURL)
		}
		target = proj.Path
	}
	checkout, err := d.git.CheckMirrorTarget(gctx, target, info.Git.RemoteURL)
	if err != nil {
		return protocol.MirrorSnapshot{}, fmt.Errorf("%s: %w", target, err)
	}
	now := time.Now().UTC()
	snap := protocol.MirrorSnapshot{
		ID:             "mir-" + uuid.NewString()[:8],
		SourceHostID:   host.ID,
		SourceHostName: host.Name,
		SourceServerID: host.ServerID,
		WorkspaceID:    info.WorkspaceID,
		WorkspaceTitle: info.WorkspaceTitle,
		TargetDir:      checkout.Top,
		Mode:           mode,
		State:          protocol.MirrorSyncing,
		Branch:         info.Git.Branch,
		MirrorBranch:   d.git.MirrorBranchName(gctx, checkout.Top, info.Git.Branch),
		OriginalBranch: checkout.Branch,
		OriginalHead:   checkout.Head,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if busy := d.mirrorOf(checkout.Top); busy != nil {
		return protocol.MirrorSnapshot{}, fmt.Errorf("%s already mirrors %s; stop that mirror first", checkout.Top, busy.WorkspaceTitle)
	}
	if err := d.git.CheckMirrorBranch(gctx, checkout.Top, snap.MirrorBranch, info.Git.HeadSHA); err != nil {
		return protocol.MirrorSnapshot{}, err
	}
	if req.DryRun {
		return snap, nil
	}
	statusHash, err := d.git.WorkingStateHash(gctx, checkout.Top)
	if err != nil {
		return protocol.MirrorSnapshot{}, err
	}
	rec := store.MirrorRecord{Mirror: snap, StatusHash: statusHash}
	rt := &d.mirrors
	rt.mu.Lock()
	for _, j := range rt.jobs {
		if j.rec.Mirror.TargetDir == checkout.Top {
			rt.mu.Unlock()
			return protocol.MirrorSnapshot{}, fmt.Errorf("%s already mirrors %s; stop that mirror first", checkout.Top, j.rec.Mirror.WorkspaceTitle)
		}
	}
	if err := d.store.SaveMirror(rec); err != nil {
		rt.mu.Unlock()
		return protocol.MirrorSnapshot{}, err
	}
	rt.jobs[snap.ID] = &mirrorJob{rec: rec}
	// The link is up (the source just answered), so losing it later pauses this mirror.
	rt.online[host.ID] = true
	rt.mu.Unlock()
	d.broadcastSessionEvent(protocol.MsgMirrorChanged, snap)
	d.scheduleMirrorSync(snap.ID)
	return snap, nil
}

// mirrorOf returns the mirror writing to the checkout at top, nil when none does.
func (d *Daemon) mirrorOf(top string) *protocol.MirrorSnapshot {
	rt := &d.mirrors
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, j := range rt.jobs {
		if j.rec.Mirror.TargetDir == top {
			m := j.rec.Mirror
			return &m
		}
	}
	return nil
}

// errMirrorLocalChanges refuses resuming or restoring a checkout with uncommitted changes.
var errMirrorLocalChanges = errors.New("the checkout has local changes; commit, stash or discard them first")

// mirrorMovedError refuses resuming a clean checkout that is not at the commit or branch the mirror left it at, and says how to go back without losing commits.
func mirrorMovedError(branch, head string) error {
	back := "git checkout -B " + branch + " " + head
	if branch == "" {
		back = "git checkout " + head
	}
	return fmt.Errorf("the checkout has new commits or another branch since the mirror last wrote it; keep commits of your own with `git branch <name>`, then go back with `%s`", back)
}

// pauseMirror pauses a mirror, or resumes it once its checkout holds nothing but the mirror's own state: exactly what it last applied, or a clean checkout at the mirrored commit.
func (d *Daemon) pauseMirror(ctx context.Context, req protocol.MirrorPauseRequest) (protocol.MirrorSnapshot, error) {
	rt := &d.mirrors
	rt.mu.Lock()
	j := rt.jobs[req.MirrorID]
	rt.mu.Unlock()
	if j == nil {
		return protocol.MirrorSnapshot{}, fmt.Errorf("mirror %q not found", req.MirrorID)
	}
	rec, _ := d.mirrorRecord(j)
	if rec.Mirror.State == protocol.MirrorApplied {
		return protocol.MirrorSnapshot{}, errors.New("the mirror was applied once and does not follow its source")
	}
	if req.Paused {
		snap, _ := d.updateMirror(req.MirrorID, func(r *store.MirrorRecord) {
			r.Mirror.State, r.Mirror.PauseReason, r.Mirror.Error = protocol.MirrorPaused, protocol.MirrorPauseUser, ""
		})
		return snap, nil
	}
	if rec.Mirror.State != protocol.MirrorPaused {
		return rec.Mirror, nil
	}
	// Hold the checkout while checking it, so a sync cannot change it in between.
	j.applyMu.Lock()
	defer j.applyMu.Unlock()
	gctx, cancel := context.WithTimeout(ctx, sessionMoveGitTimeout)
	defer cancel()
	statusHash, err := d.git.WorkingStateHash(gctx, rec.Mirror.TargetDir)
	if err != nil {
		return protocol.MirrorSnapshot{}, err
	}
	if statusHash != rec.StatusHash {
		head, branch, clean, err := d.git.MirrorTargetState(gctx, rec.Mirror.TargetDir)
		if err != nil {
			return protocol.MirrorSnapshot{}, err
		}
		wantBranch, wantHead := rec.Mirror.OriginalBranch, rec.Mirror.OriginalHead
		if rec.Mirror.AppliedAt != nil {
			wantBranch, wantHead = rec.Mirror.MirrorBranch, rec.Mirror.HeadSHA
		}
		if !clean || head != wantHead || branch != wantBranch {
			d.updateMirror(req.MirrorID, func(r *store.MirrorRecord) {
				r.Mirror.State, r.Mirror.PauseReason, r.Mirror.Error = protocol.MirrorPaused, protocol.MirrorPauseLocalChanges, ""
			})
			if clean {
				return protocol.MirrorSnapshot{}, mirrorMovedError(wantBranch, wantHead)
			}
			return protocol.MirrorSnapshot{}, errMirrorLocalChanges
		}
		// The user discarded the mirror's changes: the clean checkout at the mirrored commit is the new baseline, and the next sync fetches everything again.
		rec.Mirror.Fingerprint = ""
	}
	snap, _ := d.updateMirror(req.MirrorID, func(r *store.MirrorRecord) {
		r.StatusHash, r.Mirror.Fingerprint = statusHash, rec.Mirror.Fingerprint
		r.Mirror.State, r.Mirror.Error = protocol.MirrorSyncing, ""
	})
	// The sync waits for applyMu, which this call holds until it returns.
	d.scheduleMirrorSync(req.MirrorID)
	return snap, nil
}

// stopMirror removes a mirror; with Restore it first switches the checkout back to where it was before the mirror started, refusing while it has local changes.
func (d *Daemon) stopMirror(ctx context.Context, req protocol.MirrorStopRequest) error {
	rt := &d.mirrors
	rt.mu.Lock()
	j := rt.jobs[req.MirrorID]
	interrupted := j != nil && j.cancelFetch != nil
	if interrupted {
		// A sync still asking the source or downloading has written nothing yet, so it ends now instead of holding the stop.
		j.cancelFetch()
	}
	rt.mu.Unlock()
	if j == nil {
		return fmt.Errorf("mirror %q not found", req.MirrorID)
	}
	// Wait for a running apply so the checkout is not written while it is restored.
	j.applyMu.Lock()
	defer j.applyMu.Unlock()
	rec, ok := d.mirrorRecord(j)
	if !ok {
		return fmt.Errorf("mirror %q not found", req.MirrorID)
	}
	m := rec.Mirror
	if req.Restore {
		if err := d.restoreMirrorCheckout(ctx, rec); err != nil {
			if interrupted {
				// The mirror stays, so the sync this stop cut short runs again (once applyMu is free) instead of leaving it syncing.
				d.scheduleMirrorSync(m.ID)
			}
			return err
		}
	}
	rt.mu.Lock()
	delete(rt.jobs, m.ID)
	followed := false
	for _, other := range rt.jobs {
		o := other.rec.Mirror
		if o.SourceHostID == m.SourceHostID && o.WorkspaceID == m.WorkspaceID && o.Mode == protocol.MirrorModeLive {
			followed = true
		}
	}
	rt.mu.Unlock()
	if err := d.store.DeleteMirror(m.ID); err != nil {
		d.logger().Warn("workspace mirror: delete", "mirror", m.ID, "err", err)
	}
	if m.Mode == protocol.MirrorModeLive && !followed {
		if cli, _, err := d.conn.links.Client(m.SourceHostID); err == nil {
			go func() {
				uctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if err := cli.UnsubscribeWorkspaceMirror(uctx, m.WorkspaceID); err != nil {
					d.logger().Debug("workspace mirror: unsubscribe", "mirror", m.ID, "err", err)
				}
			}()
		}
	}
	m.State, m.PauseReason, m.UpdatedAt = protocol.MirrorStopped, "", time.Now().UTC()
	d.broadcastSessionEvent(protocol.MsgMirrorChanged, m)
	return nil
}

// restoreMirrorCheckout switches a mirror's checkout back to where it was before the mirror started, refusing while it has local changes.
func (d *Daemon) restoreMirrorCheckout(ctx context.Context, rec store.MirrorRecord) error {
	m := rec.Mirror
	// A client that goes away would leave the checkout half restored.
	gctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sessionMoveGitTimeout)
	defer cancel()
	same, err := d.checkoutUnchanged(gctx, rec)
	if err != nil {
		return err
	}
	if !same {
		// A clean checkout loses nothing when it switches back.
		_, _, clean, err := d.git.MirrorTargetState(gctx, m.TargetDir)
		if err != nil {
			return err
		}
		if !clean {
			return errMirrorLocalChanges
		}
	}
	return d.git.RestoreMirrorTarget(gctx, m.TargetDir, m.OriginalBranch, m.OriginalHead)
}

// listMirrors returns the mirrors oldest first.
func (d *Daemon) listMirrors() []protocol.MirrorSnapshot {
	rt := &d.mirrors
	rt.mu.Lock()
	out := make([]protocol.MirrorSnapshot, 0, len(rt.jobs))
	for _, j := range rt.jobs {
		out = append(out, j.rec.Mirror)
	}
	rt.mu.Unlock()
	sort.Slice(out, func(i, k int) bool { return out[i].CreatedAt.Before(out[k].CreatedAt) })
	return out
}
