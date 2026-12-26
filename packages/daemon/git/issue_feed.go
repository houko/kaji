//go:build !js

package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// maxFeedOpen bounds how many open issues the first reading of a repository takes, the newest first.
	maxFeedOpen = 200
	// maxFeedChanged bounds how many changes one later reading takes. The next one goes on from there.
	maxFeedChanged = 500
)

// FeedIssue is an issue of a repository with whether its author may be trusted.
type FeedIssue struct {
	protocol.ForgeIssue
	// Outside means that somebody who is no member of the repository wrote the issue, or that the forge does not say.
	Outside bool
}

// IssueFeed is one reading of a repository's issues.
type IssueFeed struct {
	Issues []FeedIssue
	// Next is where the next reading starts, on the forge's clock.
	Next time.Time
	// Complete is false when there are more issues than one reading takes.
	Complete bool
}

// issueQuery picks a page of issues: the open ones with Label, the newest first, or with Since those of any state changed since then, the longest unchanged first where the forge can sort so. Any means all states without Since.
type issueQuery struct {
	Label string
	Since time.Time
	Any   bool
	Page  int
}

// issuePage is one page of issues. Read counts what the forge sent, which may be more than issues, and Newest is the latest change among it.
type issuePage struct {
	Issues []FeedIssue
	Read   int
	Newest time.Time
	Last   bool
}

func (p *issuePage) saw(updated time.Time) {
	p.Read++
	if updated.After(p.Newest) {
		p.Newest = updated
	}
}

func (q issueQuery) open() bool { return q.Since.IsZero() && !q.Any }

// ReadIssueFeed reads the open issues with label of cwd's repository, or with since what changed there since then, whatever its state and labels.
func (s *Service) ReadIssueFeed(ctx context.Context, cwd, label string, since time.Time) (IssueFeed, error) {
	f, err := s.changeRequestForgeFor(ctx, cwd)
	if err != nil {
		return IssueFeed{}, err
	}
	out := IssueFeed{Next: since}
	limit := maxFeedChanged
	if since.IsZero() {
		limit = maxFeedOpen
	}
	for read, page := 0, 1; ; page++ {
		p, err := f.IssuePage(ctx, cwd, issueQuery{Label: label, Since: since, Page: page})
		if err != nil {
			return IssueFeed{}, err
		}
		out.Issues = append(out.Issues, p.Issues...)
		if p.Newest.After(out.Next) {
			out.Next = p.Newest
		}
		read += p.Read
		if p.Last || p.Read == 0 {
			out.Complete = true
			break
		}
		if read >= limit {
			break
		}
	}
	if f.ID() != "github" && slices.ContainsFunc(out.Issues, func(i FeedIssue) bool { return i.Outside }) && f.PrivateRepo(ctx, cwd) {
		// Only members write in a private repository.
		for i := range out.Issues {
			out.Issues[i].Outside = false
		}
	}
	return out, nil
}

// NewestIssues reads the issues opened last in cwd's repository, open or closed.
func (s *Service) NewestIssues(ctx context.Context, cwd string) ([]FeedIssue, error) {
	f, err := s.changeRequestForgeFor(ctx, cwd)
	if err != nil {
		return nil, err
	}
	p, err := f.IssuePage(ctx, cwd, issueQuery{Any: true, Page: 1})
	return p.Issues, err
}

// ReadIssue reads one issue of cwd's repository.
func (s *Service) ReadIssue(ctx context.Context, cwd string, number int) (protocol.ForgeIssue, error) {
	f, err := s.changeRequestForgeFor(ctx, cwd)
	if err != nil {
		return protocol.ForgeIssue{}, err
	}
	if g, ok := f.(githubForge); ok {
		// gh issue view may choose the repository that a fork came from.
		return g.readIssue(ctx, cwd, number)
	}
	issue, err := f.GetIssue(ctx, cwd, number)
	if err != nil {
		return protocol.ForgeIssue{}, err
	}
	issue.Provider = f.ID()
	return *issue, nil
}

