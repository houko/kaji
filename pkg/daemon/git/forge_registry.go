//go:build !js

package git

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// Forge is a per-forge adapter for change requests (pull/merge requests), CI checks, and issues. It mirrors Paseo's ForgeService (packages/server/src/services/forge-service.ts); GitHub goes through gh, GitLab through glab, and the Gitea family (Gitea, Forgejo, Codeberg) through tea.
type Forge interface {
	ID() string
	// CurrentPR returns the change request for the checkout's current branch, or nil when there is none.
	CurrentPR(ctx context.Context, cwd string) (*protocol.PullRequestInfo, error)
	ListPRs(ctx context.Context, cwd, state string, limit int) ([]protocol.PullRequestInfo, error)
	// GetPR returns one change request with its CI checks.
	GetPR(ctx context.Context, cwd string, number int) (*protocol.PullRequestInfo, error)
	CreatePR(ctx context.Context, cwd string, in CreatePRInput) (*protocol.PullRequestInfo, error)
	// UpdatePR edits a change request's title, body, base branch or open/closed state.
	UpdatePR(ctx context.Context, cwd string, number int, in protocol.ChangeRequestUpdateRequest) error
	// MergePR merges with method; a non-empty headSHA makes the merge fail when the change request's head is no longer that commit.
	MergePR(ctx context.Context, cwd string, number int, method, headSHA string) error
	SetAutoMerge(ctx context.Context, cwd string, number int, method string, enabled bool) error
	ListIssues(ctx context.Context, cwd, state string, limit int) ([]protocol.ForgeIssue, error)
	GetIssue(ctx context.Context, cwd string, number int) (*protocol.ForgeIssue, error)
	// Comment posts a conversation comment on an issue or change request (kind is protocol.ForgeItemIssue or protocol.ForgeItemChangeRequest).
	Comment(ctx context.Context, cwd, kind string, number int, body string) error
	// SetIssueState closes ("closed") or reopens ("open") an issue.
	SetIssueState(ctx context.Context, cwd string, number int, state string) error
	// ReviewThreads lists a change request's inline review threads, or returns an error wrapping errors.ErrUnsupported.
	ReviewThreads(ctx context.Context, cwd string, number int) ([]protocol.PRThread, error)
	// CheckLog returns the last tailLines lines of a CI check's log and whether it was cut, or an error wrapping errors.ErrUnsupported when the forge cannot read that check's log.
	CheckLog(ctx context.Context, cwd string, check protocol.CICheck, tailLines int) (string, bool, error)
	// ReplyToThread answers a review thread (a GitHub review thread node id, a GitLab discussion id); forges without thread replies return an error wrapping errors.ErrUnsupported.
	ReplyToThread(ctx context.Context, cwd string, number int, threadID, body string) error
	// SetThreadResolved resolves or reopens a review thread, or returns an error wrapping errors.ErrUnsupported.
	SetThreadResolved(ctx context.Context, cwd string, number int, threadID string, resolved bool) error
	// SubmitReview submits a review with a summary and inline comments; an event the forge cannot express returns an error wrapping errors.ErrUnsupported.
	SubmitReview(ctx context.Context, cwd string, number int, in ReviewInput) error
	// WatchSnapshot reads a change request by its canonical URL, without a checkout, for agent PR watches and linked PR badges.
	WatchSnapshot(ctx context.Context, ref protocol.ChangeRequestRef) (protocol.ChangeRequestSnapshot, error)
}

// CreatePRInput carries the fields for opening a change request.
type CreatePRInput struct {
	Title string
	Body  string
	Base  string
	Head  string
	Draft bool
}

// ErrNoForge is returned when cwd has no origin remote on a recognized forge.
var ErrNoForge = errors.New("no supported forge (GitHub, GitLab, Gitea, Forgejo, Codeberg) found for this repository's origin remote")

// forgeCLI runs a forge CLI (gh, glab, tea) and returns stdout. Tests replace it to feed recorded CLI output.
var forgeCLI = runForgeCLI

