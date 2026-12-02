//go:build !js

package git

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// Service executes Git, worktree, and forge (gh, glab, tea) operations safely without shell interpolation.
type Service struct{}

func NewService() *Service { return &Service{} }

func runGit(ctx context.Context, cwd string, args ...string) (string, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = cwd
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}

// IsGitRepo reports whether cwd sits inside a git work tree.
func (s *Service) IsGitRepo(ctx context.Context, cwd string) bool {
	out, err := runGit(ctx, cwd, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(out) == "true"
}

// RepoRoot returns the top-level directory of the git repository containing cwd.
func (s *Service) RepoRoot(ctx context.Context, cwd string) (string, error) {
	out, err := runGit(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// RemoteURL returns the origin remote URL if configured.
func (s *Service) RemoteURL(ctx context.Context, cwd string) string {
	out, err := runGit(ctx, cwd, "remote", "get-url", "origin")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// DefaultBranch guesses the repository's default branch (origin/HEAD -> main -> master -> current).
func (s *Service) DefaultBranch(ctx context.Context, cwd string) string {
	if out, err := runGit(ctx, cwd, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		branch := strings.TrimPrefix(strings.TrimSpace(out), "origin/")
		if branch != "" {
			return branch
		}
	}
	for _, candidate := range []string{"main", "master"} {
		if _, err := runGit(ctx, cwd, "show-ref", "--verify", "--quiet", "refs/heads/"+candidate); err == nil {
			return candidate
		}
	}
	if out, err := runGit(ctx, cwd, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		return strings.TrimSpace(out)
	}
	return "main"
}

// Status inspects git status, ahead/behind, diff stats, and optional PR info for cwd.
func (s *Service) Status(ctx context.Context, cwd string, baseBranch string) protocol.CheckoutStatus {
	st := protocol.CheckoutStatus{
		Cwd:       cwd,
		UpdatedAt: time.Now().UTC(),
	}
	if !s.IsGitRepo(ctx, cwd) {
		return st
	}
	st.IsGitRepo = true
	if baseBranch == "" {
		baseBranch = s.DefaultBranch(ctx, cwd)
	}
	st.BaseBranch = baseBranch

	out, err := runGit(ctx, cwd, "--no-optional-locks", "status", "--porcelain=v2", "--branch")
	if err == nil {
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimRight(line, "\r")
			switch {
			case strings.HasPrefix(line, "# branch.head "):
				st.Branch = strings.TrimSpace(strings.TrimPrefix(line, "# branch.head "))
			case strings.HasPrefix(line, "# branch.upstream "):
				st.Upstream = strings.TrimSpace(strings.TrimPrefix(line, "# branch.upstream "))
			case strings.HasPrefix(line, "# branch.ab "):
				parts := strings.Fields(strings.TrimPrefix(line, "# branch.ab "))
				if len(parts) >= 2 {
					st.Ahead, _ = strconv.Atoi(strings.TrimPrefix(parts[0], "+"))
					st.Behind, _ = strconv.Atoi(strings.TrimPrefix(parts[1], "-"))
				}
			case strings.HasPrefix(line, "1 ") || strings.HasPrefix(line, "2 "):
				fields := strings.Fields(line)
				if len(fields) >= 2 && len(fields[1]) == 2 {
					xy := fields[1]
					if xy[0] != '.' {
						st.StagedCount++
					}
					if xy[1] != '.' {
						st.ModifiedCount++
					}
				}
			case strings.HasPrefix(line, "? "):
				st.Untracked++
			}
		}
	}
	st.Dirty = st.StagedCount > 0 || st.ModifiedCount > 0 || st.Untracked > 0

	// Shortstat against HEAD for quick +add/-del indicator in sidebar.
	if statOut, err := runGit(ctx, cwd, "--no-optional-locks", "diff", "HEAD", "--numstat"); err == nil {
		add, del := parseNumstatTotals(statOut)
		st.Additions += add
		st.Deletions += del
	}

	// Best-effort change request detection through the forge that hosts origin (gh, glab, or tea).
	st.Forge = s.ForgeInfo(ctx, cwd)
	if st.Forge != nil && st.Branch != "" && st.Branch != st.BaseBranch && st.Branch != "(detached)" {
		if pr := s.currentPR(ctx, cwd, st.Forge); pr != nil {
			st.PullRequest = pr
		}
	}
	return st
}

func parseNumstatTotals(out string) (int, int) {
	var add, del int
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		if a, err := strconv.Atoi(fields[0]); err == nil {
			add += a
		}
		if d, err := strconv.Atoi(fields[1]); err == nil {
			del += d
		}
	}
	return add, del
}

// Diff returns per-file diffs with OldContent, NewContent, and unified Patch.
func (s *Service) Diff(ctx context.Context, cwd string, mode protocol.CheckoutDiffMode, baseRef string) ([]protocol.CheckoutDiffFile, error) {
	if !s.IsGitRepo(ctx, cwd) {
		return nil, nil
	}
	if mode == "" {
		mode = protocol.DiffModeWorkingTree
	}

	var files []protocol.CheckoutDiffFile
	switch mode {
	case protocol.DiffModeStaged:
		staged, err := s.diffNameStatus(ctx, cwd, true, "diff", "--cached", "--name-status")
		if err != nil {
			return nil, err
		}
		for i := range staged {
			s.populateFileDiff(ctx, cwd, &staged[i], "HEAD", ":0", []string{"diff", "--cached", "--", staged[i].Path})
		}
		files = staged

	case protocol.DiffModeBranchBase:
		if baseRef == "" {
			baseRef = s.DefaultBranch(ctx, cwd)
		}
		base, err := s.diffNameStatus(ctx, cwd, false, "diff", "--name-status", baseRef+"...HEAD")
		if err != nil {
			// Fallback if baseRef has no merge-base yet
			base, err = s.diffNameStatus(ctx, cwd, false, "diff", "--name-status", baseRef)
			if err != nil {
				return nil, err
			}
		}
		for i := range base {
			s.populateFileDiff(ctx, cwd, &base[i], baseRef, "HEAD", []string{"diff", baseRef + "...HEAD", "--", base[i].Path})
		}
		files = base

	default: // DiffModeWorkingTree: unstaged + staged + untracked
		seen := make(map[string]bool)
		if staged, err := s.diffNameStatus(ctx, cwd, true, "diff", "--cached", "--name-status"); err == nil {
			for i := range staged {
				s.populateFileDiff(ctx, cwd, &staged[i], "HEAD", ":0", []string{"diff", "--cached", "--", staged[i].Path})
				files = append(files, staged[i])
				seen["staged:"+staged[i].Path] = true
			}
		}
		if unstaged, err := s.diffNameStatus(ctx, cwd, false, "diff", "--name-status"); err == nil {
			for i := range unstaged {
				s.populateFileDiff(ctx, cwd, &unstaged[i], ":0", "", []string{"diff", "--", unstaged[i].Path})
				files = append(files, unstaged[i])
				seen["wt:"+unstaged[i].Path] = true
			}
		}
		if untrackedOut, err := runGit(ctx, cwd, "ls-files", "--others", "--exclude-standard"); err == nil {
			for _, rel := range strings.Split(strings.TrimSpace(untrackedOut), "\n") {
				rel = strings.TrimSpace(rel)
				if rel == "" || seen["wt:"+rel] {
					continue
				}
				content := readWorktreeFile(filepath.Join(cwd, rel))
				lines := 0
				if content != "" {
					lines = strings.Count(content, "\n") + 1
				}
				files = append(files, protocol.CheckoutDiffFile{
					Path:       rel,
					Status:     "untracked",
					Staged:     false,
					Additions:  lines,
					NewContent: content,
				})
			}
		}
	}
	return files, nil
}

func (s *Service) diffNameStatus(ctx context.Context, cwd string, staged bool, args ...string) ([]protocol.CheckoutDiffFile, error) {
	out, err := runGit(ctx, cwd, args...)
	if err != nil {
		return nil, err
	}
	var outFiles []protocol.CheckoutDiffFile
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		code := parts[0]
		f := protocol.CheckoutDiffFile{Staged: staged}
		switch {
		case strings.HasPrefix(code, "A"):
			f.Status = "added"
			f.Path = parts[1]
		case strings.HasPrefix(code, "D"):
			f.Status = "deleted"
			f.Path = parts[1]
		case strings.HasPrefix(code, "R") && len(parts) >= 3:
			f.Status = "renamed"
			f.OldPath = parts[1]
			f.Path = parts[2]
		default:
			f.Status = "modified"
			f.Path = parts[1]
		}
		outFiles = append(outFiles, f)
	}
	return outFiles, nil
}

func (s *Service) populateFileDiff(ctx context.Context, cwd string, f *protocol.CheckoutDiffFile, oldRef, newRef string, patchArgs []string) {
	patch, _ := runGit(ctx, cwd, patchArgs...)
	f.Patch = patch
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			f.Additions++
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			f.Deletions++
		}
	}
	oldPath := f.Path
	if f.OldPath != "" {
		oldPath = f.OldPath
	}
	if f.Status != "added" && oldRef != "" {
		spec := oldRef + ":" + oldPath
		if oldRef == ":0" {
			spec = ":0:" + oldPath
		}
		if content, err := runGit(ctx, cwd, "show", spec); err == nil {
			f.OldContent = content
		}
	}
	if f.Status != "deleted" {
		if newRef == "" {
			f.NewContent = readWorktreeFile(filepath.Join(cwd, f.Path))
		} else {
			spec := newRef + ":" + f.Path
			if newRef == ":0" {
				spec = ":0:" + f.Path
			}
			if content, err := runGit(ctx, cwd, "show", spec); err == nil {
				f.NewContent = content
			}
		}
	}
}

