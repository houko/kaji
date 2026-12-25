package client

import (
	"context"
	"slices"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// FileVersion returns the current on-disk version of cwd/relPath.
func (c *Client) FileVersion(ctx context.Context, cwd, relPath string) (protocol.FileVersion, error) {
	var out protocol.FileVersion
	return out, c.Call(ctx, protocol.MsgFileVersionReq, protocol.FileVersionRequest{Cwd: cwd, Path: relPath}, &out)
}

// SaveFile writes content only if the file still has expectedRevision ("" requires it to be absent); a conflict result carries the version found on disk.
func (c *Client) SaveFile(ctx context.Context, cwd, relPath, content, expectedRevision string) (protocol.FileSaveResult, error) {
	var out protocol.FileSaveResult
	return out, c.Call(ctx, protocol.MsgFileSaveReq, protocol.FileSaveRequest{
		Cwd:              cwd,
		Path:             relPath,
		Content:          content,
		ExpectedRevision: expectedRevision,
	}, &out)
}

// SubscribeFile starts observing cwd/relPath; changes arrive through EventHandlers.OnFileUpdate tagged with the returned subscription ID. Subscriptions end with the connection.
func (c *Client) SubscribeFile(ctx context.Context, cwd, relPath string) (protocol.FileSubscribeResponse, error) {
	var out protocol.FileSubscribeResponse
	return out, c.Call(ctx, protocol.MsgFileSubscribeReq, protocol.FileSubscribeRequest{Cwd: cwd, Path: relPath}, &out)
}

// UnsubscribeFile stops a file subscription.
func (c *Client) UnsubscribeFile(ctx context.Context, subscriptionID string) error {
	return c.Call(ctx, protocol.MsgFileUnsubscribeReq, protocol.FileUnsubscribeRequest{SubscriptionID: subscriptionID}, nil)
}

// CreateFileEntry creates an empty file or a directory (kind "file" or "directory") named name inside parentPath and returns its path.
func (c *Client) CreateFileEntry(ctx context.Context, cwd, parentPath, name, kind string) (string, error) {
	var out protocol.FileEntryMutationResponse
	err := c.Call(ctx, protocol.MsgFileEntryCreateReq, protocol.FileEntryCreateRequest{Cwd: cwd, ParentPath: parentPath, Name: name, Kind: kind}, &out)
	return out.Path, err
}

// DuplicateFileEntry copies a file or directory next to itself and returns the copy's path.
func (c *Client) DuplicateFileEntry(ctx context.Context, cwd, relPath string) (string, error) {
	var out protocol.FileEntryMutationResponse
	err := c.Call(ctx, protocol.MsgFileEntryDuplicateReq, protocol.FileEntryDuplicateRequest{Cwd: cwd, Path: relPath}, &out)
	return out.Path, err
}

// SearchFiles ranks every workspace entry against query.
func (c *Client) SearchFiles(ctx context.Context, cwd, query string, limit int) ([]protocol.FileEntry, error) {
	var out []protocol.FileEntry
	return out, c.Call(ctx, protocol.MsgFileSearchReq, protocol.FileSearchRequest{Cwd: cwd, Query: query, Limit: limit}, &out)
}

// SearchFileContents searches the text of every file in a workspace checkout; see protocol.FileContentSearchRequest.
func (c *Client) SearchFileContents(ctx context.Context, req protocol.FileContentSearchRequest) (protocol.FileContentSearchResponse, error) {
	var out protocol.FileContentSearchResponse
	return out, c.Call(ctx, protocol.MsgFileContentSearchReq, req, &out)
}

// DirectoryChanges fetches directory changes after cursor, or a snapshot when cursor is nil or no longer valid.
func (c *Client) DirectoryChanges(ctx context.Context, cursor *protocol.DirectoryCursor) (protocol.DirectoryChangesResponse, error) {
	var out protocol.DirectoryChangesResponse
	return out, c.Call(ctx, protocol.MsgDirectoryChangesReq, protocol.DirectoryChangesRequest{Cursor: cursor}, &out)
}

// orderedMirror stores items in insertion order backed by a dense slice and a lazily-populated ID->index map,
// avoiding O(N log N) sorting, per-item struct copies, and eager map builds on snapshots.
type orderedMirror[T any] struct {
	items []T
	alive []bool
	index map[string]int
	dead  int
}

func (o *orderedMirror[T]) resetFrom(src []T) {
	oldLen := len(o.items)
	n := len(src)
	if cap(o.items) >= n {
		o.items = o.items[:n]
		if oldLen > n {
			clear(o.items[n:oldLen])
		}
	} else {
		o.items = make([]T, n)
	}
	copy(o.items, src)
	o.alive = nil
	o.index = nil
	o.dead = 0
}

func (o *orderedMirror[T]) ensureIndex(getID func(*T) string) {
	if o.index != nil {
		return
	}
	o.index = make(map[string]int, max(len(o.items), 8))
	for i := range o.items {
		id := getID(&o.items[i])
		if prev, dup := o.index[id]; dup {
			if o.alive == nil {
				o.alive = make([]bool, len(o.items))
				for j := range o.alive {
					o.alive[j] = true
				}
			}
			var zero T
			o.items[prev] = zero
			o.alive[prev] = false
			o.dead++
		}
		o.index[id] = i
	}
}

func (o *orderedMirror[T]) upsert(id string, v *T, getID func(*T) string) {
	if o.index == nil {
		if len(o.items) > 0 {
			o.ensureIndex(getID)
		} else {
			o.index = make(map[string]int, 8)
		}
	}
	if idx, ok := o.index[id]; ok {
		o.items[idx] = *v
		return
	}
	o.index[id] = len(o.items)
	o.items = append(o.items, *v)
	if o.alive != nil {
		o.alive = append(o.alive, true)
	}
}

func (o *orderedMirror[T]) remove(id string, getID func(*T) string) {
	if len(o.items) == 0 {
		return
	}
	if o.index == nil {
		o.ensureIndex(getID)
	}
	idx, ok := o.index[id]
	if !ok {
		return
	}
	if o.alive == nil {
		o.alive = make([]bool, len(o.items))
		for i := range o.alive {
			o.alive[i] = true
		}
	}
	delete(o.index, id)
	var zero T
	o.items[idx] = zero
	o.alive[idx] = false
	o.dead++
}

func (o *orderedMirror[T]) snapshot(getID func(*T) string) []T {
	if o.dead > 0 {
		w := 0
		for i := range o.items {
			if !o.alive[i] {
				continue
			}
			if w != i {
				o.items[w] = o.items[i]
				if o.index != nil {
					o.index[getID(&o.items[w])] = w
				}
			}
			w++
		}
		clear(o.items[w:])
		o.items = o.items[:w]
		o.alive = nil
		o.dead = 0
	}
	if len(o.items) == 0 {
		return []T{}
	}
	out := make([]T, len(o.items))
	copy(out, o.items)
	return out
}

func projectMirrorID(p *protocol.Project) string         { return p.ID }
func workspaceMirrorID(w *protocol.Workspace) string     { return w.ID }
func sessionMirrorID(s *protocol.SessionSnapshot) string { return s.ID }

// DirectoryMirror keeps a local copy of the daemon directory up to date through cursor-based sync, so a reconnecting client transfers only what changed while it was away.
type DirectoryMirror struct {
	mu         sync.Mutex
	cursor     *protocol.DirectoryCursor
	projects   orderedMirror[protocol.Project]
	workspaces orderedMirror[protocol.Workspace]
	sessions   orderedMirror[protocol.SessionSnapshot]
}

func NewDirectoryMirror() *DirectoryMirror {
	return &DirectoryMirror{}
}

// Sync pulls changes from c and applies them, returning the response it applied.
func (m *DirectoryMirror) Sync(ctx context.Context, c *Client) (protocol.DirectoryChangesResponse, error) {
	m.mu.Lock()
	var cursor *protocol.DirectoryCursor
	if m.cursor != nil {
		cp := *m.cursor
		cursor = &cp
	}
	m.mu.Unlock()
	resp, err := c.DirectoryChanges(ctx, cursor)
	if err != nil {
		return resp, err
	}
	m.Apply(resp)
	return resp, nil
}

// Apply merges one sync response: a snapshot replaces everything, changes upsert and remove.
func (m *DirectoryMirror) Apply(resp protocol.DirectoryChangesResponse) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if resp.Mode == protocol.DirectoryModeSnapshot {
		m.projects.resetFrom(resp.Projects)
		m.workspaces.resetFrom(resp.Workspaces)
		m.sessions.resetFrom(resp.Sessions)
	} else {
		for i := range resp.Projects {
			m.projects.upsert(resp.Projects[i].ID, &resp.Projects[i], projectMirrorID)
		}
		for i := range resp.Workspaces {
			m.workspaces.upsert(resp.Workspaces[i].ID, &resp.Workspaces[i], workspaceMirrorID)
		}
		for i := range resp.Sessions {
			m.sessions.upsert(resp.Sessions[i].ID, &resp.Sessions[i], sessionMirrorID)
		}
	}
	for _, id := range resp.RemovedProjects {
		m.projects.remove(id, projectMirrorID)
	}
	for _, id := range resp.RemovedWorkspaces {
		m.workspaces.remove(id, workspaceMirrorID)
	}
	for _, id := range resp.RemovedSessions {
		m.sessions.remove(id, sessionMirrorID)
	}
	cur := resp.Cursor
	m.cursor = &cur
}

// Cursor returns the cursor of the last applied sync, nil before the first one.
func (m *DirectoryMirror) Cursor() *protocol.DirectoryCursor {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cursor == nil {
		return nil
	}
	cp := *m.cursor
	return &cp
}

// Projects returns mirrored projects in first-seen order.
func (m *DirectoryMirror) Projects() []protocol.Project {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.projects.snapshot(projectMirrorID)
}

// Workspaces returns mirrored workspaces (archived included, without checkout status) in first-seen order.
func (m *DirectoryMirror) Workspaces() []protocol.Workspace {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.workspaces.snapshot(workspaceMirrorID)
}

// Sessions returns mirrored non-archived sessions in first-seen order.
func (m *DirectoryMirror) Sessions() []protocol.SessionSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions.snapshot(sessionMirrorID)
}

var _ = slices.Clone[[]int]