// forgeCLIInput runs a forge CLI with stdin, for API requests whose JSON body is piped in (`gh api --input -`, `glab api --input -`, `tea api -d @-`). Tests replace it to record request bodies.
var forgeCLIInput = runForgeCLIInput

// forgeCLIEnv keeps forge CLIs non-interactive and their output machine-readable.
var forgeCLIEnv = []string{"GH_PROMPT_DISABLED=1", "GLAB_NO_PROMPT=1", "NO_COLOR=1", "GLAB_CHECK_UPDATE=false", "GH_NO_UPDATE_NOTIFIER=1", "TEA_NO_UPDATE_CHECK=1"}

func runForgeCLI(ctx context.Context, cwd, bin string, args ...string) (string, error) {
	return runForgeCLIInput(ctx, cwd, bin, nil, args...)
}

func runForgeCLIInput(ctx context.Context, cwd, bin string, stdin []byte, args ...string) (string, error) {
	path, err := exec.LookPath(bin)
	if err != nil {
		return "", fmt.Errorf("%s CLI not found on PATH", bin)
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), forgeCLIEnv...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), fmt.Errorf("%s %s: %s", bin, redactForgeArgs(args), msg)
	}
	return stdout.String(), nil
}

// redactForgeArgs hides user-authored values (titles, bodies) so CLI failures surfaced to clients never echo them.
func redactForgeArgs(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if i > 0 {
			switch args[i-1] {
			case "--title", "--body", "--description", "-t", "-d", "-b":
				a = "<redacted>"
			case "-f", "-F", "--raw-field", "--field":
				if k, _, ok := strings.Cut(a, "="); ok && k == "body" {
					a = k + "=<redacted>"
				}
			}
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}

func forgeCLIJSON(ctx context.Context, cwd, bin string, out any, args ...string) error {
	stdout, err := forgeCLI(ctx, cwd, bin, args...)
	if err != nil {
		return err
	}
	stdout = strings.TrimSpace(stdout)
	if stdout == "" {
		return fmt.Errorf("%s %s returned no output", bin, redactForgeArgs(args))
	}
	if err := json.Unmarshal([]byte(stdout), out); err != nil {
		return fmt.Errorf("%s %s returned invalid JSON: %w", bin, redactForgeArgs(args), err)
	}
	return nil
}

// ForgeRemote is a parsed git remote location.
type ForgeRemote struct {
	Host string
	Port string
	Path string // owner/name, without leading slash or .git suffix
	SSH  bool
}

var scpRemote = regexp.MustCompile(`^(?:[^@/\s]+@)?([^:/\s]+):(.+)$`)

// ParseForgeRemote parses https, ssh://, git://, and scp-like (git@host:owner/repo.git) remote URLs.
func ParseForgeRemote(raw string) (ForgeRemote, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ForgeRemote{}, false
	}
	var r ForgeRemote
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return ForgeRemote{}, false
		}
		r = ForgeRemote{Host: u.Hostname(), Port: u.Port(), Path: u.Path, SSH: u.Scheme == "ssh" || strings.HasPrefix(u.Scheme, "git+ssh")}
	} else {
		m := scpRemote.FindStringSubmatch(raw)
		if m == nil {
			return ForgeRemote{}, false
		}
		r = ForgeRemote{Host: m[1], Path: m[2], SSH: true}
	}
	r.Host = protocol.NormalizeForgeHost(r.Host)
	r.Path = strings.Trim(strings.TrimSuffix(strings.Trim(r.Path, "/"), ".git"), "/")
	if r.Host == "" || !strings.Contains(r.Path, "/") {
		return ForgeRemote{}, false
	}
	return r, true
}

// forgeResolution caches the forge decision for one host.
type forgeResolution struct {
	forge   string
	expires time.Time // zero means it does not expire
}

// forgeResolver maps remote hosts to forge ids: cloud hosts match directly, other hosts are probed through the CLIs that are already signed in to them, exactly like Paseo's forge-resolver.ts. It never sends anonymous HTTP requests to a remote-derived host.
type forgeResolver struct {
	mu       sync.Mutex
	byHost   map[string]forgeResolution
	sshAlias map[string]string
	now      func() time.Time
}

