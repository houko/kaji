//go:build !js

package git

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestListJiraIssues(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Atlassian answers 410 on the search endpoint it removed.
		if r.URL.Path != "/rest/api/3/search/jql" {
			w.WriteHeader(http.StatusGone)
			return
		}
		if user, token, _ := r.BasicAuth(); user != "ann@example.com" || token != "jira-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		if !strings.Contains(q.Get("fields"), "summary") || q.Get("maxResults") != "5" {
			t.Errorf("query = %v", q)
		}
		issues := []any{map[string]any{"key": "KAJI-7", "fields": map[string]any{"summary": "Fix login", "updated": "2026-01-02T03:04:05.678+0900", "status": map[string]any{"name": "In Progress"}}}}
		if !strings.Contains(q.Get("jql"), "statusCategory != Done") {
			issues = append(issues, map[string]any{"key": "KAJI-6", "fields": map[string]any{"summary": "Old", "updated": "2026-01-01T00:00:00.000+0000", "status": map[string]any{"name": "Done"}}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"issues": issues, "isLast": true})
	}))
	defer srv.Close()
	t.Setenv("JIRA_BASE_URL", srv.URL+"/")
	t.Setenv("JIRA_USER", "ann@example.com")
	t.Setenv("JIRA_API_TOKEN", "jira-token")

	open, err := (&Service{}).ListJiraIssues(t.Context(), "open", 5)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 1, 1, 18, 4, 5, 678e6, time.UTC)
	if len(open) != 1 || open[0].Identifier != "KAJI-7" || open[0].State != "in progress" || open[0].URL != srv.URL+"/browse/KAJI-7" || !open[0].UpdatedAt.Equal(want) {
		t.Fatalf("open issues = %+v", open)
	}
	if all, err := (&Service{}).ListJiraIssues(t.Context(), "all", 5); err != nil || len(all) != 2 {
		t.Fatalf("all issues = %+v, %v", all, err)
	}
}

func TestListLinearIssuesAuthorization(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"data":{"issues":{"nodes":[{"identifier":"ENG-1","title":"Open one","updatedAt":"2026-01-02T03:04:05.678Z","state":{"name":"Todo","type":"unstarted"}},{"identifier":"ENG-2","title":"Shipped","updatedAt":"2026-01-02T03:04:05.678Z","state":{"name":"Done","type":"completed"}}]}}}`))
	}))
	defer srv.Close()
	prev := linearAPIURL
	linearAPIURL = srv.URL
	defer func() { linearAPIURL = prev }()

	for token, want := range map[string]string{"lin_api_abc": "lin_api_abc", "lin_oauth_abc": "Bearer lin_oauth_abc", "Bearer abc": "Bearer abc"} {
		t.Setenv("LINEAR_API_TOKEN", token)
		issues, err := (&Service{}).ListLinearIssues(t.Context(), "open", 5)
		if err != nil || len(issues) != 1 || issues[0].Identifier != "ENG-1" {
			t.Fatalf("issues = %+v, %v", issues, err)
		}
		if got != want {
			t.Errorf("Authorization for %q = %q, want %q", token, got, want)
		}
	}
}

// TestIssueListsKeepToTheServicesLimit asks for more than a service gives at once, which has to give all it can rather than the default few.
func TestIssueListsKeepToTheServicesLimit(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked = r.URL.Query().Get("maxResults"); asked == "" {
			body, _ := io.ReadAll(r.Body)
			asked = string(body)
		}
		_, _ = w.Write([]byte(`{"issues":[],"data":{"issues":{"nodes":[]}}}`))
	}))
	defer srv.Close()
	prev := linearAPIURL
	linearAPIURL = srv.URL
	defer func() { linearAPIURL = prev }()
	t.Setenv("JIRA_BASE_URL", srv.URL)
	t.Setenv("JIRA_USER", "ann@example.com")
	t.Setenv("JIRA_API_TOKEN", "jira-token")
	t.Setenv("LINEAR_API_TOKEN", "lin_api_abc")
	for name, list := range map[string]func(context.Context, string, int) ([]protocol.ForgeIssue, error){
		"jira":   (&Service{}).ListJiraIssues,
		"linear": (&Service{}).ListLinearIssues,
	} {
		if _, err := list(t.Context(), "open", 150); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(asked, "100") {
			t.Errorf("%s was asked for %s, want 100 issues", name, asked)
		}
	}
}
