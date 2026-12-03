//go:build !js

package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// ListWorktrees parses `git worktree list --porcelain` for a repository.
func (s *Service) ListWorktrees(ctx context.Context, cwd string) ([]protocol.WorktreeEntry, error) {
	if !s.IsGitRepo(ctx, cwd) {
		return nil, errors.New("not a git repository")
	}
	out, err := runGit(ctx, cwd, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var entries []protocol.WorktreeEntry
	var cur *protocol.WorktreeEntry
	flush := func() {
		if cur != nil && cur.Path != "" {
			if len(entries) == 0 {
				cur.Main = true
			}
			entries = append(entries, *cur)
		}
		cur = nil
	}
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur = &protocol.WorktreeEntry{Path: strings.TrimPrefix(line, "worktree ")}
		case cur != nil && strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimPrefix(line, "HEAD ")
		case cur != nil && strings.HasPrefix(line, "branch "):
			cur.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		case cur != nil && line == "bare":
			cur.Bare = true
		}
	}
	flush()
	return entries, nil
}

// ApplyWorktreeInclude mirrors Paseo's worktree-include plugin: copies gitignored files
// listed in `.worktreeinclude` (e.g. .env, .env.local) from repoRoot into a new worktreeDir.
func (s *Service) ApplyWorktreeInclude(ctx context.Context, repoRoot, worktreeDir string) ([]string, error) {
	incFile := filepath.Join(repoRoot, ".worktreeinclude")
	b, err := os.ReadFile(incFile)
	if err != nil {
		return nil, nil
	}
	var patterns []string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		patterns = append(patterns, line)
	}
	if len(patterns) == 0 {
		return nil, nil
	}

	// List untracked/ignored files in repoRoot and match against patterns.
	out, err := runGit(ctx, repoRoot, "ls-files", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return nil, nil
	}
	var copied []string
	for _, rel := range strings.Split(strings.TrimSpace(out), "\n") {
		rel = strings.TrimSpace(rel)
		if rel == "" {
			continue
		}
		if !matchesAnyPattern(rel, patterns) {
			continue
		}
		src := filepath.Join(repoRoot, filepath.FromSlash(rel))
		dst := filepath.Join(worktreeDir, filepath.FromSlash(rel))
		if err := copyFileRegular(src, dst); err == nil {
			copied = append(copied, rel)
		}
	}
	return copied, nil
}

func matchesAnyPattern(rel string, patterns []string) bool {
	base := filepath.Base(rel)
	for _, pat := range patterns {
		if pat == rel || pat == base {
			return true
		}
		if ok, _ := filepath.Match(pat, rel); ok {
			return true
		}
		if ok, _ := filepath.Match(pat, base); ok {
			return true
		}
		if strings.HasSuffix(pat, "/") && strings.HasPrefix(rel, pat) {
			return true
		}
	}
	return false
}

func copyFileRegular(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil || info.IsDir() {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// CloneRepo clones a GitHub `owner/repo` shorthand or complete Git URL into targetDir.
func (s *Service) CloneRepo(ctx context.Context, repo, targetDir, proto string) (string, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return "", errors.New("repository cannot be empty")
	}
	cloneURL := repo
	if !strings.Contains(repo, "://") && !strings.HasPrefix(repo, "git@") {
		if strings.EqualFold(proto, "ssh") {
			cloneURL = "git@github.com:" + strings.TrimSuffix(repo, ".git") + ".git"
		} else {
			cloneURL = "https://github.com/" + strings.TrimSuffix(repo, ".git") + ".git"
		}
	}
	if targetDir == "" {
		base := strings.TrimSuffix(filepath.Base(strings.TrimRight(repo, "/")), ".git")
		if base == "" || base == "." {
			base = "repo"
		}
		wd, _ := os.Getwd()
		targetDir = filepath.Join(wd, base)
	}
	abs, err := filepath.Abs(targetDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	tctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(tctx, "git", "clone", cloneURL, abs)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git clone: %s", strings.TrimSpace(string(out)))
	}
	return abs, nil
}

// ListGitHubPRs lists GitHub pull requests for cwd via `gh pr list`.
func (s *Service) ListGitHubPRs(ctx context.Context, cwd, state string) ([]protocol.PullRequestInfo, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, errors.New("gh CLI not found on PATH")
	}
	if state == "" {
		state = "open"
	}
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, "gh", "pr", "list", "--state", state, "--limit", "30",
		"--json", "number,title,body,state,url,isDraft,headRefName,baseRefName,author,updatedAt,statusCheckRollup")
	cmd.Dir = cwd
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh pr list: %w", err)
	}
	var raw []struct {
		Number      int       `json:"number"`
		Title       string    `json:"title"`
		Body        string    `json:"body"`
		State       string    `json:"state"`
		URL         string    `json:"url"`
		IsDraft     bool      `json:"isDraft"`
		HeadRefName string    `json:"headRefName"`
		BaseRefName string    `json:"baseRefName"`
		UpdatedAt   time.Time `json:"updatedAt"`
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
	res := make([]protocol.PullRequestInfo, 0, len(raw))
	for _, r := range raw {
		pr := protocol.PullRequestInfo{
			Number:     r.Number,
			Title:      r.Title,
			Body:       r.Body,
			State:      strings.ToLower(r.State),
			URL:        r.URL,
			Author:     r.Author.Login,
			HeadBranch: r.HeadRefName,
			BaseBranch: r.BaseRefName,
			Draft:      r.IsDraft,
			UpdatedAt:  r.UpdatedAt,
		}
		for _, c := range r.StatusCheckRollup {
			pr.Checks = append(pr.Checks, protocol.CICheck{
				Name:       c.Name,
				Status:     strings.ToLower(c.Status),
				Conclusion: strings.ToLower(c.Conclusion),
				URL:        c.DetailsURL,
			})
		}
		res = append(res, pr)
	}
	return res, nil
}