const forgeNegativeProbeTTL = time.Minute

var defaultForgeResolver = &forgeResolver{byHost: map[string]forgeResolution{}, sshAlias: map[string]string{}, now: time.Now}

func (r *forgeResolver) resolveHost(ctx context.Context, host string) string {
	if id := protocol.ForgeForCloudHost(host); id != "" {
		return id
	}
	r.mu.Lock()
	if res, ok := r.byHost[host]; ok && (res.expires.IsZero() || r.now().Before(res.expires)) {
		r.mu.Unlock()
		return res.forge
	}
	r.mu.Unlock()

	id := probeForgeHost(ctx, host)
	res := forgeResolution{forge: id}
	if id == "" {
		res.expires = r.now().Add(forgeNegativeProbeTTL)
	}
	r.mu.Lock()
	r.byHost[host] = res
	r.mu.Unlock()
	return id
}

// sshHostname resolves an ~/.ssh/config alias (e.g. github.com-work) to its real hostname via `ssh -G`.
func (r *forgeResolver) sshHostname(ctx context.Context, alias string) string {
	r.mu.Lock()
	if h, ok := r.sshAlias[alias]; ok {
		r.mu.Unlock()
		return h
	}
	r.mu.Unlock()
	resolved := alias
	if strings.HasPrefix(alias, "-") {
		return alias
	}
	if path, err := exec.LookPath("ssh"); err == nil {
		tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		out, err := exec.CommandContext(tctx, path, "-G", alias).Output()
		cancel()
		if err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if h, ok := strings.CutPrefix(line, "hostname "); ok && strings.TrimSpace(h) != "" {
					resolved = protocol.NormalizeForgeHost(h)
					break
				}
			}
		}
	}
	r.mu.Lock()
	r.sshAlias[alias] = resolved
	r.mu.Unlock()
	return resolved
}

// probeForgeHost asks each forge CLI whether it holds a login for host: gh/glab via `auth status --hostname`, tea via `login list`. Exactly one match wins; ambiguity resolves to no forge, like Paseo's ForgeRegistry.probeHost.
func probeForgeHost(ctx context.Context, host string) string {
	type probe struct {
		id string
		fn func(context.Context, string) string
	}
	probes := []probe{
		{"github", func(ctx context.Context, h string) string {
			if _, err := forgeCLI(ctx, "", "gh", "auth", "status", "--hostname", h); err == nil {
				return "github"
			}
			return ""
		}},
		{"gitlab", func(ctx context.Context, h string) string {
			if _, err := forgeCLI(ctx, "", "glab", "auth", "status", "--hostname", h); err == nil {
				return "gitlab"
			}
			return ""
		}},
		{"gitea", resolveGiteaFamily},
	}
	var wg sync.WaitGroup
	results := make([]string, len(probes))
	for i, p := range probes {
		wg.Add(1)
		go func(i int, p probe) {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			results[i] = p.fn(pctx, host)
		}(i, p)
	}
	wg.Wait()
	var matches []string
	for _, id := range results {
		if id != "" {
			matches = append(matches, id)
		}
	}
	if len(matches) != 1 {
		return ""
	}
	return matches[0]
}

// forgeFactories is the forge registry: adding a forge means adding an adapter file and one entry here.
var forgeFactories = map[string]func(*Service) Forge{
	"github":   func(s *Service) Forge { return githubForge{svc: s} },
	"gitlab":   func(*Service) Forge { return gitlabForge{} },
	"gitea":    func(*Service) Forge { return giteaForge{id: "gitea"} },
	"forgejo":  func(*Service) Forge { return giteaForge{id: "forgejo"} },
	"codeberg": func(*Service) Forge { return giteaForge{id: "codeberg"} },
}

