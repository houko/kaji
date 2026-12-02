//go:build !js

package git

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// githubForge adapts the gh-based GitHub functions in git.go and forge.go to the Forge interface.
type githubForge struct {
	svc *Service
}

func (githubForge) ID() string { return "github" }

// CurrentPR reports a missing gh as an error so callers such as ChangeRequestChecks surface it instead of "no pull request for the current branch".
func (g githubForge) CurrentPR(ctx context.Context, cwd string) (*protocol.PullRequestInfo, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, errors.New("gh CLI not found on PATH")
	}
	return g.svc.lookupGitHubPR(ctx, cwd), nil
}

func (g githubForge) ListPRs(ctx context.Context, cwd, state string, _ int) ([]protocol.PullRequestInfo, error) {
	return g.svc.ListGitHubPRs(ctx, cwd, state)
}

func (g githubForge) GetPR(ctx context.Context, cwd string, number int) (*protocol.PullRequestInfo, error) {
	return g.svc.PRChecks(ctx, cwd, number)
}

func (g githubForge) CreatePR(ctx context.Context, cwd string, in CreatePRInput) (*protocol.PullRequestInfo, error) {
	return g.svc.CreatePR(ctx, cwd, in.Title, in.Body, in.Base, in.Draft)
}

func (g githubForge) MergePR(ctx context.Context, cwd string, number int, method string) error {
	if method == "squash" {
		return g.svc.MergePR(ctx, cwd, number)
	}
	_, err := forgeCLI(ctx, cwd, "gh", "pr", "merge", strconv.Itoa(number), "--"+method)
	return err
}

// SetAutoMerge mirrors Paseo's github-service: `gh pr merge N --auto --<method>` and `gh pr merge N --disable-auto`.
func (githubForge) SetAutoMerge(ctx context.Context, cwd string, number int, method string, enabled bool) error {
	args := []string{"pr", "merge", strconv.Itoa(number)}
	if enabled {
		args = append(args, "--auto", "--"+method)
	} else {
		args = append(args, "--disable-auto")
	}
	_, err := forgeCLI(ctx, cwd, "gh", args...)
	return err
}

func (g githubForge) ListIssues(ctx context.Context, cwd, state string, limit int) ([]protocol.ForgeIssue, error) {
	return g.svc.ListGitHubIssues(ctx, cwd, state, limit)
}

func (githubForge) GetIssue(ctx context.Context, cwd string, number int) (*protocol.ForgeIssue, error) {
	var raw struct {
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
	if err := forgeCLIJSON(ctx, cwd, "gh", &raw, "issue", "view", strconv.Itoa(number), "--json", "number,title,body,state,url,author,labels,updatedAt"); err != nil {
		return nil, err
	}
	is := &protocol.ForgeIssue{Provider: "github", Number: raw.Number, Identifier: "#" + strconv.Itoa(raw.Number), Title: raw.Title, Body: raw.Body, State: strings.ToLower(raw.State), URL: raw.URL, Author: raw.Author.Login, UpdatedAt: raw.UpdatedAt}
	for _, l := range raw.Labels {
		if l.Name != "" {
			is.Labels = append(is.Labels, l.Name)
		}
	}
	return is, nil
}
