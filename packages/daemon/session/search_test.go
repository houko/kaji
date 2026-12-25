//go:build !js

package session

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newSearchManager seeds two workspaces and three sessions, then starts a manager over them.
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
	seed := func(a protocol.SessionSnapshot, items ...protocol.TimelineItem) {
		t.Helper()
		_, err := st.SaveSession(a)
		must(err)
		for _, it := range items {
			_, err := st.AppendTimelineRow(a.ID, 0, it)
			must(err)
		}
	}
	seed(protocol.SessionSnapshot{ID: "se-claude", WorkspaceID: "ws-1", ProjectID: "proj-1", Cwd: "/repo", Title: "Fix login", Provider: "claude", Model: "claude-opus-5-5", Status: protocol.SessionStatusIdle},
		protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "The login form breaks on café names"},
		protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Edit", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "/repo/src/login.ts"}})
	seed(protocol.SessionSnapshot{ID: "se-codex", WorkspaceID: "ws-2", Cwd: "/docs", Title: "Docs refresh", Provider: "codex", Model: "gpt-5", Status: protocol.SessionStatusIdle, ParentSessionID: "se-claude"},
		protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Document the login flow"},
		protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Write", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: "guide/login.md"}})
	seed(protocol.SessionSnapshot{ID: "se-old", WorkspaceID: "ws-1", Cwd: "/repo", Title: "Old login spike", Provider: "claude", Archived: true},
		protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Try a login rewrite"})
	m, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	must(err)
	return m, st
}

func searchSessions(t *testing.T, m *Manager, req protocol.SearchSessionsRequest) protocol.SearchSessionsResponse {
	t.Helper()
	res, err := m.SearchTimeline(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func matchedSessions(res protocol.SearchSessionsResponse) []string {
	var ids []string
	for _, mt := range res.Matches {
		if !slices.Contains(ids, mt.SessionID) {
			ids = append(ids, mt.SessionID)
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
		// The title match ranks first; the archived session is left out by default.
		{query: "login", want: []string{"se-claude", "se-codex"}},
		{query: "login archived:any", want: []string{"se-old", "se-claude", "se-codex"}},
		{query: "login archived:true", want: []string{"se-old"}},
		{query: "cafe", want: []string{"se-claude"}},
		{query: "login -café", want: []string{"se-claude", "se-codex"}},
		{query: "provider:claude login", want: []string{"se-claude"}},
		{query: "provider:codex provider:claude login", want: []string{"se-claude", "se-codex"}},
		{query: "model:opus login", want: []string{"se-claude"}},
		{query: "status:idle docs", want: []string{"se-codex"}},
		{query: "status:running login", want: nil},
		{query: "workspace:pay login", want: []string{"se-claude"}},
		{query: "workspace:ws-2 login", want: []string{"se-codex"}},
		{query: "project:shop login", want: []string{"se-claude"}},
		{query: "label:urgent login", want: []string{"se-claude"}},
		{query: "pinned:true login", want: []string{"se-claude"}},
		{query: "parent:se-claude login", want: []string{"se-codex"}},
		{query: "pr:42 login", want: []string{"se-claude"}},
		{query: "pr:false login", want: []string{"se-codex"}},
		{query: "file:src/** login", want: []string{"se-claude"}},
		{query: "refunds", want: []string{"se-claude"}},
		{query: "after:2000-01-01 docs", want: []string{"se-codex"}},
		{query: "before:2000-01-01 docs", want: nil},
		// Query fields only narrow the scope the caller asked for.
		{query: "workspace:ws-2 login", scope: "ws-1", want: nil},
		{query: "login", scope: "ws-2", want: []string{"se-codex"}},
	}
	for _, tc := range tests {
		res := searchSessions(t, m, protocol.SearchSessionsRequest{Query: tc.query, WorkspaceID: tc.scope})
		if got := matchedSessions(res); !slices.Equal(got, tc.want) {
			t.Errorf("%q in %q: got %v, want %v (%+v)", tc.query, tc.scope, got, tc.want, res.Matches)
		}
	}
}

func TestSearchTimelineMatchKindsAndPaging(t *testing.T) {
	m, _ := newSearchManager(t)
	res := searchSessions(t, m, protocol.SearchSessionsRequest{Query: "login"})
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
	if res := searchSessions(t, m, protocol.SearchSessionsRequest{Query: "in:title login"}); len(res.Matches) != 1 || res.Matches[0].SessionID != "se-claude" {
		t.Fatalf("in:title: %+v", res.Matches)
	}

	page := searchSessions(t, m, protocol.SearchSessionsRequest{Query: "login", Limit: 2})
	if len(page.Matches) != 2 || !page.HasMore {
		t.Fatalf("first page: %+v", page)
	}
	next := searchSessions(t, m, protocol.SearchSessionsRequest{Query: "login", Limit: 2, Offset: 2})
	if len(next.Matches) == 0 || next.Matches[0] == page.Matches[0] {
		t.Fatalf("second page: %+v", next)
	}

	// A query of fields alone lists the sessions; file: alone lists the touched files.
	if res := searchSessions(t, m, protocol.SearchSessionsRequest{Query: "provider:codex"}); len(res.Matches) != 1 || res.Matches[0].SessionID != "se-codex" || res.Matches[0].MatchKind != protocol.SearchKindTitle {
		t.Fatalf("fields only: %+v", res.Matches)
	}
	files := searchSessions(t, m, protocol.SearchSessionsRequest{Query: "file:login.*"})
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

	warned := searchSessions(t, m, protocol.SearchSessionsRequest{Query: "author:me commit:abc login"})
	if len(warned.Warnings) != 2 || warned.Warnings[1] != "commit: needs commit trailers" {
		t.Fatalf("warnings: %v", warned.Warnings)
	}
}

func TestFindSessionsByFile(t *testing.T) {
	m, st := newSearchManager(t)
	rows, _, _, err := st.FetchTimeline("se-codex", 0, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordSessionFiles("se-codex", rows[0].Sequence, time.Now().Add(time.Minute), []string{"src/login.ts"}, protocol.SessionFileSourceDiff); err != nil {
		t.Fatal(err)
	}
	res, err := m.FindSessions(protocol.FindSessionsRequest{Path: "src/login.ts"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 || res.Rows[0].SessionID != "se-codex" || res.Rows[0].Source != protocol.SessionFileSourceDiff || res.Rows[1].SessionID != "se-claude" || res.Rows[1].Source != protocol.SessionFileSourceTool || res.Rows[1].SessionTitle != "Fix login" {
		t.Fatalf("newest change first, from diffs and tool calls: %+v", res.Rows)
	}
	if res, _ := m.FindSessions(protocol.FindSessionsRequest{Path: "src/login.ts", Provider: "claude"}); len(res.Rows) != 1 || res.Rows[0].SessionID != "se-claude" {
		t.Fatalf("provider filter: %+v", res.Rows)
	}
	if res, _ := m.FindSessions(protocol.FindSessionsRequest{Path: "src", WorkspaceID: "ws-2"}); len(res.Rows) != 1 || res.Rows[0].SessionID != "se-codex" {
		t.Fatalf("workspace scope: %+v", res.Rows)
	}
	if res, _ := m.FindSessions(protocol.FindSessionsRequest{Path: "src/login.ts", Since: "1h"}); len(res.Rows) != 2 {
		t.Fatalf("since: %+v", res.Rows)
	}
	if _, err := m.FindSessions(protocol.FindSessionsRequest{Path: "src", Since: "soon"}); err == nil {
		t.Fatal("an unreadable since should fail")
	}
}