// ForgeInfo resolves the forge hosting cwd's origin remote, or nil when origin is missing or on an unrecognized host.
func (s *Service) ForgeInfo(ctx context.Context, cwd string) *protocol.ForgeInfo {
	remote, ok := ParseForgeRemote(s.RemoteURL(ctx, cwd))
	if !ok {
		return nil
	}
	host := remote.Host
	if remote.SSH && protocol.ForgeForCloudHost(host) == "" {
		host = defaultForgeResolver.sshHostname(ctx, host)
	}
	id := defaultForgeResolver.resolveHost(ctx, host)
	if id == "" {
		return nil
	}
	webHost := protocol.ForgeWebHost(id, host)
	info := &protocol.ForgeInfo{ID: id, Host: webHost, RepoPath: remote.Path, WebURL: "https://" + webHost + "/" + remote.Path}
	if _, err := exec.LookPath(protocol.LookupForgeDefinition(id).CLI); err == nil {
		info.CLIInstalled = true
	}
	return info
}

// forgeFor resolves the adapter for cwd.
func (s *Service) forgeFor(ctx context.Context, cwd string) (Forge, *protocol.ForgeInfo, error) {
	info := s.ForgeInfo(ctx, cwd)
	if info == nil {
		return nil, nil, ErrNoForge
	}
	factory, ok := forgeFactories[info.ID]
	if !ok {
		return nil, nil, ErrNoForge
	}
	return factory(s), info, nil
}

// changeRequestForgeFor resolves the adapter for change request and issue operations. An origin that is set but not on a recognized forge falls back to gh, which is how these operations worked before forges were resolved per remote; without an origin there is no forge.
func (s *Service) changeRequestForgeFor(ctx context.Context, cwd string) (Forge, error) {
	f, _, err := s.forgeFor(ctx, cwd)
	if errors.Is(err, ErrNoForge) && s.RemoteURL(ctx, cwd) != "" {
		return forgeFactories["github"](s), nil
	}
	return f, err
}

func stampPR(pr *protocol.PullRequestInfo, forge string) *protocol.PullRequestInfo {
	if pr != nil && pr.Forge == "" {
		pr.Forge = forge
	}
	return pr
}

func stampPRs(prs []protocol.PullRequestInfo, forge string) []protocol.PullRequestInfo {
	for i := range prs {
		stampPR(&prs[i], forge)
	}
	return prs
}

func stampIssues(issues []protocol.ForgeIssue, forge string) []protocol.ForgeIssue {
	for i := range issues {
		issues[i].Provider = forge
	}
	return issues
}

// currentPR is the forge-neutral PR lookup used by Status with the forge Status already resolved; lookup failures (CLI missing, signed out) degrade to "no PR".
func (s *Service) currentPR(ctx context.Context, cwd string, info *protocol.ForgeInfo) *protocol.PullRequestInfo {
	if info == nil {
		return nil
	}
	factory, ok := forgeFactories[info.ID]
	if !ok {
		return nil
	}
	f := factory(s)
	tctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	pr, err := f.CurrentPR(tctx, cwd)
	if err != nil {
		return nil
	}
	return stampPR(pr, f.ID())
}

