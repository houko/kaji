//go:build !js

package store

import (
	"database/sql"
	"hash/fnv"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// wsTitleMeta stores the workspace fields needed by agent search title indexing.
type wsTitleMeta struct {
	title  string
	branch string
}

// agentIndexMeta stores the immutable/index-relevant fields of an agent so
// hot write paths (SaveAgent, indexTimelineRow) avoid redundant lookups.
type agentIndexMeta struct {
	workspaceID string
	cwd         string
	searchTitle string
	hasTitle    bool
}

// storeCache holds in-memory read caches and sequence watermarks for Store.
// Every mutating Store method updates or invalidates affected entries before
// releasing s.mu. Read paths acquire mu.RLock without blocking SQLite writers.
type storeCache struct {
	mu sync.RWMutex

	// Raw JSON caches (deep isolation via json.Unmarshal on read; zero aliasing risk).
	projectsByID   map[string][]byte
	projectsByPath map[string][]byte
	workspacesByID map[string][]byte
	agentsByID     map[string][]byte

	// Parsed workspace caches (deep-cloned on read via cloneWorkspace; invalidated on any workspace write/delete).
	workspacesParsed       map[string]protocol.Workspace
	wsListGen              uint64
	wsListActiveValid      bool
	wsListActive           []protocol.Workspace
	wsListActiveUnreadable []UnreadableRow
	wsListAllValid         bool
	wsListAll              []protocol.Workspace
	wsListAllUnreadable    []UnreadableRow

	// Cached agent list raw JSON slices keyed by (workspaceID, includeArchived), invalidated on agent mutation.
	agentListGen uint64
	agentLists   map[agentListKey]cachedAgentList

	// Lightweight metadata caches for indexing fast paths.
	wsMeta    map[string]wsTitleMeta
	agentMeta map[string]agentIndexMeta

	// Per-agent timeline sequence watermarks.
	timelineMaxSeq  map[string]int64 // MAX(seq) including retired
	timelineHeadSeq map[string]int64 // MAX(seq) where retired = 0

	// Bounded per-agent decoded timeline page cache (invalidated on any timeline mutation for agentID).
	timelineGen       map[string]uint64
	timelinePages     map[timelinePageKey]cachedTimelinePage
	timelineCachedRow int

	// Bounded SearchText query cache (invalidated on any agent_search_text mutation).
	searchGen   uint64
	searchCache map[uint64]cachedSearchResult

	// Per-(parent, subagent) max sequence watermark.
	subagentMaxSeq map[[2]string]int64

	// Per-bot max bot_items.number watermark.
	botItemMaxNum map[string]int

	// Authenticated principal cache keyed by raw credential string (bounded).
	credPrincipals map[string]protocol.AccessPrincipal
}

func newStoreCache() *storeCache {
	return &storeCache{
		projectsByID:     make(map[string][]byte),
		projectsByPath:   make(map[string][]byte),
		workspacesByID:   make(map[string][]byte),
		workspacesParsed: make(map[string]protocol.Workspace),
		agentsByID:       make(map[string][]byte),
		agentLists:       make(map[agentListKey]cachedAgentList),
		wsMeta:           make(map[string]wsTitleMeta),
		agentMeta:        make(map[string]agentIndexMeta),
		timelineMaxSeq:   make(map[string]int64),
		timelineHeadSeq:  make(map[string]int64),
		timelineGen:      make(map[string]uint64),
		timelinePages:    make(map[timelinePageKey]cachedTimelinePage),
		searchCache:      make(map[uint64]cachedSearchResult),
		subagentMaxSeq:   make(map[[2]string]int64),
		botItemMaxNum:    make(map[string]int),
		credPrincipals:   make(map[string]protocol.AccessPrincipal),
	}
}

type timelinePageKey struct {
	agentID  string
	cursor   int64
	limit    int
	flag     bool // includeRetired for FetchTimeline; wholeTurns for FetchTimelineBefore
	isBefore bool
}

type cachedTimelinePage struct {
	rows    []protocol.TimelineRow
	hasMore bool
}

type cachedSearchResult struct {
	queryKey string
	hits     []SearchHit
	hasMore  bool
}

const (
	maxTimelineCachedPages = 64
	maxTimelineCachedRows  = 4096
	maxSearchCacheEntries  = 64
)

func cloneAny(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return cloneAnyMap(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = cloneAny(e)
		}
		return out
	default:
		return v
	}
}

func cloneAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneAny(v)
	}
	return out
}

func timelineRowsCacheable(rows []protocol.TimelineRow) bool {
	for i := range rows {
		if rows[i].Item.Restack != nil {
			return false
		}
	}
	return true
}

