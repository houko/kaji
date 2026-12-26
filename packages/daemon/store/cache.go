//go:build !js

package store

import (
	"database/sql"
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
	projectsByID    map[string][]byte
	projectsByPath  map[string][]byte
	projectNameByID map[string]string

	// Parsed workspace caches (deep-cloned on read via cloneWorkspace; invalidated on any workspace write/delete).
	workspacesParsed       map[string]protocol.Workspace
	wsProjectID            map[string]string
	wsListGen              uint64
	wsListActiveValid      bool
	wsListActive           []protocol.Workspace
	wsListActiveUnreadable []UnreadableRow
	wsActiveDirs           map[string]struct{}  // lazily built from wsListActive on first lookup
	wsActiveBaseByCwd      map[string]string    // lazily built from wsListActive on first lookup
	wsActiveBases          []workspaceBaseEntry // lazily built from wsListActive on first lookup
	wsActiveBasesBuilt     bool
	wsListAllValid         bool
	wsListAll              []protocol.Workspace
	wsListAllUnreadable    []UnreadableRow

	// Parsed session caches (deep-cloned on read when flat; raw JSON fallback for complex fields).
	agentsByID   map[string]cachedAgent
	agentListGen uint64
	agentLists   map[agentListKey]cachedAgentList

	// Lightweight metadata caches for indexing fast paths.
	wsMeta    map[string]wsTitleMeta
	agentMeta map[string]agentIndexMeta

	// Per-agent timeline sequence watermarks.
	timelineMaxSeq  map[string]int64 // MAX(seq) including retired
	timelineHeadSeq map[string]int64 // MAX(seq) where retired = 0

	// Bounded per-agent decoded timeline page & prompt caches (invalidated on any timeline mutation for agentID).
	timelineGen         map[string]uint64
	timelinePages       map[timelinePageKey]cachedTimelinePage
	timelineCachedRow   int
	timelinePrompts     map[string][]protocol.TimelineRow
	timelineRetiredSeqs map[retiredSeqsKey][]int64
	timelineRowMeta     map[timelineRowKey]timelineRowMeta

	// Bounded SearchText query cache (invalidated on any session_search_text mutation).
	searchGen   uint64
	searchCache map[uint64]cachedSearchResult

	// Bounded SessionFiles query cache (invalidated on any session_files mutation).
	sessionFilesGen   uint64
	sessionFilesCache map[uint64]cachedSessionFilesResult

	// Per-(parent, subagent) max sequence watermark.
	subagentMaxSeq map[[2]string]int64

	// Per-bot max bot_items.number watermark.
	botItemMaxNum map[string]int

	// Authenticated principal cache keyed by raw credential string (bounded).
	credPrincipals map[string]protocol.AccessPrincipal

	// Schedules cache (parsed, deep-cloned on read; invalidated on SaveSchedule/DeleteSchedule).
	scheduleGen       uint64
	schedulesParsed   map[string]protocol.Schedule
	scheduleListValid bool
	scheduleList      []protocol.Schedule

	// Workflows cache (parsed when linear, raw JSON for state-machine specs; invalidated on SaveWorkflow/DeleteWorkflow).
	workflowGen       uint64
	workflowsByID     map[string]cachedWorkflow
	workflowListValid bool
	workflowList      []cachedWorkflow

	// Boards & board cards parsed caches (invalidated on board/card writes and deletes).
	boardGen            uint64
	boardsByID          map[string]protocol.Board
	boardLists          map[string][]protocol.Board
	boardCardGen        uint64
	boardCardsByID      map[string]protocol.BoardCard
	boardCardsByBoard   map[string][]protocol.BoardCard
	boardCardsBySession map[string][]protocol.BoardCard

	// Bots, bot counts, bot items, and bot suggestions caches.
	botGen        uint64
	botCountGen   uint64
	botsByID      map[string]protocol.Bot
	botIDByHandle map[string]string
	botCountsByID map[string]botCounts
	botListValid  bool
	botList       []protocol.Bot
	botItemGen    uint64
	botItemsByID  map[string]cachedBotItem
	botItemLists  map[protocol.BotItemListRequest][]cachedBotItem
	botSugGen     uint64
	botSugByID    map[string]protocol.BotSuggestion
	botSugLists   map[botSugListKey][]protocol.BotSuggestion

	// Plugins raw JSON cache (invalidated on SavePlugin/DeletePlugin).
	pluginGen       uint64
	pluginsByID     map[string][]byte
	pluginListValid bool
	pluginListRaw   [][]byte

	// Usage records caches (invalidated/updated on SaveUsageRecord).
	usageGen          uint64
	usageMinValid     bool
	usageMinHasRow    bool
	usageMinEnded     int64
	usageTokensValid  bool
	usageTokens       map[string]protocol.SessionUsage
	usageHistoryCache map[uint64]cachedUsageHistory
	usageLogValid     bool
	usageLogOverflow  bool
	usageLog          []compactUsageRec
	usageIntern       []string
	usageInternMap    map[string]uint32

	// Secrets cache keyed by (scope, scopeID); invalidated on UpsertSecret/DeleteSecret and DeleteProject/DeleteWorkspace.
	secretsGen     uint64
	secretsByScope map[secretScopeKey][]SecretRow

	// Shared MCP servers cache keyed by (scope, scopeID); invalidated on Save/Delete and DeleteProject.
	mcpServersGen     uint64
	mcpServersByScope map[mcpScopeKey][]protocol.SharedMcpServer

	// Settled rules cache keyed by (scopeID, rule); invalidated by scope on project/workspace/session delete.
	settledRulesGen uint64
	settledRules    map[settledRuleKey]bool

	// Cloud nodes parsed cache (invalidated on SaveCloudNode/DeleteCloudNode).
	cloudNodesGen   uint64
	cloudNodesValid bool
	cloudNodes      []CloudNodeRecord

	// Control tasks cache (invalidated on SaveControlTask/DeleteControlTask).
	controlTasksGen   uint64
	controlTasksValid bool
	controlTasks      []cachedControlTask
}

type retiredSeqsKey struct {
	sessionID string
	epoch     int
}

type cachedUsageHistory struct {
	queryKey string
	history  protocol.UsageHistory
}

type compactUsageRec struct {
	endedAt    int64
	inTok      int64
	cachedTok  int64
	outTok     int64
	costUSD    float64
	provID     uint16
	modelID    uint16
	projID     uint16
	projNameID uint16
}

type secretScopeKey struct {
	scope   string
	scopeID string
}

type mcpScopeKey struct {
	scope   protocol.SecretScope
	scopeID string
}

type settledRuleKey struct {
	scopeID string
	rule    string
}

type cachedControlTask struct {
	task   ControlTask
	raw    []byte
	hasRaw bool
}

type workspaceBaseEntry struct {
	cwd        string
	baseBranch string
}

type cachedWorkflow struct {
	wf     protocol.WorkflowSpec
	raw    []byte // set for state-machine workflows so callers get fresh JSON-unmarshaled copies
	hasRaw bool
}

type botCounts struct {
	needsYou        int
	openItems       int
	openSuggestions int
}

type cachedBotItem struct {
	item   protocol.BotItem
	raw    []byte // set when Studio != nil so callers get fresh JSON-unmarshaled copies
	hasRaw bool
}

type botSugListKey struct {
	botID           string
	includeResolved bool
}