// ListPRs lists change requests of cwd's forge repository.
func (s *Service) ListPRs(ctx context.Context, cwd, state string, limit int) ([]protocol.PullRequestInfo, error) {
	f, err := s.changeRequestForgeFor(ctx, cwd)
	if err != nil {
		return nil, err
	}
	if state == "" {
		state = "open"
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	prs, err := f.ListPRs(ctx, cwd, state, limit)
	return stampPRs(prs, f.ID()), err
}

// ChangeRequestChecks returns a change request with its CI checks; number 0 means the current branch's change request.
func (s *Service) ChangeRequestChecks(ctx context.Context, cwd string, number int) (*protocol.PullRequestInfo, error) {
	f, err := s.changeRequestForgeFor(ctx, cwd)
	if err != nil {
		return nil, err
	}
	if number <= 0 {
		pr, err := f.CurrentPR(ctx, cwd)
		if err != nil {
			return nil, err
		}
		if pr == nil {
			return nil, fmt.Errorf("no %s for the current branch", protocol.LookupForgeDefinition(f.ID()).ChangeRequestNoun)
		}
		number = pr.Number
	}
	pr, err := f.GetPR(ctx, cwd, number)
	return stampPR(pr, f.ID()), err
}

// CreateChangeRequest opens a pull/merge request for the current branch. A blank body falls back to the repository's pull request template.
func (s *Service) CreateChangeRequest(ctx context.Context, cwd, title, body, base string, draft bool) (*protocol.PullRequestInfo, error) {
	f, err := s.changeRequestForgeFor(ctx, cwd)
	if err != nil {
		return nil, err
	}
	head, err := runGit(ctx, cwd, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(body) == "" {
		if root, err := s.RepoRoot(ctx, cwd); err == nil {
			body = findPRTemplate(root, f.ID())
		}
	}
	pr, err := f.CreatePR(ctx, cwd, CreatePRInput{Title: title, Body: body, Base: base, Head: strings.TrimSpace(head), Draft: draft})
	return stampPR(pr, f.ID()), err
}

// MergeChangeRequest merges a change request with method ("merge", "squash", "rebase"; empty means squash). A non-empty expectedHeadSHA refuses the merge when the head moved from that commit: it is checked before merging and passed to the forge, which re-checks it atomically where it can.
func (s *Service) MergeChangeRequest(ctx context.Context, cwd string, number int, method, expectedHeadSHA string) error {
	method, err := normalizeMergeMethod(method)
	if err != nil {
		return err
	}
	if strings.TrimSpace(expectedHeadSHA) == "" {
		f, err := s.changeRequestForgeFor(ctx, cwd)
		if err != nil {
			return err
		}
		return f.MergePR(ctx, cwd, number, method, "")
	}
	f, number, err := s.changeRequestTarget(ctx, cwd, number)
	if err != nil {
		return err
	}
	head, err := s.requireHead(ctx, f, cwd, number, expectedHeadSHA)
	if err != nil {
		return err
	}
	return f.MergePR(ctx, cwd, number, method, head)
}

// SetChangeRequestAutoMerge enables or disables the forge's auto-merge for a change request.
func (s *Service) SetChangeRequestAutoMerge(ctx context.Context, cwd string, number int, method string, enabled bool) error {
	f, err := s.changeRequestForgeFor(ctx, cwd)
	if err != nil {
		return err
	}
	if number <= 0 {
		return errors.New("change request number is required")
	}
	method, err = normalizeMergeMethod(method)
	if err != nil {
		return err
	}
	return f.SetAutoMerge(ctx, cwd, number, method, enabled)
}

// ListForgeIssues lists issues of cwd's forge repository.
func (s *Service) ListForgeIssues(ctx context.Context, cwd, state string, limit int) ([]protocol.ForgeIssue, error) {
	f, err := s.changeRequestForgeFor(ctx, cwd)
	if err != nil {
		return nil, err
	}
	if state == "" {
		state = "open"
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	issues, err := f.ListIssues(ctx, cwd, state, limit)
	return stampIssues(issues, f.ID()), err
}

// SearchForgeItems lists open issues and change requests whose number or title matches query, ranked like Paseo's searchIssuesAndPrs: exact number matches first, then most recently updated. A kind that fails (e.g. issues disabled) does not hide the other kind's results unless both fail.
func (s *Service) SearchForgeItems(ctx context.Context, req protocol.ForgeSearchRequest) ([]protocol.ForgeItem, error) {
	f, info, err := s.forgeFor(ctx, req.Cwd)
	if err != nil {
		return nil, err
	}
	limit := req.Limit
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	wantIssues, wantPRs := len(req.Kinds) == 0, len(req.Kinds) == 0
	for _, k := range req.Kinds {
		switch k {
		case protocol.ForgeItemIssue:
			wantIssues = true
		case protocol.ForgeItemChangeRequest:
			wantPRs = true
		}
	}
	type ranked struct {
		item    protocol.ForgeItem
		updated time.Time
	}
	var (
		items   []ranked
		errs    []error
		mu      sync.Mutex
		wg      sync.WaitGroup
		fetched = 50
	)
	if wantIssues {
		wg.Add(1)
		go func() {
			defer wg.Done()
			issues, err := f.ListIssues(ctx, req.Cwd, "open", fetched)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			for _, is := range issues {
				items = append(items, ranked{item: issueItem(f.ID(), info, is), updated: is.UpdatedAt})
			}
		}()
	}
	if wantPRs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			prs, err := f.ListPRs(ctx, req.Cwd, "open", fetched)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			for _, pr := range prs {
				items = append(items, ranked{item: prItem(f.ID(), info, pr), updated: pr.UpdatedAt})
			}
		}()
	}
	wg.Wait()
	if len(items) == 0 && len(errs) > 0 {
		return nil, errs[0]
	}
	q := strings.ToLower(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(req.Query), "#!")))
	filtered := items[:0]
	for _, it := range items {
		if q == "" || strings.Contains(strings.ToLower(it.item.Title), q) || fmt.Sprint(it.item.Number) == q {
			filtered = append(filtered, it)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		ei, ej := fmt.Sprint(filtered[i].item.Number) == q, fmt.Sprint(filtered[j].item.Number) == q
		if ei != ej {
			return ei
		}
		return filtered[i].updated.After(filtered[j].updated)
	})
	out := make([]protocol.ForgeItem, 0, min(limit, len(filtered)))
	for i := 0; i < len(filtered) && i < limit; i++ {
		out = append(out, filtered[i].item)
	}
	return out, nil
}