func readWorktreeFile(absPath string) string {
	b, err := os.ReadFile(absPath)
	if err != nil {
		return ""
	}
	if len(b) > 512*1024 {
		return string(b[:512*1024])
	}
	return string(b)
}

// Commits returns recent commit history with parent hashes and refs for the commit graph.
func (s *Service) Commits(ctx context.Context, cwd string, limit int) ([]protocol.GitCommit, error) {
	if !s.IsGitRepo(ctx, cwd) {
		return nil, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 60
	}
	const sep = "\x1f"
	const recSep = "\x1e"
	format := "%H" + sep + "%h" + sep + "%P" + sep + "%s" + sep + "%an" + sep + "%ae" + sep + "%D" + sep + "%cI" + recSep
	out, err := runGit(ctx, cwd, "log", "-n", strconv.Itoa(limit), "--format="+format)
	if err != nil {
		return nil, err
	}
	var commits []protocol.GitCommit
	for _, rec := range strings.Split(out, recSep) {
		rec = strings.TrimSpace(rec)
		if rec == "" {
			continue
		}
		fields := strings.Split(rec, sep)
		if len(fields) < 8 {
			continue
		}
		var parents []string
		if strings.TrimSpace(fields[2]) != "" {
			parents = strings.Fields(fields[2])
		}
		var refs []string
		for _, r := range strings.Split(fields[6], ",") {
			r = strings.TrimSpace(r)
			if r != "" {
				refs = append(refs, r)
			}
		}
		ts, _ := time.Parse(time.RFC3339, strings.TrimSpace(fields[7]))
		commits = append(commits, protocol.GitCommit{
			Hash:      fields[0],
			ShortHash: fields[1],
			Parents:   parents,
			Subject:   fields[3],
			Author:    fields[4],
			Email:     fields[5],
			Refs:      refs,
			Timestamp: ts,
		})
	}
	return commits, nil
}