// CloseIssue closes an issue of cwd's repository.
func (s *Service) CloseIssue(ctx context.Context, cwd string, number int) error {
	f, err := s.changeRequestForgeFor(ctx, cwd)
	if err != nil {
		return err
	}
	return f.SetIssueState(ctx, cwd, number, "closed")
}

// OpenIssue opens an issue in cwd's repository, with label unless that is empty.
func (s *Service) OpenIssue(ctx context.Context, cwd, title, body, label string) (protocol.ForgeIssue, error) {
	f, err := s.changeRequestForgeFor(ctx, cwd)
	if err != nil {
		return protocol.ForgeIssue{}, err
	}
	issue, err := f.CreateIssue(ctx, cwd, title, body, label)
	if err == nil && (issue.Number <= 0 || issue.URL == "") {
		err = errors.New("the forge did not say which issue it opened")
	}
	if err != nil {
		return protocol.ForgeIssue{}, err
	}
	issue.Provider = f.ID()
	return *issue, nil
}

// createdIssue decodes the answer to a request that opened an issue.
func createdIssue(stdout string, err error, out any) error {
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(stdout), out); err != nil {
		line, _, _ := strings.Cut(strings.TrimSpace(stdout), "\n")
		return fmt.Errorf("the forge did not answer with an issue: %.200s", line)
	}
	return nil
}

// --- GitHub ---

const githubIssuePage = 100

type githubIssueAPI struct {
	Number      int       `json:"number"`
	HTMLURL     string    `json:"html_url"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	State       string    `json:"state"`
	UpdatedAt   time.Time `json:"updated_at"`
	Association string    `json:"author_association"`
	User        *struct {
		Login string `json:"login"`
	} `json:"user"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	PullRequest *json.RawMessage `json:"pull_request"`
}

func (is githubIssueAPI) toIssue() protocol.ForgeIssue {
	out := protocol.ForgeIssue{Provider: "github", Number: is.Number, Identifier: "#" + strconv.Itoa(is.Number), Title: is.Title, Body: is.Body, State: strings.ToLower(is.State), URL: is.HTMLURL, UpdatedAt: is.UpdatedAt}
	if is.User != nil {
		out.Author = is.User.Login
	}
	for _, l := range is.Labels {
		out.Labels = append(out.Labels, l.Name)
	}
	return out
}

// IssuePage reads repos/{owner}/{repo}/issues, which has pull requests among the issues. Unlike a search it knows an issue the moment it is opened.
func (g githubForge) IssuePage(ctx context.Context, cwd string, q issueQuery) (issuePage, error) {
	host, repo, err := g.repoEndpoint(ctx, cwd)
	if err != nil {
		return issuePage{}, err
	}
	v := url.Values{"per_page": {strconv.Itoa(githubIssuePage)}, "page": {strconv.Itoa(q.Page)}}
	switch {
	case q.open():
		v.Set("state", "open")
		if q.Label != "" {
			v.Set("labels", q.Label)
		}
	case !q.Since.IsZero():
		v.Set("state", "all")
		v.Set("since", q.Since.UTC().Format(time.RFC3339))
		v.Set("sort", "updated")
		v.Set("direction", "asc")
	default:
		v.Set("state", "all")
	}
	var list []githubIssueAPI
	if err := forgeCLIJSON(ctx, cwd, "gh", &list, githubHostArgs(host, "api", repo+"/issues?"+v.Encode())...); err != nil {
		return issuePage{}, err
	}
	p := issuePage{Last: len(list) < githubIssuePage}
	for _, is := range list {
		p.saw(is.UpdatedAt)
		if is.PullRequest != nil {
			continue
		}
		p.Issues = append(p.Issues, FeedIssue{ForgeIssue: is.toIssue(), Outside: !githubMember(is.Association)})
	}
	return p, nil
}