// GetForgeItem fetches one issue or change request by number, e.g. for composer auto-attachment of a pasted URL.
func (s *Service) GetForgeItem(ctx context.Context, req protocol.ForgeItemRequest) (*protocol.ForgeItem, error) {
	f, info, err := s.forgeFor(ctx, req.Cwd)
	if err != nil {
		return nil, err
	}
	if req.Number <= 0 {
		return nil, errors.New("item number is required")
	}
	switch req.Kind {
	case protocol.ForgeItemChangeRequest:
		pr, err := f.GetPR(ctx, req.Cwd, req.Number)
		if err != nil {
			return nil, err
		}
		it := prItem(f.ID(), info, *pr)
		return &it, nil
	case protocol.ForgeItemIssue, "":
		is, err := f.GetIssue(ctx, req.Cwd, req.Number)
		if err != nil {
			return nil, err
		}
		it := issueItem(f.ID(), info, *is)
		return &it, nil
	}
	return nil, fmt.Errorf("unsupported forge item kind %q", req.Kind)
}

func issueItem(forge string, info *protocol.ForgeInfo, is protocol.ForgeIssue) protocol.ForgeItem {
	it := protocol.ForgeItem{Kind: protocol.ForgeItemIssue, Forge: forge, Number: is.Number, Title: is.Title, Body: is.Body, URL: is.URL, State: is.State, Labels: is.Labels}
	if info != nil {
		it.ProjectPath = info.RepoPath
		if it.URL == "" {
			it.URL = info.IssueURL(is.Number)
		}
	}
	return it
}

func prItem(forge string, info *protocol.ForgeInfo, pr protocol.PullRequestInfo) protocol.ForgeItem {
	it := protocol.ForgeItem{Kind: protocol.ForgeItemChangeRequest, Forge: forge, Number: pr.Number, Title: pr.Title, Body: pr.Body, URL: pr.URL, State: pr.State, ProjectPath: pr.ProjectPath, BaseBranch: pr.BaseBranch, HeadBranch: pr.HeadBranch}
	if info != nil {
		if it.ProjectPath == "" {
			it.ProjectPath = info.RepoPath
		}
		if it.URL == "" {
			it.URL = info.ChangeRequestURL(pr.Number)
		}
	}
	return it
}

// assertSafePositional rejects CLI positionals that could be parsed as flags (git already forbids refs starting with "-").
func assertSafePositional(v string) error {
	if strings.HasPrefix(v, "-") {
		return fmt.Errorf("refusing to pass an argument that begins with '-': %s", v)
	}
	return nil
}