// Branches returns all local branch names.
func (s *Service) Branches(ctx context.Context, cwd string) ([]string, error) {
	out, err := runGit(ctx, cwd, "branch", "--format=%(refname:short)")
	if err != nil {
		return nil, err
	}
	var branches []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			branches = append(branches, line)
		}
	}
	return branches, nil
}

// SwitchBranch switches to an existing branch or creates a new branch.
func (s *Service) SwitchBranch(ctx context.Context, cwd, branch string, create bool) error {
	if create {
		_, err := runGit(ctx, cwd, "checkout", "-b", branch)
		return err
	}
	_, err := runGit(ctx, cwd, "checkout", branch)
	return err
}

func (s *Service) Stage(ctx context.Context, cwd string, paths []string) error {
	if len(paths) == 0 {
		_, err := runGit(ctx, cwd, "add", "-A")
		return err
	}
	args := append([]string{"add", "--"}, paths...)
	_, err := runGit(ctx, cwd, args...)
	return err
}

func (s *Service) Unstage(ctx context.Context, cwd string, paths []string) error {
	if len(paths) == 0 {
		_, err := runGit(ctx, cwd, "reset", "HEAD")
		return err
	}
	args := append([]string{"reset", "HEAD", "--"}, paths...)
	_, err := runGit(ctx, cwd, args...)
	return err
}

