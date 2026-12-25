//go:build !js

package gitops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReviewCommentColumn covers the Review pane's comment column and keys: the pane opens on the branch against its base, j and k step through the files, c and mod+enter write a note there, mod+enter sends the comments to the session on screen, the pull request's threads show beside the notes with their own mark and leave under the Local filter, and → composer quotes a comment into the session's draft.
func ReviewCommentColumn(t *testing.T) {
	fakePRLoopGitHubCLI(t, t.TempDir())
	app, d := fixture.StartTestApp(t, 1440, 900, nsgotest.Environment(core.Environment{HardwareKeyboard: true}))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	wss, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(wss) == 0 {
		t.Fatalf("list workspaces: %v", err)
	}
	wsID, demoDir := wss[0].ID, wss[0].Cwd
	sessions, err := cl.ListSessions(ctx, wsID, false)
	if err != nil || len(sessions) == 0 {
		t.Fatalf("list sessions: %v", err)
	}
	sessionID := sessions[0].ID
	app.WaitUntil(10*time.Second, func() bool {
		a, err := cl.GetSession(ctx, sessionID)
		return err == nil && a.Status == protocol.SessionStatusIdle
	})

	// The demo's work is committed on main and pushed; a feature branch, which has pull request #42, changes two files without committing them.
	fixture.RunGitT(t, demoDir, "add", "-A")
	fixture.RunGitT(t, demoDir, "commit", "-m", "Demo baseline")
	originDir := filepath.Join(t.TempDir(), "origin.git")
	fixture.RunGitT(t, demoDir, "init", "--bare", "-b", "main", originDir)
	fixture.RunGitT(t, demoDir, "remote", "add", "origin", originDir)
	fixture.RunGitT(t, demoDir, "push", "origin", "main")
	fixture.RunGitT(t, demoDir, "checkout", "-b", "feat/pr-demo")
	for name, body := range map[string]string{
		"alpha.go": "package demo\n\n// Alpha greets.\nfunc Alpha() string { return \"alpha\" }\n",
		"beta.go":  "package demo\n\n// Beta counts.\nfunc Beta(n int) int {\n\treturn n * 2\n}\n",
	} {
		if err := os.WriteFile(filepath.Join(demoDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 1. The Review pane opens on Branch vs base, with the column beside the diff.
	app.Key("mod+alt+4")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.WaitFor("id:diff-mode-select >> text:Branch vs base", 3*time.Second)
	app.WaitFor("id:diff-file-alpha.go >> id:diff-viewer", 10*time.Second)
	app.WaitFor("id:diff-file-beta.go >> id:diff-viewer", 5*time.Second)
	app.WaitFor("id:review-comments", 3*time.Second)

	// 2. j steps to the second file, which the tree selects; k steps back and j forward again.
	treeSelects := func(name string) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool {
			for _, v := range app.QueryMounted("id:diff-file-tree >> state:selected") {
				if v.Props.Label == name {
					return true
				}
			}
			return false
		})
	}
	app.Key("j")
	treeSelects("beta.go")
	app.Key("k")
	treeSelects("alpha.go")
	app.Key("j")
	treeSelects("beta.go")

	// 3. c writes a note on that file; mod+enter saves it from the field.
	app.Key("c")
	app.WaitFor("id:diff-comment-input", 3*time.Second)
	app.Type("id:diff-comment-input", "Name the doubling factor.")
	app.Key("mod+enter")
	app.WaitForGone("id:diff-comment-input", 3*time.Second)
	var note protocol.ReviewNote
	app.WaitUntil(5*time.Second, func() bool {
		u, err := cl.ListReviewNotes(ctx, wsID)
		if err != nil || len(u.Notes) != 1 {
			return false
		}
		note = u.Notes[0]
		return true
	})
	if note.File != "beta.go" || note.Body != "Name the doubling factor." {
		t.Fatalf("written note: %+v", note)
	}
	app.WaitFor("id:review-comments >> id:review-comment-"+note.ID, 3*time.Second)
	if mark := app.Find("id:review-comment-mark-" + note.ID).Text; mark != "●" {
		t.Fatalf("note mark %q, want ●", mark)
	}

	// 5. The pull request's threads show among the notes with ◆, and leave under the Local filter.
	app.WaitFor("id:review-comments >> id:review-comment-PRRT_1", 10*time.Second)
	if mark := app.Find("id:review-comment-mark-PRRT_1").Text; mark != "◆" {
		t.Fatalf("thread mark %q, want ◆", mark)
	}
	// The send button shows its key after its label, as the button's shortcut, which the label ellipsizes before.
	app.WaitFor("id:btn-send-review-shortcut", 3*time.Second)
	if app.Find("id:btn-send-review-shortcut").Text == "" {
		t.Fatal("the send button shows no key")
	}
	app.Settle()
	app.Screenshot("review/after-comment-column")
	app.Press("id:review-comments-filter-pr")
	app.WaitForGone("id:review-comment-"+note.ID, 3*time.Second)
	app.WaitFor("id:review-comment-PRRT_2", 3*time.Second)
	app.Settle()
	app.Screenshot("review/after-filter-pr")
	app.Press("id:review-comments-filter-local")
	app.WaitForGone("id:review-comment-PRRT_1", 3*time.Second)
	app.WaitFor("id:review-comment-"+note.ID, 3*time.Second)

	// 6. → composer adds the note to the session's composer as a chip naming its file and line, which Chat shows and which can be removed.
	app.Press("id:review-comment-quote-" + note.ID)
	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:pane-chat", 3*time.Second)
	app.WaitFor("id:composer-context-attachment-review_comment >> text:beta.go:1", 3*time.Second)
	if got := app.Find("id:session-composer-input").Text; got != "" {
		t.Fatalf("the comment went into the draft as text: %q", got)
	}
	app.Press("id:composer-context-attachment-review_comment >> role:button")
	app.WaitForGone("id:composer-context-attachment-review_comment", 3*time.Second)

	// 4. mod+enter sends the listed open comments to the session on screen.
	app.Key("mod+alt+4")
	app.WaitFor("id:review-comment-"+note.ID, 5*time.Second)
	app.Key("mod+enter")
	app.WaitFor("id:pane-chat", 3*time.Second)
	var sent string
	app.WaitUntil(10*time.Second, func() bool {
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID, Direction: protocol.TimelineDirectionTail, Limit: 50})
		if err != nil {
			return false
		}
		for _, r := range page.Rows {
			if r.Item.Type == protocol.TimelineUserMessage && strings.Contains(r.Item.Text, "inline code review comments") {
				sent = r.Item.Text
			}
		}
		return sent != ""
	})
	if !strings.Contains(sent, "`beta.go:1`: Name the doubling factor.") {
		t.Fatalf("sent review:\n%s", sent)
	}
	app.WaitUntil(5*time.Second, func() bool {
		u, err := cl.ListReviewNotes(ctx, wsID)
		return err == nil && len(u.Notes) == 1 && !u.Notes[0].SentAt.IsZero()
	})
}

