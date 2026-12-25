package client

import (
	"context"
	"sort"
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

// DirectoryMirror keeps a local copy of the daemon directory up to date through cursor-based sync, so a reconnecting client transfers only what changed while it was away.
type DirectoryMirror struct {
	mu         sync.Mutex
	cursor     *protocol.DirectoryCursor
	projects   map[string]protocol.Project
	workspaces map[string]protocol.Workspace
	sessions   map[string]protocol.SessionSnapshot
	order      map[string]int64 // id -> position of last upsert, to keep a stable order
	next       int64
}

func NewDirectoryMirror() *DirectoryMirror {
	return &DirectoryMirror{
		projects:   make(map[string]protocol.Project),
		workspaces: make(map[string]protocol.Workspace),
		sessions:   make(map[string]protocol.SessionSnapshot),
		order:      make(map[string]int64),
	}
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
		m.projects = make(map[string]protocol.Project)
		m.workspaces = make(map[string]protocol.Workspace)
		m.sessions = make(map[string]protocol.SessionSnapshot)
		m.order = make(map[string]int64)
	}
	for _, p := range resp.Projects {
		if _, ok := m.projects[p.ID]; !ok {
			m.next++
			m.order["p:"+p.ID] = m.next
		}
		m.projects[p.ID] = p
	}
	for _, w := range resp.Workspaces {
		if _, ok := m.workspaces[w.ID]; !ok {
			m.next++
			m.order["w:"+w.ID] = m.next
		}
		m.workspaces[w.ID] = w
	}
	for _, a := range resp.Sessions {
		if _, ok := m.sessions[a.ID]; !ok {
			m.next++
			m.order["a:"+a.ID] = m.next
		}
		m.sessions[a.ID] = a
	}
	for _, id := range resp.RemovedProjects {
		delete(m.projects, id)
		delete(m.order, "p:"+id)
	}
	for _, id := range resp.RemovedWorkspaces {
		delete(m.workspaces, id)
		delete(m.order, "w:"+id)
	}
	for _, id := range resp.RemovedSessions {
		delete(m.sessions, id)
		delete(m.order, "a:"+id)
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
	return orderedValues(m.projects, m.order, "p:")
}

// Workspaces returns mirrored workspaces (archived included, without checkout status) in first-seen order.
func (m *DirectoryMirror) Workspaces() []protocol.Workspace {
	m.mu.Lock()
	defer m.mu.Unlock()
	return orderedValues(m.workspaces, m.order, "w:")
}

// Sessions returns mirrored non-archived sessions in first-seen order.
func (m *DirectoryMirror) Sessions() []protocol.SessionSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return orderedValues(m.sessions, m.order, "a:")
}

func orderedValues[T any](values map[string]T, order map[string]int64, prefix string) []T {
	type item struct {
		pos int64
		v   T
	}
	items := make([]item, 0, len(values))
	for id, v := range values {
		items = append(items, item{order[prefix+id], v})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].pos < items[j].pos })
	out := make([]T, len(items))
	for i, it := range items {
		out[i] = it.v
	}
	return out
}
