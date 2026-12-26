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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListWorktrees parses `git worktree list --porcelain` for a repository.
func (s *Service) ListWorktrees(ctx context.Context, cwd string) ([]protocol.WorktreeEntry, error) {
	layout, ok := s.repoLayout(ctx, cwd)
	if !ok {
		return nil, errors.New("not a git repository")
	}
	if ctx.Err() != nil {
		return s.listWorktreesUncached(ctx, cwd, layout)
	}
	if entries, ok := readDirectWorktrees(layout); ok {
		return entries, nil
	}
	val, err := s.worktreeFlight.do(ctx, layout.commonDir, func(ctx context.Context) (any, error) {
		return s.listWorktreesUncached(ctx, layout.topLevel, layout)
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(val.([]protocol.WorktreeEntry)), nil
}

func (s *Service) listWorktreesUncached(ctx context.Context, cwd string, layout repoLayout) ([]protocol.WorktreeEntry, error) {
	if entries, ok := readDirectWorktrees(layout); ok {
		return entries, nil
	}
	out, err := runGit(ctx, cwd, "--no-optional-locks", "worktree", "list", "--porcelain")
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

// ApplyWorktreeInclude mirrors Paseo's worktree-include plugin: copies gitignored files that `.worktreeinclude` (gitignore syntax, e.g. .env, **/.env.local, !.env.example) selects from repoRoot into a new worktreeDir. Git itself evaluates the patterns, so `**`, `!` negation and `/` anchoring behave exactly as in .gitignore.
func (s *Service) ApplyWorktreeInclude(ctx context.Context, repoRoot, worktreeDir string) ([]string, error) {
	incFile := filepath.Join(repoRoot, ".worktreeinclude")
	if info, err := os.Stat(incFile); err != nil || info.IsDir() {
		return nil, nil
	}
	selected, err := runGit(ctx, repoRoot, "ls-files", "-z", "--others", "--ignored", "--exclude-from="+incFile)
	if err != nil || selected == "" {
		return nil, nil
	}
	ignored, err := runGit(ctx, repoRoot, "ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return nil, nil
	}
	gitignored := map[string]bool{}
	for _, rel := range strings.Split(ignored, "\x00") {
		if rel != "" {
			gitignored[rel] = true
		}
	}
	var copied []string
	for _, rel := range strings.Split(selected, "\x00") {
		if rel == "" || !gitignored[rel] {
			continue
		}
		src := filepath.Join(repoRoot, filepath.FromSlash(rel))
		dst := filepath.Join(worktreeDir, filepath.FromSlash(rel))
		if s.ownFile(repoRoot, src) {
			continue
		}
		if err := copyFileRegular(src, dst); err == nil {
			copied = append(copied, rel)
		}
	}
	return copied, nil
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

// ghStatusRollup is what gh reports as statusCheckRollup: check runs, and the commit statuses that services such as Vercel or CircleCI set, which have a context, a state and a target URL instead.
type ghStatusRollup []struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	DetailsURL string `json:"detailsUrl"`
	Context    string `json:"context"`
	State      string `json:"state"`
	TargetURL  string `json:"targetUrl"`
}

func (r ghStatusRollup) checks() []protocol.CICheck {
	var out []protocol.CICheck
	for _, c := range r {
		check := protocol.CICheck{Name: c.Name, Status: strings.ToLower(c.Status), Conclusion: strings.ToLower(c.Conclusion), URL: c.DetailsURL}
		if c.Context != "" {
			check = protocol.CICheck{Name: c.Context, Status: "completed", URL: c.TargetURL}
			switch c.State {
			case "SUCCESS":
				check.Conclusion = "success"
			case "FAILURE", "ERROR":
				check.Conclusion = "failure"
			case "PENDING":
				check.Status = "in_progress"
			default: // EXPECTED: a required status that nobody has set yet
				check.Status = "queued"
			}
		}
		out = append(out, check)
	}
	return out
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
		StatusCheckRollup ghStatusRollup `json:"statusCheckRollup"`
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
		pr.Checks = r.StatusCheckRollup.checks()
		res = append(res, pr)
	}
	return res, nil
}

// SearchGitHubRepos searches GitHub repositories via `gh search repos`.
func (s *Service) SearchGitHubRepos(ctx context.Context, query string, limit int) ([]protocol.ForgeRepoSummary, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	limit = pageLimit(limit, 15, 30)
	out, err := runGHTimeout(ctx, "", 10*time.Second, "search", "repos", query, "--limit", strconv.Itoa(limit),
		"--json", "fullName,description,url,isPrivate,stargazersCount,updatedAt")
	if err != nil {
		return nil, err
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
	args := []string{"pr", "view"}
	if number > 0 {
		args = append(args, strconv.Itoa(number))
	}
	args = append(args, "--json", "number,title,body,state,url,isDraft,headRefName,headRefOid,baseRefName,mergeable,mergeStateStatus,autoMergeRequest,author,statusCheckRollup")
	out, err := runGHTimeout(ctx, cwd, 8*time.Second, args...)
	if err != nil {
		return nil, err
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
		StatusCheckRollup ghStatusRollup `json:"statusCheckRollup"`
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
	pr.Checks = raw.StatusCheckRollup.checks()
	return pr, nil
}
