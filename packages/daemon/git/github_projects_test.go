//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReadGitHubProject(t *testing.T) {
	page := func(next, nodes string) string {
		return `{"data":{"repositoryOwner":{"projectV2":{"id":"PVT_1","title":"Roadmap","url":"https://github.com/orgs/acme/projects/7",
"field":{"id":"F_1","options":[{"id":"a","name":"Todo"},{"id":"b","name":"Done"}]},
"items":{"pageInfo":{"hasNextPage":` + next + `,"endCursor":"c1"},"nodes":[` + nodes + `]}}}}}`
	}
	issue := func(id, association string, number int) string {
		return fmt.Sprintf(`{"id":%q,"fieldValueByName":{"name":"Todo","updatedAt":"2026-12-01T10:00:00Z"},"content":{"__typename":"Issue","number":%d,"title":"Leak","body":"Fuel","url":"https://github.com/acme/rocket/issues/%d","state":"OPEN","updatedAt":"2026-12-01T09:00:00Z","authorAssociation":%q,"author":{"login":"ann"}}}`, id, number, number, association)
	}
	f := installFakeForgeInput(t, func(r recordedRequest) (string, error) {
		if graphQLVars(r)["after"] == "c1" {
			return page("false", issue("I3", "NONE", 3)+`,{"id":"D1","content":{"__typename":"DraftIssue","title":"Paint","body":"Red"}}`), nil
		}
		return page("true", strings.Join([]string{issue("I1", "MEMBER", 1), `{"id":"P1","content":{"__typename":"PullRequest"}}`, `{"id":"A1","isArchived":true,"content":{"__typename":"DraftIssue","title":"Old"}}`, `{"id":"H1","content":null}`}, ",")), nil
	})
	got, err := NewService().ReadGitHubProject(context.Background(), t.TempDir(), protocol.BoardProject{Host: "github.com", Owner: "acme", Number: 7})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "PVT_1" || got.FieldID != "F_1" || got.Title != "Roadmap" || !got.Complete || !reflect.DeepEqual(got.Options, []GitHubProjectOption{{ID: "a", Name: "Todo"}, {ID: "b", Name: "Done"}}) {
		t.Errorf("project = %+v", got)
	}
	if len(got.Items) != 3 {
		t.Fatalf("items = %+v, want both issues and the draft", got.Items)
	}
	if i := got.Items[0]; i.ID != "I1" || i.Status != "Todo" || i.StatusAt.IsZero() || i.Outside || i.Issue == nil || i.Issue.Number != 1 || i.Issue.State != "open" || i.Issue.Author != "ann" {
		t.Errorf("issue of a member: %+v", i)
	}
	if !got.Items[1].Outside {
		t.Error("an issue by somebody outside the repository does not say so")
	}
	if i := got.Items[2]; i.ID != "D1" || i.Issue != nil || i.Title != "Paint" || i.Body != "Red" || i.Status != "" || i.Outside {
		t.Errorf("draft: %+v", i)
	}
	if n := len(f.requests()); n != 2 {
		t.Errorf("%d requests for two pages", n)
	}
}

func TestGitHubProjectErrorsSayWhatToDo(t *testing.T) {
	p := protocol.BoardProject{Host: "ghe.example.com", Owner: "acme", Number: 7}
	for _, c := range []struct {
		answer string
		err    error
		want   string
	}{
		{err: errors.New("Your token has not been granted the required scopes to execute this query. The 'projectV2' field requires one of the following scopes: ['read:project']"), want: "gh auth refresh -s project --hostname ghe.example.com"},
		{answer: `{"data":{"repositoryOwner":null},"errors":[{"message":"INSUFFICIENT_SCOPES"}]}`, want: "gh auth refresh -s project --hostname ghe.example.com"},
		{answer: `{"data":{"repositoryOwner":{"projectV2":null}}}`, want: "GitHub has no project acme/7"},
		{answer: `{"data":{"repositoryOwner":{"projectV2":{"id":"P","title":"Roadmap","field":null}}}}`, want: "no field Status"},
	} {
		installFakeForgeInput(t, func(r recordedRequest) (string, error) {
			if strings.Join(r.Args, " ") != "api graphql --input - --hostname ghe.example.com" {
				t.Errorf("gh %v", r.Args)
			}
			return c.answer, c.err
		})
		if _, err := NewService().ReadGitHubProject(context.Background(), t.TempDir(), p); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("answer %s%v: %v, want %q", c.answer, c.err, err, c.want)
		}
	}
}

