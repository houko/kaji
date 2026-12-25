//go:build !js

package server

import (
	"encoding/json"
	"sort"
	"sync"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// directoryMaxTombstones bounds remembered removals per collection; a cursor older than the oldest dropped tombstone gets a snapshot.
const directoryMaxTombstones = 5000

// directorySync sequences the daemon directory (projects, workspaces, sessions) with one epoch and a shared monotonic sequence (Paseo VersionedCollection). Each sync reconciles the collections against the live store, so a value's sequence advances only when its content changed, and removals become tombstones.
type directorySync struct {
	// fetchMu serializes list-then-reconcile, so a request that listed the store earlier can never reconcile after a later one and roll values back.
	fetchMu    sync.Mutex
	mu         sync.Mutex
	epoch      string
	seq        int64
	expiredSeq int64
	projects   *versionedSet[protocol.Project]
	workspaces *versionedSet[protocol.Workspace]
	sessions   *versionedSet[protocol.SessionSnapshot]
}

type versionedValue[T any] struct {
	seq         int64
	fingerprint string
	value       T
}

type tombstone struct {
	id  string
	seq int64
}

type versionedSet[T any] struct {
	values     map[string]versionedValue[T]
	tombstones []tombstone // ordered by seq
}

func newVersionedSet[T any]() *versionedSet[T] {
	return &versionedSet[T]{values: make(map[string]versionedValue[T])}
}

func newDirectorySync() *directorySync {
	return &directorySync{
		epoch:      uuid.NewString(),
		projects:   newVersionedSet[protocol.Project](),
		workspaces: newVersionedSet[protocol.Workspace](),
		sessions:   newVersionedSet[protocol.SessionSnapshot](),
	}
}

// reconcile replaces the set's contents with current, assigning new sequences to changed or new values and tombstones to vanished ones.
func reconcile[T any](ds *directorySync, set *versionedSet[T], current []T, id func(T) string) {
	seen := make(map[string]bool, len(current))
	for _, v := range current {
		key := id(v)
		seen[key] = true
		b, _ := json.Marshal(v)
		fp := string(b)
		if prev, ok := set.values[key]; ok && prev.fingerprint == fp {
			continue
		}
		ds.seq++
		set.values[key] = versionedValue[T]{seq: ds.seq, fingerprint: fp, value: v}
		set.dropTombstone(key)
	}
	ids := make([]string, 0)
	for key := range set.values {
		if !seen[key] {
			ids = append(ids, key)
		}
	}
	sort.Strings(ids)
	for _, key := range ids {
		delete(set.values, key)
		ds.seq++
		set.tombstones = append(set.tombstones, tombstone{id: key, seq: ds.seq})
	}
	for len(set.tombstones) > directoryMaxTombstones {
		if set.tombstones[0].seq > ds.expiredSeq {
			ds.expiredSeq = set.tombstones[0].seq
		}
		set.tombstones = set.tombstones[1:]
	}
}

func (s *versionedSet[T]) dropTombstone(id string) {
	for i, t := range s.tombstones {
		if t.id == id {
			s.tombstones = append(s.tombstones[:i], s.tombstones[i+1:]...)
			return
		}
	}
}

// after returns values changed after seq (all values when snapshot) ordered by sequence, and removals after seq.
func (s *versionedSet[T]) after(seq int64, snapshot bool) ([]T, []string) {
	type item struct {
		seq int64
		v   T
	}
	items := make([]item, 0, len(s.values))
	for _, v := range s.values {
		if snapshot || v.seq > seq {
			items = append(items, item{v.seq, v.value})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].seq < items[j].seq })
	values := make([]T, len(items))
	for i, it := range items {
		values[i] = it.v
	}
	var removed []string
	if !snapshot {
		for _, t := range s.tombstones {
			if t.seq > seq {
				removed = append(removed, t.id)
			}
		}
	}
	return values, removed
}

// read reconciles against the given lists and answers a cursor with changes or a snapshot.
func (ds *directorySync) read(cursor *protocol.DirectoryCursor, projects []protocol.Project, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot) protocol.DirectoryChangesResponse {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	for i := range workspaces {
		workspaces[i].CheckoutStatus = nil
	}
	reconcile(ds, ds.projects, projects, func(p protocol.Project) string { return p.ID })
	reconcile(ds, ds.workspaces, workspaces, func(w protocol.Workspace) string { return w.ID })
	reconcile(ds, ds.sessions, sessions, func(a protocol.SessionSnapshot) string { return a.ID })

	resp := protocol.DirectoryChangesResponse{
		Mode:   protocol.DirectoryModeChanges,
		Cursor: protocol.DirectoryCursor{Epoch: ds.epoch, Seq: ds.seq},
	}
	var after int64
	switch {
	case cursor == nil || cursor.Epoch == "":
		resp.Mode, resp.Reason = protocol.DirectoryModeSnapshot, protocol.DirectorySnapshotNoCursor
	case cursor.Epoch != ds.epoch:
		resp.Mode, resp.Reason = protocol.DirectoryModeSnapshot, protocol.DirectorySnapshotEpochChanged
	case cursor.Seq < ds.expiredSeq || cursor.Seq > ds.seq:
		resp.Mode, resp.Reason = protocol.DirectoryModeSnapshot, protocol.DirectorySnapshotCursorExpired
	default:
		after = cursor.Seq
	}
	snapshot := resp.Mode == protocol.DirectoryModeSnapshot
	resp.Projects, resp.RemovedProjects = ds.projects.after(after, snapshot)
	resp.Workspaces, resp.RemovedWorkspaces = ds.workspaces.after(after, snapshot)
	resp.Sessions, resp.RemovedSessions = ds.sessions.after(after, snapshot)
	return resp
}

// directoryChanges answers directory.changes from the live store and session manager.
func (d *Daemon) directoryChanges(req protocol.DirectoryChangesRequest) (protocol.DirectoryChangesResponse, error) {
	d.dirSyncOnce.Do(func() { d.dirSync = newDirectorySync() })
	d.dirSync.fetchMu.Lock()
	defer d.dirSync.fetchMu.Unlock()
	projects, err := d.store.ListProjects()
	if err != nil {
		return protocol.DirectoryChangesResponse{}, err
	}
	workspaces, err := d.store.ListWorkspaces(true)
	if err != nil {
		return protocol.DirectoryChangesResponse{}, err
	}
	sessions := d.sessions.List("", false)
	return d.dirSync.read(req.Cursor, projects, workspaces, sessions), nil
}
