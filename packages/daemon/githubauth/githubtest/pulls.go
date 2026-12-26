package githubtest

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Pull is a pull request of a repository on this GitHub. Head is a branch, or owner:branch for one in a fork.
type Pull struct {
	Number     int
	Title      string
	Head, SHA  string
	State      string // "open", "closed" or "merged"
	Reviewers  []string
	Created    time.Time
	Updated    time.Time
	Closed     time.Time
	Repository string
	// Conflict says that it cannot be merged, and Unknown that GitHub has not worked that out yet.
	Conflict, Unknown bool
	Draft             bool
	// Behind is how many commits of its base branch it does not have.
	Behind int
}

// Comment is a review of a pull request, or a comment on its code when Path is set.
type Comment struct {
	Repository   string
	Number       int
	Author, Text string
	Verdict      string // the state of a review, such as APPROVED
	Path         string
	At           time.Time
}

// Check is a check run, or a commit status when Status is set.
type Check struct {
	Name, Conclusion string // an empty conclusion is a run that goes on
	At               time.Time
	Status           bool
}

type pulls struct {
	list   []Pull
	checks map[string][]Check // by commit
	// answers counts the answers by status code.
	answers map[int]int
	// limitUntil refuses every request as over the limit until then.
	limitUntil time.Time
	remaining  int
	// merges counts the questions for what merges.
	merges int
	// comments have their place in the list as ID.
	comments []Comment
	// base is the newest commit of every base branch.
	base string
}

func (s *Server) handlePulls(mux *http.ServeMux) {
	s.pulls = pulls{checks: map[string][]Check{}, answers: map[int]int{}, remaining: 5000, base: "base0"}
	mux.HandleFunc("POST /api/graphql", s.authorized(s.mergeStates))
	mux.HandleFunc("GET /api/repos/{owner}/{repo}/pulls", s.authorized(s.listPulls))
	mux.HandleFunc("GET /api/repos/{owner}/{repo}/pulls/{number}", s.authorized(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		i := slices.IndexFunc(s.pulls.list, func(p Pull) bool {
			return strings.EqualFold(p.Repository, r.PathValue("owner")+"/"+r.PathValue("repo")) && strconv.Itoa(p.Number) == r.PathValue("number")
		})
		var p Pull
		if i >= 0 {
			p = s.pulls.list[i]
		}
		s.mu.Unlock()
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		answer := map[string]any{"number": p.Number, "mergeable": !p.Conflict}
		if p.Unknown {
			answer["mergeable"] = nil
		}
		s.conditional(w, r, answer)
	}))
	mux.HandleFunc("GET /api/repos/{owner}/{repo}/pulls/comments", s.authorized(func(w http.ResponseWriter, r *http.Request) {
		out := s.commentsOf(r, func(c Comment) bool { return c.Path != "" })
		slices.Reverse(out)
		s.conditional(w, r, out)
	}))
	mux.HandleFunc("GET /api/repos/{owner}/{repo}/pulls/{number}/reviews", s.authorized(func(w http.ResponseWriter, r *http.Request) {
		s.conditional(w, r, s.commentsOf(r, func(c Comment) bool { return c.Path == "" && strconv.Itoa(c.Number) == r.PathValue("number") }))
	}))
	mux.HandleFunc("GET /api/repos/{owner}/{repo}/git/ref/heads/{branch...}", s.authorized(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		base := s.pulls.base
		s.mu.Unlock()
		s.conditional(w, r, map[string]any{"ref": "refs/heads/" + r.PathValue("branch"), "object": map[string]any{"sha": base}})
	}))
	mux.HandleFunc("GET /api/repos/{owner}/{repo}/compare/{range}", s.authorized(func(w http.ResponseWriter, r *http.Request) {
		base, head, _ := strings.Cut(r.PathValue("range"), "...")
		s.mu.Lock()
		i := slices.IndexFunc(s.pulls.list, func(p Pull) bool { return p.SHA == head })
		if i < 0 || base != s.pulls.base {
			s.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		behind := s.pulls.list[i].Behind
		s.mu.Unlock()
		s.conditional(w, r, map[string]any{"behind_by": behind})
	}))
	mux.HandleFunc("GET /api/repos/{owner}/{repo}/commits/{sha}/check-runs", s.authorized(func(w http.ResponseWriter, r *http.Request) {
		runs := []map[string]any{}
		for _, c := range s.checksOf(r.PathValue("sha"), false) {
			run := map[string]any{"name": c.Name, "status": "in_progress", "html_url": "https://github.com/runs/" + c.Name}
			if c.Conclusion != "" {
				run["status"], run["conclusion"], run["completed_at"] = "completed", c.Conclusion, c.At.Format(time.RFC3339)
			}
			runs = append(runs, run)
		}
		s.conditional(w, r, map[string]any{"total_count": len(runs), "check_runs": runs})
	}))
	mux.HandleFunc("GET /api/repos/{owner}/{repo}/commits/{sha}/status", s.authorized(func(w http.ResponseWriter, r *http.Request) {
		statuses := []map[string]any{}
		for _, c := range s.checksOf(r.PathValue("sha"), true) {
			statuses = append(statuses, map[string]any{"context": c.Name, "state": c.Conclusion, "updated_at": c.At.Format(time.RFC3339), "target_url": "javascript:alert(1)"})
		}
		s.conditional(w, r, map[string]any{"statuses": statuses})
	}))
}

