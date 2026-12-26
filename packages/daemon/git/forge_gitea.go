//go:build !js

package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// giteaForge serves the Gitea family (Gitea, Forgejo, Codeberg) through tea, ported from Paseo's gitea-service.ts and gitea-checks.ts. id is the brand id; the CLI and API are shared.
type giteaForge struct {
	id string
}

func (g giteaForge) ID() string { return g.id }

// giteaPRListFields are requested explicitly because tea's default field set omits url, mergeable, base, head, ci, and body.
const (
	giteaPRListFields    = "index,state,author,url,title,body,mergeable,base,head,created,updated,labels,comments,ci"
	giteaIssueListFields = "index,state,author,url,title,body,labels,comments,created,updated"
	giteaLookupPageSize  = 50
	giteaOpenLookupPages = 4
)

// giteaPRListItem is a `tea pr list -o json` row; tea flattens every value to a string.
type giteaPRListItem struct {
	Index     string `json:"index"`
	State     string `json:"state"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Mergeable string `json:"mergeable"`
	Base      string `json:"base"`
	Head      string `json:"head"`
	Updated   string `json:"updated"`
	Labels    string `json:"labels"`
	CI        string `json:"ci"`
	Author    string `json:"author"`
}

type giteaIssueListItem struct {
	Index   string `json:"index"`
	State   string `json:"state"`
	URL     string `json:"url"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Labels  string `json:"labels"`
	Updated string `json:"updated"`
	Author  string `json:"author"`
}

type giteaUser struct {
	Login string `json:"login"`
}

type giteaRepoRef struct {
	ID    int        `json:"id"`
	Owner *giteaUser `json:"owner"`
}

// giteaPRAPI is the REST pull request object (`tea api repos/{owner}/{repo}/pulls/{index}`).
type giteaPRAPI struct {
	Number    int    `json:"number"`
	HTMLURL   string `json:"html_url"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	State     string `json:"state"`
	Draft     *bool  `json:"draft"`
	Merged    bool   `json:"merged"`
	Mergeable *bool  `json:"mergeable"`
	// MergeCommitSHA is null until the pull request is merged.
	MergeCommitSHA string     `json:"merge_commit_sha"`
	UpdatedAt      string     `json:"updated_at"`
	User           *giteaUser `json:"user"`
	Labels         []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Head struct {
		Ref  string        `json:"ref"`
		SHA  string        `json:"sha"`
		Repo *giteaRepoRef `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref  string        `json:"ref"`
		Repo *giteaRepoRef `json:"repo"`
	} `json:"base"`
}

