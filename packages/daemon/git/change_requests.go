//go:build !js

package git

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PullRequestCheckoutTarget is what the forge reports about a pull request head, enough to fetch it and to tell a fork's change request from a same-repository one.
type PullRequestCheckoutTarget struct {
	Number            int
	BaseRefName       string
	HeadRefName       string
	IsCrossRepository bool
	HeadOwner         string
	HeadRepoURL       string
	HeadRepoSSHURL    string
	// RemoteNames are the local remotes pointing at the repository the PR merges into, tried in order when fetching refs/pull/<n>/head.
	RemoteNames []string
}

// HeadRepository returns "owner/repo" of the PR head for display in the untrusted-automation gate.
func (t PullRequestCheckoutTarget) HeadRepository() string {
	raw := t.HeadRepoURL
	if raw == "" {
		raw = t.HeadRepoSSHURL
	}
	if raw == "" {
		if t.HeadOwner != "" {
			return t.HeadOwner
		}
		return "unknown repository"
	}
	parts := strings.FieldsFunc(strings.TrimSuffix(raw, ".git"), func(r rune) bool { return r == '/' || r == ':' })
	if len(parts) == 0 {
		return "unknown repository"
	}
	repo := parts[len(parts)-1]
	owner := strings.TrimSpace(t.HeadOwner)
	if owner == "" && len(parts) >= 2 {
		owner = parts[len(parts)-2]
	}
	if owner == "" {
		return repo
	}
	return owner + "/" + repo
}

func runGHTimeout(ctx context.Context, cwd string, timeout time.Duration, args ...string) ([]byte, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, errors.New("gh CLI not found on PATH")
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "gh", args...)
	cmd.Dir = cwd
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.Bytes(), fmt.Errorf("gh %s: %s", strings.Join(args[:min(2, len(args))], " "), msg)
	}
	return stdout.Bytes(), nil
}