func currentBranchAndHead(ctx context.Context, cwd string) (string, string, error) {
	branch, err := runGit(ctx, cwd, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", "", err
	}
	head, _ := runGit(ctx, cwd, "rev-parse", "HEAD")
	return strings.TrimSpace(branch), strings.TrimSpace(head), nil
}

func parseForgeTime(v string) time.Time {
	if v == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05 -0700 MST", "2006-01-02T15:04:05Z0700"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t
		}
	}
	return time.Time{}
}

// prTemplateMaxBytes caps a pull request template read; a larger file is skipped rather than cut mid-template.
const prTemplateMaxBytes = 64 * 1024

// prTemplateCandidates are the conventional pull request template paths in Orca's lookup order (src/main/source-control/pull-request-template.ts).
var prTemplateCandidates = []string{
	".github/pull_request_template.md",
	".github/PULL_REQUEST_TEMPLATE.md",
	".gitea/pull_request_template.md",
	".gitea/PULL_REQUEST_TEMPLATE.md",
	"pull_request_template.md",
	"PULL_REQUEST_TEMPLATE.md",
	"docs/pull_request_template.md",
	"docs/PULL_REQUEST_TEMPLATE.md",
}

// mrTemplateCandidates are GitLab's merge request templates, which take precedence on GitLab.
var mrTemplateCandidates = []string{
	".gitlab/merge_request_templates/Default.md",
	".gitlab/merge_request_templates/default.md",
	".gitlab/merge_request_template.md",
	".gitlab/MERGE_REQUEST_TEMPLATE.md",
}

// forgejoTemplateCandidates are Forgejo's own template paths, which take precedence on Forgejo and Codeberg.
var forgejoTemplateCandidates = []string{
	".forgejo/pull_request_template.md",
	".forgejo/PULL_REQUEST_TEMPLATE.md",
}

func prTemplateCandidatesFor(forge string) []string {
	switch forge {
	case "gitlab":
		return append(append([]string(nil), mrTemplateCandidates...), prTemplateCandidates...)
	case "forgejo", "codeberg":
		return append(append([]string(nil), forgejoTemplateCandidates...), prTemplateCandidates...)
	}
	return prTemplateCandidates
}

// findPRTemplate returns the first non-blank pull request template of the repository at repoRoot for forge ("" for the generic list), or "". A candidate with a symlink anywhere on its path is skipped, as Orca does: a committed link could point at a file outside the checkout or at an ignored secret inside it, and forges do not follow them either. Files over prTemplateMaxBytes are skipped.
func findPRTemplate(repoRoot, forge string) string {
	if repoRoot == "" {
		return ""
	}
	root, err := filepath.EvalSymlinks(repoRoot)
	if err != nil {
		return ""
	}
	for _, rel := range prTemplateCandidatesFor(forge) {
		file, ok := regularFileWithoutSymlinks(root, rel)
		if !ok {
			continue
		}
		f, err := os.Open(file)
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(f, prTemplateMaxBytes+1))
		f.Close()
		if err != nil || len(b) > prTemplateMaxBytes || strings.TrimSpace(string(b)) == "" {
			continue
		}
		return string(b)
	}
	return ""
}

// regularFileWithoutSymlinks resolves rel (slash-separated, relative) under root and reports whether every component exists, none is a symlink, and the last is a regular file.
func regularFileWithoutSymlinks(root, rel string) (string, bool) {
	if rel == "" || path.IsAbs(rel) || strings.HasPrefix(path.Clean(rel), "..") {
		return "", false
	}
	cur := root
	segs := strings.Split(path.Clean(rel), "/")
	for i, seg := range segs {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return "", false
		}
		if i == len(segs)-1 && !info.Mode().IsRegular() {
			return "", false
		}
	}
	return cur, true
}

// PullRequestTemplate returns the pull request template of cwd's repository for its forge, or "" when it has none.
func (s *Service) PullRequestTemplate(ctx context.Context, cwd string) string {
	root, err := s.RepoRoot(ctx, cwd)
	if err != nil {
		return ""
	}
	forge := ""
	if info := s.ForgeInfo(ctx, cwd); info != nil {
		forge = info.ID
	}
	return findPRTemplate(root, forge)
}
