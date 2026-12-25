//go:build !js

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceFromIssueCLI(t *testing.T) {
	installReviewGH(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"issues":[{"key":"KAJI-7","fields":{"summary":"Fix login","updated":"2026-01-02T03:04:05.678+0900","status":{"name":"To Do"}}}]}`)
	}))
	defer srv.Close()
	t.Setenv("LINEAR_API_TOKEN", "")
	t.Setenv("JIRA_BASE_URL", srv.URL)
	t.Setenv("JIRA_USER", "ann@example.com")
	t.Setenv("JIRA_API_TOKEN", "token")
	repo, _ := newShipRepo(t)
	c, cl := startAreaDaemon(t, "")
	ctx := t.Context()

	create := func(args ...string) []string {
		return append([]string{"workspace", "create", "--path", repo, "--base", "main"}, args...)
	}
	for want, args := range map[string][]string{
		"--issue needs --provider":       {"--issue", "3"},
		"go with --issue":                {"--provider", "demo"},
		"must be the number of an issue": {"--issue", "KAJI-7", "--provider", "demo"},
		"linear or jira, not \"trello\"": {"--issue", "KAJI-7", "--provider", "demo", "--tracker", "trello"},
		"unknown provider":               {"--issue", "3", "--provider", "nope"},
		"has no model":                   {"--issue", "3", "--provider", "demo/none"},
		"KAJI-8 is not among the":        {"--issue", "KAJI-8", "--provider", "demo", "--tracker", "jira"},
		"LINEAR_API_TOKEN":               {"--issue", "ENG-1", "--provider", "demo", "--tracker", "linear"},
		"[issue pr-number] are set":      {"--issue", "3", "--provider", "demo", "--pr-number", "7"},
		"the value is empty":             {"--issue", "", "--provider", "demo"},
	} {
		c.refused(want, create(args...)...)
	}
	c.refused("does not exist", "workspace", "create", "--path", filepath.Join(repo, "nosuch"), "--issue", "3", "--provider", "demo")
	if list, err := cl.ListWorkspaces(ctx, true); err != nil || len(list) != 0 {
		t.Fatalf("refused commands left %+v, %v", list, err)
	}

	started := func(ws protocol.Workspace) (protocol.SessionSnapshot, string) {
		t.Helper()
		sessions, err := cl.ListSessions(ctx, ws.ID, true)
		if err != nil || len(sessions) != 1 {
			t.Fatalf("sessions of %s = %+v, %v", ws.ID, sessions, err)
		}
		tl, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessions[0].ID, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range tl.Rows {
			if row.Item.Type == protocol.TimelineUserMessage {
				return sessions[0], row.Item.Text
			}
		}
		t.Fatalf("session %s got no prompt", sessions[0].ID)
		return sessions[0], ""
	}
	var list []protocol.Workspace
	c.run(&list, create("--issue", "#3", "--provider", "demo")...)
	ws := list[0]
	if ws.Kind != protocol.WorkspaceKindWorktree || ws.Branch != "issue-3" || ws.Title != "#3 Leak" {
		t.Fatalf("workspace = %+v", ws)
	}
	if a, prompt := started(ws); a.Provider != "demo" || prompt != "Resolve github issue #3: Leak\n\nFuel" {
		t.Fatalf("session of %s got %q", a.Provider, prompt)
	}

	// With --project alone the issue is looked up in the project's directory, and a title or branch of one's own stays.
	c.run(&list, "workspace", "create", "--project", ws.ProjectID, "--base", "main", "--issue", "kaji-7", "--tracker", "jira", "--provider", "demo", "--title", "Login", "--new-branch", "fix/login")
	if list[0].Branch != "fix/login" || list[0].Title != "Login" {
		t.Fatalf("workspace = %+v", list[0])
	}
	if _, prompt := started(list[0]); prompt != "Resolve jira issue KAJI-7: Fix login" {
		t.Fatalf("session got %q", prompt)
	}
	c.run(&list, "workspace", "create", "--project", ws.ProjectID, "--base", "main", "--issue", "3", "--new-branch", "leak-again", "--provider", "demo")
	if list[0].Branch != "leak-again" || list[0].Title != "#3 Leak" {
		t.Fatalf("workspace = %+v", list[0])
	}
}