type giteaIssueAPI struct {
	Number    int        `json:"number"`
	HTMLURL   string     `json:"html_url"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	State     string     `json:"state"`
	UpdatedAt string     `json:"updated_at"`
	User      *giteaUser `json:"user"`
	Labels    []struct {
		Name string `json:"name"`
	} `json:"labels"`
	PullRequest *json.RawMessage `json:"pull_request"`
}

type giteaCommitStatus struct {
	ID        int    `json:"id"`
	Status    string `json:"status"`
	TargetURL string `json:"target_url"`
	Context   string `json:"context"`
}

type giteaCombinedStatus struct {
	State    string              `json:"state"`
	Statuses []giteaCommitStatus `json:"statuses"`
}

type giteaActionTask struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	DisplayTitle string `json:"display_title"`
	WorkflowID   string `json:"workflow_id"`
	HeadSHA      string `json:"head_sha"`
	Status       string `json:"status"`
	NeedApproval bool   `json:"need_approval"`
	URL          string `json:"url"`
}

func mapGiteaState(state string) string {
	switch strings.ToLower(state) {
	case "open":
		return "open"
	case "merged":
		return "merged"
	}
	return "closed"
}

func splitGiteaLabels(v string) []string {
	var out []string
	for _, l := range strings.Split(v, ",") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// stripGiteaHeadOwner turns tea's cross-repo "owner:branch" head into the branch name.
func stripGiteaHeadOwner(head string) string {
	if i := strings.IndexByte(head, ':'); i >= 0 {
		return head[i+1:]
	}
	return head
}

// giteaRepoFromURL parses owner/name from https://host/owner/name/pulls/N.
func giteaRepoFromURL(raw string) (string, string) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", ""
	}
	seg := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(seg) >= 2 {
		return seg[0], seg[1]
	}
	return "", ""
}

var giteaWIPTitle = regexp.MustCompile(`(?i)^(?:wip:|\[wip\])`)

func (g giteaForge) listItemToPR(it giteaPRListItem) protocol.PullRequestInfo {
	n, _ := strconv.Atoi(it.Index)
	state := mapGiteaState(it.State)
	mergeable := strings.EqualFold(it.Mergeable, "true")
	owner, name := giteaRepoFromURL(it.URL)
	pr := protocol.PullRequestInfo{
		Number:     n,
		Title:      it.Title,
		Body:       it.Body,
		State:      state,
		URL:        it.URL,
		Author:     it.Author,
		HeadBranch: stripGiteaHeadOwner(it.Head),
		BaseBranch: it.Base,
		// tea does not expose draft status; Gitea marks drafts with a WIP title prefix and reports them unmergeable.
		Draft:     state == "open" && !mergeable && giteaWIPTitle.MatchString(it.Title),
		Mergeable: giteaListMergeable(it.Mergeable),
		UpdatedAt: parseForgeTime(it.Updated),
		Forge:     g.id,
	}
	if owner != "" && name != "" {
		pr.ProjectPath = owner + "/" + name
	}
	if s := giteaCIStatusCheck(it.CI); s != nil {
		pr.Checks = []protocol.CICheck{*s}
	}
	return pr
}

// giteaCIStatusCheck summarizes tea's aggregate "ci" column as one check so list rows still show CI state.
func giteaCIStatusCheck(ci string) *protocol.CICheck {
	if ci == "" {
		return nil
	}
	c := giteaCommitStatusCheck(giteaCommitStatus{Status: ci, Context: "CI"})
	return &c
}

func (g giteaForge) apiToPR(p giteaPRAPI) *protocol.PullRequestInfo {
	state := mapGiteaState(p.State)
	if p.Merged {
		state = "merged"
	}
	mergeable := p.Mergeable != nil && *p.Mergeable
	draft := false
	if p.Draft != nil {
		draft = *p.Draft
	} else {
		draft = state == "open" && !mergeable && giteaWIPTitle.MatchString(p.Title)
	}
	pr := &protocol.PullRequestInfo{
		Number:     p.Number,
		Title:      p.Title,
		Body:       p.Body,
		State:      state,
		URL:        p.HTMLURL,
		HeadBranch: p.Head.Ref,
		HeadSHA:    p.Head.SHA,
		BaseBranch: p.Base.Ref,
		Draft:      draft,
		Mergeable:  p.Mergeable,
		UpdatedAt:  parseForgeTime(p.UpdatedAt),
		Forge:      g.id,
	}
	if p.User != nil {
		pr.Author = p.User.Login
	}
	if owner, name := giteaRepoFromURL(p.HTMLURL); owner != "" && name != "" {
		pr.ProjectPath = owner + "/" + name
	}
	return pr
}

// giteaCommitStatusCheck maps a commit status. Gitea's "warning" is terminal and non-passing (it blocks merges), so it is a failure carrying the warning trait.
func giteaCommitStatusCheck(s giteaCommitStatus) protocol.CICheck {
	name := s.Context
	if name == "" {
		name = "status-" + strconv.Itoa(s.ID)
	}
	c := protocol.CICheck{Name: name, URL: s.TargetURL}
	switch strings.ToLower(s.Status) {
	case "success":
		c.Status, c.Conclusion = "completed", "success"
	case "failure", "error":
		c.Status, c.Conclusion = "completed", "failure"
	case "warning":
		c.Status, c.Conclusion = "completed", "failure"
		c.Traits = []string{protocol.ForgeCheckTraitWarning}
	case "running":
		c.Status = "in_progress"
	default:
		c.Status = "queued"
	}
	return c
}

func giteaActionTaskCheck(t giteaActionTask) protocol.CICheck {
	name := t.Name
	if name == "" {
		name = t.DisplayTitle
	}
	if name == "" {
		name = t.WorkflowID
	}
	if name == "" {
		name = "actions-" + strconv.Itoa(t.ID)
	}
	c := protocol.CICheck{Name: name, URL: t.URL}
	raw := strings.ToLower(t.Status)
	switch raw {
	case "success":
		c.Status, c.Conclusion = "completed", "success"
	case "failure", "failed", "error":
		c.Status, c.Conclusion = "completed", "failure"
	case "cancelled", "canceled":
		c.Status, c.Conclusion = "completed", "cancelled"
	case "skipped":
		c.Status, c.Conclusion = "completed", "skipped"
	case "running", "in_progress":
		c.Status = "in_progress"
	default:
		c.Status = "queued"
	}
	if raw == "blocked" && t.NeedApproval {
		c.Traits = []string{protocol.ForgeCheckTraitActionRequired}
	}
	return c
}

var giteaActionRunURL = regexp.MustCompile(`/actions/runs/(\d+)(?:/jobs/\d+)?/?$`)
var giteaActionJobURL = regexp.MustCompile(`/actions/runs/\d+/jobs/\d+/?$`)

func giteaRunIDFromURL(raw string) int {
	u, err := url.Parse(raw)
	if err != nil {
		return 0
	}
	m := giteaActionRunURL.FindStringSubmatch(u.Path)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// combineGiteaChecks drops the commit statuses that only shadow an Actions job already listed as a task and keeps every task once, so a check is not reported twice.
func combineGiteaChecks(statuses []giteaCommitStatus, tasks []giteaActionTask) []protocol.CICheck {
	runIDs := map[int]bool{}
	for _, t := range tasks {
		if id := giteaRunIDFromURL(t.URL); id != 0 {
			runIDs[id] = true
		}
	}
	var checks []protocol.CICheck
	for _, s := range statuses {
		if u, err := url.Parse(s.TargetURL); err == nil && giteaActionJobURL.MatchString(u.Path) && runIDs[giteaRunIDFromURL(s.TargetURL)] {
			continue
		}
		checks = append(checks, giteaCommitStatusCheck(s))
	}
	seen := map[int]bool{}
	for _, t := range tasks {
		if seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		checks = append(checks, giteaActionTaskCheck(t))
	}
	return checks
}

// repoAPIPath returns repos/{owner}/{repo} for cwd's origin, or tea's own placeholders when origin cannot be parsed.
func giteaRepoAPIPath(ctx context.Context, cwd string) (string, string) {
	remote, ok := forgeRemote((&Service{}).RemoteURL(ctx, cwd))
	if !ok {
		return "repos/{owner}/{repo}", ""
	}
	owner, name := remote.Owner(), remote.Repo()
	return "repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name), owner
}

func (g giteaForge) loadChecks(ctx context.Context, cwd, repoPath, sha string) []protocol.CICheck {
	if sha == "" {
		return nil
	}
	var combined giteaCombinedStatus
	_ = forgeCLIJSON(ctx, cwd, "tea", &combined, "api", repoPath+"/commits/"+url.PathEscape(sha)+"/status")
	var tasks []giteaActionTask
	fetched := 0
	for page := 1; page <= 5; page++ {
		var resp struct {
			WorkflowRuns []giteaActionTask `json:"workflow_runs"`
			TotalCount   int               `json:"total_count"`
		}
		if err := forgeCLIJSON(ctx, cwd, "tea", &resp, "api", fmt.Sprintf("%s/actions/tasks?limit=50&page=%d", repoPath, page)); err != nil || len(resp.WorkflowRuns) == 0 {
			break
		}
		fetched += len(resp.WorkflowRuns)
		for _, t := range resp.WorkflowRuns {
			// The legacy tasks endpoint cannot filter by commit, so filter locally.
			if t.HeadSHA == sha {
				tasks = append(tasks, t)
			}
		}
		if resp.TotalCount > 0 && fetched >= resp.TotalCount {
			break
		}
	}
	return combineGiteaChecks(combined.Statuses, tasks)
}

func (g giteaForge) listPRItems(ctx context.Context, cwd, state string, limit, page int) ([]giteaPRListItem, error) {
	args := []string{"pr", "list", "--fields", giteaPRListFields, "--state", state, "-o", "json", "--limit", strconv.Itoa(limit)}
	if page > 0 {
		args = append(args, "--page", strconv.Itoa(page))
	}
	var items []giteaPRListItem
	if err := forgeCLIJSON(ctx, cwd, "tea", &items, args...); err != nil {
		return nil, err
	}
	return items, nil
}

// CurrentPR matches the checkout branch (and, for cross-fork heads, the origin owner) against open PRs first, then recently updated PRs of any state, like Paseo's findCurrentPullRequestForHeadRef.
func (g giteaForge) CurrentPR(ctx context.Context, cwd string) (*protocol.PullRequestInfo, error) {
	branch, head, err := currentBranchAndHead(ctx, cwd)
	if err != nil {
		return nil, err
	}
	if branch == "" || branch == "HEAD" {
		return nil, nil
	}
	repoPath, owner := giteaRepoAPIPath(ctx, cwd)
	matchesHead := func(h string) bool {
		if stripGiteaHeadOwner(h) != branch {
			return false
		}
		if i := strings.IndexByte(h, ':'); i >= 0 {
			return owner != "" && h[:i] == owner
		}
		return true
	}
	for page := 1; page <= giteaOpenLookupPages; page++ {
		items, err := g.listPRItems(ctx, cwd, "open", giteaLookupPageSize, page)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if matchesHead(it.Head) {
				n, _ := strconv.Atoi(it.Index)
				return g.GetPR(ctx, cwd, n)
			}
		}
		if len(items) < giteaLookupPageSize {
			break
		}
	}
	var recent []giteaPRAPI
	if err := forgeCLIJSON(ctx, cwd, "tea", &recent, "api", fmt.Sprintf("%s/pulls?state=all&sort=recentupdate&page=1&limit=%d", repoPath, giteaLookupPageSize)); err != nil {
		return nil, err
	}
	var candidates []giteaPRAPI
	for _, p := range recent {
		h := p.Head.Ref
		if p.Head.Repo != nil && p.Head.Repo.Owner != nil && p.Base.Repo != nil && p.Base.Repo.Owner != nil && p.Head.Repo.Owner.Login != p.Base.Repo.Owner.Login {
			h = p.Head.Repo.Owner.Login + ":" + p.Head.Ref
		}
		if matchesHead(h) || (head != "" && p.Head.SHA == head) {
			candidates = append(candidates, p)
		}
	}
	match := pickChangeRequest(len(candidates), func(i int) bool { return mapGiteaState(candidates[i].State) == "open" && !candidates[i].Merged }, func(i int) bool { return head != "" && candidates[i].Head.SHA == head })
	if match < 0 {
		return nil, nil
	}
	pr := g.apiToPR(candidates[match])
	pr.Checks = g.loadChecks(ctx, cwd, repoPath, candidates[match].Head.SHA)
	return pr, nil
}

func (g giteaForge) ListPRs(ctx context.Context, cwd, state string, limit int) ([]protocol.PullRequestInfo, error) {
	teaState := state
	if teaState == "merged" {
		teaState = "closed"
	}
	items, err := g.listPRItems(ctx, cwd, teaState, limit, 0)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.PullRequestInfo, 0, len(items))
	for _, it := range items {
		pr := g.listItemToPR(it)
		if state == "merged" && pr.State != "merged" {
			continue
		}
		out = append(out, pr)
	}
	return out, nil
}

func (g giteaForge) GetPR(ctx context.Context, cwd string, number int) (*protocol.PullRequestInfo, error) {
	if number <= 0 {
		return nil, errors.New("pull request number is required")
	}
	repoPath, _ := giteaRepoAPIPath(ctx, cwd)
	var p giteaPRAPI
	if err := forgeCLIJSON(ctx, cwd, "tea", &p, "api", repoPath+"/pulls/"+strconv.Itoa(number)); err != nil {
		return nil, err
	}
	if p.Number == 0 {
		// tea api exits 0 on HTTP errors, so an error body parses as an empty object.
		return nil, fmt.Errorf("pull request #%d not found", number)
	}
	pr := g.apiToPR(p)
	pr.Checks = g.loadChecks(ctx, cwd, repoPath, p.Head.SHA)
	return pr, nil
}

var giteaPRURL = regexp.MustCompile(`https?://\S+/pulls/(\d+)`)

// CreatePR opens a pull request; Gitea has no draft flag in tea, so a draft gets Gitea's "WIP: " title prefix.
func (g giteaForge) CreatePR(ctx context.Context, cwd string, in CreatePRInput) (*protocol.PullRequestInfo, error) {
	title := in.Title
	if in.Draft && !giteaWIPTitle.MatchString(title) {
		title = "WIP: " + title
	}
	args := []string{"pr", "create", "--title", title, "--description", in.Body, "--head", in.Head}
	if in.Base != "" {
		args = append(args, "--base", in.Base)
	}
	stdout, err := forgeCLI(ctx, cwd, "tea", args...)
	if err != nil {
		return nil, err
	}
	m := giteaPRURL.FindStringSubmatch(stdout)
	if m == nil {
		return nil, errors.New("tea reported a created pull request but returned no URL")
	}
	n, _ := strconv.Atoi(m[1])
	if pr, err := g.GetPR(ctx, cwd, n); err == nil {
		return pr, nil
	}
	return &protocol.PullRequestInfo{Number: n, Title: title, Body: in.Body, State: "open", URL: m[0], HeadBranch: in.Head, BaseBranch: in.Base, Draft: in.Draft, Forge: g.id}, nil
}

// MergePR refuses unless Gitea reports the PR as mergeable, mirroring Paseo's assertGiteaDirectMergeReady. tea pr merge cannot pin the head, so a headSHA merges through the REST endpoint with head_commit_id, which Gitea refuses when the head moved.
func (g giteaForge) MergePR(ctx context.Context, cwd string, number int, method, headSHA string) error {
	repoPath, _ := giteaRepoAPIPath(ctx, cwd)
	var p giteaPRAPI
	if err := forgeCLIJSON(ctx, cwd, "tea", &p, "api", repoPath+"/pulls/"+strconv.Itoa(number)); err != nil {
		return err
	}
	if p.Merged {
		return errors.New("this pull request is already merged")
	}
	if p.Mergeable == nil || !*p.Mergeable {
		return errors.New("Gitea does not report this pull request as ready for direct merge")
	}
	if headSHA != "" {
		return giteaAPIWrite(ctx, cwd, "POST", repoPath+"/pulls/"+strconv.Itoa(number)+"/merge", map[string]any{"Do": method, "head_commit_id": headSHA})
	}
	_, err := forgeCLI(ctx, cwd, "tea", "pr", "merge", strconv.Itoa(number), "--style", method)
	return err
}

// SetAutoMerge is not offered by tea; Paseo's Gitea adapter reports it as unsupported too.
func (g giteaForge) SetAutoMerge(context.Context, string, int, string, bool) error {
	return fmt.Errorf("%s does not support auto-merge through tea", protocol.LookupForgeDefinition(g.id).DisplayName)
}

func (g giteaForge) ListIssues(ctx context.Context, cwd, state string, limit int) ([]protocol.ForgeIssue, error) {
	if state == "" {
		state = "open"
	}
	var items []giteaIssueListItem
	if err := forgeCLIJSON(ctx, cwd, "tea", &items, "issue", "list", "--fields", giteaIssueListFields, "--state", state, "-o", "json", "--limit", strconv.Itoa(limit)); err != nil {
		return nil, err
	}
	out := make([]protocol.ForgeIssue, 0, len(items))
	for _, it := range items {
		n, _ := strconv.Atoi(it.Index)
		out = append(out, protocol.ForgeIssue{
			Provider:   g.id,
			Number:     n,
			Identifier: "#" + it.Index,
			Title:      it.Title,
			Body:       it.Body,
			State:      mapGiteaState(it.State),
			URL:        it.URL,
			Author:     it.Author,
			Labels:     splitGiteaLabels(it.Labels),
			UpdatedAt:  parseForgeTime(it.Updated),
		})
	}
	return out, nil
}

func (g giteaForge) GetIssue(ctx context.Context, cwd string, number int) (*protocol.ForgeIssue, error) {
	if number <= 0 {
		return nil, errors.New("issue number is required")
	}
	repoPath, _ := giteaRepoAPIPath(ctx, cwd)
	var is giteaIssueAPI
	if err := forgeCLIJSON(ctx, cwd, "tea", &is, "api", repoPath+"/issues/"+strconv.Itoa(number)); err != nil {
		return nil, err
	}
	if is.Number == 0 {
		return nil, fmt.Errorf("issue #%d not found", number)
	}
	out := &protocol.ForgeIssue{Provider: g.id, Number: is.Number, Identifier: "#" + strconv.Itoa(is.Number), Title: is.Title, Body: is.Body, State: mapGiteaState(is.State), URL: is.HTMLURL, UpdatedAt: parseForgeTime(is.UpdatedAt)}
	if is.User != nil {
		out.Author = is.User.Login
	}
	for _, l := range is.Labels {
		out.Labels = append(out.Labels, l.Name)
	}
	return out, nil
}

// teaLogin is one `tea login list -o json` row.
type teaLogin struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	SSHHost string `json:"ssh_host"`
}