// ReviewThreadsMovedToReview covers the PR pane's thread line: the card counts the open review threads and opens the Review pane's comment column on them.
func ReviewThreadsMovedToReview(t *testing.T) {
	fakePRLoopGitHubCLI(t, t.TempDir())
	app, d := fixture.StartTestApp(t, 1440, 900)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	demoDir := fixture.DemoWorkspaceCwd(t, d)
	originDir := filepath.Join(t.TempDir(), "origin.git")
	fixture.RunGitT(t, demoDir, "init", "--bare", "-b", "main", originDir)
	fixture.RunGitT(t, demoDir, "remote", "add", "origin", originDir)
	fixture.RunGitT(t, demoDir, "push", "origin", "main")

	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.Press("id:git-new-branch-btn")
	app.Type("id:git-new-branch-input", "feat/pr-demo")
	app.Key("enter")
	app.WaitFor("text:Polish onboarding flow", 8*time.Second)
	app.WaitFor("id:git-pr-threads-review", 10*time.Second)
	app.WaitFor("text:2 unresolved threads → Review", 3*time.Second)
	app.Settle()
	app.Screenshot("review/after-git-threads")

	app.Press("id:git-pr-threads-review")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.WaitFor("id:review-comments >> id:review-comment-PRRT_1", 5*time.Second)
	if !app.Find("id:review-comments-filter-pr").Props.Pressed {
		t.Fatal("the column did not open on the PR filter")
	}
}
