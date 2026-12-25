package state

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StartWorkspaceFromPR creates a worktree workspace checked out from a pull request and selects it. A fork's PR comes back untrusted, with its setup hooks and scripts blocked until the user allows them.
func (s *AppState) StartWorkspaceFromPR(pr protocol.PullRequestInfo) {
	ws := s.SelectedWorkspace()
	if ws == nil || pr.Number <= 0 {
		return
	}
	baseCwd := ws.Cwd
	if ws.OriginalWorkDir != "" {
		baseCwd = ws.OriginalWorkDir
	}
	req := protocol.CreateWorkspaceRequest{
		ProjectID:      ws.ProjectID,
		Cwd:            baseCwd,
		Title:          fmt.Sprintf("#%d %s", pr.Number, pr.Title),
		CreateWorktree: true,
		WorktreeAction: protocol.WorktreeActionCheckout,
		CheckoutSource: &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Forge: "github", Number: pr.Number},
	}
	go func() {
		cl := s.WaitClient(5 * time.Second)
		if cl == nil {
			s.Scope.Post(func() { s.NotifyError(locales.DaemonNotConnected(s.Scope)) })
			return
		}
		// Fetching a PR head (and a fork's branch) can take far longer than a local branch-off.
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		resp, err := cl.CreateWorkspace(ctx, req)
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		// The daemon broadcasts the new workspace; a full RefreshAll here would race a quick trust and restore the untrusted flag from its older ListWorkspaces snapshot.
		s.Scope.Post(func() {
			s.upsertWorkspace(resp.Workspace)
			s.SelectWorkspace(resp.Workspace.ID)
		})
	}()
}

// TrustWorkspace lifts the untrusted-automation gate of a workspace checked out from a fork's pull request.
func (s *AppState) TrustWorkspace(workspaceID string) {
	cl := s.Client()
	if cl == nil || workspaceID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		ws, err := cl.TrustWorkspace(ctx, workspaceID)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertWorkspace(ws)
		})
	}()
}

// LoadPRTimeline fetches the activity of a pull request and hands it to done on the UI thread.
func (s *AppState) LoadPRTimeline(cwd string, number int, done func(*protocol.PRTimeline, error)) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		tl, err := cl.PRTimeline(ctx, cwd, number)
		s.Scope.Post(func() {
			if err != nil {
				done(nil, err)
				return
			}
			done(&tl, nil)
		})
	}()
}

// AttachPRContext adds pull request text (a comment, thread or check) to the composer's pending attachments; key keeps one attachment per item.
func (s *AppState) AttachPRContext(name, key, text string) {
	cur := s.PendingAttachments.GetUntracked()
	for _, a := range cur {
		if a.Path == key {
			return
		}
	}
	next := append(append([]protocol.SessionAttachment(nil), cur...), protocol.SessionAttachment{
		Type:     protocol.AttachmentPRContext,
		Name:     name,
		Path:     key,
		MimeType: "text/plain",
		Data:     text,
	})
	s.PendingAttachments.Set(next)
}

func prHeader(pr protocol.PullRequestInfo) []string {
	return []string{
		fmt.Sprintf("Pull request: #%d %s", pr.Number, pr.Title),
		"Pull request URL: " + pr.URL,
	}
}

// PRActivityContext formats a review or comment for a session, as Paseo's context-attachment.ts does.
func PRActivityContext(pr protocol.PullRequestInfo, it protocol.PRTimelineItem) string {
	heading := "GitHub pull request comment"
	if it.Kind == "review" {
		heading = "GitHub pull request review"
	}
	lines := append([]string{heading}, prHeader(pr)...)
	lines = append(lines, "URL: "+it.URL, "Author: "+it.Author)
	if it.ReviewState != "" {
		lines = append(lines, "State: "+it.ReviewState)
	}
	if !it.CreatedAt.IsZero() {
		lines = append(lines, "Created: "+it.CreatedAt.UTC().Format(time.RFC3339))
	}
	if it.Path != "" {
		lines = append(lines, "Location: "+PRLocation(it.Path, it.StartLine, it.Line))
	}
	if body := strings.TrimSpace(it.Body); body != "" {
		lines = append(lines, "", body)
	}
	return strings.Join(lines, "\n")
}

// PRCheckContext formats one CI check for a session.
func PRCheckContext(pr protocol.PullRequestInfo, c protocol.CICheck) string {
	lines := append([]string{"GitHub pull request check"}, prHeader(pr)...)
	lines = append(lines, "Check: "+c.Name, "Status: "+CheckState(c))
	if c.URL != "" {
		lines = append(lines, "Check URL: "+c.URL)
	}
	return strings.Join(lines, "\n")
}

// PRLocation renders path:line or path:start-end.
func PRLocation(path string, start, line int) string {
	switch {
	case start > 0 && line > 0 && start != line:
		return path + ":" + strconv.Itoa(start) + "-" + strconv.Itoa(line)
	case line > 0:
		return path + ":" + strconv.Itoa(line)
	default:
		return path
	}
}

// CheckState collapses a check's status and conclusion to "failure", "success" or "pending".
func CheckState(c protocol.CICheck) string {
	switch c.Conclusion {
	case "failure", "cancelled", "timed_out", "action_required", "startup_failure":
		return "failure"
	case "success", "neutral", "skipped":
		return "success"
	}
	return "pending"
}