// SearchGitHubRepos searches GitHub repositories via `gh search repos`.
func (s *Service) SearchGitHubRepos(ctx context.Context, query string, limit int) ([]protocol.ForgeRepoSummary, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, errors.New("gh CLI not found on PATH")
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 30 {
		limit = 15
	}
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, "gh", "search", "repos", query, "--limit", strconv.Itoa(limit),
		"--json", "fullName,description,url,isPrivate,stargazersCount,updatedAt")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh search repos: %w", err)
	}
	var raw []struct {
		FullName        string `json:"fullName"`
		Description     string `json:"description"`
		URL             string `json:"url"`
		IsPrivate       bool   `json:"isPrivate"`
		StargazersCount int    `json:"stargazersCount"`
		UpdatedAt       string `json:"updatedAt"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	res := make([]protocol.ForgeRepoSummary, 0, len(raw))
	for _, r := range raw {
		res = append(res, protocol.ForgeRepoSummary{
			FullName:    r.FullName,
			Description: r.Description,
			HTMLURL:     r.URL,
			CloneURL:    "https://github.com/" + r.FullName + ".git",
			Private:     r.IsPrivate,
			Stars:       r.StargazersCount,
			UpdatedAt:   r.UpdatedAt,
		})
	}
	return res, nil
}

// PRChecks fetches detailed CI checks for the current branch or specified GitHub PR number.
func (s *Service) PRChecks(ctx context.Context, cwd string, number int) (*protocol.PullRequestInfo, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, errors.New("gh CLI not found on PATH")
	}
	tctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	args := []string{"pr", "view"}
	if number > 0 {
		args = append(args, strconv.Itoa(number))
	}
	args = append(args, "--json", "number,title,body,state,url,isDraft,headRefName,headRefOid,baseRefName,mergeable,mergeStateStatus,autoMergeRequest,author,statusCheckRollup")
	cmd := exec.CommandContext(tctx, "gh", args...)
	cmd.Dir = cwd
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh pr view: %w", err)
	}
	var raw struct {
		Number           int    `json:"number"`
		Title            string `json:"title"`
		Body             string `json:"body"`
		State            string `json:"state"`
		URL              string `json:"url"`
		IsDraft          bool   `json:"isDraft"`
		HeadRefName      string `json:"headRefName"`
		HeadRefOid       string `json:"headRefOid"`
		BaseRefName      string `json:"baseRefName"`
		Mergeable        string `json:"mergeable"`
		MergeStateStatus string `json:"mergeStateStatus"`
		AutoMergeRequest any    `json:"autoMergeRequest"`
		Author           struct {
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
	pr := &protocol.PullRequestInfo{
		Number:           raw.Number,
		Title:            raw.Title,
		Body:             raw.Body,
		State:            strings.ToLower(raw.State),
		URL:              raw.URL,
		Author:           raw.Author.Login,
		HeadBranch:       raw.HeadRefName,
		HeadSHA:          raw.HeadRefOid,
		BaseBranch:       raw.BaseRefName,
		Draft:            raw.IsDraft,
		Mergeable:        githubMergeable(raw.Mergeable),
		MergeStateStatus: raw.MergeStateStatus,
		AutoMerge:        raw.AutoMergeRequest != nil,
		UpdatedAt:        time.Now().UTC(),
	}
	for _, c := range raw.StatusCheckRollup {
		pr.Checks = append(pr.Checks, protocol.CICheck{
			Name:       c.Name,
			Status:     strings.ToLower(c.Status),
			Conclusion: strings.ToLower(c.Conclusion),
			URL:        c.DetailsURL,
		})
	}
	return pr, nil
}