func newStoreCache() *storeCache {
	return &storeCache{
		projectsByID:        make(map[string][]byte),
		projectsByPath:      make(map[string][]byte),
		projectNameByID:     make(map[string]string),
		workspacesParsed:    make(map[string]protocol.Workspace),
		wsProjectID:         make(map[string]string),
		agentsByID:          make(map[string]cachedAgent),
		agentLists:          make(map[agentListKey]cachedAgentList),
		wsMeta:              make(map[string]wsTitleMeta),
		agentMeta:           make(map[string]agentIndexMeta),
		timelineMaxSeq:      make(map[string]int64),
		timelineHeadSeq:     make(map[string]int64),
		timelineGen:         make(map[string]uint64),
		timelinePages:       make(map[timelinePageKey]cachedTimelinePage),
		timelinePrompts:     make(map[string][]protocol.TimelineRow),
		timelineRetiredSeqs: make(map[retiredSeqsKey][]int64),
		timelineRowMeta:     make(map[timelineRowKey]timelineRowMeta),
		searchCache:         make(map[uint64]cachedSearchResult),
		sessionFilesCache:   make(map[uint64]cachedSessionFilesResult),
		subagentMaxSeq:      make(map[[2]string]int64),
		botItemMaxNum:       make(map[string]int),
		credPrincipals:      make(map[string]protocol.AccessPrincipal),
		schedulesParsed:     make(map[string]protocol.Schedule),
		workflowsByID:       make(map[string]cachedWorkflow),
		boardsByID:          make(map[string]protocol.Board),
		boardLists:          make(map[string][]protocol.Board),
		boardCardsByID:      make(map[string]protocol.BoardCard),
		boardCardsByBoard:   make(map[string][]protocol.BoardCard),
		boardCardsBySession: make(map[string][]protocol.BoardCard),
		botsByID:            make(map[string]protocol.Bot),
		botIDByHandle:       make(map[string]string),
		botCountsByID:       make(map[string]botCounts),
		botItemsByID:        make(map[string]cachedBotItem),
		botItemLists:        make(map[protocol.BotItemListRequest][]cachedBotItem),
		botSugByID:          make(map[string]protocol.BotSuggestion),
		botSugLists:         make(map[botSugListKey][]protocol.BotSuggestion),
		pluginsByID:         make(map[string][]byte),
		usageHistoryCache:   make(map[uint64]cachedUsageHistory),
		mcpServersByScope:   make(map[mcpScopeKey][]protocol.SharedMcpServer),
		settledRules:        make(map[settledRuleKey]bool),
		secretsByScope:      make(map[secretScopeKey][]SecretRow),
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

type cachedSessionFilesResult struct {
	queryKey string
	files    []protocol.SessionFileTouch
}

type timelineRowKey struct {
	sessionID string
	seq       int64
}

type timelineRowMeta struct {
	ts          int64
	retired     bool
	itemType    string
	turnID      string
	itemID      string
	searchKind  string
	searchText  string
	hadToolFile bool
}

const (
	maxTimelineCachedPages = 64
	maxTimelineCachedRows  = 4096
	maxTimelineRowMeta     = 256
	maxSearchCacheEntries  = 64
	maxSessionFilesEntries = 64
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
	nExitCodes := 0
	for i := range out {
		if d := out[i].Item.Detail; d != nil {
			nDetails++
			if d.ExitCode != nil {
				nExitCodes++
			}
		}
	}
	var details []protocol.ToolCallDetail
	if nDetails > 0 {
		details = make([]protocol.ToolCallDetail, nDetails)
	}
	var exitCodes []int
	if nExitCodes > 0 {
		exitCodes = make([]int, nExitCodes)
	}
	di := 0
	ei := 0
	for i := range out {
		it := &out[i].Item
		if it.Detail != nil {
			details[di] = *it.Detail
			if details[di].ExitCode != nil {
				exitCodes[ei] = *details[di].ExitCode
				details[di].ExitCode = &exitCodes[ei]
				ei++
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
		if it.Repeat != nil {
			cp := *it.Repeat
			it.Repeat = &cp
		}
		if it.Retry != nil {
			cp := *it.Retry
			it.Retry = &cp
		}
		if it.Handover != nil {
			cp := *it.Handover
			it.Handover = &cp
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
	delete(c.timelinePrompts, agentID)
	for k := range c.timelineRetiredSeqs {
		if k.sessionID == agentID {
			delete(c.timelineRetiredSeqs, k)
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) getTimelineRetiredSeqs(sessionID string, epoch int) ([]int64, bool, uint64) {
	c.mu.RLock()
	gen := c.timelineGen[sessionID]
	seqs, ok := c.timelineRetiredSeqs[retiredSeqsKey{sessionID: sessionID, epoch: epoch}]
	if ok {
		cloned := slices.Clone(seqs)
		c.mu.RUnlock()
		return cloned, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setTimelineRetiredSeqs(sessionID string, epoch int, gen uint64, seqs []int64) {
	cloned := slices.Clone(seqs)
	c.mu.Lock()
	if c.timelineGen[sessionID] == gen {
		if len(c.timelineRetiredSeqs) >= maxTimelineCachedPages {
			clear(c.timelineRetiredSeqs)
		}
		c.timelineRetiredSeqs[retiredSeqsKey{sessionID: sessionID, epoch: epoch}] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) getTimelinePrompts(agentID string) ([]protocol.TimelineRow, bool, uint64) {
	c.mu.RLock()
	gen := c.timelineGen[agentID]
	rows, ok := c.timelinePrompts[agentID]
	if ok {
		cloned := cloneTimelineRows(rows)
		c.mu.RUnlock()
		return cloned, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setTimelinePrompts(agentID string, gen uint64, rows []protocol.TimelineRow) {
	if len(rows) > maxTimelineCachedRows/2 || !timelineRowsCacheable(rows) {
		return
	}
	cloned := cloneTimelineRows(rows)
	c.mu.Lock()
	if c.timelineGen[agentID] == gen {
		if len(c.timelinePrompts) >= maxTimelineCachedPages {
			clear(c.timelinePrompts)
		}
		c.timelinePrompts[agentID] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) getTimelineRowMeta(sessionID string, seq int64) (timelineRowMeta, bool) {
	c.mu.RLock()
	m, ok := c.timelineRowMeta[timelineRowKey{sessionID: sessionID, seq: seq}]
	c.mu.RUnlock()
	return m, ok
}

func (c *storeCache) setTimelineRowMeta(sessionID string, seq int64, m timelineRowMeta) {
	c.mu.Lock()
	if len(c.timelineRowMeta) >= maxTimelineRowMeta {
		clear(c.timelineRowMeta)
	}
	c.timelineRowMeta[timelineRowKey{sessionID: sessionID, seq: seq}] = m
	c.mu.Unlock()
}

func (c *storeCache) invalidateTimelineRowMetaForSession(sessionID string) {
	c.mu.Lock()
	for k := range c.timelineRowMeta {
		if k.sessionID == sessionID {
			delete(c.timelineRowMeta, k)
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) clearTimelineRowMeta() {
	c.mu.Lock()
	clear(c.timelineRowMeta)
	c.mu.Unlock()
}

const (
	fnv64Offset = uint64(14695981039346656037)
	fnv64Prime  = uint64(1099511628211)
)

func fnv64aBytes(b []byte) uint64 {
	h := fnv64Offset
	for _, c := range b {
		h ^= uint64(c)
		h *= fnv64Prime
	}
	return h
}

func appendSessionFilesCacheKey(dst []byte, q SessionFilesQuery) (uint64, []byte) {
	b := dst[:0]
	if !q.After.IsZero() {
		b = strconv.AppendInt(b, q.After.UnixNano(), 10)
	}
	b = append(b, '|')
	if !q.Before.IsZero() {
		b = strconv.AppendInt(b, q.Before.UnixNano(), 10)
	}
	b = append(b, '|')
	for _, id := range q.SessionIDs {
		b = append(b, id...)
		b = append(b, 0)
	}
	b = append(b, 1)
	for _, p := range q.Patterns {
		b = append(b, p...)
		b = append(b, 0)
	}
	return fnv64aBytes(b), b
}

func (c *storeCache) getSessionFilesResult(hash uint64, keyBytes []byte) ([]protocol.SessionFileTouch, bool, uint64) {
	c.mu.RLock()
	gen := c.sessionFilesGen
	entry, ok := c.sessionFilesCache[hash]
	if ok && entry.queryKey == string(keyBytes) {
		files := slices.Clone(entry.files)
		c.mu.RUnlock()
		return files, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setSessionFilesResult(hash uint64, keyBytes []byte, gen uint64, files []protocol.SessionFileTouch) {
	cloned := slices.Clone(files)
	keyStr := string(keyBytes)
	c.mu.Lock()
	if c.sessionFilesGen == gen {
		if len(c.sessionFilesCache) >= maxSessionFilesEntries {
			clear(c.sessionFilesCache)
		}
		c.sessionFilesCache[hash] = cachedSessionFilesResult{
			queryKey: keyStr,
			files:    cloned,
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateSessionFiles() {
	c.mu.Lock()
	c.sessionFilesGen++
	clear(c.sessionFilesCache)
	c.mu.Unlock()
}

func appendSearchCacheKey(dst []byte, q SearchTextQuery, limit int) (uint64, []byte) {
	b := dst[:0]
	b = strconv.AppendInt(b, int64(limit), 10)
	b = append(b, '|')
	b = strconv.AppendInt(b, int64(max(q.Offset, 0)), 10)
	b = append(b, '|')
	if !q.After.IsZero() {
		b = strconv.AppendInt(b, q.After.UnixNano(), 10)
	}
	b = append(b, '|')
	if !q.Before.IsZero() {
		b = strconv.AppendInt(b, q.Before.UnixNano(), 10)
	}
	b = append(b, '|')
	for _, id := range q.SessionIDs {
		b = append(b, id...)
		b = append(b, 0)
	}
	b = append(b, 1)
	for _, t := range q.Terms {
		b = append(b, t...)
		b = append(b, 0)
	}
	b = append(b, 1)
	for _, t := range q.Exclude {
		b = append(b, t...)
		b = append(b, 0)
	}
	b = append(b, 1)
	for _, k := range q.Kinds {
		b = append(b, k...)
		b = append(b, 0)
	}
	return fnv64aBytes(b), b
}

func (c *storeCache) getSearchResult(hash uint64, keyBytes []byte) ([]SearchHit, bool, bool, uint64) {
	c.mu.RLock()
	gen := c.searchGen
	entry, ok := c.searchCache[hash]
	if ok && entry.queryKey == string(keyBytes) {
		hits := slices.Clone(entry.hits)
		hasMore := entry.hasMore
		c.mu.RUnlock()
		return hits, hasMore, true, gen
	}
	c.mu.RUnlock()
	return nil, false, false, gen
}

func (c *storeCache) setSearchResult(hash uint64, keyBytes []byte, gen uint64, hits []SearchHit, hasMore bool) {
	cloned := slices.Clone(hits)
	keyStr := string(keyBytes)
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

type cachedAgent struct {
	snap   protocol.SessionSnapshot
	raw    []byte // set when complex nested fields are present so callers get fresh JSON-unmarshaled copies
	hasRaw bool
}

type cachedAgentList struct {
	entries    []cachedAgent
	unreadable []UnreadableRow
}

func sessionCacheable(a *protocol.SessionSnapshot) bool {
	return len(a.PendingPermissions) == 0 &&
		len(a.PendingQuestions) == 0 &&
		len(a.QueuedMessages) == 0 &&
		len(a.ProviderOptions) == 0 &&
		len(a.BackgroundWork) == 0 &&
		len(a.ProviderSubagents) == 0 &&
		a.UsageLimit == nil &&
		a.Goal == nil &&
		a.Progress == nil &&
		a.Limits == nil
}

func cloneSessionSnapshot(a protocol.SessionSnapshot) protocol.SessionSnapshot {
	if a.Rules != nil {
		a.Rules = slices.Clone(a.Rules)
	}
	if a.AttentionTimestamp != nil {
		a.AttentionTimestamp = cloneTimePtr(a.AttentionTimestamp)
	}
	if a.Persistence != nil {
		cp := *a.Persistence
		if cp.Metadata != nil {
			cp.Metadata = cloneAnyMap(cp.Metadata)
		}
		a.Persistence = &cp
	}
	if a.Usage != nil {
		cp := *a.Usage
		a.Usage = &cp
	}
	if a.Metrics != nil {
		a.Metrics = slices.Clone(a.Metrics)
	}
	if a.Labels != nil {
		a.Labels = maps.Clone(a.Labels)
	}
	if a.TurnStartedAt != nil {
		a.TurnStartedAt = cloneTimePtr(a.TurnStartedAt)
	}
	if a.WaitingOn != nil {
		cp := *a.WaitingOn
		if cp.SessionIDs != nil {
			cp.SessionIDs = slices.Clone(cp.SessionIDs)
		}
		a.WaitingOn = &cp
	}
	if a.Recap != nil {
		cp := *a.Recap
		a.Recap = &cp
	}
	if a.Finish != nil {
		cp := *a.Finish
		if cp.Kept != nil {
			kept := *cp.Kept
			cp.Kept = &kept
		}
		a.Finish = &cp
	}
	if a.MoveProposal != nil {
		cp := *a.MoveProposal
		a.MoveProposal = &cp
	}
	if a.RuleProposals != nil {
		a.RuleProposals = slices.Clone(a.RuleProposals)
	}
	if a.AutoCompact != nil {
		cp := *a.AutoCompact
		a.AutoCompact = &cp
	}
	if a.PermissionRules != nil {
		a.PermissionRules = slices.Clone(a.PermissionRules)
	}
	if a.LaterMessages != nil {
		lms := make([]protocol.LaterMessage, len(a.LaterMessages))
		copy(lms, a.LaterMessages)
		for i := range lms {
			if lms[i].Attachments != nil {
				lms[i].Attachments = slices.Clone(lms[i].Attachments)
			}
		}
		a.LaterMessages = lms
	}
	if a.MutedUntil != nil {
		a.MutedUntil = cloneTimePtr(a.MutedUntil)
	}
	return a
}

func makeCachedAgent(a protocol.SessionSnapshot, raw []byte) cachedAgent {
	if sessionCacheable(&a) {
		return cachedAgent{snap: cloneSessionSnapshot(a)}
	}
	return cachedAgent{raw: slices.Clone(raw), hasRaw: true}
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
	if w.RepositoryWorktrees != nil {
		w.RepositoryWorktrees = slices.Clone(w.RepositoryWorktrees)
	}
	if w.ExtraDirs != nil {
		w.ExtraDirs = slices.Clone(w.ExtraDirs)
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
	if w.ArenaCheck != nil {
		cp := *w.ArenaCheck
		cp.FinishedAt = cloneTimePtr(cp.FinishedAt)
		w.ArenaCheck = &cp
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
	clear(c.projectNameByID)
	clear(c.workspacesParsed)
	clear(c.wsProjectID)
	c.wsListGen++
	c.wsListActiveValid = false
	c.wsListActive = nil
	c.wsListActiveUnreadable = nil
	c.wsActiveDirs = nil
	c.wsActiveBaseByCwd = nil
	c.wsActiveBases = nil
	c.wsActiveBasesBuilt = false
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
	clear(c.timelinePrompts)
	clear(c.timelineRetiredSeqs)
	clear(c.timelineRowMeta)
	c.searchGen++
	clear(c.searchCache)
	c.sessionFilesGen++
	clear(c.sessionFilesCache)
	clear(c.subagentMaxSeq)
	clear(c.botItemMaxNum)
	clear(c.credPrincipals)
	c.scheduleGen++
	clear(c.schedulesParsed)
	c.scheduleListValid = false
	c.scheduleList = nil
	c.workflowGen++
	clear(c.workflowsByID)
	c.workflowListValid = false
	c.workflowList = nil
	c.boardGen++
	clear(c.boardsByID)
	clear(c.boardLists)
	c.boardCardGen++
	clear(c.boardCardsByID)
	clear(c.boardCardsByBoard)
	clear(c.boardCardsBySession)
	c.botGen++
	c.botCountGen++
	clear(c.botsByID)
	clear(c.botIDByHandle)
	clear(c.botCountsByID)
	c.botListValid = false
	c.botList = nil
	c.botItemGen++
	clear(c.botItemsByID)
	clear(c.botItemLists)
	c.botSugGen++
	clear(c.botSugByID)
	clear(c.botSugLists)
	c.pluginGen++
	clear(c.pluginsByID)
	c.pluginListValid = false
	c.pluginListRaw = nil
	c.usageGen++
	c.usageMinValid = false
	c.usageMinHasRow = false
	c.usageMinEnded = 0
	c.usageTokensValid = false
	c.usageTokens = nil
	clear(c.usageHistoryCache)
	c.usageLogValid = false
	c.usageLogOverflow = false
	c.usageLog = nil
	c.usageIntern = nil
	c.usageInternMap = nil
	c.secretsGen++
	clear(c.secretsByScope)
}

func (c *storeCache) getProject(id string) ([]byte, bool) {
	c.mu.RLock()
	b, ok := c.projectsByID[id]
	c.mu.RUnlock()
	return b, ok
}

func (c *storeCache) getProjectName(id string) (string, bool) {
	c.mu.RLock()
	name, ok := c.projectNameByID[id]
	c.mu.RUnlock()
	return name, ok
}

func (c *storeCache) getWorkspaceProjectID(id string) (string, bool) {
	c.mu.RLock()
	pid, ok := c.wsProjectID[id]
	c.mu.RUnlock()
	return pid, ok
}

func (c *storeCache) getProjectByPath(path string) ([]byte, bool) {
	c.mu.RLock()
	b, ok := c.projectsByPath[path]
	c.mu.RUnlock()
	return b, ok
}

func (c *storeCache) setProject(id, path, name string, raw []byte) {
	cp := slices.Clone(raw)
	c.mu.Lock()
	// If path changed for this id, clear path index so stale path doesn't linger.
	if _, existed := c.projectsByID[id]; existed {
		clear(c.projectsByPath)
	}
	c.projectsByID[id] = cp
	c.projectNameByID[id] = name
	if path != "" {
		c.projectsByPath[path] = cp
	}
	c.mu.Unlock()
}

func (c *storeCache) deleteProject(id string) {
	c.mu.Lock()
	delete(c.projectsByID, id)
	delete(c.projectNameByID, id)
	clear(c.projectsByPath)
	c.mcpServersGen++
	delete(c.mcpServersByScope, mcpScopeKey{scope: protocol.SecretScopeProject, scopeID: id})
	c.secretsGen++
	delete(c.secretsByScope, secretScopeKey{scope: string(protocol.SecretScopeProject), scopeID: id})
	c.invalidateSettledRulesScopeLocked(id)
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
			c.wsActiveDirs = nil
			c.wsActiveBaseByCwd = nil
			c.wsActiveBases = nil
			c.wsActiveBasesBuilt = false
			c.wsListActiveValid = true
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) buildActiveWorkspaceIndexesLocked() {
	if c.wsActiveBasesBuilt {
		return
	}
	activeDirs := make(map[string]struct{}, len(c.wsListActive)*2)
	activeBaseByCwd := make(map[string]string, len(c.wsListActive))
	var activeBases []workspaceBaseEntry
	for i := range c.wsListActive {
		w := &c.wsListActive[i]
		if w.Cwd != "" {
			activeDirs[w.Cwd] = struct{}{}
		}
		if w.OriginalWorkDir != "" {
			activeDirs[w.OriginalWorkDir] = struct{}{}
		}
		if base := strings.TrimSpace(w.BaseBranch); base != "" && w.Cwd != "" {
			if _, exists := activeBaseByCwd[w.Cwd]; !exists {
				activeBaseByCwd[w.Cwd] = base
			}
			activeBases = append(activeBases, workspaceBaseEntry{cwd: w.Cwd, baseBranch: base})
		}
	}
	c.wsActiveDirs = activeDirs
	c.wsActiveBaseByCwd = activeBaseByCwd
	c.wsActiveBases = activeBases
	c.wsActiveBasesBuilt = true
}

func (c *storeCache) exactActiveWorkspaceBase(cwd string) (base string, found bool, cacheValid bool) {
	c.mu.RLock()
	if !c.wsListActiveValid {
		c.mu.RUnlock()
		return "", false, false
	}
	if c.wsActiveBasesBuilt {
		base, found = c.wsActiveBaseByCwd[cwd]
		c.mu.RUnlock()
		return base, found, true
	}
	c.mu.RUnlock()
	c.mu.Lock()
	if !c.wsListActiveValid {
		c.mu.Unlock()
		return "", false, false
	}
	c.buildActiveWorkspaceIndexesLocked()
	base, found = c.wsActiveBaseByCwd[cwd]
	c.mu.Unlock()
	return base, found, true
}

func (c *storeCache) isActiveWorkspaceDir(dir string) (matched bool, cacheValid bool) {
	c.mu.RLock()
	if !c.wsListActiveValid {
		c.mu.RUnlock()
		return false, false
	}
	if c.wsActiveBasesBuilt {
		_, matched = c.wsActiveDirs[dir]
		c.mu.RUnlock()
		return matched, true
	}
	c.mu.RUnlock()
	c.mu.Lock()
	if !c.wsListActiveValid {
		c.mu.Unlock()
		return false, false
	}
	c.buildActiveWorkspaceIndexesLocked()
	_, matched = c.wsActiveDirs[dir]
	c.mu.Unlock()
	return matched, true
}

func (c *storeCache) visitActiveWorkspaceBases(fn func(cwd, baseBranch string) bool) (cacheValid bool) {
	c.mu.RLock()
	if !c.wsListActiveValid {
		c.mu.RUnlock()
		return false
	}
	if !c.wsActiveBasesBuilt {
		c.mu.RUnlock()
		c.mu.Lock()
		if !c.wsListActiveValid {
			c.mu.Unlock()
			return false
		}
		c.buildActiveWorkspaceIndexesLocked()
		c.mu.Unlock()
		c.mu.RLock()
		if !c.wsListActiveValid {
			c.mu.RUnlock()
			return false
		}
	}
	for i := range c.wsActiveBases {
		if !fn(c.wsActiveBases[i].cwd, c.wsActiveBases[i].baseBranch) {
			break
		}
	}
	c.mu.RUnlock()
	return true
}

func (c *storeCache) setWorkspace(w protocol.Workspace) (metaChanged bool) {
	cw := cloneWorkspace(w)
	next := wsTitleMeta{title: w.Title, branch: w.Branch}
	c.mu.Lock()
	prev, hadMeta := c.wsMeta[w.ID]
	c.workspacesParsed[w.ID] = cw
	c.wsProjectID[w.ID] = w.ProjectID
	c.wsMeta[w.ID] = next
	c.wsListGen++
	c.wsListActiveValid = false
	c.wsListActive = nil
	c.wsListActiveUnreadable = nil
	c.wsActiveDirs = nil
	c.wsActiveBaseByCwd = nil
	c.wsActiveBases = nil
	c.wsActiveBasesBuilt = false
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

func (c *storeCache) cacheWorkspaceRead(w protocol.Workspace) {
	cw := cloneWorkspace(w)
	c.mu.Lock()
	c.workspacesParsed[w.ID] = cw
	c.wsProjectID[w.ID] = w.ProjectID
	c.wsMeta[w.ID] = wsTitleMeta{title: w.Title, branch: w.Branch}
	c.mu.Unlock()
}

func (c *storeCache) deleteWorkspace(id string) {
	c.mu.Lock()
	delete(c.workspacesParsed, id)
	delete(c.wsProjectID, id)
	delete(c.wsMeta, id)
	c.wsListGen++
	c.wsListActiveValid = false
	c.wsListActive = nil
	c.wsListActiveUnreadable = nil
	c.wsActiveDirs = nil
	c.wsActiveBaseByCwd = nil
	c.wsActiveBases = nil
	c.wsActiveBasesBuilt = false
	c.wsListAllValid = false
	c.wsListAll = nil
	c.wsListAllUnreadable = nil
	for aid, am := range c.agentMeta {
		if am.workspaceID == id {
			am.hasTitle = false
			c.agentMeta[aid] = am
		}
	}
	c.secretsGen++
	delete(c.secretsByScope, secretScopeKey{scope: string(protocol.SecretScopeWorkspace), scopeID: id})
	c.invalidateSettledRulesScopeLocked(id)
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

func (c *storeCache) getAgent(id string) (cachedAgent, bool) {
	c.mu.RLock()
	entry, ok := c.agentsByID[id]
	c.mu.RUnlock()
	if !ok {
		return cachedAgent{}, false
	}
	if !entry.hasRaw {
		entry.snap = cloneSessionSnapshot(entry.snap)
	}
	return entry, true
}

func (c *storeCache) getAgentCloneMeta(id string) (workspaceID string, epoch int, ok bool) {
	c.mu.RLock()
	entry, found := c.agentsByID[id]
	c.mu.RUnlock()
	if !found || entry.hasRaw {
		return "", 0, false
	}
	return entry.snap.WorkspaceID, entry.snap.Epoch, true
}

func (c *storeCache) getAgentList(workspaceID string, includeArchived bool) ([]protocol.SessionSnapshot, [][]byte, []UnreadableRow, bool, uint64) {
	key := agentListKey{workspaceID: workspaceID, includeArchived: includeArchived}
	c.mu.RLock()
	gen := c.agentListGen
	entry, ok := c.agentLists[key]
	if !ok {
		c.mu.RUnlock()
		return nil, nil, nil, false, gen
	}
	var out []protocol.SessionSnapshot
	var rawByIdx [][]byte
	if n := len(entry.entries); n > 0 {
		out = make([]protocol.SessionSnapshot, n)
		for i := range entry.entries {
			if entry.entries[i].hasRaw {
				if rawByIdx == nil {
					rawByIdx = make([][]byte, n)
				}
				rawByIdx[i] = entry.entries[i].raw
			} else {
				out[i] = cloneSessionSnapshot(entry.entries[i].snap)
			}
		}
	}
	var unreadable []UnreadableRow
	if len(entry.unreadable) > 0 {
		unreadable = slices.Clone(entry.unreadable)
	}
	c.mu.RUnlock()
	return out, rawByIdx, unreadable, true, gen
}

func (c *storeCache) setAgentList(workspaceID string, includeArchived bool, gen uint64, entries []cachedAgent, unreadable []UnreadableRow) {
	key := agentListKey{workspaceID: workspaceID, includeArchived: includeArchived}
	entry := cachedAgentList{
		entries:    entries,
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

func (c *storeCache) setAgent(a protocol.SessionSnapshot, raw []byte, mutate bool) {
	entry := makeCachedAgent(a, raw)
	c.mu.Lock()
	c.agentsByID[a.ID] = entry
	am := c.agentMeta[a.ID]
	if am.workspaceID != a.WorkspaceID {
		am.hasTitle = false
	}
	am.workspaceID = a.WorkspaceID
	am.cwd = a.Cwd
	c.agentMeta[a.ID] = am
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
	delete(c.timelinePrompts, id)
	for k := range c.timelineRetiredSeqs {
		if k.sessionID == id {
			delete(c.timelineRetiredSeqs, k)
		}
	}
	for k := range c.timelineRowMeta {
		if k.sessionID == id {
			delete(c.timelineRowMeta, k)
		}
	}
	c.invalidateSettledRulesScopeLocked(id)
	c.searchGen++
	clear(c.searchCache)
	c.sessionFilesGen++
	clear(c.sessionFilesCache)
	c.agentListGen++
	clear(c.agentLists)
	c.mu.Unlock()
}

func (c *storeCache) invalidateAgentsAndWorkspaces() {
	c.mu.Lock()
	clear(c.agentsByID)
	clear(c.workspacesParsed)
	clear(c.wsProjectID)
	c.wsListGen++
	c.wsListActiveValid = false
	c.wsListActive = nil
	c.wsListActiveUnreadable = nil
	c.wsActiveDirs = nil
	c.wsActiveBaseByCwd = nil
	c.wsActiveBases = nil
	c.wsActiveBasesBuilt = false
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

// --- Schedule cache ---

func cloneSchedule(sc protocol.Schedule) protocol.Schedule {
	if sc.LastRunAt != nil {
		sc.LastRunAt = cloneTimePtr(sc.LastRunAt)
	}
	if sc.NextRunAt != nil {
		sc.NextRunAt = cloneTimePtr(sc.NextRunAt)
	}
	if sc.ExpiresAt != nil {
		sc.ExpiresAt = cloneTimePtr(sc.ExpiresAt)
	}
	if sc.PreRun != nil {
		cp := *sc.PreRun
		sc.PreRun = &cp
	}
	if sc.Deferred != nil {
		cp := *sc.Deferred
		sc.Deferred = &cp
	}
	if sc.Webhook != nil {
		cp := *sc.Webhook
		if cp.Events != nil {
			cp.Events = slices.Clone(cp.Events)
		}
		sc.Webhook = &cp
	}
	if sc.PRTrigger != nil {
		cp := *sc.PRTrigger
		sc.PRTrigger = &cp
	}
	return sc
}

func cloneSchedules(src []protocol.Schedule) []protocol.Schedule {
	if src == nil {
		return nil
	}
	out := make([]protocol.Schedule, len(src))
	for i := range src {
		out[i] = cloneSchedule(src[i])
	}
	return out
}

func (c *storeCache) getSchedule(id string) (protocol.Schedule, bool, uint64) {
	c.mu.RLock()
	gen := c.scheduleGen
	sc, ok := c.schedulesParsed[id]
	c.mu.RUnlock()
	if !ok {
		return protocol.Schedule{}, false, gen
	}
	return cloneSchedule(sc), true, gen
}

func (c *storeCache) cacheScheduleRead(gen uint64, sc protocol.Schedule) {
	cloned := cloneSchedule(sc)
	c.mu.Lock()
	if c.scheduleGen == gen {
		c.schedulesParsed[sc.ID] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) getScheduleList() ([]protocol.Schedule, bool, uint64) {
	c.mu.RLock()
	gen := c.scheduleGen
	if c.scheduleListValid {
		out := cloneSchedules(c.scheduleList)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setScheduleList(gen uint64, list []protocol.Schedule) {
	cloned := cloneSchedules(list)
	c.mu.Lock()
	if c.scheduleGen == gen {
		c.scheduleList = cloned
		c.scheduleListValid = true
		for i := range cloned {
			c.schedulesParsed[cloned[i].ID] = cloned[i]
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setSchedule(sc protocol.Schedule) {
	cloned := cloneSchedule(sc)
	c.mu.Lock()
	c.scheduleGen++
	c.schedulesParsed[sc.ID] = cloned
	c.scheduleListValid = false
	c.scheduleList = nil
	c.mu.Unlock()
}

func (c *storeCache) deleteSchedule(id string) {
	c.mu.Lock()
	c.scheduleGen++
	delete(c.schedulesParsed, id)
	c.scheduleListValid = false
	c.scheduleList = nil
	c.mu.Unlock()
}

// --- Workflow cache (parsed for linear specs, raw JSON for state-machine specs) ---

func workflowStepsCacheable(steps []protocol.WorkflowStep) bool {
	for i := range steps {
		st := &steps[i]
		if len(st.On) > 0 || st.Target != nil {
			return false
		}
		if len(st.Then) > 0 && !workflowStepsCacheable(st.Then) {
			return false
		}
		if len(st.Else) > 0 && !workflowStepsCacheable(st.Else) {
			return false
		}
		if len(st.Branches) > 0 && !workflowStepsCacheable(st.Branches) {
			return false
		}
	}
	return true
}

func workflowCacheable(wf protocol.WorkflowSpec) bool {
	return len(wf.States) == 0 && len(wf.Inputs) == 0 && wf.Subject == nil && workflowStepsCacheable(wf.Steps)
}

func cloneWorkflowSteps(src []protocol.WorkflowStep) []protocol.WorkflowStep {
	if src == nil {
		return nil
	}
	out := make([]protocol.WorkflowStep, len(src))
	copy(out, src)
	for i := range out {
		st := &out[i]
		if st.Choices != nil {
			st.Choices = slices.Clone(st.Choices)
		}
		if st.Then != nil {
			st.Then = cloneWorkflowSteps(st.Then)
		}
		if st.Else != nil {
			st.Else = cloneWorkflowSteps(st.Else)
		}
		if st.Branches != nil {
			st.Branches = cloneWorkflowSteps(st.Branches)
		}
		if st.Env != nil {
			st.Env = maps.Clone(st.Env)
		}
		if st.Outputs != nil {
			st.Outputs = slices.Clone(st.Outputs)
		}
	}
	return out
}

func cloneLinearWorkflow(wf protocol.WorkflowSpec) protocol.WorkflowSpec {
	if wf.Variables != nil {
		wf.Variables = maps.Clone(wf.Variables)
	}
	if wf.Values != nil {
		wf.Values = maps.Clone(wf.Values)
	}
	if wf.Steps != nil {
		wf.Steps = cloneWorkflowSteps(wf.Steps)
	}
	return wf
}

func makeCachedWorkflow(wf protocol.WorkflowSpec, raw []byte) cachedWorkflow {
	if workflowCacheable(wf) {
		return cachedWorkflow{wf: cloneLinearWorkflow(wf)}
	}
	return cachedWorkflow{raw: slices.Clone(raw), hasRaw: true}
}

func (c *storeCache) getWorkflow(id string) (cachedWorkflow, bool, uint64) {
	c.mu.RLock()
	gen := c.workflowGen
	entry, ok := c.workflowsByID[id]
	c.mu.RUnlock()
	if !ok {
		return cachedWorkflow{}, false, gen
	}
	if !entry.hasRaw {
		entry.wf = cloneLinearWorkflow(entry.wf)
	}
	return entry, true, gen
}

func (c *storeCache) cacheWorkflowRead(gen uint64, wf protocol.WorkflowSpec, raw []byte) {
	entry := makeCachedWorkflow(wf, raw)
	c.mu.Lock()
	if c.workflowGen == gen {
		c.workflowsByID[wf.ID] = entry
	}
	c.mu.Unlock()
}

func (c *storeCache) getWorkflowList() ([]protocol.WorkflowSpec, [][]byte, bool, uint64) {
	c.mu.RLock()
	gen := c.workflowGen
	if !c.workflowListValid {
		c.mu.RUnlock()
		return nil, nil, false, gen
	}
	n := len(c.workflowList)
	if n == 0 {
		c.mu.RUnlock()
		return nil, nil, true, gen
	}
	out := make([]protocol.WorkflowSpec, n)
	var rawByIdx [][]byte
	for i := range c.workflowList {
		if c.workflowList[i].hasRaw {
			if rawByIdx == nil {
				rawByIdx = make([][]byte, n)
			}
			rawByIdx[i] = c.workflowList[i].raw
		} else {
			out[i] = cloneLinearWorkflow(c.workflowList[i].wf)
		}
	}
	c.mu.RUnlock()
	return out, rawByIdx, true, gen
}

func (c *storeCache) setWorkflowList(gen uint64, ids []string, entries []cachedWorkflow) {
	c.mu.Lock()
	if c.workflowGen == gen {
		c.workflowList = entries
		c.workflowListValid = true
		for i := range ids {
			if i < len(entries) && ids[i] != "" {
				c.workflowsByID[ids[i]] = entries[i]
			}
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setWorkflow(wf protocol.WorkflowSpec, raw []byte) {
	entry := makeCachedWorkflow(wf, raw)
	c.mu.Lock()
	c.workflowGen++
	c.workflowsByID[wf.ID] = entry
	c.workflowListValid = false
	c.workflowList = nil
	c.mu.Unlock()
}

func (c *storeCache) deleteWorkflow(id string) {
	c.mu.Lock()
	c.workflowGen++
	delete(c.workflowsByID, id)
	c.workflowListValid = false
	c.workflowList = nil
	c.mu.Unlock()
}

// --- Boards & Board Cards cache ---

func cloneBoardCard(c protocol.BoardCard) protocol.BoardCard {
	if c.Attachments != nil {
		c.Attachments = slices.Clone(c.Attachments)
	}
	if c.StartedAt != nil {
		c.StartedAt = cloneTimePtr(c.StartedAt)
	}
	if c.FinishedAt != nil {
		c.FinishedAt = cloneTimePtr(c.FinishedAt)
	}
	if c.Issue != nil {
		c.Issue = new(*c.Issue)
	}
	return c
}

func cloneBoardCards(src []protocol.BoardCard) []protocol.BoardCard {
	if src == nil {
		return nil
	}
	out := make([]protocol.BoardCard, len(src))
	for i := range src {
		out[i] = cloneBoardCard(src[i])
	}
	return out
}

func (c *storeCache) getBoard(id string) (protocol.Board, bool, uint64) {
	c.mu.RLock()
	gen := c.boardGen
	b, ok := c.boardsByID[id]
	c.mu.RUnlock()
	return b, ok, gen
}

func (c *storeCache) cacheBoardRead(gen uint64, b protocol.Board) {
	c.mu.Lock()
	if c.boardGen == gen {
		c.boardsByID[b.ID] = b
	}
	c.mu.Unlock()
}

func (c *storeCache) getBoardList(projectID string) ([]protocol.Board, bool, uint64) {
	c.mu.RLock()
	gen := c.boardGen
	list, ok := c.boardLists[projectID]
	if ok {
		out := slices.Clone(list)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setBoardList(projectID string, gen uint64, list []protocol.Board) {
	cp := slices.Clone(list)
	c.mu.Lock()
	if c.boardGen == gen {
		if len(c.boardLists) >= 128 {
			clear(c.boardLists)
		}
		c.boardLists[projectID] = cp
		for _, b := range cp {
			c.boardsByID[b.ID] = b
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setBoard(b protocol.Board) {
	c.mu.Lock()
	c.boardGen++
	c.boardsByID[b.ID] = b
	clear(c.boardLists)
	c.mu.Unlock()
}

func (c *storeCache) deleteBoard(id string) {
	c.mu.Lock()
	c.boardGen++
	delete(c.boardsByID, id)
	clear(c.boardLists)
	c.boardCardGen++
	clear(c.boardCardsByID)
	clear(c.boardCardsByBoard)
	clear(c.boardCardsBySession)
	c.mu.Unlock()
}

func (c *storeCache) getBoardCard(id string) (protocol.BoardCard, bool, uint64) {
	c.mu.RLock()
	gen := c.boardCardGen
	card, ok := c.boardCardsByID[id]
	c.mu.RUnlock()
	if !ok {
		return protocol.BoardCard{}, false, gen
	}
	return cloneBoardCard(card), true, gen
}

func (c *storeCache) cacheBoardCardRead(gen uint64, card protocol.BoardCard) {
	cloned := cloneBoardCard(card)
	c.mu.Lock()
	if c.boardCardGen == gen {
		c.boardCardsByID[card.ID] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) getBoardCardsByBoard(boardID string) ([]protocol.BoardCard, bool, uint64) {
	c.mu.RLock()
	gen := c.boardCardGen
	list, ok := c.boardCardsByBoard[boardID]
	if ok {
		out := cloneBoardCards(list)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setBoardCardsByBoard(boardID string, gen uint64, list []protocol.BoardCard) {
	cloned := cloneBoardCards(list)
	c.mu.Lock()
	if c.boardCardGen == gen {
		if len(c.boardCardsByBoard) >= 128 {
			clear(c.boardCardsByBoard)
		}
		c.boardCardsByBoard[boardID] = cloned
		for i := range cloned {
			c.boardCardsByID[cloned[i].ID] = cloned[i]
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) getBoardCardsBySession(sessionID string) ([]protocol.BoardCard, bool, uint64) {
	c.mu.RLock()
	gen := c.boardCardGen
	list, ok := c.boardCardsBySession[sessionID]
	if ok {
		out := cloneBoardCards(list)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setBoardCardsBySession(sessionID string, gen uint64, list []protocol.BoardCard) {
	cloned := cloneBoardCards(list)
	c.mu.Lock()
	if c.boardCardGen == gen {
		if len(c.boardCardsBySession) >= 128 {
			clear(c.boardCardsBySession)
		}
		c.boardCardsBySession[sessionID] = cloned
		for i := range cloned {
			c.boardCardsByID[cloned[i].ID] = cloned[i]
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setBoardCard(card protocol.BoardCard) {
	cloned := cloneBoardCard(card)
	c.mu.Lock()
	c.boardCardGen++
	c.boardCardsByID[card.ID] = cloned
	clear(c.boardCardsByBoard)
	clear(c.boardCardsBySession)
	c.mu.Unlock()
}

func (c *storeCache) deleteBoardCard(id string) {
	c.mu.Lock()
	c.boardCardGen++
	delete(c.boardCardsByID, id)
	clear(c.boardCardsByBoard)
	clear(c.boardCardsBySession)
	c.mu.Unlock()
}

// --- Bots, BotItems, BotSuggestions caches ---

func cloneBot(b protocol.Bot) protocol.Bot {
	if b.LastLookAroundAt != nil {
		b.LastLookAroundAt = cloneTimePtr(b.LastLookAroundAt)
	}
	if b.LastMemoryUpkeepAt != nil {
		b.LastMemoryUpkeepAt = cloneTimePtr(b.LastMemoryUpkeepAt)
	}
	return b
}

func cloneBots(src []protocol.Bot) []protocol.Bot {
	if src == nil {
		return nil
	}
	out := make([]protocol.Bot, len(src))
	for i := range src {
		out[i] = cloneBot(src[i])
	}
	return out
}

func cloneBotItemFlat(it protocol.BotItem) protocol.BotItem {
	if it.SuggestedReplies != nil {
		it.SuggestedReplies = slices.Clone(it.SuggestedReplies)
	}
	if it.Links != nil {
		it.Links = slices.Clone(it.Links)
	}
	if it.Comments != nil {
		it.Comments = slices.Clone(it.Comments)
	}
	return it
}

func makeCachedBotItem(it protocol.BotItem, raw []byte) cachedBotItem {
	if it.Studio == nil {
		return cachedBotItem{item: cloneBotItemFlat(it)}
	}
	return cachedBotItem{raw: slices.Clone(raw), hasRaw: true}
}

func (c *storeCache) getBot(idOrHandle string) (b protocol.Bot, hasBot bool, hasCounts bool, botGen uint64, countGen uint64) {
	q := strings.TrimSpace(idOrHandle)
	c.mu.RLock()
	botGen = c.botGen
	countGen = c.botCountGen
	found, ok := c.botsByID[q]
	if !ok {
		if norm := protocol.NormalizeBotHandle(q); norm != "" {
			if id, okH := c.botIDByHandle[norm]; okH {
				found, ok = c.botsByID[id]
			}
		}
	}
	if ok {
		b = cloneBot(found)
		hasBot = true
		if cnt, okC := c.botCountsByID[found.ID]; okC {
			b.NeedsYouCount = cnt.needsYou
			b.OpenItemsCount = cnt.openItems
			b.OpenSuggestions = cnt.openSuggestions
			hasCounts = true
		}
	}
	c.mu.RUnlock()
	return b, hasBot, hasCounts, botGen, countGen
}

func (c *storeCache) cacheBotRead(botGen, countGen uint64, b protocol.Bot, counts botCounts) {
	cloned := cloneBot(b)
	norm := protocol.NormalizeBotHandle(b.Handle)
	c.mu.Lock()
	if c.botGen == botGen {
		c.botsByID[b.ID] = cloned
		if norm != "" {
			c.botIDByHandle[norm] = b.ID
		}
	}
	if c.botCountGen == countGen {
		c.botCountsByID[b.ID] = counts
	}
	c.mu.Unlock()
}

func (c *storeCache) cacheBotCounts(countGen uint64, botID string, counts botCounts) {
	c.mu.Lock()
	if c.botCountGen == countGen {
		c.botCountsByID[botID] = counts
	}
	c.mu.Unlock()
}

func (c *storeCache) getBotList() ([]protocol.Bot, bool, uint64, uint64) {
	c.mu.RLock()
	botGen := c.botGen
	countGen := c.botCountGen
	if c.botListValid {
		out := cloneBots(c.botList)
		c.mu.RUnlock()
		return out, true, botGen, countGen
	}
	c.mu.RUnlock()
	return nil, false, botGen, countGen
}

func (c *storeCache) setBotList(botGen, countGen uint64, list []protocol.Bot) {
	cloned := cloneBots(list)
	if cloned == nil {
		cloned = []protocol.Bot{}
	}
	c.mu.Lock()
	if c.botGen == botGen && c.botCountGen == countGen {
		c.botList = cloned
		c.botListValid = true
		for i := range cloned {
			b := cloned[i]
			c.botsByID[b.ID] = b
			if norm := protocol.NormalizeBotHandle(b.Handle); norm != "" {
				c.botIDByHandle[norm] = b.ID
			}
			c.botCountsByID[b.ID] = botCounts{
				needsYou:        b.NeedsYouCount,
				openItems:       b.OpenItemsCount,
				openSuggestions: b.OpenSuggestions,
			}
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setBot(b protocol.Bot) {
	cloned := cloneBot(b)
	norm := protocol.NormalizeBotHandle(b.Handle)
	c.mu.Lock()
	c.botGen++
	if prev, existed := c.botsByID[b.ID]; existed {
		prevNorm := protocol.NormalizeBotHandle(prev.Handle)
		if prevNorm != "" && prevNorm != norm {
			delete(c.botIDByHandle, prevNorm)
		}
	}
	c.botsByID[b.ID] = cloned
	if norm != "" {
		c.botIDByHandle[norm] = b.ID
	}
	c.botListValid = false
	c.botList = nil
	c.mu.Unlock()
}

func (c *storeCache) deleteBot(id string) {
	c.mu.Lock()
	c.botGen++
	c.botCountGen++
	if prev, ok := c.botsByID[id]; ok {
		if norm := protocol.NormalizeBotHandle(prev.Handle); norm != "" {
			delete(c.botIDByHandle, norm)
		}
		delete(c.botsByID, id)
	} else {
		clear(c.botIDByHandle)
	}
	delete(c.botCountsByID, id)
	c.botListValid = false
	c.botList = nil
	delete(c.botItemMaxNum, id)
	c.botItemGen++
	clear(c.botItemsByID)
	clear(c.botItemLists)
	c.botSugGen++
	clear(c.botSugByID)
	clear(c.botSugLists)
	c.mu.Unlock()
}

func (c *storeCache) getBotItem(id string) (cachedBotItem, bool, uint64) {
	c.mu.RLock()
	gen := c.botItemGen
	entry, ok := c.botItemsByID[id]
	c.mu.RUnlock()
	if !ok {
		return cachedBotItem{}, false, gen
	}
	if !entry.hasRaw {
		entry.item = cloneBotItemFlat(entry.item)
	}
	return entry, true, gen
}

func (c *storeCache) cacheBotItemRead(gen uint64, it protocol.BotItem, raw []byte) {
	entry := makeCachedBotItem(it, raw)
	c.mu.Lock()
	if c.botItemGen == gen {
		c.botItemsByID[it.ID] = entry
	}
	c.mu.Unlock()
}

func (c *storeCache) getBotItemList(req protocol.BotItemListRequest) ([]protocol.BotItem, [][]byte, bool, uint64) {
	c.mu.RLock()
	gen := c.botItemGen
	entries, ok := c.botItemLists[req]
	if !ok {
		c.mu.RUnlock()
		return nil, nil, false, gen
	}
	out := make([]protocol.BotItem, len(entries))
	var rawByIdx [][]byte
	for i := range entries {
		if entries[i].hasRaw {
			if rawByIdx == nil {
				rawByIdx = make([][]byte, len(entries))
			}
			rawByIdx[i] = entries[i].raw
		} else {
			out[i] = cloneBotItemFlat(entries[i].item)
		}
	}
	c.mu.RUnlock()
	return out, rawByIdx, true, gen
}

func (c *storeCache) setBotItemList(req protocol.BotItemListRequest, gen uint64, entries []cachedBotItem) {
	c.mu.Lock()
	if c.botItemGen == gen {
		if len(c.botItemLists) >= 128 {
			clear(c.botItemLists)
		}
		c.botItemLists[req] = entries
	}
	c.mu.Unlock()
}

func (c *storeCache) afterSaveBotItem(botID string, num int) {
	c.mu.Lock()
	if cur, ok := c.botItemMaxNum[botID]; !ok || num > cur {
		c.botItemMaxNum[botID] = num
	}
	c.botItemGen++
	clear(c.botItemsByID)
	clear(c.botItemLists)
	c.botCountGen++
	clear(c.botCountsByID)
	c.botGen++
	c.botListValid = false
	c.botList = nil
	c.mu.Unlock()
}

func (c *storeCache) invalidateBotItems() {
	c.mu.Lock()
	c.botItemGen++
	clear(c.botItemsByID)
	clear(c.botItemLists)
	c.botCountGen++
	clear(c.botCountsByID)
	c.botGen++
	c.botListValid = false
	c.botList = nil
	c.mu.Unlock()
}

func (c *storeCache) getBotSuggestion(id string) (protocol.BotSuggestion, bool, uint64) {
	c.mu.RLock()
	gen := c.botSugGen
	sug, ok := c.botSugByID[id]
	c.mu.RUnlock()
	return sug, ok, gen
}

func (c *storeCache) cacheBotSuggestionRead(gen uint64, sug protocol.BotSuggestion) {
	c.mu.Lock()
	if c.botSugGen == gen {
		c.botSugByID[sug.ID] = sug
	}
	c.mu.Unlock()
}

func (c *storeCache) getBotSuggestionList(botID string, includeResolved bool) ([]protocol.BotSuggestion, bool, uint64) {
	key := botSugListKey{botID: botID, includeResolved: includeResolved}
	c.mu.RLock()
	gen := c.botSugGen
	list, ok := c.botSugLists[key]
	if ok {
		out := make([]protocol.BotSuggestion, len(list))
		copy(out, list)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setBotSuggestionList(botID string, includeResolved bool, gen uint64, list []protocol.BotSuggestion) {
	key := botSugListKey{botID: botID, includeResolved: includeResolved}
	cp := make([]protocol.BotSuggestion, len(list))
	copy(cp, list)
	c.mu.Lock()
	if c.botSugGen == gen {
		if len(c.botSugLists) >= 128 {
			clear(c.botSugLists)
		}
		c.botSugLists[key] = cp
		for _, sug := range cp {
			c.botSugByID[sug.ID] = sug
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setBotSuggestion(sug protocol.BotSuggestion) {
	c.mu.Lock()
	c.botSugGen++
	c.botSugByID[sug.ID] = sug
	clear(c.botSugLists)
	c.botCountGen++
	clear(c.botCountsByID)
	c.botGen++
	c.botListValid = false
	c.botList = nil
	c.mu.Unlock()
}

// --- Plugins cache (raw JSON) ---

func (c *storeCache) getPlugin(id string) ([]byte, bool, uint64) {
	c.mu.RLock()
	gen := c.pluginGen
	raw, ok := c.pluginsByID[id]
	c.mu.RUnlock()
	return raw, ok, gen
}

func (c *storeCache) cachePluginRead(gen uint64, id string, raw []byte) {
	cp := slices.Clone(raw)
	c.mu.Lock()
	if c.pluginGen == gen {
		c.pluginsByID[id] = cp
	}
	c.mu.Unlock()
}

func (c *storeCache) getPluginList() ([][]byte, bool, uint64) {
	c.mu.RLock()
	gen := c.pluginGen
	if c.pluginListValid {
		raws := c.pluginListRaw
		c.mu.RUnlock()
		return raws, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setPluginList(gen uint64, ids []string, raws [][]byte) {
	c.mu.Lock()
	if c.pluginGen == gen {
		c.pluginListRaw = raws
		c.pluginListValid = true
		for i := range ids {
			if i < len(raws) && ids[i] != "" {
				c.pluginsByID[ids[i]] = raws[i]
			}
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setPlugin(id string, raw []byte) {
	cp := slices.Clone(raw)
	c.mu.Lock()
	c.pluginGen++
	c.pluginsByID[id] = cp
	c.pluginListValid = false
	c.pluginListRaw = nil
	c.mu.Unlock()
}

func (c *storeCache) deletePlugin(id string) {
	c.mu.Lock()
	c.pluginGen++
	delete(c.pluginsByID, id)
	c.pluginListValid = false
	c.pluginListRaw = nil
	c.mu.Unlock()
}

// preparedStmts caches compiled *sql.Stmt instances for hot read and write queries,
// avoiding repeated SQLite SQL parsing and VDBE compilation in modernc.org/sqlite.
type preparedStmts struct {
	// Writer statements (on s.db, executed under s.mu)
	beginTx                     *sql.Stmt
	commitTx                    *sql.Stmt
	rollbackTx                  *sql.Stmt
	insertTimeline              *sql.Stmt
	insertTimelineBatch64       *sql.Stmt
	updateTimelineStreaming     *sql.Stmt
	updateTimelineFull          *sql.Stmt
	selectTimelineMeta          *sql.Stmt
	selectTimelineMetaAndSearch *sql.Stmt
	upsertAgent                 *sql.Stmt
	upsertWorkspace             *sql.Stmt
	upsertProject               *sql.Stmt
	upsertSchedule              *sql.Stmt
	upsertWorkflow              *sql.Stmt
	upsertBoard                 *sql.Stmt
	upsertBoardCard             *sql.Stmt
	upsertBot                   *sql.Stmt
	upsertBotItem               *sql.Stmt
	upsertBotSuggestion         *sql.Stmt
	upsertPlugin                *sql.Stmt
	insertUsageRecord           *sql.Stmt
	upsertMcpServer             *sql.Stmt
	deleteMcpServer             *sql.Stmt
	upsertCloudNode             *sql.Stmt
	deleteCloudNode             *sql.Stmt
	insertSettledRule           *sql.Stmt
	upsertControlTask           *sql.Stmt
	deleteControlTask           *sql.Stmt
	maxBotItemNum               *sql.Stmt
	selectSearchText            *sql.Stmt
	updateSearchText            *sql.Stmt
	deleteSearchText            *sql.Stmt
	insertSearchText            *sql.Stmt
	insertSearchTextBatch64     *sql.Stmt
	deleteAgentFileTool         *sql.Stmt
	insertAgentFile             *sql.Stmt
	insertAgentFileBatch64      *sql.Stmt
	cloneSrcMeta                *sql.Stmt
	cloneSrcMetaMax             *sql.Stmt
	cloneTimelineFull           *sql.Stmt
	cloneTimelineMax            *sql.Stmt
	cloneSearchFull             *sql.Stmt
	cloneSearchMax              *sql.Stmt
	cloneFilesFull              *sql.Stmt
	cloneFilesMax               *sql.Stmt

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
	sessionFilesByPrefix    *sql.Stmt
	sessionFilesBySession   *sql.Stmt
	getSchedule             *sql.Stmt
	listSchedules           *sql.Stmt
	getWorkflow             *sql.Stmt
	listWorkflows           *sql.Stmt
	getBoard                *sql.Stmt
	listBoardsAll           *sql.Stmt
	listBoardsByProject     *sql.Stmt
	getBoardCard            *sql.Stmt
	listBoardCards          *sql.Stmt
	boardCardsForSession    *sql.Stmt
	getBot                  *sql.Stmt
	listBots                *sql.Stmt
	botItemCountsByBot      *sql.Stmt
	botSugCountByBot        *sql.Stmt
	getBotItem              *sql.Stmt
	listBotItemsByBotOpen   *sql.Stmt
	getBotSuggestion        *sql.Stmt
	listBotSugsAll          *sql.Stmt
	listBotSugsOpen         *sql.Stmt
	getPlugin               *sql.Stmt
	listPlugins             *sql.Stmt
	usageMinEnded           *sql.Stmt
	usageRecordsSince       *sql.Stmt
	usageRecordsAll         *sql.Stmt
	usageHistoryUniform     *sql.Stmt
	usageTokens             *sql.Stmt
	listMcpServers          *sql.Stmt
	listCloudNodes          *sql.Stmt
	isRuleSettled           *sql.Stmt
	listControlTasks        *sql.Stmt
	retiredTimelineSeqs     *sql.Stmt
	listSecrets             *sql.Stmt
	getSecret               *sql.Stmt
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
	if s.readDB != s.db {
		prep(w, &ps.beginTx, `BEGIN`)
		prep(w, &ps.commitTx, `COMMIT`)
		prep(w, &ps.rollbackTx, `ROLLBACK`)
	}
	prep(w, &ps.insertTimeline, `INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id) VALUES (?, ?, ?, 0, ?, ?, ?, ?, ?)`)
	prep(w, &ps.insertTimelineBatch64, `INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id) VALUES `+strings.TrimSuffix(strings.Repeat(`(?, ?, ?, 0, ?, ?, ?, ?, ?),`, 64), `,`))
	prep(w, &ps.updateTimelineStreaming, `UPDATE timeline_rows SET item_json = ? WHERE session_id = ? AND seq = ?`)
	prep(w, &ps.updateTimelineFull, `UPDATE timeline_rows SET item_json = ?, item_type = ?, turn_id = ?, item_id = ? WHERE session_id = ? AND seq = ?`)
	prep(w, &ps.selectTimelineMeta, `SELECT ts, retired, item_type, turn_id, item_id FROM timeline_rows WHERE session_id = ? AND seq = ?`)
	prep(w, &ps.selectTimelineMetaAndSearch, `SELECT t.ts, t.retired, t.item_type, t.turn_id, t.item_id, s.kind, s.text FROM timeline_rows t LEFT JOIN session_search_text s ON s.session_id = t.session_id AND s.seq = t.seq AND s.kind != ? WHERE t.session_id = ? AND t.seq = ?`)
	prep(w, &ps.upsertAgent, `INSERT INTO sessions(id, workspace_id, cwd, archived, data, seq, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, cwd=excluded.cwd, archived=excluded.archived, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertWorkspace, `INSERT INTO workspaces(id, project_id, cwd, archived, data, seq, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, cwd=excluded.cwd, archived=excluded.archived, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertProject, `INSERT INTO projects(id, path, name, data, seq, updated_at) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET path=excluded.path, name=excluded.name, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertSchedule, `INSERT INTO schedules(id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertWorkflow, `INSERT INTO workflows(id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertBoard, `INSERT INTO boards(id, project_id, data, created_at) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, data=excluded.data`)
	prep(w, &ps.upsertBoardCard, `INSERT INTO board_cards(id, board_id, session_id, data, created_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET board_id=excluded.board_id, session_id=excluded.session_id, data=excluded.data`)
	prep(w, &ps.upsertBot, `INSERT INTO bots(id, handle, data, updated_at) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET handle=excluded.handle, data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertBotItem, `INSERT INTO bot_items(id, bot_id, group_id, number, status, data, updated_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET bot_id=excluded.bot_id, group_id=excluded.group_id, number=excluded.number, status=excluded.status, data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertBotSuggestion, `INSERT INTO bot_suggestions(id, bot_id, status, data, updated_at) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status, data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertPlugin, `INSERT INTO plugins(id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.insertUsageRecord, `INSERT INTO usage_records(turn_id, session_id, project_id, project, provider, model, ended_at, input_tokens, cached_input_tokens, output_tokens, cost_usd) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(turn_id) DO NOTHING`)
	prep(w, &ps.upsertMcpServer, `INSERT INTO mcp_servers(scope, scope_id, name, disabled, config, updated_at) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(scope, scope_id, name) DO UPDATE SET disabled=excluded.disabled, config=excluded.config, updated_at=excluded.updated_at`)
	prep(w, &ps.deleteMcpServer, `DELETE FROM mcp_servers WHERE scope = ? AND scope_id = ? AND name = ?`)
	prep(w, &ps.upsertCloudNode, `INSERT INTO cloud_nodes(id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.deleteCloudNode, `DELETE FROM cloud_nodes WHERE id = ?`)
	prep(w, &ps.insertSettledRule, `INSERT INTO settled_rules(scope_id, rule, settled_at) VALUES (?, ?, ?) ON CONFLICT(scope_id, rule) DO NOTHING`)
	prep(w, &ps.upsertControlTask, `INSERT INTO control_tasks(key, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(key) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.deleteControlTask, `DELETE FROM control_tasks WHERE key = ?`)
	prep(w, &ps.maxBotItemNum, `SELECT COALESCE(MAX(number), 0) FROM bot_items WHERE bot_id = ?`)
	prep(w, &ps.selectSearchText, `SELECT kind, text FROM session_search_text WHERE session_id = ? AND seq = ? AND kind != ?`)
	prep(w, &ps.updateSearchText, `UPDATE session_search_text SET text = ?, ts = ? WHERE session_id = ? AND seq = ? AND kind = ?`)
	prep(w, &ps.deleteSearchText, `DELETE FROM session_search_text WHERE session_id = ? AND seq = ? AND kind != ?`)
	prep(w, &ps.insertSearchText, `INSERT INTO session_search_text(session_id, seq, kind, text, ts) VALUES (?, ?, ?, ?, ?)`)
	prep(w, &ps.insertSearchTextBatch64, `INSERT INTO session_search_text(session_id, seq, kind, text, ts) VALUES `+strings.TrimSuffix(strings.Repeat(`(?, ?, ?, ?, ?),`, 64), `,`))
	prep(w, &ps.deleteAgentFileTool, `DELETE FROM session_files WHERE session_id = ? AND turn_seq = ? AND source = ?`)
	prep(w, &ps.insertAgentFile, `INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(session_id, path, turn_seq) DO NOTHING`)
	prep(w, &ps.insertAgentFileBatch64, `INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source) VALUES `+strings.TrimSuffix(strings.Repeat(`(?, ?, ?, ?, ?, ?),`, 64), `,`)+` ON CONFLICT(session_id, path, turn_seq) DO NOTHING`)
	prep(w, &ps.cloneSrcMeta, `SELECT COUNT(*), COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ? AND retired = 0`)
	prep(w, &ps.cloneSrcMetaMax, `SELECT COUNT(*), COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq <= ?`)
	prep(w, &ps.cloneTimelineFull, `INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id) SELECT ?, ?, seq, 0, ?, item_json, item_type, turn_id, item_id FROM timeline_rows WHERE session_id = ? AND retired = 0 ORDER BY seq ASC`)
	prep(w, &ps.cloneTimelineMax, `INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id) SELECT ?, ?, seq, 0, ?, item_json, item_type, turn_id, item_id FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq <= ? ORDER BY seq ASC`)
	prep(w, &ps.cloneSearchFull, `INSERT INTO session_search_text(session_id, seq, kind, text, ts) SELECT ?, seq, kind, text, ? FROM session_search_text WHERE session_id = ? AND kind != ? AND text != ''`)
	prep(w, &ps.cloneSearchMax, `INSERT INTO session_search_text(session_id, seq, kind, text, ts) SELECT ?, seq, kind, text, ? FROM session_search_text WHERE session_id = ? AND kind != ? AND seq <= ? AND text != ''`)
	prep(w, &ps.cloneFilesFull, `INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source) SELECT ?, ?, path, turn_seq, ?, source FROM session_files WHERE session_id = ? AND source = ? ON CONFLICT(session_id, path, turn_seq) DO NOTHING`)
	prep(w, &ps.cloneFilesMax, `INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source) SELECT ?, ?, path, turn_seq, ?, source FROM session_files WHERE session_id = ? AND source = ? AND turn_seq <= ? ON CONFLICT(session_id, path, turn_seq) DO NOTHING`)

	// Reader statements
	prep(r, &ps.getProject, `SELECT data FROM projects WHERE id = ?`)
	prep(r, &ps.findProjectByPath, `SELECT data FROM projects WHERE path = ?`)
	prep(r, &ps.getWorkspace, `SELECT data FROM workspaces WHERE id = ?`)
	prep(r, &ps.getAgent, `SELECT data FROM sessions WHERE id = ?`)
	prep(r, &ps.fetchTimelineActive, `SELECT epoch, seq, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq > ? ORDER BY seq ASC LIMIT ?`)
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
	prep(r, &ps.listAgentsByWSActive, `SELECT rowid, data FROM sessions WHERE workspace_id = ? AND archived = 0 ORDER BY updated_at DESC`)
	prep(r, &ps.listAgentsByWSAll, `SELECT rowid, data FROM sessions WHERE workspace_id = ? ORDER BY updated_at DESC`)
	prep(r, &ps.listAgentsActive, `SELECT rowid, data FROM sessions WHERE archived = 0 ORDER BY updated_at DESC`)
	prep(r, &ps.listAgentsAll, `SELECT rowid, data FROM sessions ORDER BY updated_at DESC`)
	prep(r, &ps.listWorkspacesActive, `SELECT rowid, data FROM workspaces WHERE archived = 0 ORDER BY updated_at DESC`)
	prep(r, &ps.listWorkspacesAll, `SELECT rowid, data FROM workspaces ORDER BY updated_at DESC`)
	prep(r, &ps.principalForCredential, `SELECT p.data FROM access_credentials c JOIN access_principals p ON p.id = c.principal_id WHERE c.token_hash = ?`)
	prep(r, &ps.listBotItemCounts, `SELECT bot_id, SUM(CASE WHEN status = 'needs_you' THEN 1 ELSE 0 END), COUNT(*) FROM bot_items WHERE status != 'closed' GROUP BY bot_id`)
	prep(r, &ps.listBotSuggestionCounts, `SELECT bot_id, COUNT(*) FROM bot_suggestions WHERE status = 'open' GROUP BY bot_id`)
	prep(r, &ps.selectTimelineItemJSON, `SELECT item_json FROM timeline_rows WHERE session_id = ? AND seq = ?`)
	prep(r, &ps.sessionFilesByPrefix, `SELECT session_id, workspace_id, path, turn_seq, ts, source FROM session_files WHERE path >= ? AND path < ? ORDER BY ts DESC, turn_seq DESC`)
	prep(r, &ps.sessionFilesBySession, `SELECT session_id, workspace_id, path, turn_seq, ts, source FROM session_files WHERE session_id = ? ORDER BY ts DESC, turn_seq DESC`)
	prep(r, &ps.getSchedule, `SELECT data FROM schedules WHERE id = ?`)
	prep(r, &ps.listSchedules, `SELECT id, data FROM schedules ORDER BY updated_at DESC`)
	prep(r, &ps.getWorkflow, `SELECT data FROM workflows WHERE id = ?`)
	prep(r, &ps.listWorkflows, `SELECT id, data FROM workflows ORDER BY updated_at DESC`)
	prep(r, &ps.getBoard, `SELECT data FROM boards WHERE id = ?`)
	prep(r, &ps.listBoardsAll, `SELECT id, data FROM boards ORDER BY created_at ASC, rowid ASC`)
	prep(r, &ps.listBoardsByProject, `SELECT id, data FROM boards WHERE project_id = ? ORDER BY created_at ASC, rowid ASC`)
	prep(r, &ps.getBoardCard, `SELECT data FROM board_cards WHERE id = ?`)
	prep(r, &ps.listBoardCards, `SELECT id, data FROM board_cards WHERE board_id = ? ORDER BY created_at ASC, rowid ASC`)
	prep(r, &ps.boardCardsForSession, `SELECT id, data FROM board_cards WHERE session_id = ? ORDER BY created_at ASC, rowid ASC`)
	prep(r, &ps.getBot, `SELECT data FROM bots WHERE id = ? OR handle = ? LIMIT 1`)
	prep(r, &ps.listBots, `SELECT data FROM bots ORDER BY updated_at DESC`)
	prep(r, &ps.botItemCountsByBot, `SELECT COALESCE(SUM(CASE WHEN status = 'needs_you' THEN 1 ELSE 0 END), 0), COUNT(*) FROM bot_items WHERE bot_id = ? AND status != 'closed'`)
	prep(r, &ps.botSugCountByBot, `SELECT COUNT(*) FROM bot_suggestions WHERE bot_id = ? AND status = 'open'`)
	prep(r, &ps.getBotItem, `SELECT data FROM bot_items WHERE id = ?`)
	prep(r, &ps.listBotItemsByBotOpen, `SELECT data FROM bot_items WHERE bot_id = ? AND status != 'closed' ORDER BY CASE status WHEN 'needs_you' THEN 0 WHEN 'in_progress' THEN 1 WHEN 'waiting' THEN 2 WHEN 'planned' THEN 3 ELSE 4 END, updated_at DESC`)
	prep(r, &ps.getBotSuggestion, `SELECT data FROM bot_suggestions WHERE id = ?`)
	prep(r, &ps.listBotSugsAll, `SELECT data FROM bot_suggestions WHERE bot_id = ? ORDER BY updated_at DESC`)
	prep(r, &ps.listBotSugsOpen, `SELECT data FROM bot_suggestions WHERE bot_id = ? AND status = 'open' ORDER BY updated_at DESC`)
	prep(r, &ps.getPlugin, `SELECT data FROM plugins WHERE id = ?`)
	prep(r, &ps.listPlugins, `SELECT id, data FROM plugins ORDER BY id ASC`)
	prep(r, &ps.usageMinEnded, `SELECT MIN(ended_at) FROM usage_records`)
	prep(r, &ps.usageRecordsSince, `SELECT ended_at, provider, model, project_id, project, input_tokens, cached_input_tokens, output_tokens, cost_usd FROM usage_records WHERE ended_at >= ? AND ended_at < ? ORDER BY ended_at ASC`)
	prep(r, &ps.usageRecordsAll, `SELECT ended_at, provider, model, project_id, project, input_tokens, cached_input_tokens, output_tokens, cost_usd FROM usage_records ORDER BY ended_at ASC LIMIT 65537`)
	prep(r, &ps.usageHistoryUniform, `SELECT MIN((ended_at - ?) / ?, ?) AS pidx, provider, model, project_id, MAX(project), COUNT(*), SUM(input_tokens), SUM(cached_input_tokens), SUM(output_tokens), SUM(cost_usd) FROM usage_records WHERE ended_at >= ? AND ended_at < ? GROUP BY pidx, provider, model, project_id ORDER BY pidx ASC`)
	prep(r, &ps.usageTokens, `SELECT provider, SUM(input_tokens), SUM(cached_input_tokens), SUM(output_tokens) FROM usage_records GROUP BY provider`)
	prep(r, &ps.listMcpServers, `SELECT name, disabled, config, updated_at FROM mcp_servers WHERE scope = ? AND scope_id = ? ORDER BY name ASC`)
	prep(r, &ps.listCloudNodes, `SELECT data FROM cloud_nodes ORDER BY rowid`)
	prep(r, &ps.isRuleSettled, `SELECT EXISTS(SELECT 1 FROM settled_rules WHERE scope_id = ? AND rule = ?)`)
	prep(r, &ps.listControlTasks, `SELECT data FROM control_tasks`)
	prep(r, &ps.retiredTimelineSeqs, `SELECT seq FROM timeline_rows WHERE session_id = ? AND retired = 1 AND epoch = ? ORDER BY seq ASC`)
	prep(r, &ps.listSecrets, `SELECT id, scope, scope_id, name, nonce, ciphertext, created_at, updated_at FROM secrets WHERE scope = ? AND scope_id = ? ORDER BY name ASC`)
	prep(r, &ps.getSecret, `SELECT id, scope, scope_id, name, nonce, ciphertext, created_at, updated_at FROM secrets WHERE scope = ? AND scope_id = ? AND name = ?`)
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
		ps.sessionFilesByPrefix, ps.sessionFilesBySession,
		ps.getSchedule, ps.listSchedules, ps.getWorkflow, ps.listWorkflows,
		ps.getBoard, ps.listBoardsAll, ps.listBoardsByProject,
		ps.getBoardCard, ps.listBoardCards, ps.boardCardsForSession,
		ps.getBot, ps.listBots, ps.botItemCountsByBot, ps.botSugCountByBot,
		ps.getBotItem, ps.listBotItemsByBotOpen, ps.getBotSuggestion, ps.listBotSugsAll, ps.listBotSugsOpen,
		ps.getPlugin, ps.listPlugins,
		ps.usageMinEnded, ps.usageRecordsSince, ps.usageRecordsAll, ps.usageHistoryUniform, ps.usageTokens,
		ps.listMcpServers, ps.listCloudNodes, ps.isRuleSettled, ps.listControlTasks, ps.retiredTimelineSeqs,
		ps.listSecrets, ps.getSecret,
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
		ps.beginTx, ps.commitTx, ps.rollbackTx,
		ps.insertTimeline, ps.insertTimelineBatch64, ps.updateTimelineStreaming, ps.updateTimelineFull, ps.selectTimelineMeta, ps.selectTimelineMetaAndSearch,
		ps.upsertAgent, ps.upsertWorkspace, ps.upsertProject,
		ps.upsertSchedule, ps.upsertWorkflow, ps.upsertBoard, ps.upsertBoardCard,
		ps.upsertBot, ps.upsertBotItem, ps.upsertBotSuggestion, ps.upsertPlugin,
		ps.insertUsageRecord, ps.upsertMcpServer, ps.deleteMcpServer,
		ps.upsertCloudNode, ps.deleteCloudNode, ps.insertSettledRule,
		ps.upsertControlTask, ps.deleteControlTask, ps.maxBotItemNum,
		ps.selectSearchText, ps.updateSearchText, ps.deleteSearchText, ps.insertSearchText, ps.insertSearchTextBatch64,
		ps.deleteAgentFileTool, ps.insertAgentFile, ps.insertAgentFileBatch64,
		ps.cloneSrcMeta, ps.cloneSrcMetaMax, ps.cloneTimelineFull, ps.cloneTimelineMax,
		ps.cloneSearchFull, ps.cloneSearchMax, ps.cloneFilesFull, ps.cloneFilesMax,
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

// --- Pass 6 read/write cache helpers (usage, mcp_servers, settled_rules, cloud_nodes, control_tasks) ---

const (
	maxUsageHistoryCacheEntries = 16
	maxUsageLogEntries          = 65536
	maxUsageInternStrings       = 65000
	maxSettledRulesCacheEntries = 2048
)

func (c *storeCache) internUsageLocked(s string) (uint16, bool) {
	if c.usageInternMap == nil {
		c.usageInternMap = make(map[string]uint32, 32)
	}
	if id, ok := c.usageInternMap[s]; ok {
		return uint16(id), true
	}
	if len(c.usageIntern) >= maxUsageInternStrings {
		return 0, false
	}
	id := uint32(len(c.usageIntern))
	c.usageIntern = append(c.usageIntern, s)
	c.usageInternMap[s] = id
	return uint16(id), true
}

func (c *storeCache) noteUsageRecordSaved(endedAt int64, provider, model, projectID, project string, inTok, cachedTok, outTok int64, costUSD float64, inserted bool) {
	c.mu.Lock()
	c.usageGen++
	c.usageTokensValid = false
	c.usageTokens = nil
	clear(c.usageHistoryCache)
	if inserted {
		if c.usageMinValid {
			if !c.usageMinHasRow || endedAt < c.usageMinEnded {
				c.usageMinHasRow = true
				c.usageMinEnded = endedAt
			}
		}
		if c.usageLogValid {
			if len(c.usageLog) >= maxUsageLogEntries {
				c.usageLogValid = false
				c.usageLogOverflow = true
				c.usageLog = nil
				c.usageIntern = nil
				c.usageInternMap = nil
			} else {
				provID, ok1 := c.internUsageLocked(provider)
				modelID, ok2 := c.internUsageLocked(model)
				projID, ok3 := c.internUsageLocked(projectID)
				projNameID, ok4 := c.internUsageLocked(project)
				if !ok1 || !ok2 || !ok3 || !ok4 {
					c.usageLogValid = false
					c.usageLogOverflow = true
					c.usageLog = nil
					c.usageIntern = nil
					c.usageInternMap = nil
				} else {
					rec := compactUsageRec{
						endedAt:    endedAt,
						inTok:      inTok,
						cachedTok:  cachedTok,
						outTok:     outTok,
						costUSD:    costUSD,
						provID:     provID,
						modelID:    modelID,
						projID:     projID,
						projNameID: projNameID,
					}
					n := len(c.usageLog)
					if n == 0 || endedAt >= c.usageLog[n-1].endedAt {
						c.usageLog = append(c.usageLog, rec)
					} else {
						// Binary search for upper_bound of endedAt to preserve insertion order for equal timestamps.
						lo, hi := 0, n
						for lo < hi {
							mid := int(uint(lo+hi) >> 1)
							if c.usageLog[mid].endedAt <= endedAt {
								lo = mid + 1
							} else {
								hi = mid
							}
						}
						c.usageLog = slices.Insert(c.usageLog, lo, rec)
					}
				}
			}
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setUsageLog(gen uint64, recs []compactUsageRec, intern []string, internMap map[string]uint32, overflow bool) {
	c.mu.Lock()
	if c.usageGen == gen {
		if overflow {
			c.usageLogValid = false
			c.usageLogOverflow = true
			c.usageLog = nil
			c.usageIntern = nil
			c.usageInternMap = nil
		} else {
			c.usageLog = recs
			c.usageIntern = intern
			c.usageInternMap = internMap
			c.usageLogValid = true
			c.usageLogOverflow = false
			c.usageMinValid = true
			if len(recs) > 0 {
				c.usageMinHasRow = true
				c.usageMinEnded = recs[0].endedAt
			} else {
				c.usageMinHasRow = false
				c.usageMinEnded = 0
			}
		}
	}
	c.mu.Unlock()
}

func cloneSecretRows(src []SecretRow) []SecretRow {
	if src == nil {
		return nil
	}
	out := make([]SecretRow, len(src))
	copy(out, src)
	for i := range out {
		if out[i].Nonce != nil {
			out[i].Nonce = slices.Clone(out[i].Nonce)
		}
		if out[i].Ciphertext != nil {
			out[i].Ciphertext = slices.Clone(out[i].Ciphertext)
		}
	}
	return out
}

func (c *storeCache) getSecrets(scope, scopeID string) ([]SecretRow, bool, uint64) {
	c.mu.RLock()
	gen := c.secretsGen
	list, ok := c.secretsByScope[secretScopeKey{scope: scope, scopeID: scopeID}]
	if ok {
		cloned := cloneSecretRows(list)
		c.mu.RUnlock()
		return cloned, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setSecrets(scope, scopeID string, gen uint64, list []SecretRow) {
	cloned := cloneSecretRows(list)
	c.mu.Lock()
	if c.secretsGen == gen {
		c.secretsByScope[secretScopeKey{scope: scope, scopeID: scopeID}] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateSecretsScope(scope, scopeID string) {
	c.mu.Lock()
	c.secretsGen++
	delete(c.secretsByScope, secretScopeKey{scope: scope, scopeID: scopeID})
	c.mu.Unlock()
}

func appendUsageHistoryCacheKey(dst []byte, starts []time.Time) (uint64, []byte) {
	b := dst[:0]
	for _, t := range starts {
		b = strconv.AppendInt(b, t.Unix(), 10)
		b = append(b, ',')
	}
	return fnv64aBytes(b), b
}

func cloneUsageHistory(h protocol.UsageHistory) protocol.UsageHistory {
	if h.Rows == nil {
		h.Rows = []protocol.UsageHistoryRow{}
	} else {
		h.Rows = slices.Clone(h.Rows)
	}
	h.Since = cloneTimePtr(h.Since)
	return h
}

func (c *storeCache) getUsageMin() (minEnded int64, hasRow, hit bool, gen uint64) {
	c.mu.RLock()
	gen = c.usageGen
	if c.usageMinValid {
		minEnded, hasRow, hit = c.usageMinEnded, c.usageMinHasRow, true
	}
	c.mu.RUnlock()
	return minEnded, hasRow, hit, gen
}

func (c *storeCache) setUsageMin(gen uint64, minEnded int64, hasRow bool) {
	c.mu.Lock()
	if c.usageGen == gen {
		c.usageMinValid = true
		c.usageMinHasRow = hasRow
		c.usageMinEnded = minEnded
	}
	c.mu.Unlock()
}

func (c *storeCache) getUsageHistory(hash uint64, keyBytes []byte) (protocol.UsageHistory, bool, uint64) {
	c.mu.RLock()
	gen := c.usageGen
	entry, ok := c.usageHistoryCache[hash]
	if ok && entry.queryKey == string(keyBytes) {
		out := cloneUsageHistory(entry.history)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return protocol.UsageHistory{}, false, gen
}

func (c *storeCache) setUsageHistory(hash uint64, keyBytes []byte, gen uint64, h protocol.UsageHistory) {
	cloned := cloneUsageHistory(h)
	keyStr := string(keyBytes)
	c.mu.Lock()
	if c.usageGen == gen {
		if len(c.usageHistoryCache) >= maxUsageHistoryCacheEntries {
			clear(c.usageHistoryCache)
		}
		c.usageHistoryCache[hash] = cachedUsageHistory{queryKey: keyStr, history: cloned}
	}
	c.mu.Unlock()
}

func (c *storeCache) getUsageTokens() (map[string]protocol.SessionUsage, bool, uint64) {
	c.mu.RLock()
	gen := c.usageGen
	if c.usageTokensValid {
		out := maps.Clone(c.usageTokens)
		if out == nil {
			out = map[string]protocol.SessionUsage{}
		}
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setUsageTokens(gen uint64, tokens map[string]protocol.SessionUsage) {
	cloned := maps.Clone(tokens)
	c.mu.Lock()
	if c.usageGen == gen {
		c.usageTokens = cloned
		c.usageTokensValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) getUsageLogStatus() (valid, overflow bool, gen uint64) {
	c.mu.RLock()
	valid, overflow, gen = c.usageLogValid, c.usageLogOverflow, c.usageGen
	c.mu.RUnlock()
	return valid, overflow, gen
}

func cloneSharedMcpServer(s protocol.SharedMcpServer) protocol.SharedMcpServer {
	if s.Config.Args != nil {
		s.Config.Args = slices.Clone(s.Config.Args)
	}
	if s.Config.Env != nil {
		s.Config.Env = maps.Clone(s.Config.Env)
	}
	if s.Config.Headers != nil {
		s.Config.Headers = maps.Clone(s.Config.Headers)
	}
	return s
}

func cloneSharedMcpServers(src []protocol.SharedMcpServer) []protocol.SharedMcpServer {
	out := make([]protocol.SharedMcpServer, len(src))
	for i := range src {
		out[i] = cloneSharedMcpServer(src[i])
	}
	return out
}

func (c *storeCache) getMcpServers(scope protocol.SecretScope, scopeID string) ([]protocol.SharedMcpServer, bool, uint64) {
	c.mu.RLock()
	gen := c.mcpServersGen
	list, ok := c.mcpServersByScope[mcpScopeKey{scope: scope, scopeID: scopeID}]
	if ok {
		cloned := cloneSharedMcpServers(list)
		c.mu.RUnlock()
		return cloned, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setMcpServers(scope protocol.SecretScope, scopeID string, gen uint64, list []protocol.SharedMcpServer) {
	cloned := cloneSharedMcpServers(list)
	c.mu.Lock()
	if c.mcpServersGen == gen {
		c.mcpServersByScope[mcpScopeKey{scope: scope, scopeID: scopeID}] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateMcpServersScope(scope protocol.SecretScope, scopeID string) {
	c.mu.Lock()
	c.mcpServersGen++
	delete(c.mcpServersByScope, mcpScopeKey{scope: scope, scopeID: scopeID})
	c.mu.Unlock()
}

func (c *storeCache) getSettledRule(scopeID, rule string) (bool, bool, uint64) {
	c.mu.RLock()
	gen := c.settledRulesGen
	v, ok := c.settledRules[settledRuleKey{scopeID: scopeID, rule: rule}]
	c.mu.RUnlock()
	return v, ok, gen
}

func (c *storeCache) setSettledRule(scopeID, rule string, gen uint64, settled bool) {
	c.mu.Lock()
	if c.settledRulesGen == gen {
		if len(c.settledRules) >= maxSettledRulesCacheEntries {
			clear(c.settledRules)
		}
		c.settledRules[settledRuleKey{scopeID: scopeID, rule: rule}] = settled
	}
	c.mu.Unlock()
}

func (c *storeCache) putSettledRule(scopeID, rule string) {
	c.mu.Lock()
	c.settledRulesGen++
	if len(c.settledRules) >= maxSettledRulesCacheEntries {
		clear(c.settledRules)
	}
	c.settledRules[settledRuleKey{scopeID: scopeID, rule: rule}] = true
	c.mu.Unlock()
}

func (c *storeCache) invalidateSettledRulesScopeLocked(scopeID string) {
	c.settledRulesGen++
	for k := range c.settledRules {
		if k.scopeID == scopeID {
			delete(c.settledRules, k)
		}
	}
}

func cloneCloudNodeRecord(rec CloudNodeRecord) CloudNodeRecord {
	rec.Node.ReadyAt = cloneTimePtr(rec.Node.ReadyAt)
	rec.Node.IdleSince = cloneTimePtr(rec.Node.IdleSince)
	return rec
}

func cloneCloudNodeRecords(src []CloudNodeRecord) []CloudNodeRecord {
	if src == nil {
		return nil
	}
	out := make([]CloudNodeRecord, len(src))
	for i := range src {
		out[i] = cloneCloudNodeRecord(src[i])
	}
	return out
}

func (c *storeCache) getCloudNodes() ([]CloudNodeRecord, bool, uint64) {
	c.mu.RLock()
	gen := c.cloudNodesGen
	if c.cloudNodesValid {
		out := cloneCloudNodeRecords(c.cloudNodes)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setCloudNodes(gen uint64, list []CloudNodeRecord) {
	cloned := cloneCloudNodeRecords(list)
	c.mu.Lock()
	if c.cloudNodesGen == gen {
		c.cloudNodes = cloned
		c.cloudNodesValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateCloudNodes() {
	c.mu.Lock()
	c.cloudNodesGen++
	c.cloudNodesValid = false
	c.cloudNodes = nil
	c.mu.Unlock()
}

func cloneFlatControlTask(t ControlTask) ControlTask {
	t.ETA = cloneTimePtr(t.ETA)
	return t
}

func (c *storeCache) getControlTasks() ([]cachedControlTask, bool, uint64) {
	c.mu.RLock()
	gen := c.controlTasksGen
	if c.controlTasksValid {
		out := slices.Clone(c.controlTasks)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setControlTasks(gen uint64, list []cachedControlTask) {
	c.mu.Lock()
	if c.controlTasksGen == gen {
		c.controlTasks = list
		c.controlTasksValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateControlTasks() {
	c.mu.Lock()
	c.controlTasksGen++
	c.controlTasksValid = false
	c.controlTasks = nil
	c.mu.Unlock()
}

// Keep time import used by cloneAccessPrincipal.
var _ = time.Time{}