func cloneTimelineRows(src []protocol.TimelineRow) []protocol.TimelineRow {
	if src == nil {
		return nil
	}
	out := make([]protocol.TimelineRow, len(src))
	copy(out, src)
	nDetails := 0
	for i := range out {
		if out[i].Item.Detail != nil {
			nDetails++
		}
	}
	var details []protocol.ToolCallDetail
	if nDetails > 0 {
		details = make([]protocol.ToolCallDetail, nDetails)
	}
	di := 0
	for i := range out {
		it := &out[i].Item
		if it.Detail != nil {
			details[di] = *it.Detail
			if details[di].ExitCode != nil {
				v := *details[di].ExitCode
				details[di].ExitCode = &v
			}
			if details[di].RawInput != nil {
				details[di].RawInput = cloneAnyMap(details[di].RawInput)
			}
			it.Detail = &details[di]
			di++
		}
		if it.Attachments != nil {
			it.Attachments = slices.Clone(it.Attachments)
		}
		if it.Todos != nil {
			it.Todos = slices.Clone(it.Todos)
		}
		if it.Stall != nil {
			cp := *it.Stall
			if cp.InFlightTools != nil {
				cp.InFlightTools = slices.Clone(cp.InFlightTools)
			}
			it.Stall = &cp
		}
		if it.Limit != nil {
			cp := *it.Limit
			it.Limit = &cp
		}
		if it.TurnDiff != nil {
			cp := *it.TurnDiff
			it.TurnDiff = &cp
		}
		if it.TurnUsage != nil {
			cp := *it.TurnUsage
			it.TurnUsage = &cp
		}
		if it.PluginData != nil {
			it.PluginData = cloneAnyMap(it.PluginData)
		}
		if it.Goal != nil {
			cp := *it.Goal
			it.Goal = &cp
		}
		if it.AutoReview != nil {
			cp := *it.AutoReview
			it.AutoReview = &cp
		}
		if it.Compaction != nil {
			cp := *it.Compaction
			it.Compaction = &cp
		}
		if it.Cancel != nil {
			cp := *it.Cancel
			it.Cancel = &cp
		}
	}
	return out
}

func (c *storeCache) getTimelinePage(key timelinePageKey) ([]protocol.TimelineRow, bool, bool, uint64) {
	c.mu.RLock()
	gen := c.timelineGen[key.agentID]
	entry, ok := c.timelinePages[key]
	if ok {
		rows := cloneTimelineRows(entry.rows)
		hasMore := entry.hasMore
		c.mu.RUnlock()
		return rows, hasMore, true, gen
	}
	c.mu.RUnlock()
	return nil, false, false, gen
}

