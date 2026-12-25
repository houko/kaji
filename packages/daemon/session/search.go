//go:build !js

package session

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// searchDefaultLimit and searchMaxLimit bound one page of search or find results.
const (
	searchDefaultLimit = 50
	searchMaxLimit     = 200
)

func searchLimit(n int) int {
	if n <= 0 || n > searchMaxLimit {
		return searchDefaultLimit
	}
	return n
}

// SearchTimeline answers a session search query (protocol.ParseSearchQuery): fields over session and workspace state narrow the sessions in memory, then the store matches text and touched files among them. req.WorkspaceID is a hard scope that query fields only narrow. A query of fields alone lists the matching sessions.
func (m *Manager) SearchTimeline(req protocol.SearchSessionsRequest) (protocol.SearchSessionsResponse, error) {
	resp := protocol.SearchSessionsResponse{Query: req.Query, Matches: []protocol.ChatSearchMatch{}}
	if strings.TrimSpace(req.Query) == "" {
		return resp, nil
	}
	q, warns := protocol.ParseSearchQuery(req.Query, time.Now())
	for _, w := range warns {
		resp.Warnings = append(resp.Warnings, w.String())
	}
	sessions, err := m.searchCandidates(q, req.WorkspaceID)
	if err != nil {
		return resp, err
	}
	limit, offset := searchLimit(req.Limit), max(req.Offset, 0)
	if len(q.Files) > 0 {
		touchQuery := store.SessionFilesQuery{SessionIDs: sessionIDs(sessions), Patterns: q.Files}
		if !q.HasText() {
			touchQuery.After, touchQuery.Before = q.After, q.Before
		}
		touches, err := m.store.SessionFiles(touchQuery)
		if err != nil {
			return resp, err
		}
		if !q.HasText() {
			page, more := pageOf(touches, offset, limit)
			for _, t := range page {
				a := sessions[t.SessionID]
				resp.Matches = append(resp.Matches, protocol.ChatSearchMatch{
					SessionID:    a.ID,
					SessionTitle: a.Title,
					WorkspaceID:  a.WorkspaceID,
					Provider:     a.Provider,
					Sequence:     t.TurnSeq,
					MatchKind:    protocol.SearchKindFile,
					Path:         t.Path,
					Snippet:      t.Path,
					Timestamp:    t.Timestamp,
				})
			}
			resp.HasMore = more
			return resp, nil
		}
		touched := make(map[string]protocol.SessionSnapshot)
		for _, t := range touches {
			touched[t.SessionID] = sessions[t.SessionID]
		}
		sessions = touched
	}
	if !q.HasText() {
		return m.listSearchSessions(resp, sessions, q, offset, limit), nil
	}
	hits, more, err := m.store.SearchText(store.SearchTextQuery{
		SessionIDs: sessionIDs(sessions),
		Terms:      q.Terms,
		Exclude:    q.Exclude,
		Kinds:      q.Kinds,
		After:      q.After,
		Before:     q.Before,
		Offset:     offset,
		Limit:      limit,
	})
	if err != nil {
		return resp, err
	}
	for _, h := range hits {
		a := sessions[h.SessionID]
		snippet := h.Snippet
		if h.Kind == protocol.SearchKindTitle {
			snippet = a.Title
		}
		resp.Matches = append(resp.Matches, protocol.ChatSearchMatch{
			SessionID:    a.ID,
			SessionTitle: a.Title,
			WorkspaceID:  a.WorkspaceID,
			Provider:     a.Provider,
			Sequence:     h.Seq,
			ItemType:     h.ItemType,
			MatchKind:    h.Kind,
			Snippet:      snippet,
			Timestamp:    h.Timestamp,
		})
	}
	resp.HasMore = more
	return resp, nil
}

// listSearchSessions answers a query of fields alone with the matching sessions themselves, most recently active first, after:/before: bounding their last activity.
func (m *Manager) listSearchSessions(resp protocol.SearchSessionsResponse, sessions map[string]protocol.SessionSnapshot, q protocol.SearchQuery, offset, limit int) protocol.SearchSessionsResponse {
	list := make([]protocol.SessionSnapshot, 0, len(sessions))
	for _, a := range sessions {
		if (!q.After.IsZero() && a.UpdatedAt.Before(q.After)) || (!q.Before.IsZero() && !a.UpdatedAt.Before(q.Before)) {
			continue
		}
		list = append(list, a)
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].UpdatedAt.Equal(list[j].UpdatedAt) {
			return list[i].UpdatedAt.After(list[j].UpdatedAt)
		}
		return list[i].ID < list[j].ID
	})
	page, more := pageOf(list, offset, limit)
	for _, a := range page {
		resp.Matches = append(resp.Matches, protocol.ChatSearchMatch{
			SessionID:    a.ID,
			SessionTitle: a.Title,
			WorkspaceID:  a.WorkspaceID,
			Provider:     a.Provider,
			MatchKind:    protocol.SearchKindTitle,
			Snippet:      a.Title,
			Timestamp:    a.UpdatedAt,
		})
	}
	resp.HasMore = more
	return resp
}