// GitHubRepo returns the owner and name of the GitHub repository at cwd.
func (s *Service) GitHubRepo(ctx context.Context, cwd string) (string, string, error) {
	out, err := runGHTimeout(ctx, cwd, 10*time.Second, "repo", "view", "--json", "owner,name")
	if err != nil {
		return "", "", err
	}
	var raw struct {
		Owner struct {
			Login string `json:"login"`
		} `json:"owner"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return "", "", err
	}
	if raw.Owner.Login == "" || raw.Name == "" {
		return "", "", errors.New("unable to resolve GitHub repository")
	}
	return raw.Owner.Login, raw.Name, nil
}

const prCheckoutTargetQuery = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      number baseRefName headRefName isCrossRepository
      headRepositoryOwner { login }
      headRepository { sshUrl url }
    }
  }
}`

// PRCheckoutTarget resolves a GitHub pull request's head and base, as Paseo's getPullRequestCheckoutTarget does.
func (s *Service) PRCheckoutTarget(ctx context.Context, repoRoot string, number int) (PullRequestCheckoutTarget, error) {
	owner, name, err := s.GitHubRepo(ctx, repoRoot)
	if err != nil {
		return PullRequestCheckoutTarget{}, err
	}
	out, err := runGHTimeout(ctx, repoRoot, 15*time.Second, "api", "graphql",
		"-f", "query="+prCheckoutTargetQuery,
		"-F", "owner="+owner, "-F", "name="+name, "-F", "number="+strconv.Itoa(number))
	if err != nil {
		return PullRequestCheckoutTarget{}, err
	}
	var raw struct {
		Data struct {
			Repository struct {
				PullRequest *struct {
					Number              int    `json:"number"`
					BaseRefName         string `json:"baseRefName"`
					HeadRefName         string `json:"headRefName"`
					IsCrossRepository   bool   `json:"isCrossRepository"`
					HeadRepositoryOwner *struct {
						Login string `json:"login"`
					} `json:"headRepositoryOwner"`
					HeadRepository *struct {
						SSHURL string `json:"sshUrl"`
						URL    string `json:"url"`
					} `json:"headRepository"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return PullRequestCheckoutTarget{}, err
	}
	pr := raw.Data.Repository.PullRequest
	if pr == nil {
		return PullRequestCheckoutTarget{}, fmt.Errorf("pull request #%d not found", number)
	}
	t := PullRequestCheckoutTarget{
		Number:            pr.Number,
		BaseRefName:       pr.BaseRefName,
		HeadRefName:       pr.HeadRefName,
		IsCrossRepository: pr.IsCrossRepository,
		RemoteNames:       s.remotesForRepository(ctx, repoRoot, owner+"/"+name),
	}
	if pr.HeadRepositoryOwner != nil {
		t.HeadOwner = pr.HeadRepositoryOwner.Login
	}
	if pr.HeadRepository != nil {
		t.HeadRepoURL = pr.HeadRepository.URL
		t.HeadRepoSSHURL = pr.HeadRepository.SSHURL
	}
	return t, nil
}

// remotesForRepository lists the remotes whose URL points at owner/name, falling back to origin and upstream when none match.
func (s *Service) remotesForRepository(ctx context.Context, repoRoot, slug string) []string {
	out, err := runGit(ctx, repoRoot, "remote", "-v")
	var names []string
	seen := make(map[string]bool)
	want := strings.ToLower(slug)
	if err == nil {
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 || seen[fields[0]] {
				continue
			}
			u := strings.ToLower(strings.TrimSuffix(strings.TrimRight(fields[1], "/"), ".git"))
			if strings.HasSuffix(u, "/"+want) || strings.HasSuffix(u, ":"+want) {
				seen[fields[0]] = true
				names = append(names, fields[0])
			}
		}
	}
	if len(names) > 0 {
		return names
	}
	return []string{"origin", "upstream"}
}

// ForkLocalBranchName names the local branch of a checked-out PR: the head branch for a same-repository PR, owner/head for a fork's, as Paseo's buildForkLocalBranchName does.
func ForkLocalBranchName(t PullRequestCheckoutTarget, headRef string) string {
	if !t.IsCrossRepository {
		return headRef
	}
	owner := strings.Trim(nonSlugBranchRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(t.HeadOwner)), "-"), "-")
	if owner == "" {
		return fmt.Sprintf("pr-%d/%s", t.Number, headRef)
	}
	return owner + "/" + headRef
}

var nonSlugBranchRe = regexp.MustCompile(`[^a-z0-9._-]+`)

func validateBranchName(ctx context.Context, cwd, branch string) error {
	if _, err := runGit(ctx, cwd, "check-ref-format", "--branch", branch); err != nil {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	return nil
}

// resolveUniqueLocalBranchName returns candidate, or a variant with a numbered segment when it collides with an existing branch or with a branch's parent path (git refs form a namespace).
func resolveUniqueLocalBranchName(ctx context.Context, cwd, candidate string) (string, error) {
	out, err := runGit(ctx, cwd, "for-each-ref", "--format=%(refname:strip=2)", "refs/heads/")
	if err != nil {
		return "", err
	}
	existing := make(map[string]bool)
	for _, b := range strings.Split(strings.TrimSpace(out), "\n") {
		if b != "" {
			existing[b] = true
		}
	}
	original := strings.Split(candidate, "/")
	segments := append([]string(nil), original...)
	for suffix := 1; ; suffix++ {
		name := strings.Join(segments, "/")
		parentConflict := -1
		for i := range segments {
			if existing[strings.Join(segments[:i+1], "/")] {
				parentConflict = i
				break
			}
		}
		childConflict := false
		for b := range existing {
			if strings.HasPrefix(b, name+"/") {
				childConflict = true
				break
			}
		}
		if parentConflict == -1 && !childConflict {
			return name, nil
		}
		at := len(segments) - 1
		if parentConflict != -1 {
			at = parentConflict
		}
		segments[at] = fmt.Sprintf("%s-%d", original[at], suffix)
	}
}

// fetchFirstAvailableRef fetches remoteRef from the first of remotes that serves it into destination and returns that remote's name. A destination of Kaji's own is overwritten, a branch never is.
func fetchFirstAvailableRef(ctx context.Context, cwd string, remotes []string, remoteRef, destination string) (string, error) {
	spec := remoteRef + ":" + destination
	if !strings.HasPrefix(destination, "refs/heads/") {
		spec = "+" + spec
	}
	var lastErr error
	for _, remote := range remotes {
		fctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		_, err := runGit(fctx, cwd, "fetch", remote, spec)
		cancel()
		if err == nil {
			return remote, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no remotes to fetch from")
	}
	return "", fmt.Errorf("unable to fetch %s into %s: %w", remoteRef, destination, lastErr)
}

func localBranchExists(ctx context.Context, cwd, branch string) bool {
	_, err := runGit(ctx, cwd, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

// ensureLocalBranch makes branch exist locally: fetched from origin, or tracking the one remote that has it, as `git checkout <branch>` does.
func ensureLocalBranch(ctx context.Context, cwd, branch string) error {
	if localBranchExists(ctx, cwd, branch) {
		return nil
	}
	fctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	_, err := runGit(fctx, cwd, "fetch", "origin", "refs/heads/"+branch+":refs/heads/"+branch)
	cancel()
	if err == nil {
		return nil
	}
	out, err := runGit(ctx, cwd, "remote")
	if err != nil {
		return err
	}
	var candidates []string
	for _, remote := range strings.Fields(out) {
		if _, err := runGit(ctx, cwd, "show-ref", "--verify", "--quiet", "refs/remotes/"+remote+"/"+branch); err == nil {
			candidates = append(candidates, remote+"/"+branch)
		}
	}
	if len(candidates) != 1 {
		return fmt.Errorf("branch %q does not exist locally or on exactly one remote", branch)
	}
	_, err = runGit(ctx, cwd, "branch", "--track", branch, candidates[0])
	return err
}

func isBranchCheckedOut(ctx context.Context, s *Service, cwd, branch string) bool {
	entries, err := s.ListWorktrees(ctx, cwd)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Branch == branch {
			return true
		}
	}
	return false
}

func defaultWorktreeDir(repoRoot, branch string) string {
	return filepath.Join(filepath.Dir(repoRoot), filepath.Base(repoRoot)+"-wt-"+sanitizeSlug(branch))
}

// CreateWorktreeFromRequest creates a worktree in one of Paseo's modes: branch off a ref or a PR head, check out an existing (possibly remote-only) branch, or check out a PR, fork PRs included.
func (s *Service) CreateWorktreeFromRequest(ctx context.Context, req protocol.WorktreeCreateRequest) (protocol.WorktreeCreateResult, error) {
	if strings.TrimSpace(req.RepoRoot) == "" {
		return protocol.WorktreeCreateResult{}, errors.New("repoRoot is required")
	}
	var prNumber int
	if req.CheckoutSource != nil {
		if req.CheckoutSource.Forge != "" && req.CheckoutSource.Forge != "github" {
			return protocol.WorktreeCreateResult{}, fmt.Errorf("checkout from change request is not supported for %s yet", req.CheckoutSource.Forge)
		}
		if req.CheckoutSource.Number <= 0 {
			return protocol.WorktreeCreateResult{}, errors.New("checkoutSource.number must be positive")
		}
		prNumber = req.CheckoutSource.Number
	}
	action := req.Action
	if action == "" {
		if prNumber > 0 {
			action = protocol.WorktreeActionCheckout
		} else {
			action = protocol.WorktreeActionBranchOff
		}
	}
	switch action {
	case protocol.WorktreeActionCheckout:
		if prNumber > 0 {
			return s.checkoutPullRequestWorktree(ctx, req, prNumber)
		}
		branch := strings.TrimSpace(req.RefName)
		if branch == "" {
			branch = strings.TrimSpace(req.Branch)
		}
		if branch == "" {
			return protocol.WorktreeCreateResult{}, errors.New(`action "checkout" requires refName or checkoutSource`)
		}
		return s.checkoutBranchWorktree(ctx, req, branch)
	case protocol.WorktreeActionBranchOff:
		if prNumber > 0 {
			return s.branchOffPullRequestWorktree(ctx, req, prNumber)
		}
		base := strings.TrimSpace(req.RefName)
		if base == "" {
			base = req.BaseBranch
		}
		path, err := s.CreateWorktree(ctx, req.RepoRoot, req.Branch, base, req.TargetDir)
		if err != nil {
			return protocol.WorktreeCreateResult{}, err
		}
		branch := req.Branch
		if b := s.CurrentBranch(ctx, path); b != "" {
			branch = b
		}
		return protocol.WorktreeCreateResult{Path: path, Branch: branch, BaseBranch: base}, nil
	default:
		return protocol.WorktreeCreateResult{}, fmt.Errorf("unknown worktree action %q", action)
	}
}

func (s *Service) checkoutBranchWorktree(ctx context.Context, req protocol.WorktreeCreateRequest, branch string) (protocol.WorktreeCreateResult, error) {
	if err := validateBranchName(ctx, req.RepoRoot, branch); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	newBranch := branchMissing(ctx, req.RepoRoot, branch)
	if err := ensureLocalBranch(ctx, req.RepoRoot, branch); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	var args []string
	local := branch
	if isBranchCheckedOut(ctx, s, req.RepoRoot, branch) {
		// A branch can be checked out in one worktree only: start a uniquely named branch at the same commit instead.
		unique, err := resolveUniqueLocalBranchName(ctx, req.RepoRoot, branch)
		if err != nil {
			return protocol.WorktreeCreateResult{}, err
		}
		local, newBranch = unique, true
	}
	dir := req.TargetDir
	if dir == "" {
		dir = defaultWorktreeDir(req.RepoRoot, local)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	if local != branch {
		args = append(args, "-b", local, "--no-track", dir, "refs/heads/"+branch)
	} else {
		args = append(args, dir, branch)
	}
	if err := s.addWorktree(ctx, req.RepoRoot, dir, local, newBranch, args...); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	return protocol.WorktreeCreateResult{Path: dir, Branch: local, BaseBranch: req.BaseBranch}, nil
}

func untrustedSourceFor(t PullRequestCheckoutTarget) *protocol.UntrustedWorkspaceSource {
	if !t.IsCrossRepository {
		return nil
	}
	return &protocol.UntrustedWorkspaceSource{Kind: "change_request", Forge: "github", Number: t.Number, HeadRepository: t.HeadRepository()}
}

// untrustedMarkerFile lives in a worktree's private git dir (.git/worktrees/<name>), so it follows the checkout rather than any workspace record and disappears with the worktree, like Paseo's worktree metadata untrustedSource.
const untrustedMarkerFile = "kaji-untrusted-source.json"

func untrustedMarkerPath(ctx context.Context, checkout string) (string, error) {
	out, err := runGit(ctx, checkout, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	return filepath.Join(strings.TrimSpace(out), untrustedMarkerFile), nil
}

// SetCheckoutUntrustedSource records (src non-nil) or clears (src nil) the untrusted origin of a checkout.
func (s *Service) SetCheckoutUntrustedSource(ctx context.Context, checkout string, src *protocol.UntrustedWorkspaceSource) error {
	path, err := untrustedMarkerPath(ctx, checkout)
	if err != nil {
		return err
	}
	if src == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// CheckoutUntrustedSource returns the untrusted origin recorded for the checkout containing dir, or nil.
func (s *Service) CheckoutUntrustedSource(ctx context.Context, dir string) *protocol.UntrustedWorkspaceSource {
	path, err := untrustedMarkerPath(ctx, dir)
	if err != nil {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var src protocol.UntrustedWorkspaceSource
	if err := json.Unmarshal(b, &src); err != nil {
		// A marker that cannot be read still marks the checkout untrusted.
		return &protocol.UntrustedWorkspaceSource{Kind: "change_request", Forge: "github", HeadRepository: "unknown repository"}
	}
	return &src
}

// markUntrusted records the untrusted origin of a freshly created worktree, failing closed: a fork checkout whose origin cannot be recorded is removed again.
func (s *Service) markUntrusted(ctx context.Context, repoRoot, dir string, src *protocol.UntrustedWorkspaceSource) error {
	if src == nil {
		return nil
	}
	// The worktree is there now, so a client that goes away must not leave it without its origin.
	ctx = context.WithoutCancel(ctx)
	if err := s.SetCheckoutUntrustedSource(ctx, dir, src); err != nil {
		_, _ = runGit(ctx, repoRoot, "worktree", "remove", "--force", dir)
		return fmt.Errorf("record untrusted checkout: %w", err)
	}
	return nil
}

// checkoutPullRequestWorktree checks out a change request. One whose source names no forge may also be a merge request, or a pull request that gh cannot look up.
func (s *Service) checkoutPullRequestWorktree(ctx context.Context, req protocol.WorktreeCreateRequest, number int) (protocol.WorktreeCreateResult, error) {
	anyForge := req.CheckoutSource.Forge == ""
	if anyForge {
		if info := s.ForgeInfo(ctx, req.RepoRoot); info != nil && info.ID != "github" {
			return s.checkoutUnresolvedChangeRequest(ctx, req, number)
		}
	}
	target, err := s.PRCheckoutTarget(ctx, req.RepoRoot, number)
	if err != nil && anyForge {
		res, fetchErr := s.checkoutUnresolvedChangeRequest(ctx, req, number)
		if fetchErr != nil {
			return res, fmt.Errorf("%w (looking it up: %w)", fetchErr, err)
		}
		return res, nil
	}
	if err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	return s.checkoutPullRequestTarget(ctx, req, target)
}

// checkoutUnresolvedChangeRequest checks out the head of a change request nothing is known about beyond its number. It may come from a fork, so the checkout is untrusted.
func (s *Service) checkoutUnresolvedChangeRequest(ctx context.Context, req protocol.WorktreeCreateRequest, number int) (protocol.WorktreeCreateResult, error) {
	local, forge, err := s.FetchPullRequestHead(ctx, req.RepoRoot, number, req.Branch)
	if err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	dir := req.TargetDir
	if dir == "" {
		dir = defaultWorktreeDir(req.RepoRoot, local)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	if err := s.addWorktree(ctx, req.RepoRoot, dir, local, true, dir, local); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	untrusted := &protocol.UntrustedWorkspaceSource{Kind: "change_request", Forge: forge, Number: number, HeadRepository: PullRequestCheckoutTarget{}.HeadRepository()}
	if err := s.markUntrusted(ctx, req.RepoRoot, dir, untrusted); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	return protocol.WorktreeCreateResult{Path: dir, Branch: local, BaseBranch: req.BaseBranch, UntrustedSource: untrusted}, nil
}

// checkoutPullRequestTarget fetches refs/pull/<n>/head into a local branch, adds a worktree on it, and wires push and upstream so commits land on the PR's head branch (in the fork, for a fork's PR).
func (s *Service) checkoutPullRequestTarget(ctx context.Context, req protocol.WorktreeCreateRequest, target PullRequestCheckoutTarget) (protocol.WorktreeCreateResult, error) {
	headRef := strings.TrimSpace(req.RefName)
	if headRef == "" {
		headRef = target.HeadRefName
	}
	if headRef == "" {
		return protocol.WorktreeCreateResult{}, fmt.Errorf("pull request #%d has no head branch", target.Number)
	}
	candidate := strings.TrimSpace(req.Branch)
	if candidate == "" {
		candidate = ForkLocalBranchName(target, headRef)
	}
	if err := validateBranchName(ctx, req.RepoRoot, candidate); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	local, err := resolveUniqueLocalBranchName(ctx, req.RepoRoot, candidate)
	if err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	if _, err := fetchFirstAvailableRef(ctx, req.RepoRoot, target.RemoteNames, fmt.Sprintf("refs/pull/%d/head", target.Number), "refs/heads/"+local); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	dir := req.TargetDir
	if dir == "" {
		dir = defaultWorktreeDir(req.RepoRoot, local)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	if err := s.addWorktree(ctx, req.RepoRoot, dir, local, true, dir, local); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	untrusted := untrustedSourceFor(target)
	if err := s.markUntrusted(ctx, req.RepoRoot, dir, untrusted); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	s.configurePullRequestRemotes(ctx, dir, local, headRef, target)
	base := target.BaseRefName
	if base == "" {
		base = s.DefaultBranch(ctx, req.RepoRoot)
	}
	return protocol.WorktreeCreateResult{Path: dir, Branch: local, BaseBranch: base, UntrustedSource: untrusted}, nil
}

// configurePullRequestRemotes mirrors Paseo's resolveChangeRequestRemotePlan: a fork's PR pushes to a kaji-pr-<n> remote for the fork and tracks it; a same-repository PR tracks origin/<head>, with a push remote when the local branch name differs from the head. Remote wiring is best effort: the worktree is usable without it.
func (s *Service) configurePullRequestRemotes(ctx context.Context, dir, local, headRef string, target PullRequestCheckoutTarget) {
	remoteName := fmt.Sprintf("kaji-pr-%d", target.Number)
	pushURL := ""
	track := false
	if target.IsCrossRepository {
		pushURL = target.HeadRepoSSHURL
		if pushURL == "" {
			pushURL = target.HeadRepoURL
		}
		track = true
	} else {
		fctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		_, err := runGit(fctx, dir, "fetch", "origin", "+refs/heads/"+headRef+":refs/remotes/origin/"+headRef)
		cancel()
		if err == nil {
			_, _ = runGit(ctx, dir, "branch", "--set-upstream-to", "origin/"+headRef, local)
		}
		if local != headRef {
			pushURL = strings.TrimSpace(firstLine(runGitOut(ctx, dir, "remote", "get-url", "--push", "origin")))
		}
	}
	if pushURL == "" {
		return
	}
	_, _ = runGit(ctx, dir, "config", "remote."+remoteName+".url", pushURL)
	_, _ = runGit(ctx, dir, "config", "remote."+remoteName+".push", "HEAD:refs/heads/"+headRef)
	_, _ = runGit(ctx, dir, "config", "branch."+local+".pushRemote", remoteName)
	if !track {
		return
	}
	_, _ = runGit(ctx, dir, "config", "remote."+remoteName+".fetch", "+refs/heads/"+headRef+":refs/remotes/"+remoteName+"/"+headRef)
	fctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	_, err := runGit(fctx, dir, "fetch", remoteName, "+refs/heads/"+headRef+":refs/remotes/"+remoteName+"/"+headRef)
	cancel()
	if err == nil {
		_, _ = runGit(ctx, dir, "branch", "--set-upstream-to", remoteName+"/"+headRef, local)
	}
}

func runGitOut(ctx context.Context, cwd string, args ...string) string {
	out, _ := runGit(ctx, cwd, args...)
	return out
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// branchOffPullRequestWorktree starts a new branch from a PR head without checking the PR out, so a follow-up PR can stack on it. The head lands in refs/kaji/change-requests/<n>, outside refs/remotes, which branch pickers list.
func (s *Service) branchOffPullRequestWorktree(ctx context.Context, req protocol.WorktreeCreateRequest, number int) (protocol.WorktreeCreateResult, error) {
	target, err := s.PRCheckoutTarget(ctx, req.RepoRoot, number)
	if err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	startPoint := fmt.Sprintf("refs/kaji/change-requests/%d", number)
	remote, err := fetchFirstAvailableRef(ctx, req.RepoRoot, target.RemoteNames, fmt.Sprintf("refs/pull/%d/head", number), startPoint)
	if err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	// A same-repository PR's own branch is the base, so the new PR stacks on it; a fork's branch is not in this repository, so its target branch is.
	baseName := target.BaseRefName
	if !target.IsCrossRepository && target.HeadRefName != "" {
		baseName = target.HeadRefName
	}
	base := baseName
	fctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	if _, err := runGit(fctx, req.RepoRoot, "fetch", remote, "+refs/heads/"+baseName+":refs/remotes/"+remote+"/"+baseName); err == nil {
		base = remote + "/" + baseName
	}
	cancel()
	branch := strings.TrimSpace(req.Branch)
	if branch == "" {
		branch = AutoBranchName(fmt.Sprintf("pr-%d", number))
	}
	if err := validateBranchName(ctx, req.RepoRoot, branch); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	dir := req.TargetDir
	if dir == "" {
		dir = defaultWorktreeDir(req.RepoRoot, branch)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	if err := s.addWorktree(ctx, req.RepoRoot, dir, branch, branchMissing(ctx, req.RepoRoot, branch), "-b", branch, dir, startPoint); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	untrusted := untrustedSourceFor(target)
	if err := s.markUntrusted(ctx, req.RepoRoot, dir, untrusted); err != nil {
		return protocol.WorktreeCreateResult{}, err
	}
	return protocol.WorktreeCreateResult{Path: dir, Branch: branch, BaseBranch: base, UntrustedSource: untrusted}, nil
}

// ArchiveWorktree removes a worktree's directory and keeps its branch. A worktree with uncommitted or untracked changes, with commits only its detached HEAD holds, or with gitignored files the main checkout has no copy of, is refused unless force is set, so archiving never loses work by default. The last refusal is a *protocol.AtRiskLocalFilesError.
func (s *Service) ArchiveWorktree(ctx context.Context, repoRoot, name string, force bool) (protocol.WorktreeArchiveResult, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return protocol.WorktreeArchiveResult{}, errors.New("worktree name is required")
	}
	entries, err := s.ListWorktrees(ctx, repoRoot)
	if err != nil {
		return protocol.WorktreeArchiveResult{}, err
	}
	var match *protocol.WorktreeEntry
	for i := range entries {
		e := entries[i]
		if samePath(e.Path, name) || filepath.Base(e.Path) == name || e.Branch == name {
			match = &entries[i]
			break
		}
	}
	if match == nil {
		return protocol.WorktreeArchiveResult{}, fmt.Errorf("worktree not found: %s", name)
	}
	if match.Main {
		return protocol.WorktreeArchiveResult{}, errors.New("the main working tree cannot be archived")
	}
	if !force {
		var mainCheckout string
		for _, e := range entries {
			if e.Main {
				mainCheckout = e.Path
			}
		}
		dirty, err := s.dirtyIgnoringSharedLinks(ctx, match.Path, mainCheckout)
		if err != nil {
			return protocol.WorktreeArchiveResult{}, err
		}
		if dirty {
			return protocol.WorktreeArchiveResult{}, fmt.Errorf("worktree %s has uncommitted changes; commit them or archive with force", filepath.Base(match.Path))
		}
		if files := s.AtRiskLocalFiles(ctx, match.Path, mainCheckout); files.Risky() {
			return protocol.WorktreeArchiveResult{Path: match.Path, Branch: match.Branch}, &protocol.AtRiskLocalFilesError{Path: match.Path, Files: files}
		}
	}
	if err := s.RemoveWorktree(ctx, repoRoot, match.Path, force); err != nil {
		return protocol.WorktreeArchiveResult{}, err
	}
	return protocol.WorktreeArchiveResult{Path: match.Path, Branch: match.Branch, RemovedDirectory: true}, nil
}

// WorktreeDirty reports whether a worktree has work that is not committed, not counting its shared directory links.
func (s *Service) WorktreeDirty(ctx context.Context, worktreeDir, mainCheckout string) (bool, error) {
	return s.dirtyIgnoringSharedLinks(ctx, worktreeDir, mainCheckout)
}

// dirtyIgnoringSharedLinks reports uncommitted or untracked changes in a worktree, not counting shared directory links, which removal unlinks without touching their targets.
func (s *Service) dirtyIgnoringSharedLinks(ctx context.Context, worktreeDir, mainCheckout string) (bool, error) {
	out, err := runGit(ctx, worktreeDir, "--no-optional-locks", "status", "--porcelain", "-z")
	if err != nil {
		return false, err
	}
	var links map[string]bool
	for _, entry := range strings.Split(out, "\x00") {
		if entry == "" {
			continue
		}
		rel, untracked := strings.CutPrefix(entry, "?? ")
		if !untracked {
			return true, nil
		}
		if links == nil {
			links = map[string]bool{}
			found, err := s.sharedLinks(ctx, worktreeDir, mainCheckout)
			if err != nil {
				return false, err
			}
			for _, l := range found {
				links[l.Rel] = true
			}
		}
		if !links[rel] {
			return true, nil
		}
	}
	return false, nil
}

func samePath(a, b string) bool {
	if !filepath.IsAbs(b) {
		return false
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA == nil && errB == nil {
		return ra == rb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

const prTimelineQuery = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      number reviewDecision
      comments(last: 100) { nodes { id url body createdAt author { login } } }
      reviews(first: 100) { nodes { id url body state submittedAt author { login } } }
      reviewThreads(first: 50) {
        nodes {
          id isResolved isOutdated path line startLine
          comments(first: 50) { nodes { id url body createdAt author { login } pullRequestReview { id } } }
        }
      }
    }
  }
}`

// PRActivity reads a pull request's reviews, conversation comments and inline review threads. number 0 means the PR of the branch checked out at cwd.
func (s *Service) PRActivity(ctx context.Context, cwd string, number int) (protocol.PRTimeline, error) {
	if number <= 0 {
		out, err := runGHTimeout(ctx, cwd, 10*time.Second, "pr", "view", "--json", "number")
		if err != nil {
			return protocol.PRTimeline{}, err
		}
		var raw struct {
			Number int `json:"number"`
		}
		if err := json.Unmarshal(out, &raw); err != nil || raw.Number == 0 {
			return protocol.PRTimeline{}, errors.New("no pull request for the current branch")
		}
		number = raw.Number
	}
	owner, name, err := s.GitHubRepo(ctx, cwd)
	if err != nil {
		return protocol.PRTimeline{}, err
	}
	out, err := runGHTimeout(ctx, cwd, 20*time.Second, "api", "graphql",
		"-f", "query="+prTimelineQuery,
		"-F", "owner="+owner, "-F", "name="+name, "-F", "number="+strconv.Itoa(number))
	if err != nil {
		return protocol.PRTimeline{}, err
	}
	return parsePRActivity(out, number)
}

type ghAuthor struct {
	Login string `json:"login"`
}

func (a *ghAuthor) name() string {
	if a == nil || a.Login == "" {
		return "ghost"
	}
	return a.Login
}

func parsePRActivity(out []byte, number int) (protocol.PRTimeline, error) {
	var raw struct {
		Data struct {
			Repository struct {
				PullRequest *struct {
					Number         int    `json:"number"`
					ReviewDecision string `json:"reviewDecision"`
					Comments       struct {
						Nodes []struct {
							ID        string    `json:"id"`
							URL       string    `json:"url"`
							Body      string    `json:"body"`
							CreatedAt time.Time `json:"createdAt"`
							Author    *ghAuthor `json:"author"`
						} `json:"nodes"`
					} `json:"comments"`
					Reviews struct {
						Nodes []struct {
							ID          string     `json:"id"`
							URL         string     `json:"url"`
							Body        string     `json:"body"`
							State       string     `json:"state"`
							SubmittedAt *time.Time `json:"submittedAt"`
							Author      *ghAuthor  `json:"author"`
						} `json:"nodes"`
					} `json:"reviews"`
					ReviewThreads struct {
						Nodes []struct {
							ID         string `json:"id"`
							IsResolved bool   `json:"isResolved"`
							IsOutdated bool   `json:"isOutdated"`
							Path       string `json:"path"`
							Line       *int   `json:"line"`
							StartLine  *int   `json:"startLine"`
							Comments   struct {
								Nodes []struct {
									ID                string    `json:"id"`
									URL               string    `json:"url"`
									Body              string    `json:"body"`
									CreatedAt         time.Time `json:"createdAt"`
									Author            *ghAuthor `json:"author"`
									PullRequestReview *struct {
										ID string `json:"id"`
									} `json:"pullRequestReview"`
								} `json:"nodes"`
							} `json:"comments"`
						} `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return protocol.PRTimeline{}, err
	}
	if len(raw.Errors) > 0 {
		return protocol.PRTimeline{}, errors.New(raw.Errors[0].Message)
	}
	pr := raw.Data.Repository.PullRequest
	if pr == nil {
		return protocol.PRTimeline{}, fmt.Errorf("pull request #%d not found", number)
	}
	tl := protocol.PRTimeline{Number: pr.Number, ReviewDecision: strings.ToLower(pr.ReviewDecision)}
	for _, c := range pr.Comments.Nodes {
		tl.Items = append(tl.Items, protocol.PRTimelineItem{ID: c.ID, Kind: "comment", Author: c.Author.name(), Body: c.Body, URL: c.URL, CreatedAt: c.CreatedAt})
	}
	for _, r := range pr.Reviews.Nodes {
		if r.SubmittedAt == nil {
			continue // pending reviews are private to their author
		}
		tl.Items = append(tl.Items, protocol.PRTimelineItem{ID: r.ID, Kind: "review", Author: r.Author.name(), Body: r.Body, URL: r.URL, CreatedAt: *r.SubmittedAt, ReviewState: strings.ToLower(r.State)})
	}
	for _, th := range pr.ReviewThreads.Nodes {
		line, start := 0, 0
		if th.Line != nil {
			line = *th.Line
		}
		if th.StartLine != nil {
			start = *th.StartLine
		}
		for _, c := range th.Comments.Nodes {
			item := protocol.PRTimelineItem{
				ID: c.ID, Kind: "review_comment", Author: c.Author.name(), Body: c.Body, URL: c.URL, CreatedAt: c.CreatedAt,
				ThreadID: th.ID, Path: th.Path, Line: line, StartLine: start, IsResolved: th.IsResolved, IsOutdated: th.IsOutdated,
			}
			if c.PullRequestReview != nil {
				item.ReviewID = c.PullRequestReview.ID
			}
			tl.Items = append(tl.Items, item)
		}
	}
	sortTimeline(tl.Items)
	return tl, nil
}

// sortTimeline orders items chronologically; a review sorts before the inline comments submitted with it, which share its timestamp.
func sortTimeline(items []protocol.PRTimelineItem) {
	rank := func(it protocol.PRTimelineItem) int {
		if it.Kind == "review" {
			return 0
		}
		return 1
	}
	for i := 1; i < len(items); i++ {
		for j := i; j > 0; j-- {
			a, b := items[j-1], items[j]
			if a.CreatedAt.After(b.CreatedAt) || (a.CreatedAt.Equal(b.CreatedAt) && rank(a) > rank(b)) {
				items[j-1], items[j] = b, a
				continue
			}
			break
		}
	}
}

var githubPRURLRe = regexp.MustCompile(`(?i)^https://([a-z0-9.-]+)/([a-z0-9_-]+)/([a-z0-9_.-]+)/pull/(\d+)/?(?:[?#]\S*)?$`)

// ResolveGitHubChangeRequest canonicalizes a GitHub pull request URL to https://host/owner/repo/pull/N in lower case.
func ResolveGitHubChangeRequest(input string) (string, error) {
	m := githubPRURLRe.FindStringSubmatch(strings.TrimSpace(input))
	if m == nil {
		return "", errors.New("enter a GitHub pull request URL")
	}
	n, err := strconv.Atoi(m[4])
	if err != nil || n < 1 || n > 2147483647 || m[3] == "." || m[3] == ".." {
		return "", errors.New("enter a GitHub pull request URL")
	}
	host := strings.TrimSuffix(strings.ToLower(m[1]), ".")
	return fmt.Sprintf("https://%s/%s/%s/pull/%d", host, strings.ToLower(m[2]), strings.ToLower(m[3]), n), nil
}

func changeRequestIdentity(canonical string) (host, owner, repo string, number int) {
	u, err := url.Parse(canonical)
	if err != nil {
		return "", "", "", 0
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 4 {
		return u.Hostname(), "", "", 0
	}
	number, _ = strconv.Atoi(parts[3])
	return u.Hostname(), parts[0], parts[1], number
}

// ChangeRequestHost returns the forge host of a canonical change request URL of any forge.
func ChangeRequestHost(canonical string) string {
	if ref, ok := protocol.ParseChangeRequestURL(canonical); ok {
		return ref.Host
	}
	host, _, _, _ := changeRequestIdentity(canonical)
	return host
}

// DescribeChangeRequest renders "owner/repo #N" ("group/project !N" for a GitLab merge request), prefixed by the host off the forge's cloud host.
func DescribeChangeRequest(canonical string) string {
	if ref, ok := protocol.ParseChangeRequestURL(canonical); ok {
		return ref.Label()
	}
	host, owner, repo, number := changeRequestIdentity(canonical)
	project := owner + "/" + repo
	if host != "github.com" {
		project = host + "/" + project
	}
	return fmt.Sprintf("%s #%d", project, number)
}

// RateLimitError reports that a forge host asked the client to stop until ResetAt.
type RateLimitError struct {
	Host    string
	ResetAt time.Time
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("change request polling for %s is rate-limited until %s", e.Host, e.ResetAt.UTC().Format(time.RFC3339))
}

// ParseCLIHTTPResponse splits `gh api --include` output into the final status code, headers and body, skipping interim responses such as 100 Continue; status is 0 when the output does not start with a response head.
func ParseCLIHTTPResponse(raw string) (int, http.Header, string) {
	trimmed := strings.TrimLeft(raw, " \t\r\n")
	br := bufio.NewReader(strings.NewReader(trimmed))
	for {
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			return 0, http.Header{}, strings.TrimSpace(trimmed)
		}
		if resp.StatusCode >= 100 && resp.StatusCode < 200 && resp.StatusCode != http.StatusSwitchingProtocols {
			continue
		}
		// gh prints the body it received, so a framing header that disagrees with it only shortens the read; what was read is the body.
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header, strings.TrimSpace(string(body))
	}
}

const (
	minRateLimitPause = time.Second
	maxRateLimitPause = 15 * time.Minute
)

func clampPause(target, now time.Time) time.Time {
	if target.Before(now.Add(minRateLimitPause)) {
		target = now.Add(minRateLimitPause)
	}
	if target.After(now.Add(maxRateLimitPause)) {
		target = now.Add(maxRateLimitPause)
	}
	return target
}

// RetryAfter reads Retry-After or an exhausted (X-)RateLimit-Remaining with its reset into the time polling may resume. force treats a missing signal as a 60 second pause (for a 403/429 without headers).
func RetryAfter(headers http.Header, now time.Time, force bool) (time.Time, bool) {
	if ra := headers.Get("Retry-After"); ra != "" {
		if secs, err := strconv.ParseFloat(ra, 64); err == nil && secs >= 0 {
			return clampPause(now.Add(time.Duration(secs*float64(time.Second))), now), true
		}
		if t, err := http.ParseTime(ra); err == nil {
			return clampPause(t, now), true
		}
	}
	remainingRaw := headers.Get("RateLimit-Remaining")
	if remainingRaw == "" {
		remainingRaw = headers.Get("X-RateLimit-Remaining")
	}
	resetRaw := headers.Get("RateLimit-Reset")
	if resetRaw == "" {
		resetRaw = headers.Get("X-RateLimit-Reset")
	}
	remaining, remErr := strconv.ParseFloat(remainingRaw, 64)
	reset, resetErr := strconv.ParseFloat(resetRaw, 64)
	if (force || (remErr == nil && remaining <= 1)) && resetErr == nil && reset > 0 {
		return clampPause(time.Unix(int64(reset), 0), now), true
	}
	if force {
		return clampPause(now.Add(time.Minute), now), true
	}
	return time.Time{}, false
}

const changeRequestSnapshotQuery = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      state headRefOid reviewDecision mergeable mergeStateStatus
      statusCheckRollup {
        state
        contexts(first: 100) {
          nodes {
            __typename
            ... on CheckRun { id name status conclusion detailsUrl }
            ... on StatusContext { id context state targetUrl }
          }
        }
      }
      comments(last: 100) { nodes { id url } }
      reviews(first: 100) { nodes { id url state submittedAt } }
      reviewThreads(first: 50) { nodes { id isResolved comments(first: 10) { nodes { id url publishedAt } } } }
    }
  }
}`

var failedCheckStates = map[string]bool{"FAILURE": true, "ERROR": true, "TIMED_OUT": true, "ACTION_REQUIRED": true, "STARTUP_FAILURE": true}

func changeRequestCheckState(status string) string {
	switch {
	case status == "SUCCESS":
		return "passed"
	case status == "EXPECTED" || status == "PENDING":
		return "pending"
	case failedCheckStates[status]:
		return "failed"
	default:
		return "neutral"
	}
}

// ReadGitHubChangeRequest reads one watched pull request's state, checks and activity through `gh api graphql --include`, turning 403/429 responses and exhausted quotas into a RateLimitError.
func (s *Service) ReadGitHubChangeRequest(ctx context.Context, canonical string) (protocol.ChangeRequestSnapshot, error) {
	host, owner, repo, number := changeRequestIdentity(canonical)
	if owner == "" || number == 0 {
		return protocol.ChangeRequestSnapshot{}, fmt.Errorf("invalid change request URL %q", canonical)
	}
	args := []string{"api", "graphql", "--include"}
	if host != "github.com" {
		args = append(args, "--hostname", host)
	}
	args = append(args, "-f", "query="+changeRequestSnapshotQuery, "-F", "owner="+owner, "-F", "name="+repo, "-F", "number="+strconv.Itoa(number))
	wd, _ := os.Getwd()
	out, runErr := runGHTimeout(ctx, wd, 30*time.Second, args...)
	status, headers, body := ParseCLIHTTPResponse(string(out))
	now := time.Now()
	if status == 403 || status == 429 {
		resetAt, _ := RetryAfter(headers, now, true)
		return protocol.ChangeRequestSnapshot{}, &RateLimitError{Host: host, ResetAt: resetAt}
	}
	if runErr != nil && status == 0 {
		return protocol.ChangeRequestSnapshot{}, runErr
	}
	if status >= 400 {
		return protocol.ChangeRequestSnapshot{}, fmt.Errorf("GitHub responded %d for %s", status, canonical)
	}
	snap, err := ParseGitHubChangeRequestSnapshot([]byte(body))
	if err != nil {
		return protocol.ChangeRequestSnapshot{}, err
	}
	if resetAt, ok := RetryAfter(headers, now, false); ok {
		// The read succeeded but used the last of the quota: pause the host before the next poll.
		return snap, &RateLimitError{Host: host, ResetAt: resetAt}
	}
	return snap, nil
}

// ParseGitHubChangeRequestSnapshot converts the snapshot GraphQL response into a ChangeRequestSnapshot.
func ParseGitHubChangeRequestSnapshot(body []byte) (protocol.ChangeRequestSnapshot, error) {
	var raw struct {
		Data struct {
			Repository struct {
				PullRequest *struct {
					State             string `json:"state"`
					HeadRefOid        string `json:"headRefOid"`
					ReviewDecision    string `json:"reviewDecision"`
					Mergeable         string `json:"mergeable"`
					MergeStateStatus  string `json:"mergeStateStatus"`
					StatusCheckRollup *struct {
						State    string `json:"state"`
						Contexts struct {
							Nodes []struct {
								Typename   string `json:"__typename"`
								ID         string `json:"id"`
								Name       string `json:"name"`
								Status     string `json:"status"`
								Conclusion string `json:"conclusion"`
								DetailsURL string `json:"detailsUrl"`
								Context    string `json:"context"`
								State      string `json:"state"`
								TargetURL  string `json:"targetUrl"`
							} `json:"nodes"`
						} `json:"contexts"`
					} `json:"statusCheckRollup"`
					Comments struct {
						Nodes []struct {
							ID  string `json:"id"`
							URL string `json:"url"`
						} `json:"nodes"`
					} `json:"comments"`
					Reviews struct {
						Nodes []struct {
							ID          string  `json:"id"`
							URL         string  `json:"url"`
							State       string  `json:"state"`
							SubmittedAt *string `json:"submittedAt"`
						} `json:"nodes"`
					} `json:"reviews"`
					ReviewThreads struct {
						Nodes []struct {
							IsResolved bool `json:"isResolved"`
							Comments   struct {
								Nodes []struct {
									ID          string  `json:"id"`
									URL         string  `json:"url"`
									PublishedAt *string `json:"publishedAt"`
								} `json:"nodes"`
							} `json:"comments"`
						} `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return protocol.ChangeRequestSnapshot{}, err
	}
	if len(raw.Errors) > 0 {
		return protocol.ChangeRequestSnapshot{}, errors.New(raw.Errors[0].Message)
	}
	pr := raw.Data.Repository.PullRequest
	if pr == nil {
		return protocol.ChangeRequestSnapshot{}, errors.New("pull request not found")
	}
	snap := protocol.ChangeRequestSnapshot{
		ChangeRequestStatus: protocol.ChangeRequestStatus{
			State:            strings.ToLower(pr.State),
			HeadSha:          pr.HeadRefOid,
			ChecksState:      "neutral",
			Checks:           []protocol.ChangeRequestCheck{},
			ReviewDecision:   pr.ReviewDecision,
			Mergeable:        githubMergeable(pr.Mergeable),
			MergeStateStatus: pr.MergeStateStatus,
		},
		Activity: []protocol.ChangeRequestActivity{},
	}
	if pr.StatusCheckRollup != nil {
		snap.ChecksState = changeRequestCheckState(pr.StatusCheckRollup.State)
		for _, c := range pr.StatusCheckRollup.Contexts.Nodes {
			if c.Typename == "CheckRun" {
				st := "PENDING"
				if c.Status == "COMPLETED" {
					st = c.Conclusion
				}
				snap.Checks = append(snap.Checks, protocol.ChangeRequestCheck{ID: c.ID, Name: c.Name, URL: httpURL(c.DetailsURL), State: changeRequestCheckState(st)})
				continue
			}
			snap.Checks = append(snap.Checks, protocol.ChangeRequestCheck{ID: c.ID, Name: c.Context, URL: httpURL(c.TargetURL), State: changeRequestCheckState(c.State)})
		}
	}
	for _, c := range pr.Comments.Nodes {
		snap.Activity = append(snap.Activity, protocol.ChangeRequestActivity{ID: c.ID, Kind: "comment", URL: c.URL})
	}
	for _, r := range pr.Reviews.Nodes {
		if r.SubmittedAt == nil {
			continue
		}
		kind := "review"
		if r.State == "APPROVED" {
			kind = "approval"
		}
		snap.Activity = append(snap.Activity, protocol.ChangeRequestActivity{ID: r.ID, Kind: kind, URL: r.URL})
	}
	for _, th := range pr.ReviewThreads.Nodes {
		if !th.IsResolved {
			snap.UnresolvedThreads++
		}
		for _, c := range th.Comments.Nodes {
			if c.PublishedAt == nil {
				continue
			}
			snap.Activity = append(snap.Activity, protocol.ChangeRequestActivity{ID: c.ID, Kind: "inline comment", URL: c.URL})
		}
	}
	return snap, nil
}

func httpURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

// PullRequestForCheckout looks up the pull request of the branch checked out at cwd, returning a RateLimitError when GitHub throttles the read and (nil, nil) when the branch has no pull request.
func (s *Service) PullRequestForCheckout(ctx context.Context, cwd string) (*protocol.PullRequestInfo, error) {
	out, err := runGHTimeout(ctx, cwd, 10*time.Second, "pr", "view", "--json", "number,title,body,state,url,isDraft,headRefName,baseRefName,author,statusCheckRollup")
	if err != nil {
		msg := strings.ToLower(err.Error())
		switch {
		case strings.Contains(msg, "rate limit") || strings.Contains(msg, "http 429") || strings.Contains(msg, "secondary rate"):
			host := "github.com"
			if remote := s.RemoteURL(ctx, cwd); remote != "" {
				host = RemoteHost(remote)
			}
			return nil, &RateLimitError{Host: host, ResetAt: time.Now().Add(time.Minute)}
		case strings.Contains(msg, "no pull requests found"):
			s.noteFoundPR(cwd, "", nil)
			return nil, nil
		}
		return nil, err
	}
	var raw struct {
		Number      int    `json:"number"`
		Title       string `json:"title"`
		Body        string `json:"body"`
		State       string `json:"state"`
		URL         string `json:"url"`
		IsDraft     bool   `json:"isDraft"`
		HeadRefName string `json:"headRefName"`
		BaseRefName string `json:"baseRefName"`
		Author      struct {
			Login string `json:"login"`
		} `json:"author"`
		StatusCheckRollup []struct {
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			DetailsURL string `json:"detailsUrl"`
		} `json:"statusCheckRollup"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	if raw.Number == 0 {
		return nil, nil
	}
	pr := &protocol.PullRequestInfo{
		Number:     raw.Number,
		Title:      raw.Title,
		Body:       raw.Body,
		State:      strings.ToLower(raw.State),
		URL:        raw.URL,
		Author:     raw.Author.Login,
		HeadBranch: raw.HeadRefName,
		BaseBranch: raw.BaseRefName,
		Draft:      raw.IsDraft,
		UpdatedAt:  time.Now().UTC(),
	}
	for _, c := range raw.StatusCheckRollup {
		pr.Checks = append(pr.Checks, protocol.CICheck{Name: c.Name, Status: strings.ToLower(c.Status), Conclusion: strings.ToLower(c.Conclusion), URL: c.DetailsURL})
	}
	// A status gives gh less time than this lookup has, so on a slow connection this is the only answer there is.
	s.noteFoundPR(cwd, s.CurrentBranch(ctx, cwd), pr)
	return pr, nil
}

// RemoteHost returns the lowercased host of a git remote URL (https://host/..., ssh://git@host/..., git@host:owner/repo or host:owner/repo), or "github.com" when the remote has no host.
func RemoteHost(remote string) string {
	if r, ok := gitremote.Parse(remote); ok && r.Host != "" {
		return r.Host
	}
	return "github.com"
}