func (g githubForge) readIssue(ctx context.Context, cwd string, number int) (protocol.ForgeIssue, error) {
	host, repo, err := g.repoEndpoint(ctx, cwd)
	if err != nil {
		return protocol.ForgeIssue{}, err
	}
	var is githubIssueAPI
	if err := forgeCLIJSON(ctx, cwd, "gh", &is, githubHostArgs(host, "api", repo+"/issues/"+strconv.Itoa(number))...); err != nil {
		return protocol.ForgeIssue{}, err
	}
	return is.toIssue(), nil
}

// githubHostArgs are the arguments of gh api for a host.
func githubHostArgs(host string, args ...string) []string {
	if host != "" && host != "github.com" {
		args = append(args, "--hostname", host)
	}
	return args
}

// githubMember reports whether an author_association is one of somebody with a say in the repository.
func githubMember(association string) bool {
	switch association {
	case "OWNER", "MEMBER", "COLLABORATOR":
		return true
	}
	return false
}

// PrivateRepo is not asked of GitHub, which says of every author who they are.
func (githubForge) PrivateRepo(context.Context, string) bool { return false }

func (g githubForge) CreateIssue(ctx context.Context, cwd, title, body, label string) (*protocol.ForgeIssue, error) {
	host, repo, err := g.repoEndpoint(ctx, cwd)
	if err != nil {
		return nil, err
	}
	post := map[string]any{"title": title, "body": body}
	if label != "" {
		post["labels"] = []string{label}
	}
	b, err := json.Marshal(post)
	if err != nil {
		return nil, err
	}
	var is githubIssueAPI
	stdout, err := forgeCLIInput(ctx, cwd, "gh", b, githubHostArgs(host, "api", "--method", "POST", repo+"/issues", "--input", "-")...)
	if err := createdIssue(stdout, err, &is); err != nil {
		return nil, err
	}
	out := is.toIssue()
	return &out, nil
}

// --- GitLab ---

const gitlabIssuePage = 100

func (gitlabForge) IssuePage(ctx context.Context, cwd string, q issueQuery) (issuePage, error) {
	v := url.Values{"per_page": {strconv.Itoa(gitlabIssuePage)}, "page": {strconv.Itoa(q.Page)}}
	switch {
	case q.open():
		v.Set("state", "opened")
		if q.Label != "" {
			v.Set("labels", q.Label)
		}
	case !q.Since.IsZero():
		v.Set("updated_after", q.Since.UTC().Format(time.RFC3339Nano))
		v.Set("order_by", "updated_at")
		v.Set("sort", "asc")
	}
	var list []gitlabIssue
	if err := forgeCLIJSON(ctx, cwd, "glab", &list, "api", "projects/:fullpath/issues?"+v.Encode()); err != nil {
		return issuePage{}, err
	}
	p := issuePage{Last: len(list) < gitlabIssuePage}
	for _, is := range list {
		issue := is.toIssue()
		p.saw(issue.UpdatedAt)
		p.Issues = append(p.Issues, FeedIssue{ForgeIssue: issue, Outside: true})
	}
	return p, nil
}

func (gitlabForge) PrivateRepo(ctx context.Context, cwd string) bool {
	var project struct {
		Visibility string `json:"visibility"`
	}
	return forgeCLIJSON(ctx, cwd, "glab", &project, "api", "projects/:fullpath") == nil && project.Visibility == "private"
}

func (gitlabForge) CreateIssue(ctx context.Context, cwd, title, body, label string) (*protocol.ForgeIssue, error) {
	post := map[string]any{"title": title, "description": body}
	if label != "" {
		post["labels"] = label
	}
	b, err := json.Marshal(post)
	if err != nil {
		return nil, err
	}
	var is gitlabIssue
	stdout, err := forgeCLIInput(ctx, cwd, "glab", b, "api", "--method", "POST", "-H", "Content-Type: application/json", "--input", "-", "projects/:fullpath/issues")
	if err := createdIssue(stdout, err, &is); err != nil {
		return nil, err
	}
	out := is.toIssue()
	return &out, nil
}