func (c *storeCache) setTimelinePage(key timelinePageKey, gen uint64, rows []protocol.TimelineRow, hasMore bool) {
	if len(rows) > maxTimelineCachedRows/2 || !timelineRowsCacheable(rows) {
		return
	}
	cloned := cloneTimelineRows(rows)
	c.mu.Lock()
	if c.timelineGen[key.agentID] == gen {
		if prev, existed := c.timelinePages[key]; existed {
			c.timelineCachedRow -= len(prev.rows)
		}
		if len(c.timelinePages) >= maxTimelineCachedPages || c.timelineCachedRow+len(cloned) > maxTimelineCachedRows {
			clear(c.timelinePages)
			c.timelineCachedRow = 0
		}
		c.timelinePages[key] = cachedTimelinePage{rows: cloned, hasMore: hasMore}
		c.timelineCachedRow += len(cloned)
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateTimeline(agentID string) {
	c.mu.Lock()
	c.timelineGen[agentID]++
	for k, v := range c.timelinePages {
		if k.agentID == agentID {
			c.timelineCachedRow -= len(v.rows)
			delete(c.timelinePages, k)
		}
	}
	c.mu.Unlock()
}

func buildSearchCacheKey(q SearchTextQuery, limit int) (uint64, string) {
	var b strings.Builder
	b.Grow(64 + len(q.SessionIDs)*10 + len(q.Terms)*12)
	b.WriteString(strconv.Itoa(limit))
	b.WriteByte('|')
	b.WriteString(strconv.Itoa(max(q.Offset, 0)))
	b.WriteByte('|')
	if !q.After.IsZero() {
		b.WriteString(strconv.FormatInt(q.After.UnixNano(), 10))
	}
	b.WriteByte('|')
	if !q.Before.IsZero() {
		b.WriteString(strconv.FormatInt(q.Before.UnixNano(), 10))
	}
	b.WriteByte('|')
	for _, id := range q.SessionIDs {
		b.WriteString(id)
		b.WriteByte(0)
	}
	b.WriteByte(1)
	for _, t := range q.Terms {
		b.WriteString(t)
		b.WriteByte(0)
	}
	b.WriteByte(1)
	for _, t := range q.Exclude {
		b.WriteString(t)
		b.WriteByte(0)
	}
	b.WriteByte(1)
	for _, k := range q.Kinds {
		b.WriteString(k)
		b.WriteByte(0)
	}
	keyStr := b.String()
	h := fnv.New64a()
	_, _ = h.Write(stringBytes(keyStr))
	return h.Sum64(), keyStr
}

func (c *storeCache) getSearchResult(hash uint64, keyStr string) ([]SearchHit, bool, bool, uint64) {
	c.mu.RLock()
	gen := c.searchGen
	entry, ok := c.searchCache[hash]
	if ok && entry.queryKey == keyStr {
		hits := slices.Clone(entry.hits)
		hasMore := entry.hasMore
		c.mu.RUnlock()
		return hits, hasMore, true, gen
	}
	c.mu.RUnlock()
	return nil, false, false, gen
}

func (c *storeCache) setSearchResult(hash uint64, keyStr string, gen uint64, hits []SearchHit, hasMore bool) {
	cloned := slices.Clone(hits)
	c.mu.Lock()
	if c.searchGen == gen {
		if len(c.searchCache) >= maxSearchCacheEntries {
			clear(c.searchCache)
		}
		c.searchCache[hash] = cachedSearchResult{
			queryKey: keyStr,
			hits:     cloned,
			hasMore:  hasMore,
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateSearch() {
	c.mu.Lock()
	c.searchGen++
	clear(c.searchCache)
	c.mu.Unlock()
}

type agentListKey struct {
	workspaceID     string
	includeArchived bool
}

type cachedAgentList struct {
	raws       [][]byte
	unreadable []UnreadableRow
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func cloneBoolPtr(b *bool) *bool {
	if b == nil {
		return nil
	}
	v := *b
	return &v
}

func cloneWorkspace(w protocol.Workspace) protocol.Workspace {
	if w.LabelIDs != nil {
		w.LabelIDs = slices.Clone(w.LabelIDs)
	}
	if w.Env != nil {
		w.Env = maps.Clone(w.Env)
	}
	if w.ActiveSessionIDs != nil {
		w.ActiveSessionIDs = slices.Clone(w.ActiveSessionIDs)
	}
	if w.ArchivedSessionIDs != nil {
		w.ArchivedSessionIDs = slices.Clone(w.ArchivedSessionIDs)
	}
	if w.ArchivedAt != nil {
		w.ArchivedAt = cloneTimePtr(w.ArchivedAt)
	}
	if w.SnoozedUntil != nil {
		w.SnoozedUntil = cloneTimePtr(w.SnoozedUntil)
	}
	if w.CommentUpdatedAt != nil {
		w.CommentUpdatedAt = cloneTimePtr(w.CommentUpdatedAt)
	}
	if w.MutedUntil != nil {
		w.MutedUntil = cloneTimePtr(w.MutedUntil)
	}
	if w.WorktreeRemovalError != nil {
		cp := *w.WorktreeRemovalError
		w.WorktreeRemovalError = &cp
	}
	if w.UntrustedSource != nil {
		cp := *w.UntrustedSource
		w.UntrustedSource = &cp
	}
	if w.CheckoutStatus != nil {
		cs := *w.CheckoutStatus
		if cs.ConflictFiles != nil {
			cs.ConflictFiles = slices.Clone(cs.ConflictFiles)
		}
		if cs.Forge != nil {
			f := *cs.Forge
			f.SignedIn = cloneBoolPtr(f.SignedIn)
			cs.Forge = &f
		}
		if cs.PullRequest != nil {
			pr := *cs.PullRequest
			pr.Mergeable = cloneBoolPtr(pr.Mergeable)
			if pr.Checks != nil {
				checks := make([]protocol.CICheck, len(pr.Checks))
				for i, ch := range pr.Checks {
					if ch.Traits != nil {
						ch.Traits = slices.Clone(ch.Traits)
					}
					checks[i] = ch
				}
				pr.Checks = checks
			}
			cs.PullRequest = &pr
		}
		w.CheckoutStatus = &cs
	}
	return w
}

func cloneWorkspaces(src []protocol.Workspace) []protocol.Workspace {
	if src == nil {
		return nil
	}
	out := make([]protocol.Workspace, len(src))
	for i := range src {
		out[i] = cloneWorkspace(src[i])
	}
	return out
}

func (c *storeCache) clearAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.projectsByID)
	clear(c.projectsByPath)
	clear(c.workspacesByID)
	clear(c.workspacesParsed)
	c.wsListGen++
	c.wsListActiveValid = false
	c.wsListActive = nil
	c.wsListActiveUnreadable = nil
	c.wsListAllValid = false
	c.wsListAll = nil
	c.wsListAllUnreadable = nil
	clear(c.agentsByID)
	c.agentListGen++
	clear(c.agentLists)
	clear(c.wsMeta)
	clear(c.agentMeta)
	clear(c.timelineMaxSeq)
	clear(c.timelineHeadSeq)
	clear(c.timelineGen)
	clear(c.timelinePages)
	c.timelineCachedRow = 0
	c.searchGen++
	clear(c.searchCache)
	clear(c.subagentMaxSeq)
	clear(c.botItemMaxNum)
	clear(c.credPrincipals)
}

func (c *storeCache) getProject(id string) ([]byte, bool) {
	c.mu.RLock()
	b, ok := c.projectsByID[id]
	c.mu.RUnlock()
	return b, ok
}

func (c *storeCache) getProjectByPath(path string) ([]byte, bool) {
	c.mu.RLock()
	b, ok := c.projectsByPath[path]
	c.mu.RUnlock()
	return b, ok
}

func (c *storeCache) setProject(id, path string, raw []byte) {
	cp := slices.Clone(raw)
	c.mu.Lock()
	// If path changed for this id, clear path index so stale path doesn't linger.
	if _, existed := c.projectsByID[id]; existed {
		clear(c.projectsByPath)
	}
	c.projectsByID[id] = cp
	if path != "" {
		c.projectsByPath[path] = cp
	}
	c.mu.Unlock()
}

func (c *storeCache) deleteProject(id string) {
	c.mu.Lock()
	delete(c.projectsByID, id)
	clear(c.projectsByPath)
	c.mu.Unlock()
}

func (c *storeCache) getWorkspaceParsed(id string) (protocol.Workspace, bool) {
	c.mu.RLock()
	w, ok := c.workspacesParsed[id]
	c.mu.RUnlock()
	if !ok {
		return protocol.Workspace{}, false
	}
	return cloneWorkspace(w), true
}

func (c *storeCache) getWorkspaceList(includeArchived bool) ([]protocol.Workspace, []UnreadableRow, bool, uint64) {
	c.mu.RLock()
	gen := c.wsListGen
	if includeArchived {
		if c.wsListAllValid {
			list := cloneWorkspaces(c.wsListAll)
			unreadable := slices.Clone(c.wsListAllUnreadable)
			c.mu.RUnlock()
			return list, unreadable, true, gen
		}
	} else {
		if c.wsListActiveValid {
			list := cloneWorkspaces(c.wsListActive)
			unreadable := slices.Clone(c.wsListActiveUnreadable)
			c.mu.RUnlock()
			return list, unreadable, true, gen
		}
	}
	c.mu.RUnlock()
	return nil, nil, false, gen
}

func (c *storeCache) setWorkspaceList(includeArchived bool, gen uint64, list []protocol.Workspace, unreadable []UnreadableRow) {
	clonedList := cloneWorkspaces(list)
	clonedUnreadable := slices.Clone(unreadable)
	c.mu.Lock()
	if c.wsListGen == gen {
		if includeArchived {
			c.wsListAll = clonedList
			c.wsListAllUnreadable = clonedUnreadable
			c.wsListAllValid = true
		} else {
			c.wsListActive = clonedList
			c.wsListActiveUnreadable = clonedUnreadable
			c.wsListActiveValid = true
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setWorkspace(w protocol.Workspace, raw []byte) (metaChanged bool) {
	cp := slices.Clone(raw)
	cw := cloneWorkspace(w)
	next := wsTitleMeta{title: w.Title, branch: w.Branch}
	c.mu.Lock()
	prev, hadMeta := c.wsMeta[w.ID]
	c.workspacesByID[w.ID] = cp
	c.workspacesParsed[w.ID] = cw
	c.wsMeta[w.ID] = next
	c.wsListGen++
	c.wsListActiveValid = false
	c.wsListActive = nil
	c.wsListActiveUnreadable = nil
	c.wsListAllValid = false
	c.wsListAll = nil
	c.wsListAllUnreadable = nil
	if !hadMeta || prev != next {
		metaChanged = true
		// Workspace title/branch changed; invalidate cached searchTitle for agents in this workspace.
		for aid, am := range c.agentMeta {
			if am.workspaceID == w.ID {
				am.hasTitle = false
				c.agentMeta[aid] = am
			}
		}
	}
	c.mu.Unlock()
	return metaChanged
}

func (c *storeCache) cacheWorkspaceRead(w protocol.Workspace, raw []byte) {
	cp := slices.Clone(raw)
	cw := cloneWorkspace(w)
	c.mu.Lock()
	c.workspacesByID[w.ID] = cp
	c.workspacesParsed[w.ID] = cw
	c.wsMeta[w.ID] = wsTitleMeta{title: w.Title, branch: w.Branch}
	c.mu.Unlock()
}

func (c *storeCache) deleteWorkspace(id string) {
	c.mu.Lock()
	delete(c.workspacesByID, id)
	delete(c.workspacesParsed, id)
	delete(c.wsMeta, id)
	c.wsListGen++
	c.wsListActiveValid = false
	c.wsListActive = nil
	c.wsListActiveUnreadable = nil
	c.wsListAllValid = false
	c.wsListAll = nil
	c.wsListAllUnreadable = nil
	for aid, am := range c.agentMeta {
		if am.workspaceID == id {
			am.hasTitle = false
			c.agentMeta[aid] = am
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) getWorkspaceMeta(id string) (wsTitleMeta, bool) {
	c.mu.RLock()
	m, ok := c.wsMeta[id]
	c.mu.RUnlock()
	return m, ok
}

func (c *storeCache) setWorkspaceMeta(id string, m wsTitleMeta) {
	c.mu.Lock()
	c.wsMeta[id] = m
	c.mu.Unlock()
}

func (c *storeCache) getAgent(id string) ([]byte, bool) {
	c.mu.RLock()
	b, ok := c.agentsByID[id]
	c.mu.RUnlock()
	return b, ok
}

func (c *storeCache) getAgentList(workspaceID string, includeArchived bool) (cachedAgentList, bool, uint64) {
	key := agentListKey{workspaceID: workspaceID, includeArchived: includeArchived}
	c.mu.RLock()
	gen := c.agentListGen
	entry, ok := c.agentLists[key]
	c.mu.RUnlock()
	return entry, ok, gen
}

func (c *storeCache) setAgentList(workspaceID string, includeArchived bool, gen uint64, raws [][]byte, unreadable []UnreadableRow) {
	key := agentListKey{workspaceID: workspaceID, includeArchived: includeArchived}
	entry := cachedAgentList{
		raws:       raws,
		unreadable: slices.Clone(unreadable),
	}
	c.mu.Lock()
	if c.agentListGen == gen {
		if len(c.agentLists) >= 128 {
			clear(c.agentLists)
		}
		c.agentLists[key] = entry
	}
	c.mu.Unlock()
}

func (c *storeCache) setAgent(id, workspaceID, cwd string, raw []byte, mutate bool) {
	cp := slices.Clone(raw)
	c.mu.Lock()
	c.agentsByID[id] = cp
	am := c.agentMeta[id]
	if am.workspaceID != workspaceID {
		am.hasTitle = false
	}
	am.workspaceID = workspaceID
	am.cwd = cwd
	c.agentMeta[id] = am
	if mutate {
		c.agentListGen++
		clear(c.agentLists)
	}
	c.mu.Unlock()
}

func (c *storeCache) getAgentMeta(id string) (agentIndexMeta, bool) {
	c.mu.RLock()
	m, ok := c.agentMeta[id]
	c.mu.RUnlock()
	return m, ok
}

func (c *storeCache) setAgentSearchTitle(id, workspaceID, cwd, searchTitle string) {
	c.mu.Lock()
	am := c.agentMeta[id]
	am.workspaceID = workspaceID
	am.cwd = cwd
	am.searchTitle = searchTitle
	am.hasTitle = true
	c.agentMeta[id] = am
	c.mu.Unlock()
}

func (c *storeCache) invalidateSearchTitles() {
	c.mu.Lock()
	for id, am := range c.agentMeta {
		am.hasTitle = false
		c.agentMeta[id] = am
	}
	c.mu.Unlock()
}

func (c *storeCache) deleteAgent(id string) {
	c.mu.Lock()
	delete(c.agentsByID, id)
	delete(c.agentMeta, id)
	delete(c.timelineMaxSeq, id)
	delete(c.timelineHeadSeq, id)
	c.timelineGen[id]++
	for k, v := range c.timelinePages {
		if k.agentID == id {
			c.timelineCachedRow -= len(v.rows)
			delete(c.timelinePages, k)
		}
	}
	c.searchGen++
	clear(c.searchCache)
	c.agentListGen++
	clear(c.agentLists)
	c.mu.Unlock()
}

func (c *storeCache) invalidateAgentsAndWorkspaces() {
	c.mu.Lock()
	clear(c.agentsByID)
	clear(c.workspacesByID)
	clear(c.workspacesParsed)
	c.wsListGen++
	c.wsListActiveValid = false
	c.wsListActive = nil
	c.wsListActiveUnreadable = nil
	c.wsListAllValid = false
	c.wsListAll = nil
	c.wsListAllUnreadable = nil
	c.agentListGen++
	clear(c.agentLists)
	clear(c.wsMeta)
	clear(c.agentMeta)
	c.mu.Unlock()
}

func (c *storeCache) getTimelineMaxSeq(agentID string) (int64, bool) {
	c.mu.RLock()
	v, ok := c.timelineMaxSeq[agentID]
	c.mu.RUnlock()
	return v, ok
}

func (c *storeCache) setTimelineMaxSeq(agentID string, seq int64) {
	c.mu.Lock()
	c.timelineMaxSeq[agentID] = seq
	c.mu.Unlock()
}

func (c *storeCache) getTimelineHeadSeq(agentID string) (int64, bool) {
	c.mu.RLock()
	v, ok := c.timelineHeadSeq[agentID]
	c.mu.RUnlock()
	return v, ok
}

func (c *storeCache) setTimelineHeadSeq(agentID string, seq int64) {
	c.mu.Lock()
	c.timelineHeadSeq[agentID] = seq
	c.mu.Unlock()
}

func (c *storeCache) invalidateTimelineHeadSeq(agentID string) {
	c.mu.Lock()
	delete(c.timelineHeadSeq, agentID)
	c.mu.Unlock()
}

func (c *storeCache) getSubagentMaxSeq(parentID, subagentID string) (int64, bool) {
	c.mu.RLock()
	v, ok := c.subagentMaxSeq[[2]string{parentID, subagentID}]
	c.mu.RUnlock()
	return v, ok
}

func (c *storeCache) setSubagentMaxSeq(parentID, subagentID string, seq int64) {
	c.mu.Lock()
	c.subagentMaxSeq[[2]string{parentID, subagentID}] = seq
	c.mu.Unlock()
}

func (c *storeCache) deleteSubagentParent(parentID string) {
	c.mu.Lock()
	for k := range c.subagentMaxSeq {
		if k[0] == parentID {
			delete(c.subagentMaxSeq, k)
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) getBotItemMaxNum(botID string) (int, bool) {
	c.mu.RLock()
	v, ok := c.botItemMaxNum[botID]
	c.mu.RUnlock()
	return v, ok
}

func (c *storeCache) setBotItemMaxNum(botID string, n int) {
	c.mu.Lock()
	if cur, ok := c.botItemMaxNum[botID]; !ok || n > cur {
		c.botItemMaxNum[botID] = n
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateBotItemMaxNum(botID string) {
	c.mu.Lock()
	if botID == "" {
		clear(c.botItemMaxNum)
	} else {
		delete(c.botItemMaxNum, botID)
	}
	c.mu.Unlock()
}

func cloneAccessPrincipal(p protocol.AccessPrincipal) protocol.AccessPrincipal {
	if p.Permissions != nil {
		p.Permissions = slices.Clone(p.Permissions)
	}
	if p.LastSeenAt != nil {
		t := *p.LastSeenAt
		p.LastSeenAt = &t
	}
	if p.ExpiresAt != nil {
		t := *p.ExpiresAt
		p.ExpiresAt = &t
	}
	return p
}

func (c *storeCache) getPrincipalForCred(cred string) (protocol.AccessPrincipal, bool) {
	c.mu.RLock()
	p, ok := c.credPrincipals[cred]
	c.mu.RUnlock()
	if !ok {
		return protocol.AccessPrincipal{}, false
	}
	return cloneAccessPrincipal(p), true
}

func (c *storeCache) setPrincipalForCred(cred string, p protocol.AccessPrincipal) {
	cp := cloneAccessPrincipal(p)
	c.mu.Lock()
	if len(c.credPrincipals) >= 256 {
		clear(c.credPrincipals)
	}
	c.credPrincipals[cred] = cp
	c.mu.Unlock()
}

func (c *storeCache) clearCredPrincipals() {
	c.mu.Lock()
	clear(c.credPrincipals)
	c.mu.Unlock()
}

// preparedStmts caches compiled *sql.Stmt instances for hot read and write queries,
// avoiding repeated SQLite SQL parsing and VDBE compilation in modernc.org/sqlite.
type preparedStmts struct {
	// Writer statements (on s.db, executed under s.mu)
	insertTimeline          *sql.Stmt
	insertTimelineBatch32   *sql.Stmt
	updateTimelineStreaming *sql.Stmt
	selectTimelineMeta      *sql.Stmt
	upsertAgent             *sql.Stmt
	upsertWorkspace         *sql.Stmt
	upsertProject           *sql.Stmt
	upsertBotItem           *sql.Stmt
	maxBotItemNum           *sql.Stmt
	selectSearchText        *sql.Stmt
	updateSearchText        *sql.Stmt
	deleteSearchText        *sql.Stmt
	insertSearchText        *sql.Stmt
	insertSearchTextBatch32 *sql.Stmt
	deleteAgentFileTool     *sql.Stmt
	insertAgentFile         *sql.Stmt
	insertAgentFileBatch32  *sql.Stmt

	// Reader statements (on s.roDB(), safe for concurrent use)
	getProject              *sql.Stmt
	findProjectByPath       *sql.Stmt
	getWorkspace            *sql.Stmt
	getAgent                *sql.Stmt
	fetchTimelineActive     *sql.Stmt
	fetchTimelineAll        *sql.Stmt
	timelineMaxSeq          *sql.Stmt
	timelineHeadSeq         *sql.Stmt
	hasTimelineRowsAfter    *sql.Stmt
	hasTimelineRowsBefore   *sql.Stmt
	activeRowsBefore        *sql.Stmt
	activeRowsRange         *sql.Stmt
	prevDiffTurnSeq         *sql.Stmt
	prevLegacyTurnStop      *sql.Stmt
	listTimelinePrompts     *sql.Stmt
	turnRows                *sql.Stmt
	findTimelineByItemID    *sql.Stmt
	firstUserItem           *sql.Stmt
	firstExchangeReplies    *sql.Stmt
	listAgentsByWSActive    *sql.Stmt
	listAgentsByWSAll       *sql.Stmt
	listAgentsActive        *sql.Stmt
	listAgentsAll           *sql.Stmt
	listWorkspacesActive    *sql.Stmt
	listWorkspacesAll       *sql.Stmt
	principalForCredential  *sql.Stmt
	listBotItemCounts       *sql.Stmt
	listBotSuggestionCounts *sql.Stmt
	searchTextFTSSingleTerm *sql.Stmt
	selectTimelineItemJSON  *sql.Stmt
}

func (s *Store) prepareHotStmts() error {
	w := s.db
	r := s.roDB()
	ps := &preparedStmts{}
	var err error
	prep := func(db *sql.DB, dst **sql.Stmt, q string) {
		if err != nil {
			return
		}
		*dst, err = db.Prepare(q)
	}

	// Writer statements
	prep(w, &ps.insertTimeline, `INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id) VALUES (?, ?, ?, 0, ?, ?, ?, ?, ?)`)
	prep(w, &ps.insertTimelineBatch32, `INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id) VALUES `+strings.TrimSuffix(strings.Repeat(`(?, ?, ?, 0, ?, ?, ?, ?, ?),`, 32), `,`))
	prep(w, &ps.updateTimelineStreaming, `UPDATE timeline_rows SET item_json = ? WHERE session_id = ? AND seq = ?`)
	prep(w, &ps.selectTimelineMeta, `SELECT ts, retired, item_type, turn_id, item_id FROM timeline_rows WHERE session_id = ? AND seq = ?`)
	prep(w, &ps.upsertAgent, `INSERT INTO sessions(id, workspace_id, cwd, archived, data, seq, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, cwd=excluded.cwd, archived=excluded.archived, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertWorkspace, `INSERT INTO workspaces(id, project_id, cwd, archived, data, seq, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, cwd=excluded.cwd, archived=excluded.archived, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertProject, `INSERT INTO projects(id, path, name, data, seq, updated_at) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET path=excluded.path, name=excluded.name, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertBotItem, `INSERT INTO bot_items(id, bot_id, group_id, number, status, data, updated_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET bot_id=excluded.bot_id, group_id=excluded.group_id, number=excluded.number, status=excluded.status, data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.maxBotItemNum, `SELECT COALESCE(MAX(number), 0) FROM bot_items WHERE bot_id = ?`)
	prep(w, &ps.selectSearchText, `SELECT kind, text FROM session_search_text WHERE session_id = ? AND seq = ? AND kind != ?`)
	prep(w, &ps.updateSearchText, `UPDATE session_search_text SET text = ?, ts = ? WHERE session_id = ? AND seq = ? AND kind = ?`)
	prep(w, &ps.deleteSearchText, `DELETE FROM session_search_text WHERE session_id = ? AND seq = ? AND kind != ?`)
	prep(w, &ps.insertSearchText, `INSERT INTO session_search_text(session_id, seq, kind, text, ts) VALUES (?, ?, ?, ?, ?)`)
	prep(w, &ps.insertSearchTextBatch32, `INSERT INTO session_search_text(session_id, seq, kind, text, ts) VALUES `+strings.TrimSuffix(strings.Repeat(`(?, ?, ?, ?, ?),`, 32), `,`))
	prep(w, &ps.deleteAgentFileTool, `DELETE FROM session_files WHERE session_id = ? AND turn_seq = ? AND source = ?`)
	prep(w, &ps.insertAgentFile, `INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(session_id, path, turn_seq) DO NOTHING`)
	prep(w, &ps.insertAgentFileBatch32, `INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source) VALUES `+strings.TrimSuffix(strings.Repeat(`(?, ?, ?, ?, ?, ?),`, 32), `,`)+` ON CONFLICT(session_id, path, turn_seq) DO NOTHING`)

	// Reader statements
	prep(r, &ps.getProject, `SELECT data FROM projects WHERE id = ?`)
	prep(r, &ps.findProjectByPath, `SELECT data FROM projects WHERE path = ?`)
	prep(r, &ps.getWorkspace, `SELECT data FROM workspaces WHERE id = ?`)
	prep(r, &ps.getAgent, `SELECT data FROM sessions WHERE id = ?`)
	prep(r, &ps.fetchTimelineActive, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq > ? ORDER BY seq ASC LIMIT ?`)
	prep(r, &ps.fetchTimelineAll, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND seq > ? ORDER BY seq ASC LIMIT ?`)
	prep(r, &ps.timelineMaxSeq, `SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ?`)
	prep(r, &ps.timelineHeadSeq, `SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ? AND retired = 0`)
	prep(r, &ps.hasTimelineRowsAfter, `SELECT EXISTS(SELECT 1 FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq > ?)`)
	prep(r, &ps.hasTimelineRowsBefore, `SELECT EXISTS(SELECT 1 FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq < ?)`)
	prep(r, &ps.activeRowsBefore, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq < ? ORDER BY seq DESC LIMIT ?`)
	prep(r, &ps.activeRowsRange, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq > ? AND seq < ? ORDER BY seq ASC`)
	prep(r, &ps.prevDiffTurnSeq, `SELECT seq FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq < ? AND turn_id != ? ORDER BY seq DESC LIMIT 1`)
	prep(r, &ps.prevLegacyTurnStop, `SELECT seq, turn_id, item_type FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq < ? AND (turn_id != '' OR item_type = 'user_message') ORDER BY seq DESC LIMIT 1`)
	prep(r, &ps.listTimelinePrompts, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND item_type = 'user_message' ORDER BY seq ASC`)
	prep(r, &ps.turnRows, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND turn_id != '' AND turn_id = ? AND +retired = 0 ORDER BY seq ASC`)
	prep(r, &ps.findTimelineByItemID, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND item_id != '' AND item_id = ? AND retired = 0 ORDER BY seq DESC LIMIT 1`)
	prep(r, &ps.firstUserItem, `SELECT item_json FROM timeline_rows WHERE session_id = ? AND item_type = 'user_message' ORDER BY seq ASC LIMIT 1`)
	prep(r, &ps.firstExchangeReplies, `SELECT item_json FROM timeline_rows WHERE session_id = ? AND turn_id != '' AND turn_id = ? AND item_type = 'assistant_message' ORDER BY seq ASC`)
	prep(r, &ps.listAgentsByWSActive, `SELECT id, workspace_id, cwd, data FROM sessions WHERE workspace_id = ? AND archived = 0 ORDER BY updated_at DESC`)
	prep(r, &ps.listAgentsByWSAll, `SELECT id, workspace_id, cwd, data FROM sessions WHERE workspace_id = ? ORDER BY updated_at DESC`)
	prep(r, &ps.listAgentsActive, `SELECT id, workspace_id, cwd, data FROM sessions WHERE archived = 0 ORDER BY updated_at DESC`)
	prep(r, &ps.listAgentsAll, `SELECT id, workspace_id, cwd, data FROM sessions ORDER BY updated_at DESC`)
	prep(r, &ps.listWorkspacesActive, `SELECT id, project_id, cwd, data FROM workspaces WHERE archived = 0 ORDER BY updated_at DESC`)
	prep(r, &ps.listWorkspacesAll, `SELECT id, project_id, cwd, data FROM workspaces ORDER BY updated_at DESC`)
	prep(r, &ps.principalForCredential, `SELECT p.data FROM access_credentials c JOIN access_principals p ON p.id = c.principal_id WHERE c.token_hash = ?`)
	prep(r, &ps.listBotItemCounts, `SELECT bot_id, SUM(CASE WHEN status = 'needs_you' THEN 1 ELSE 0 END), COUNT(*) FROM bot_items WHERE status != 'closed' GROUP BY bot_id`)
	prep(r, &ps.listBotSuggestionCounts, `SELECT bot_id, COUNT(*) FROM bot_suggestions WHERE status = 'open' GROUP BY bot_id`)
	prep(r, &ps.selectTimelineItemJSON, `SELECT item_json FROM timeline_rows WHERE session_id = ? AND seq = ?`)
	if s.searchFTS {
		prep(r, &ps.searchTextFTSSingleTerm, `
			SELECT s.session_id, s.seq, s.kind, s.ts
			FROM session_search_fts f CROSS JOIN session_search_text s ON s.rowid = f.rowid
			WHERE session_search_fts MATCH ? AND instr(s.text, ?) > 0
		`)
	}

	if err != nil {
		ps.closeAll()
		return err
	}
	s.stmts = ps
	return nil
}

func (ps *preparedStmts) closeReadStmts() {
	if ps == nil {
		return
	}
	for _, st := range []*sql.Stmt{
		ps.getProject, ps.findProjectByPath, ps.getWorkspace, ps.getAgent,
		ps.fetchTimelineActive, ps.fetchTimelineAll, ps.timelineMaxSeq, ps.timelineHeadSeq,
		ps.hasTimelineRowsAfter, ps.hasTimelineRowsBefore, ps.activeRowsBefore, ps.activeRowsRange,
		ps.prevDiffTurnSeq, ps.prevLegacyTurnStop, ps.listTimelinePrompts, ps.turnRows,
		ps.findTimelineByItemID, ps.firstUserItem, ps.firstExchangeReplies,
		ps.listAgentsByWSActive, ps.listAgentsByWSAll, ps.listAgentsActive, ps.listAgentsAll,
		ps.listWorkspacesActive, ps.listWorkspacesAll, ps.principalForCredential,
		ps.listBotItemCounts, ps.listBotSuggestionCounts, ps.searchTextFTSSingleTerm, ps.selectTimelineItemJSON,
	} {
		if st != nil {
			_ = st.Close()
		}
	}
}

func (ps *preparedStmts) closeWriteStmts() {
	if ps == nil {
		return
	}
	for _, st := range []*sql.Stmt{
		ps.insertTimeline, ps.insertTimelineBatch32, ps.updateTimelineStreaming, ps.selectTimelineMeta,
		ps.upsertAgent, ps.upsertWorkspace, ps.upsertProject,
		ps.upsertBotItem, ps.maxBotItemNum,
		ps.selectSearchText, ps.updateSearchText, ps.deleteSearchText, ps.insertSearchText, ps.insertSearchTextBatch32,
		ps.deleteAgentFileTool, ps.insertAgentFile, ps.insertAgentFileBatch32,
	} {
		if st != nil {
			_ = st.Close()
		}
	}
}

func (ps *preparedStmts) closeAll() {
	ps.closeReadStmts()
	ps.closeWriteStmts()
}

// Keep time import used by cloneAccessPrincipal.
var _ = time.Time{}