// FindSessions lists the sessions that touched files matching req.Path, each with its latest change, newest first: an edit or write tool call, or a finished turn's diff.
func (m *Manager) FindSessions(req protocol.FindSessionsRequest) (protocol.FindSessionsResponse, error) {
	resp := protocol.FindSessionsResponse{Path: req.Path, Rows: []protocol.SessionFileTouch{}}
	if strings.TrimSpace(req.Path) == "" {
		return resp, nil
	}
	now := time.Now()
	q := protocol.SearchQuery{Archived: protocol.SearchArchivedFalse}
	if req.IncludeArchived {
		q.Archived = protocol.SearchArchivedAny
	}
	if p := strings.ToLower(strings.TrimSpace(req.Provider)); p != "" {
		q.Providers = []string{p}
	}
	var fq store.SessionFilesQuery
	for _, bound := range []struct {
		v   string
		dst *time.Time
	}{{req.Since, &fq.After}, {req.Until, &fq.Before}} {
		if strings.TrimSpace(bound.v) == "" {
			continue
		}
		t, ok := protocol.ParseSearchDate(bound.v, now)
		if !ok {
			return resp, fmt.Errorf("%q is not a date (use an ISO date, today, yesterday, 24h, 3d or 2w)", bound.v)
		}
		*bound.dst = t
	}
	sessions, err := m.searchCandidates(q, req.WorkspaceID)
	if err != nil {
		return resp, err
	}
	fq.SessionIDs, fq.Patterns = sessionIDs(sessions), []string{req.Path}
	touches, err := m.store.SessionFiles(fq)
	if err != nil {
		return resp, err
	}
	page, _ := pageOf(touches, 0, searchLimit(req.Limit))
	for _, t := range page {
		t.SessionTitle = sessions[t.SessionID].Title
		resp.Rows = append(resp.Rows, t)
	}
	return resp, nil
}

// BackfillSearchIndex indexes timeline rows and turn diffs recorded before the search index existed; it resumes where an earlier run stopped and returns at once when nothing is left.
func (m *Manager) BackfillSearchIndex(ctx context.Context) error {
	return m.store.BackfillSearchIndex(ctx, turnDiffNames)
}

// searchCandidates returns the sessions in scope that pass the query's field filters, keyed by ID.
func (m *Manager) searchCandidates(q protocol.SearchQuery, scope string) (map[string]protocol.SessionSnapshot, error) {
	var wsByID map[string]protocol.Workspace
	needWorkspaces := len(q.Workspaces) > 0 || len(q.Projects) > 0 || len(q.Labels) > 0 || q.Pinned != nil || q.PR != ""
	if needWorkspaces {
		workspaces, err := m.store.ListWorkspaces(true)
		if err != nil {
			return nil, err
		}
		wsByID = make(map[string]protocol.Workspace, len(workspaces))
		for _, w := range workspaces {
			wsByID[w.ID] = w
		}
	}
	projectIDs, err := m.searchProjectIDs(q.Projects)
	if err != nil {
		return nil, err
	}
	labelIDs, err := m.searchLabelIDs(q.Labels)
	if err != nil {
		return nil, err
	}
	var prNumbers map[string][]int
	if q.PR != "" {
		refs, err := m.store.ListSessionPRRefs("")
		if err != nil {
			return nil, err
		}
		prNumbers = make(map[string][]int)
		for _, r := range refs {
			prNumbers[r.SessionID] = append(prNumbers[r.SessionID], r.Number)
		}
	}
	normModels := normalizeSearchValues(q.Models)
	normWorkspaces := normalizeSearchValues(q.Workspaces)
	out := make(map[string]protocol.SessionSnapshot)
	for _, a := range m.List(scope, true) {
		var ws protocol.Workspace
		if wsByID != nil {
			ws = wsByID[a.WorkspaceID]
		}
		if !searchArchivedMatches(q.Archived, a.Archived) ||
			!anyEqualFold(q.Providers, a.Provider) ||
			!searchNormalizedModelMatches(normModels, a.Model) ||
			!searchStatusMatches(q.Statuses, a) ||
			!searchNormalizedWorkspaceMatches(q.Workspaces, normWorkspaces, ws) ||
			(projectIDs != nil && !projectIDs[a.ProjectID] && !projectIDs[ws.ProjectID]) ||
			(labelIDs != nil && !slices.ContainsFunc(ws.LabelIDs, func(id string) bool { return labelIDs[id] })) ||
			(q.Pinned != nil && ws.Pinned != *q.Pinned) ||
			(len(q.Parents) > 0 && !slices.Contains(q.Parents, a.ParentSessionID)) ||
			!searchPRMatches(q.PR, ws, prNumbers[a.ID]) {
			continue
		}
		out[a.ID] = a
	}
	return out, nil
}