func TestParseGitHubProject(t *testing.T) {
	installFakeForgeCLI(t, nil, nil)
	repo, _ := newForgeRepo(t, "https://github.com/acme/widgets.git", "feat/x")
	svc := NewService()
	for ref, want := range map[string]protocol.BoardProject{
		"7":       {Host: "github.com", Owner: "acme", Number: 7},
		" #7 ":    {Host: "github.com", Owner: "acme", Number: 7},
		"octo/12": {Host: "github.com", Owner: "octo", Number: 12},
		"https://github.com/orgs/octo/projects/3/views/1?pane=info": {Host: "github.com", Owner: "octo", Number: 3},
		"https://GHE.example.com/users/ann/projects/4":              {Host: "ghe.example.com", Owner: "ann", Number: 4},
	} {
		if got, err := svc.ParseGitHubProject(context.Background(), repo, ref); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q = %+v, %v; want %+v", ref, got, err, want)
		}
	}
	for _, ref := range []string{"", "roadmap", "0", "-3", "acme/roadmap", "a/b/3", "https://github.com/acme/widgets/issues/3", "https://github.com/orgs/acme/projects"} {
		if got, err := svc.ParseGitHubProject(context.Background(), repo, ref); err == nil {
			t.Errorf("%q was read as %+v", ref, got)
		}
	}
}

func TestListAndChangeGitHubProjects(t *testing.T) {
	installFakeForgeCLI(t, nil, nil)
	repo, _ := newForgeRepo(t, "https://github.com/acme/widgets.git", "feat/x")
	f := installFakeForgeInput(t, func(r recordedRequest) (string, error) {
		q := graphQLQuery(r)
		switch {
		case strings.Contains(q, "projectsV2("):
			if graphQLVars(r)["owner"] == "nobody" {
				return `{"data":{"repositoryOwner":null}}`, nil
			}
			return `{"data":{"repositoryOwner":{"projectsV2":{"nodes":[{"number":7,"title":"Roadmap","url":"u7","closed":false},{"number":3,"title":"Old","url":"u3","closed":true}]}}}}`, nil
		case strings.Contains(q, "resource("):
			if graphQLVars(r)["url"] == "https://github.com/acme/widgets/issues/404" {
				return `{"data":{"resource":null}}`, nil
			}
			return `{"data":{"resource":{"id":"I_1"}}}`, nil
		case strings.Contains(q, "addProjectV2ItemById"):
			return `{"data":{"addProjectV2ItemById":{"item":{"id":"IT_1"}}}}`, nil
		case strings.Contains(q, "addProjectV2DraftIssue"):
			return `{"data":{"addProjectV2DraftIssue":{"projectItem":{"id":"IT_2"}}}}`, nil
		}
		return `{"data":{}}`, nil
	})
	svc, ctx := NewService(), context.Background()
	list, err := svc.GitHubProjects(ctx, repo, "")
	if want := []protocol.BoardProject{{Host: "github.com", Owner: "acme", Number: 7, Title: "Roadmap", URL: "u7"}}; err != nil || !reflect.DeepEqual(list, want) {
		t.Errorf("projects = %+v, %v", list, err)
	}
	if _, err := svc.GitHubProjects(ctx, repo, "nobody"); err == nil {
		t.Error("an owner GitHub does not know has no projects, without an error")
	}
	p := GitHubProject{ID: "PVT_1", FieldID: "F_1"}
	if err := svc.SetGitHubProjectStatus(ctx, repo, "github.com", p, "IT_9", "opt"); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if v := graphQLVars(reqs[len(reqs)-1]); !reflect.DeepEqual(v, map[string]any{"project": "PVT_1", "item": "IT_9", "field": "F_1", "option": "opt"}) {
		t.Errorf("status variables: %v", v)
	}
	if id, err := svc.AddToGitHubProject(ctx, repo, "github.com", p, "https://github.com/acme/widgets/issues/1", "", ""); err != nil || id != "IT_1" {
		t.Errorf("added issue = %q, %v", id, err)
	}
	if id, err := svc.AddToGitHubProject(ctx, repo, "github.com", p, "", "Paint", "Red"); err != nil || id != "IT_2" {
		t.Errorf("added draft = %q, %v", id, err)
	}
	if _, err := svc.AddToGitHubProject(ctx, repo, "github.com", p, "https://github.com/acme/widgets/issues/404", "", ""); err == nil {
		t.Error("an issue GitHub does not have was added")
	}
}