// teaLoginForHost returns the tea login name configured for host, or "".
func teaLoginForHost(stdout, host string) string {
	var logins []teaLogin
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &logins); err != nil {
		return ""
	}
	host = protocol.NormalizeForgeHost(host)
	for _, l := range logins {
		candidates := []string{l.SSHHost, l.Name}
		if u, err := url.Parse(l.URL); err == nil {
			candidates = append(candidates, u.Hostname())
		}
		for _, c := range candidates {
			if c != "" && protocol.NormalizeForgeHost(c) == host {
				return l.Name
			}
		}
	}
	return ""
}

var httpStatusLine = regexp.MustCompile(`(?m)^HTTP/\d(?:\.\d)?\s+(\d{3})`)

// resolveGiteaFamily returns "gitea" or "forgejo" when tea holds a login for host, else "". Forgejo is recognized by its /api/forgejo/v1/version namespace, asked through the authenticated tea login only; an inconclusive answer keeps the Gitea default.
func resolveGiteaFamily(ctx context.Context, host string) string {
	stdout, err := forgeCLI(ctx, "", "tea", "login", "list", "-o", "json")
	if err != nil {
		return ""
	}
	login := teaLoginForHost(stdout, host)
	if login == "" {
		return ""
	}
	out, err := forgeCLI(ctx, "", "tea", "api", "--login", login, "-i", "/api/forgejo/v1/version")
	if err != nil {
		return "gitea"
	}
	if m := httpStatusLine.FindStringSubmatch(out); m != nil {
		if code, _ := strconv.Atoi(m[1]); code >= 200 && code < 300 {
			return "forgejo"
		}
	}
	return "gitea"
}