func normalizeSearchValues(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = protocol.NormalizeSearchText(v)
	}
	return out
}

// searchProjectIDs resolves project: values (an ID or a name) to project IDs; nil when the query has no project filter.
func (m *Manager) searchProjectIDs(values []string) (map[string]bool, error) {
	if len(values) == 0 {
		return nil, nil
	}
	projects, err := m.store.ListProjects()
	if err != nil {
		return nil, err
	}
	ids := make(map[string]bool)
	for _, p := range projects {
		for _, v := range values {
			if p.ID == v || protocol.NormalizeSearchText(p.Name) == protocol.NormalizeSearchText(v) {
				ids[p.ID] = true
			}
		}
	}
	return ids, nil
}

// searchLabelIDs resolves label: names to workspace label IDs; nil when the query has no label filter.
func (m *Manager) searchLabelIDs(names []string) (map[string]bool, error) {
	if len(names) == 0 {
		return nil, nil
	}
	labels, err := m.store.ListLabels()
	if err != nil {
		return nil, err
	}
	ids := make(map[string]bool)
	for _, l := range labels {
		for _, n := range names {
			if protocol.NormalizeSearchText(l.Name) == protocol.NormalizeSearchText(n) {
				ids[l.ID] = true
			}
		}
	}
	return ids, nil
}

func searchArchivedMatches(want string, archived bool) bool {
	switch want {
	case protocol.SearchArchivedAny:
		return true
	case protocol.SearchArchivedTrue:
		return archived
	default:
		return !archived
	}
}

func anyEqualFold(values []string, v string) bool {
	if len(values) == 0 {
		return true
	}
	return slices.ContainsFunc(values, func(w string) bool { return strings.EqualFold(w, v) })
}

func searchNormalizedModelMatches(normValues []string, model string) bool {
	if len(normValues) == 0 {
		return true
	}
	m := protocol.NormalizeSearchText(model)
	return slices.ContainsFunc(normValues, func(v string) bool { return strings.Contains(m, v) })
}

func searchStatusMatches(values []string, a protocol.SessionSnapshot) bool {
	if len(values) == 0 {
		return true
	}
	return slices.ContainsFunc(values, func(v string) bool {
		switch v {
		case protocol.SearchStatusRunning:
			return a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing
		case protocol.SearchStatusIdle:
			return a.Status == protocol.SessionStatusIdle
		case protocol.SearchStatusError:
			return a.Status == protocol.SessionStatusError
		case protocol.SearchStatusAttention:
			return a.AttentionRequired
		}
		return false
	})
}

// searchNormalizedWorkspaceMatches matches workspace: values against the workspace ID or the start of its title.
func searchNormalizedWorkspaceMatches(rawValues, normValues []string, ws protocol.Workspace) bool {
	if len(rawValues) == 0 {
		return true
	}
	if ws.ID == "" {
		return false
	}
	title := protocol.NormalizeSearchText(ws.Title)
	for i, v := range rawValues {
		if ws.ID == v || strings.HasPrefix(title, normValues[i]) {
			return true
		}
	}
	return false
}

// searchPRMatches checks pr: against the workspace's checked-out change request and the change requests the session opened or mentioned.
func searchPRMatches(want string, ws protocol.Workspace, refNumbers []int) bool {
	if want == "" {
		return true
	}
	var numbers []int
	numbers = append(numbers, refNumbers...)
	if cs := ws.CheckoutStatus; cs != nil && cs.PullRequest != nil {
		numbers = append(numbers, cs.PullRequest.Number)
	}
	switch want {
	case "true":
		return len(numbers) > 0
	case "false":
		return len(numbers) == 0
	}
	n, err := strconv.Atoi(want)
	return err == nil && slices.Contains(numbers, n)
}

func sessionIDs(sessions map[string]protocol.SessionSnapshot) []string {
	ids := make([]string, 0, len(sessions))
	for id := range sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func pageOf[T any](list []T, offset, limit int) ([]T, bool) {
	if offset >= len(list) {
		return nil, false
	}
	end := min(offset+limit, len(list))
	return list[offset:end], end < len(list)
}