// SetPull adds a pull request, or replaces the one of its number. It is updated now unless it says otherwise.
func (s *Server) SetPull(p Pull) {
	p = stamped(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pulls.list = slices.DeleteFunc(s.pulls.list, func(o Pull) bool { return o.Repository == p.Repository && o.Number == p.Number })
	s.pulls.list = append(s.pulls.list, p)
}

// AddComment adds a review or a comment. It is of now unless it says otherwise, and does not update its pull request.
func (s *Server) AddComment(c Comment) {
	if c.At.IsZero() {
		c.At = time.Now().UTC().Truncate(time.Second)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pulls.comments = append(s.pulls.comments, c)
}

// SetBase is the newest commit of the base branch.
func (s *Server) SetBase(sha string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pulls.base = sha
}

func (s *Server) commentsOf(r *http.Request, of func(Comment) bool) []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []map[string]any{}
	for i, c := range s.pulls.comments {
		if !strings.EqualFold(c.Repository, r.PathValue("owner")+"/"+r.PathValue("repo")) || !of(c) {
			continue
		}
		page, at := fmt.Sprintf("%s/pull/%d", c.Repository, c.Number), c.At.Format(time.RFC3339)
		out = append(out, map[string]any{
			"id": i + 1, "user": map[string]any{"login": c.Author}, "body": c.Text, "state": c.Verdict, "submitted_at": at, "created_at": at, "path": c.Path, "line": 7,
			"html_url": fmt.Sprintf("https://github.com/%s#c%d", page, i+1), "pull_request_url": fmt.Sprintf("https://api.github.com/repos/%s/pulls/%d", c.Repository, c.Number),
		})
	}
	return out
}

// SetChecks replaces the checks of a commit.
func (s *Server) SetChecks(sha string, checks ...Check) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pulls.checks[sha] = checks
}

// Limit refuses every request as over the rate limit until t.
func (s *Server) Limit(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pulls.limitUntil = t
}

// SetRemaining is what the answers say is left of 5000 requests.
func (s *Server) SetRemaining(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pulls.remaining = n
}

// Answers is how many requests about pull requests were answered with the status code.
func (s *Server) Answers(code int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pulls.answers[code]
}

// Merges is how often it was asked which pull requests merge.
func (s *Server) Merges() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pulls.merges
}

// mergeStates answers the one GraphQL query of the repository watch, in pages of one.
func (s *Server) mergeStates(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Variables struct{ Owner, Name, Base, After string }
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	v := req.Variables
	s.mu.Lock()
	defer s.mu.Unlock()
	if v.After == "" {
		s.pulls.merges++
	}
	nodes := []map[string]any{}
	for _, p := range s.pulls.list {
		if strings.EqualFold(p.Repository, v.Owner+"/"+v.Name) && p.State == "open" && (v.Base == "" || v.Base == "main") {
			mergeable := "MERGEABLE"
			switch {
			case p.Unknown:
				mergeable = "UNKNOWN"
			case p.Conflict:
				mergeable = "CONFLICTING"
			}
			nodes = append(nodes, map[string]any{"number": p.Number, "headRefOid": p.SHA, "mergeable": mergeable})
		}
	}
	at, _ := strconv.Atoi(v.After)
	next := min(at+1, len(nodes))
	reply(w, map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequests": map[string]any{
		"nodes": nodes[min(at, len(nodes)):next], "pageInfo": map[string]any{"hasNextPage": next < len(nodes), "endCursor": strconv.Itoa(next)},
	}}}})
}