func (s *Service) Discard(ctx context.Context, cwd string, paths []string) error {
	if len(paths) == 0 {
		if _, err := runGit(ctx, cwd, "checkout", "--", "."); err != nil {
			return err
		}
		_, _ = runGit(ctx, cwd, "clean", "-fd")
		return nil
	}
	var firstErr error
	for _, p := range paths {
		if _, err := runGit(ctx, cwd, "checkout", "--", p); err != nil {
			// Untracked file: remove with git clean instead.
			if _, cleanErr := runGit(ctx, cwd, "clean", "-fd", "--", p); cleanErr != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func (s *Service) Commit(ctx context.Context, cwd, message string) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("commit message cannot be empty")
	}
	_, err := runGit(ctx, cwd, "commit", "-m", message)
	return err
}

func (s *Service) Push(ctx context.Context, cwd string) error {
	if _, err := runGit(ctx, cwd, "push"); err != nil {
		if strings.Contains(err.Error(), "no upstream") || strings.Contains(err.Error(), "set-upstream") {
			_, err2 := runGit(ctx, cwd, "push", "-u", "origin", "HEAD")
			return err2
		}
		return err
	}
	return nil
}

func (s *Service) Pull(ctx context.Context, cwd string) error {
	_, err := runGit(ctx, cwd, "pull", "--ff-only")
	return err
}

// Stash runs git stash push / pop / list.
func (s *Service) Stash(ctx context.Context, cwd, action, message string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "pop":
		return runGit(ctx, cwd, "stash", "pop")
	case "list":
		return runGit(ctx, cwd, "stash", "list")
	default:
		if strings.TrimSpace(message) != "" {
			return runGit(ctx, cwd, "stash", "push", "-u", "-m", message)
		}
		return runGit(ctx, cwd, "stash", "push", "-u")
	}
}

// CreateWorktree creates a new git worktree on a new or existing branch.
func (s *Service) CreateWorktree(ctx context.Context, repoRoot, branch, baseBranch, targetDir string) (string, error) {
	if branch == "" {
		branch = AutoBranchName("workspace")
	}
	if targetDir == "" {
		parent := filepath.Dir(repoRoot)
		slug := sanitizeSlug(branch)
		targetDir = filepath.Join(parent, filepath.Base(repoRoot)+"-wt-"+slug)
	}
	if err := os.MkdirAll(filepath.Dir(targetDir), 0o755); err != nil {
		return "", err
	}
	// Check if branch already exists.
	_, existsErr := runGit(ctx, repoRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if existsErr == nil {
		if _, err := runGit(ctx, repoRoot, "worktree", "add", targetDir, branch); err != nil {
			return "", err
		}
		return targetDir, nil
	}
	args := []string{"worktree", "add", "-b", branch, targetDir}
	if baseBranch != "" {
		args = append(args, baseBranch)
	}
	if _, err := runGit(ctx, repoRoot, args...); err != nil {
		return "", err
	}
	return targetDir, nil
}

// RemoveWorktree removes a git worktree cleanly.
func (s *Service) RemoveWorktree(ctx context.Context, repoRoot, worktreeDir string, force bool) error {
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, worktreeDir)
	_, err := runGit(ctx, repoRoot, args...)
	return err
}

var nonSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

func sanitizeSlug(input string) string {
	s := strings.ToLower(strings.TrimSpace(input))
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	if s == "" {
		return "task"
	}
	return s
}

// AutoBranchName derives a clean kaji/<slug> branch name from a task title or prompt.
func AutoBranchName(prompt string) string {
	return "kaji/" + sanitizeSlug(prompt) + "-" + strconv.FormatInt(time.Now().Unix()%10000, 10)
}

