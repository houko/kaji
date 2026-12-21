//go:build !js

package agent

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newSearchManager seeds two workspaces and three agents, then starts a manager over them.
func newSearchManager(t *testing.T) (*Manager, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = st.SaveProject(protocol.Project{ID: "proj-1", Name: "Shop", Path: "/repo"})
	must(err)
	_, err = st.SaveLabel(protocol.WorkspaceLabel{ID: "lbl-1", Name: "Urgent", Color: "red"})
	must(err)
	_, err = st.SaveWorkspace(protocol.Workspace{ID: "ws-1", ProjectID: "proj-1", Title: "Payments API", Branch: "feat/refunds", Pinned: true, LabelIDs: []string{"lbl-1"}, Cwd: "/repo",
		CheckoutStatus: &protocol.CheckoutStatus{PullRequest: &protocol.PullRequestInfo{Number: 42}}})
	must(err)
	_, err = st.SaveWorkspace(protocol.Workspace{ID: "ws-2", Title: "Docs", Cwd: "/docs"})
	must(err)
	seed := func(a protocol.AgentSnapshot, items ...protocol.TimelineItem) {
		t.Helper()
		_, err := st.SaveAgent(a)
		must(err)
		for _, it := range items {
			_, err := st.AppendTimelineRow(a.ID, 0, it)
			must(err)
		}
	}
	seed(protocol.AgentSnapshot{ID: "ag-claude", WorkspaceID: "ws-1", ProjectID: "proj-1", Cwd: "/repo", Title: "Fix login", Provider: "claude", Model: "claude-opus-5-5", Status: protocol.AgentStatusIdle},
		protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "The login form breaks on café names"},
		protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Edit", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "/repo/src/login.ts"}})
	seed(protocol.AgentSnapshot{ID: "ag-codex", WorkspaceID: "ws-2", Cwd: "/docs", Title: "Docs refresh", Provider: "codex", Model: "gpt-5", Status: protocol.AgentStatusIdle, ParentAgentID: "ag-claude"},
		protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Document the login flow"},
		protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Write", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: "guide/login.md"}})
	seed(protocol.AgentSnapshot{ID: "ag-old", WorkspaceID: "ws-1", Cwd: "/repo", Title: "Old login spike", Provider: "claude", Archived: true},
		protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Try a login rewrite"})
	m, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	must(err)
	return m, st
}

func searchAgents(t *testing.T, m *Manager, req protocol.SearchAgentsRequest) protocol.SearchAgentsResponse {
	t.Helper()
	res, err := m.SearchTimeline(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func matchedAgents(res protocol.SearchAgentsResponse) []string {
	var ids []string
	for _, mt := range res.Matches {
		if !slices.Contains(ids, mt.AgentID) {
			ids = append(ids, mt.AgentID)
		}
	}
	return ids
}

func TestSearchTimelineQueryLanguage(t *testing.T) {
	m, _ := newSearchManager(t)
	tests := []struct {
		query, scope string
		want         []string
	}{
		// The title match ranks first; the archived agent is left out by default.
		{query: "login", want: []string{"ag-claude", "ag-codex"}},
		{query: "login archived:any", want: []string{"ag-old", "ag-claude", "ag-codex"}},
		{query: "login archived:true", want: []string{"ag-old"}},
		{query: "cafe", want: []string{"ag-claude"}},
		{query: "login -café", want: []string{"ag-claude", "ag-codex"}},
		{query: "provider:claude login", want: []string{"ag-claude"}},
		{query: "provider:codex provider:claude login", want: []string{"ag-claude", "ag-codex"}},
		{query: "model:opus login", want: []string{"ag-claude"}},
		{query: "status:idle docs", want: []string{"ag-codex"}},
		{query: "status:running login", want: nil},
		{query: "workspace:pay login", want: []string{"ag-claude"}},
		{query: "workspace:ws-2 login", want: []string{"ag-codex"}},
		{query: "project:shop login", want: []string{"ag-claude"}},
		{query: "label:urgent login", want: []string{"ag-claude"}},
		{query: "pinned:true login", want: []string{"ag-claude"}},
		{query: "parent:ag-claude login", want: []string{"ag-codex"}},
		{query: "pr:42 login", want: []string{"ag-claude"}},
		{query: "pr:false login", want: []string{"ag-codex"}},
		{query: "file:src/** login", want: []string{"ag-claude"}},
		{query: "refunds", want: []string{"ag-claude"}},
		{query: "after:2000-01-01 docs", want: []string{"ag-codex"}},
		{query: "before:2000-01-01 docs", want: nil},
		// Query fields only narrow the scope the caller asked for.
		{query: "workspace:ws-2 login", scope: "ws-1", want: nil},
		{query: "login", scope: "ws-2", want: []string{"ag-codex"}},
	}
	for _, tc := range tests {
		res := searchAgents(t, m, protocol.SearchAgentsRequest{Query: tc.query, WorkspaceID: tc.scope})
		if got := matchedAgents(res); !slices.Equal(got, tc.want) {
			t.Errorf("%q in %q: got %v, want %v (%+v)", tc.query, tc.scope, got, tc.want, res.Matches)
		}
	}
}

func TestSearchTimelineMatchKindsAndPaging(t *testing.T) {
	m, _ := newSearchManager(t)
	res := searchAgents(t, m, protocol.SearchAgentsRequest{Query: "login"})
	if len(res.Matches) < 3 || res.Matches[0].MatchKind != protocol.SearchKindTitle || res.Matches[0].Snippet != "Fix login" {
		t.Fatalf("title first: %+v", res.Matches)
	}
	kinds := map[string]bool{}
	for _, mt := range res.Matches {
		kinds[mt.MatchKind] = true
	}
	if !kinds[protocol.SearchKindMessage] || !kinds[protocol.SearchKindTool] {
		t.Fatalf("message and tool matches: %+v", res.Matches)
	}
	if res := searchAgents(t, m, protocol.SearchAgentsRequest{Query: "in:title login"}); len(res.Matches) != 1 || res.Matches[0].AgentID != "ag-claude" {
		t.Fatalf("in:title: %+v", res.Matches)
	}

	page := searchAgents(t, m, protocol.SearchAgentsRequest{Query: "login", Limit: 2})
	if len(page.Matches) != 2 || !page.HasMore {
		t.Fatalf("first page: %+v", page)
	}
	next := searchAgents(t, m, protocol.SearchAgentsRequest{Query: "login", Limit: 2, Offset: 2})
	if len(next.Matches) == 0 || next.Matches[0] == page.Matches[0] {
		t.Fatalf("second page: %+v", next)
	}

	// A query of fields alone lists the agents; file: alone lists the touched files.
	if res := searchAgents(t, m, protocol.SearchAgentsRequest{Query: "provider:codex"}); len(res.Matches) != 1 || res.Matches[0].AgentID != "ag-codex" || res.Matches[0].MatchKind != protocol.SearchKindTitle {
		t.Fatalf("fields only: %+v", res.Matches)
	}
	files := searchAgents(t, m, protocol.SearchAgentsRequest{Query: "file:login.*"})
	var paths []string
	for _, mt := range files.Matches {
		if mt.MatchKind != protocol.SearchKindFile {
			t.Fatalf("file match kind: %+v", mt)
		}
		paths = append(paths, mt.Path)
	}
	slices.Sort(paths)
	if !slices.Equal(paths, []string{"guide/login.md", "src/login.ts"}) {
		t.Fatalf("file matches: %v", paths)
	}

	warned := searchAgents(t, m, protocol.SearchAgentsRequest{Query: "author:me commit:abc login"})
	if len(warned.Warnings) != 2 || warned.Warnings[1] != "commit: needs commit trailers" {
		t.Fatalf("warnings: %v", warned.Warnings)
	}
}

func TestFindAgentsByFile(t *testing.T) {
	m, st := newSearchManager(t)
	rows, _, _, err := st.FetchTimeline("ag-codex", 0, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordAgentFiles("ag-codex", rows[0].Sequence, time.Now().Add(time.Minute), []string{"src/login.ts"}, protocol.AgentFileSourceDiff); err != nil {
		t.Fatal(err)
	}
	res, err := m.FindAgents(protocol.FindAgentsRequest{Path: "src/login.ts"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 || res.Rows[0].AgentID != "ag-codex" || res.Rows[0].Source != protocol.AgentFileSourceDiff || res.Rows[1].AgentID != "ag-claude" || res.Rows[1].Source != protocol.AgentFileSourceTool || res.Rows[1].AgentTitle != "Fix login" {
		t.Fatalf("newest change first, from diffs and tool calls: %+v", res.Rows)
	}
	if res, _ := m.FindAgents(protocol.FindAgentsRequest{Path: "src/login.ts", Provider: "claude"}); len(res.Rows) != 1 || res.Rows[0].AgentID != "ag-claude" {
		t.Fatalf("provider filter: %+v", res.Rows)
	}
	if res, _ := m.FindAgents(protocol.FindAgentsRequest{Path: "src", WorkspaceID: "ws-2"}); len(res.Rows) != 1 || res.Rows[0].AgentID != "ag-codex" {
		t.Fatalf("workspace scope: %+v", res.Rows)
	}
	if res, _ := m.FindAgents(protocol.FindAgentsRequest{Path: "src/login.ts", Since: "1h"}); len(res.Rows) != 2 {
		t.Fatalf("since: %+v", res.Rows)
	}
	if _, err := m.FindAgents(protocol.FindAgentsRequest{Path: "src", Since: "soon"}); err == nil {
		t.Fatal("an unreadable since should fail")
	}
}