// --- Gitea family ---

// giteaIssuePage is what Gitea sends at most unless its administrator allows more.
const giteaIssuePage = 50

func (g giteaForge) toFeed(is giteaIssueAPI) protocol.ForgeIssue {
	out := protocol.ForgeIssue{Provider: g.id, Number: is.Number, Identifier: "#" + strconv.Itoa(is.Number), Title: is.Title, Body: is.Body, State: mapGiteaState(is.State), URL: is.HTMLURL, UpdatedAt: parseForgeTime(is.UpdatedAt)}
	if is.User != nil {
		out.Author = is.User.Login
	}
	for _, l := range is.Labels {
		out.Labels = append(out.Labels, l.Name)
	}
	return out
}

// IssuePage reads repos/{owner}/{repo}/issues, which has no order but the newest first. tea api exits 0 on HTTP errors, whose object is no list and so an error here.
func (g giteaForge) IssuePage(ctx context.Context, cwd string, q issueQuery) (issuePage, error) {
	repoPath, _ := giteaRepoAPIPath(ctx, cwd)
	v := url.Values{"type": {"issues"}, "state": {"all"}, "limit": {strconv.Itoa(giteaIssuePage)}, "page": {strconv.Itoa(q.Page)}}
	switch {
	case q.open():
		v.Set("state", "open")
		if q.Label != "" {
			v.Set("labels", q.Label)
		}
	case !q.Since.IsZero():
		v.Set("since", q.Since.UTC().Format(time.RFC3339))
	}
	var list []giteaIssueAPI
	if err := forgeCLIJSON(ctx, cwd, "tea", &list, "api", repoPath+"/issues?"+v.Encode()); err != nil {
		return issuePage{}, err
	}
	// A server may be set to send fewer than asked for, so only an empty page is surely the last.
	p := issuePage{Last: len(list) == 0}
	for _, is := range list {
		issue := g.toFeed(is)
		p.saw(issue.UpdatedAt)
		if is.PullRequest == nil {
			p.Issues = append(p.Issues, FeedIssue{ForgeIssue: issue, Outside: true})
		}
	}
	return p, nil
}

func (g giteaForge) PrivateRepo(ctx context.Context, cwd string) bool {
	repoPath, _ := giteaRepoAPIPath(ctx, cwd)
	var repo struct {
		Private bool `json:"private"`
	}
	return forgeCLIJSON(ctx, cwd, "tea", &repo, "api", repoPath) == nil && repo.Private
}

// CreateIssue opens the issue with the ID of label, which is how Gitea takes it. A label the repository does not have is left out.
func (g giteaForge) CreateIssue(ctx context.Context, cwd, title, body, label string) (*protocol.ForgeIssue, error) {
	repoPath, _ := giteaRepoAPIPath(ctx, cwd)
	post := map[string]any{"title": title, "body": body}
	if label != "" {
		var labels []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		}
		if err := forgeCLIJSON(ctx, cwd, "tea", &labels, "api", repoPath+"/labels?limit=50"); err != nil {
			return nil, err
		}
		for _, l := range labels {
			if strings.EqualFold(l.Name, label) {
				post["labels"] = []int64{l.ID}
				break
			}
		}
	}
	b, err := json.Marshal(post)
	if err != nil {
		return nil, err
	}
	var is struct {
		giteaIssueAPI
		Message string `json:"message"`
	}
	stdout, err := forgeCLIInput(ctx, cwd, "tea", b, "api", "--method", "POST", "-d", "@-", repoPath+"/issues")
	if err := createdIssue(stdout, err, &is); err != nil {
		return nil, err
	}
	if is.Number == 0 && is.Message != "" {
		return nil, errors.New(is.Message)
	}
	out := g.toFeed(is.giteaIssueAPI)
	return &out, nil
}