func (s *Service) lookupGitHubPR(ctx context.Context, cwd string) *protocol.PullRequestInfo {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil
	}
	tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, "gh", "pr", "view", "--json", "number,title,body,state,url,isDraft,headRefName,baseRefName,author,statusCheckRollup")
	cmd.Dir = cwd
	out, err := cmd.Output()
	if err != nil {
		return nil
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
	if err := json.Unmarshal(out, &raw); err != nil || raw.Number == 0 {
		return nil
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
		pr.Checks = append(pr.Checks, protocol.CICheck{
			Name:       c.Name,
			Status:     strings.ToLower(c.Status),
			Conclusion: strings.ToLower(c.Conclusion),
			URL:        c.DetailsURL,
		})
	}
	return pr
}

// CreatePR opens a GitHub pull request via gh CLI.
func (s *Service) CreatePR(ctx context.Context, cwd, title, body, base string, draft bool) (*protocol.PullRequestInfo, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, errors.New("gh CLI not found on PATH")
	}
	args := []string{"pr", "create", "--title", title, "--body", body}
	if base != "" {
		args = append(args, "--base", base)
	}
	if draft {
		args = append(args, "--draft")
	}
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("gh pr create: %s", strings.TrimSpace(string(out)))
	}
	return s.lookupGitHubPR(ctx, cwd), nil
}

