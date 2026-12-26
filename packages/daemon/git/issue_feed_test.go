//go:build !js

package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// answerForgeCLI answers forge API reads by their endpoint and records them.
func answerForgeCLI(t *testing.T, answer func(endpoint string, query url.Values) (string, error)) *[]string {
	t.Helper()
	installFakeForgeCLI(t, nil, nil)
	var asked []string
	forgeCLI = func(_ context.Context, _, _ string, args ...string) (string, error) {
		if len(args) < 2 || args[0] != "api" {
			return "", fmt.Errorf("unexpected call %v", args)
		}
		asked = append(asked, args[1])
		path, query, _ := strings.Cut(args[1], "?")
		v, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		return answer(path, v)
	}
	return &asked
}

func numbers(issues []FeedIssue) []int {
	var out []int
	for _, i := range issues {
		out = append(out, i.Number)
	}
	return out
}

func TestReadIssueFeedOfGitHub(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://github.com/acme/rocket.git", "work")
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	// A page is full of 100, the pull requests among them included.
	page := func(from, n int) string {
		var list []map[string]any
		for i := from; i < from+n; i++ {
			is := map[string]any{"number": i, "title": "T", "state": "open", "html_url": fmt.Sprintf("https://github.com/acme/rocket/issues/%d", i), "updated_at": start.Add(time.Duration(i) * time.Minute), "author_association": "MEMBER"}
			switch i % 3 {
			case 1:
				is["author_association"] = "CONTRIBUTOR"
			case 2:
				is["pull_request"] = map[string]any{}
			}
			list = append(list, is)
		}
		b, _ := json.Marshal(list)
		return string(b)
	}
	total := 130
	asked := answerForgeCLI(t, func(path string, q url.Values) (string, error) {
		if path != "repos/acme/rocket/issues" {
			return "", errors.New("unexpected " + path)
		}
		p := 0
		fmt.Sscan(q.Get("page"), &p)
		return page((p-1)*100, min(100, max(0, total-(p-1)*100))), nil
	})
	svc := NewService()
	feed, err := svc.ReadIssueFeed(t.Context(), repo, "good first issue", time.Time{})
	if err != nil || !feed.Complete || len(feed.Issues) != 87 || !feed.Next.Equal(start.Add(129*time.Minute)) {
		t.Fatalf("%d issues up to %v, complete %v, %v", len(feed.Issues), feed.Next, feed.Complete, err)
	}
	if feed.Issues[0].Outside || !feed.Issues[1].Outside || slices.Contains(numbers(feed.Issues), 2) {
		t.Fatalf("issues: %+v", feed.Issues[:2])
	}
	if q := (*asked)[0]; !strings.Contains(q, "state=open") || !strings.Contains(q, "labels=good+first+issue") || strings.Contains(q, "since") {
		t.Errorf("asked %s", q)
	}

	// What changed is read the oldest change first, so a long list goes on where it stopped.
	*asked, total = nil, 1000
	feed, err = svc.ReadIssueFeed(t.Context(), repo, "good first issue", start)
	if err != nil || feed.Complete || !feed.Next.Equal(start.Add(499*time.Minute)) || len(*asked) != 5 {
		t.Fatalf("up to %v, complete %v, %d pages, %v", feed.Next, feed.Complete, len(*asked), err)
	}
	if q := (*asked)[0]; !strings.Contains(q, "state=all") || !strings.Contains(q, "since=2026-12-01T10%3A00%3A00Z") || !strings.Contains(q, "direction=asc") || strings.Contains(q, "labels") {
		t.Errorf("asked %s", q)
	}
}

func TestReadIssueFeedOfOtherForges(t *testing.T) {
	const updated = `"updated_at":"2026-12-01T10:00:00Z"`
	for _, c := range []struct {
		forge, origin, list, private, public string
	}{
		{"gitlab", "https://gitlab.com/acme/rocket.git", `[{"iid":3,"title":"Leak","description":"Fuel","state":"opened","web_url":"https://gitlab.com/acme/rocket/-/issues/3",` + updated + `}]`, `{"visibility":"private"}`, `{"visibility":"public"}`},
		{"codeberg", "https://codeberg.org/acme/rocket.git", `[{"number":3,"title":"Leak","body":"Fuel","state":"open","html_url":"https://codeberg.org/acme/rocket/issues/3",` + updated + `}]`, `{"private":true}`, `{"private":false}`},
	} {
		for _, private := range []bool{true, false} {
			repo, _ := newForgeRepo(t, c.origin, "work")
			answerForgeCLI(t, func(path string, q url.Values) (string, error) {
				switch {
				case strings.HasSuffix(path, "/issues"):
					if q.Get("page") != "1" {
						return "[]", nil
					}
					return c.list, nil
				case private:
					return c.private, nil
				}
				return c.public, nil
			})
			feed, err := NewService().ReadIssueFeed(t.Context(), repo, "", time.Time{})
			if err != nil || len(feed.Issues) != 1 || !feed.Complete || feed.Next.IsZero() {
				t.Fatalf("%s: %+v, %v", c.forge, feed, err)
			}
			if i := feed.Issues[0]; i.Number != 3 || i.State != "open" || i.Body != "Fuel" || i.URL == "" || i.Outside == private {
				t.Errorf("%s, private %v: %+v", c.forge, private, i)
			}
		}
	}
}

func TestOpenIssueOnEveryForge(t *testing.T) {
	for _, c := range []struct {
		origin, answer, endpoint, url string
		labels                        any
	}{
		{"https://github.com/acme/rocket.git", `{"number":9,"html_url":"https://github.com/acme/rocket/issues/9","state":"open"}`, "repos/acme/rocket/issues", "https://github.com/acme/rocket/issues/9", []any{"bug"}},
		{"https://gitlab.com/acme/rocket.git", `{"iid":9,"web_url":"https://gitlab.com/acme/rocket/-/issues/9","state":"opened"}`, "projects/:fullpath/issues", "https://gitlab.com/acme/rocket/-/issues/9", "bug"},
		{"https://codeberg.org/acme/rocket.git", `{"number":9,"html_url":"https://codeberg.org/acme/rocket/issues/9","state":"open"}`, "repos/acme/rocket/issues", "https://codeberg.org/acme/rocket/issues/9", []any{float64(12)}},
	} {
		repo, _ := newForgeRepo(t, c.origin, "work")
		answerForgeCLI(t, func(string, url.Values) (string, error) {
			return `[{"id":11,"name":"docs"},{"id":12,"name":"bug"}]`, nil
		})
		answer := c.answer
		sent := installFakeForgeInput(t, func(recordedRequest) (string, error) { return answer, nil })
		issue, err := NewService().OpenIssue(t.Context(), repo, "Leak", "Fuel", "bug")
		if err != nil || issue.Number != 9 || issue.URL != c.url || issue.State != "open" {
			t.Fatalf("%s: %+v, %v", c.origin, issue, err)
		}
		reqs := sent.requests()
		if len(reqs) != 1 || !slices.Contains(reqs[0].Args, c.endpoint) || reqs[0].Body["title"] != "Leak" || fmt.Sprint(reqs[0].Body["labels"]) != fmt.Sprint(c.labels) {
			t.Errorf("%s: sent %+v", c.origin, reqs)
		}
		// tea reports a refusal as an answer.
		answer = `{"message":"you may not"}`
		if _, err := NewService().OpenIssue(t.Context(), repo, "Leak", "Fuel", ""); err == nil {
			t.Errorf("%s: a refusal opened an issue", c.origin)
		}
	}
}