// Delivery is the payload of a pull_request webhook about p, which is updated now unless it says otherwise.
func Delivery(action string, p Pull) []byte {
	b, _ := json.Marshal(map[string]any{"action": action, "number": p.Number, "pull_request": pullJSON(stamped(p)), "repository": map[string]any{"full_name": p.Repository}})
	return b
}

// stamped fills in the times that p leaves out.
func stamped(p Pull) Pull {
	now := time.Now().UTC().Truncate(time.Second)
	for _, t := range []*time.Time{&p.Created, &p.Updated} {
		if t.IsZero() {
			*t = now
		}
	}
	if p.State != "open" && p.Closed.IsZero() {
		p.Closed = p.Updated
	}
	return p
}

func pullJSON(p Pull) map[string]any {
	headRepo, branch := p.Repository, p.Head
	if owner, name, ok := strings.Cut(p.Head, ":"); ok {
		_, repo, _ := strings.Cut(p.Repository, "/")
		headRepo, branch = owner+"/"+repo, name
	}
	reviewers := []map[string]any{}
	for _, name := range p.Reviewers {
		reviewers = append(reviewers, map[string]any{"login": name})
	}
	pr := map[string]any{
		"number": p.Number, "title": p.Title, "state": "open", "draft": p.Draft, "html_url": fmt.Sprintf("https://github.com/%s/pull/%d", p.Repository, p.Number),
		"user": map[string]any{"login": Login}, "requested_reviewers": reviewers,
		"created_at": p.Created.Format(time.RFC3339), "updated_at": p.Updated.Format(time.RFC3339),
		"head": map[string]any{"ref": branch, "sha": p.SHA, "repo": map[string]any{"full_name": headRepo}},
		"base": map[string]any{"ref": "main", "repo": map[string]any{"full_name": p.Repository}},
	}
	if p.State != "open" {
		pr["state"], pr["closed_at"] = "closed", p.Closed.Format(time.RFC3339)
		if p.State == "merged" {
			pr["merged_at"] = p.Closed.Format(time.RFC3339)
		}
	}
	return pr
}

func (s *Server) checksOf(sha string, status bool) []Check {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.pulls.checks[sha]), func(c Check) bool { return c.Status != status })
}

func (s *Server) listPulls(w http.ResponseWriter, r *http.Request) {
	repo := r.PathValue("owner") + "/" + r.PathValue("repo")
	s.mu.Lock()
	list := slices.DeleteFunc(slices.Clone(s.pulls.list), func(p Pull) bool {
		return !strings.EqualFold(p.Repository, repo) || r.FormValue("state") == "open" && p.State != "open"
	})
	s.mu.Unlock()
	slices.SortFunc(list, func(a, b Pull) int { return b.Updated.Compare(a.Updated) })
	size, _ := strconv.Atoi(r.FormValue("per_page"))
	page, _ := strconv.Atoi(r.FormValue("page"))
	list = list[min(len(list), (page-1)*size):min(len(list), page*size)]
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		out = append(out, pullJSON(p))
	}
	s.conditional(w, r, out)
}

// conditional answers v, or that it is what the client has already.
func (s *Server) conditional(w http.ResponseWriter, r *http.Request, v any) {
	body, _ := json.Marshal(v)
	tag := fmt.Sprintf(`W/"%x"`, sha256.Sum256(body))
	s.mu.Lock()
	defer s.mu.Unlock()
	code, remaining, reset := http.StatusOK, s.pulls.remaining, time.Now().Add(time.Hour)
	switch {
	case time.Now().Before(s.pulls.limitUntil):
		code, remaining, reset = http.StatusForbidden, 0, s.pulls.limitUntil
		body = []byte(`{"message":"API rate limit exceeded"}`)
	case r.Header.Get("If-None-Match") == tag:
		code = http.StatusNotModified
	}
	s.pulls.answers[code]++
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("ETag", tag)
	h.Set("X-RateLimit-Limit", "5000")
	h.Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
	h.Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
	w.WriteHeader(code)
	if code != http.StatusNotModified {
		_, _ = w.Write(body)
	}
}