// MergePR merges a pull request via gh CLI.
func (s *Service) MergePR(ctx context.Context, cwd string, number int) error {
	if _, err := exec.LookPath("gh"); err != nil {
		return errors.New("gh CLI not found on PATH")
	}
	cmd := exec.CommandContext(ctx, "gh", "pr", "merge", strconv.Itoa(number), "--squash")
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("gh pr merge: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// MergeBranch merges branch into the currently checked-out branch of cwd (used by Arena Winner Adoption).
func (s *Service) MergeBranch(ctx context.Context, cwd, branch string) (string, error) {
	if strings.TrimSpace(branch) == "" {
		return "", errors.New("branch is required")
	}
	out, err := runGit(ctx, cwd, "merge", "--no-edit", branch)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// ListGitHubIssues returns GitHub issues for the repository at cwd via the gh CLI (GitHub only).
func (s *Service) ListGitHubIssues(ctx context.Context, cwd, state string, limit int) ([]protocol.ForgeIssue, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, errors.New("gh CLI not found on PATH")
	}
	if state == "" {
		state = "open"
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	tctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, "gh", "issue", "list",
		"--state", state,
		"--limit", strconv.Itoa(limit),
		"--json", "number,title,body,state,url,author,labels,updatedAt",
	)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("gh issue list: %s", strings.TrimSpace(string(out)))
	}
	var raw []struct {
		Number    int       `json:"number"`
		Title     string    `json:"title"`
		Body      string    `json:"body"`
		State     string    `json:"state"`
		URL       string    `json:"url"`
		UpdatedAt time.Time `json:"updatedAt"`
		Author    struct {
			Login string `json:"login"`
		} `json:"author"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	res := make([]protocol.ForgeIssue, 0, len(raw))
	for _, r := range raw {
		labels := make([]string, 0, len(r.Labels))
		for _, l := range r.Labels {
			if l.Name != "" {
				labels = append(labels, l.Name)
			}
		}
		res = append(res, protocol.ForgeIssue{
			Provider:   "github",
			Number:     r.Number,
			Identifier: fmt.Sprintf("#%d", r.Number),
			Title:      r.Title,
			Body:       r.Body,
			State:      strings.ToLower(r.State),
			URL:        r.URL,
			Author:     r.Author.Login,
			Labels:     labels,
			UpdatedAt:  r.UpdatedAt,
		})
	}
	return res, nil
}

// ListLinearIssues reads the host's Linear task feed through the official GraphQL API.
// The token is kept in the daemon environment so it never crosses the client RPC.
func (s *Service) ListLinearIssues(ctx context.Context, state string, limit int) ([]protocol.ForgeIssue, error) {
	token := strings.TrimSpace(os.Getenv("LINEAR_API_TOKEN"))
	if token == "" {
		return nil, errors.New("LINEAR_API_TOKEN is not configured")
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	query := `query($first:Int!){issues(first:$first,orderBy:updatedAt){nodes{identifier,title,description,url,updatedAt,creator{name},state{name,type},labels{nodes{name}}}}}`
	body, err := json.Marshal(map[string]any{"query": query, "variables": map[string]any{"first": limit}})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.linear.app/graphql", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(strings.ToLower(token), "bearer ") {
		token = "Bearer " + token
	}
	req.Header.Set("Authorization", token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("linear issues: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("linear issues: HTTP %s", resp.Status)
	}
	var payload struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Data struct {
			Issues struct {
				Nodes []struct {
					Identifier string    `json:"identifier"`
					Title      string    `json:"title"`
					Body       string    `json:"description"`
					URL        string    `json:"url"`
					UpdatedAt  time.Time `json:"updatedAt"`
					Creator    struct {
						Name string `json:"name"`
					} `json:"creator"`
					State  struct{ Name, Type string } `json:"state"`
					Labels struct {
						Nodes []struct {
							Name string `json:"name"`
						} `json:"nodes"`
					} `json:"labels"`
				} `json:"nodes"`
			} `json:"issues"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	if len(payload.Errors) > 0 {
		return nil, errors.New(payload.Errors[0].Message)
	}
	out := make([]protocol.ForgeIssue, 0, len(payload.Data.Issues.Nodes))
	for _, item := range payload.Data.Issues.Nodes {
		labels := make([]string, 0, len(item.Labels.Nodes))
		for _, label := range item.Labels.Nodes {
			if label.Name != "" {
				labels = append(labels, label.Name)
			}
		}
		out = append(out, protocol.ForgeIssue{
			Provider:   "linear",
			Identifier: item.Identifier,
			Title:      item.Title,
			Body:       item.Body,
			State:      strings.ToLower(item.State.Type),
			URL:        item.URL,
			Author:     item.Creator.Name,
			Labels:     labels,
			UpdatedAt:  item.UpdatedAt,
		})
	}
	if state == "" || state == "open" {
		filtered := out[:0]
		for _, item := range out {
			if item.State != "completed" && item.State != "canceled" && item.State != "cancelled" {
				filtered = append(filtered, item)
			}
		}
		out = filtered
	}
	return out, nil
}

// ListJiraIssues reads Jira's standard issue search endpoint when Jira is configured.
func (s *Service) ListJiraIssues(ctx context.Context, state string, limit int) ([]protocol.ForgeIssue, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("JIRA_BASE_URL")), "/")
	token := strings.TrimSpace(os.Getenv("JIRA_API_TOKEN"))
	user := strings.TrimSpace(os.Getenv("JIRA_USER"))
	if baseURL == "" || token == "" || user == "" {
		return nil, errors.New("JIRA_BASE_URL, JIRA_USER, and JIRA_API_TOKEN are not configured")
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	query := `project is not EMPTY ORDER BY updated DESC`
	endpoint := baseURL + "/rest/api/3/search?jql=" + url.QueryEscape(query) + "&maxResults=" + strconv.Itoa(limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(user, token)
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("jira issues: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("jira issues: HTTP %s", resp.Status)
	}
	var payload struct {
		Issues []struct {
			Key    string `json:"key"`
			Fields struct {
				Summary     string    `json:"summary"`
				Description any       `json:"description"`
				Updated     time.Time `json:"updated"`
				Status      struct {
					Name string `json:"name"`
				} `json:"status"`
			} `json:"fields"`
		} `json:"issues"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]protocol.ForgeIssue, 0, len(payload.Issues))
	for _, issue := range payload.Issues {
		status := strings.ToLower(issue.Fields.Status.Name)
		if state == "open" && (strings.Contains(status, "done") || strings.Contains(status, "closed")) {
			continue
		}
		out = append(out, protocol.ForgeIssue{Provider: "jira", Identifier: issue.Key, Title: issue.Fields.Summary, State: status, URL: baseURL + "/browse/" + issue.Key, UpdatedAt: issue.Fields.Updated})
	}
	return out, nil
}
