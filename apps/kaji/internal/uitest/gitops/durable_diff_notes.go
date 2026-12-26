//go:build !js

package gitops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startDiffNotesApp opens the app on daemon d in English; a second call is the app started again, with nothing kept but what the daemon stores.
func startDiffNotesApp(t *testing.T, d *server.Daemon) *nsgotest.App {
	t.Helper()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, fixture.EnglishStorage(nil), nsgotest.Size(1280, 820), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop))
}

// openDiffNotesWorkspace opens the workspace's diff pane on app.go.
func openDiffNotesWorkspace(app *nsgotest.App, wsID string) {
	app.WaitFor("id:ws-row-"+wsID, 5*time.Second)
	app.Press("id:ws-row-" + wsID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	fixture.ShowDocument(app, "diff")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.WaitFor("id:diff-file-app.go >> id:diff-viewer", 5*time.Second)
}

// DurableDiffNotesVisualAcceptance covers the daemon-kept review notes: 'c' writes one, which waits unsaved while another pane or workspace is on screen, a note from another client shows up live in the diff and the comment column, both come back in an app started again, Resolve collapses one and keeps it out of the next send, the "Send to…" menu sends the rest to the chosen session and marks them sent, and Clear all asks first.
func DurableDiffNotesVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })

	// A short neutral path keeps the machine's temp directory out of screenshots.
	repo, err := os.MkdirTemp("/tmp", "diff-notes-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	const before = "package app\n\nfunc Total(items []int) int {\n\treturn 0\n}\n"
	const after = "package app\n\n// Total sums the items.\nfunc Total(items []int) int {\n\tsum := 0\n\tfor _, v := range items {\n\t\tsum += v\n\t}\n\treturn sum\n}\n"
	fixture.RunGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte(after), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            repo,
		Title:          "Totals",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Reviewer"},
		InitialPrompt:  "Summarize this workspace",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	wsID, sessionID := res.Workspace.ID, res.Session.ID
	if _, err := cl.WaitForFinish(ctx, sessionID, 20000); err != nil {
		t.Fatal(err)
	}
	other, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	notes := func() []protocol.ReviewNote {
		t.Helper()
		u, err := cl.ListReviewNotes(ctx, wsID)
		if err != nil {
			t.Fatal(err)
		}
		return u.Notes
	}

	app := startDiffNotesApp(t, d)
	openDiffNotesWorkspace(app, wsID)

	// In this short window the comments leave the diff its room: without any they are one line, and later that line folds them.
	diffKeepsItsRoom := func(comments int) {
		t.Helper()
		app.Settle()
		app.WaitFor(fmt.Sprintf("id:review-comments >> text:/^%d comment/", comments), 5*time.Second)
		if app.Exists("id:review-comments-list") {
			t.Errorf("the list of %d comments takes the room of the diff", comments)
		}
		if h := app.Find("id:diff-file-stack").Bounds().Size.Height; h < 160 {
			t.Errorf("the diff is %.0f high beside %d comments", h, comments)
		}
		pane, part := app.Find("id:pane-diff").Bounds(), app.Find("id:review-comments").Bounds()
		if part.Origin.Y+part.Size.Height > pane.Origin.Y+pane.Size.Height+.5 {
			t.Errorf("the comments run past the pane: %v in %v", part, pane)
		}
	}
	diffKeepsItsRoom(0)
	app.Screenshot("durable-diff-notes/no-comments")

	// 'c' opens the note composer on the selected file's first line.
	app.Key("c")
	app.WaitFor("id:diff-comment-input", 3*time.Second)
	const written = "Keep the package doc next to the type."
	app.Type("id:diff-comment-input", written)
	// What is not saved yet waits while the chat or another workspace is on screen, which has none of its own.
	kept := func() {
		t.Helper()
		app.WaitFor("id:diff-comment-input", 5*time.Second)
		if got := app.Find("id:diff-comment-input").Text; got != written {
			t.Fatalf("the unfinished note is %q", got)
		}
		app.WaitFor("id:pane-diff >> text:app.go L1", 3*time.Second)
	}
	fixture.ShowDocument(app, "chat")
	app.WaitForGone("id:pane-diff", 3*time.Second)
	fixture.ShowDocument(app, "diff")
	app.WaitFor("id:diff-file-app.go >> id:diff-viewer", 5*time.Second)
	app.Settle()
	app.Screenshot("durable-diff-notes/draft-kept")
	kept()
	app.Press("id:ws-row-" + other.Workspace.ID)
	app.WaitForGone("id:diff-comment-input", 5*time.Second)
	openDiffNotesWorkspace(app, wsID)
	kept()
	app.Press("id:diff-comment-save")
	app.WaitForGone("id:diff-comment-input", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return len(notes()) == 1 })
	first := notes()[0]
	if first.File != "app.go" || first.StartLine != 0 || first.AnchorText != "package app" {
		t.Fatalf("written note: %+v", first)
	}
	app.WaitFor("id:review-note-"+first.ID, 5*time.Second)

	// Another client's note on a range arrives without a refresh.
	added, err := cl.UpsertReviewNotes(ctx, wsID, []protocol.ReviewNote{{
		File: "app.go", StartLine: 4, EndLine: 7, Body: "Use a range-over-func helper instead of the manual loop.",
		AnchorText: protocol.ReviewNoteAnchor(after, 4, 7),
	}})
	if err != nil || len(added.Notes) != 2 {
		t.Fatalf("second note: %+v %v", added, err)
	}
	second := added.Notes[1]
	app.WaitFor("id:review-note-"+second.ID, 5*time.Second)
	app.Settle()
	app.Screenshot("durable-diff-notes/note-cards")

	// The line of the comments unfolds the list of both, by line, and folds it again.
	diffKeepsItsRoom(2)
	app.Screenshot("durable-diff-notes/folded")
	app.Press("id:review-comments-fold")
	app.WaitFor("id:review-comments >> id:review-comment-"+second.ID, 3*time.Second)
	app.Press("id:review-comments-fold")
	app.WaitForGone("id:review-comments-list", 3*time.Second)
	app.Press("id:review-comments-fold")
	app.WaitFor("id:review-comments >> id:review-comment-"+second.ID, 3*time.Second)
	app.Settle()
	app.Screenshot("durable-diff-notes/notes-list")

	// An app started again shows both notes, from the daemon.
	again := startDiffNotesApp(t, d)
	openDiffNotesWorkspace(again, wsID)
	again.WaitFor("id:review-note-"+first.ID, 5*time.Second)
	again.WaitFor("id:review-note-"+second.ID, 5*time.Second)

	// Resolve collapses the first note, in the other app too.
	again.Press("id:review-note-resolve-" + first.ID)
	again.WaitFor("id:review-note-resolved-"+first.ID, 5*time.Second)
	app.WaitFor("id:review-note-resolved-"+first.ID, 5*time.Second)

	// The send menu lists the workspace's session and a new one; the open note goes to the session.
	again.Press("id:btn-send-review-to")
	again.WaitFor("id:review-send-session-"+sessionID, 3*time.Second)
	again.WaitFor("id:review-send-new-session", 3*time.Second)
	again.Settle()
	again.Screenshot("durable-diff-notes/send-menu")
	again.Press("id:review-send-session-" + sessionID)
	again.WaitFor("id:pane-chat", 3*time.Second)
	var sent string
	again.WaitUntil(10*time.Second, func() bool {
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
	if !strings.Contains(sent, "`app.go:5-8`: Use a range-over-func helper") || strings.Contains(sent, "package doc") {
		t.Fatalf("sent review:\n%s", sent)
	}
	again.WaitUntil(5*time.Second, func() bool {
		ns := notes()
		return len(ns) == 2 && ns[0].SentAt.IsZero() && !ns[1].SentAt.IsZero() && !ns[1].Resolved
	})

	// The sent note stays pinned with its Sent mark.
	again.Press("id:tab-diff")
	again.WaitFor("id:review-note-"+second.ID, 5*time.Second)
	again.Settle()
	again.Screenshot("durable-diff-notes/sent-and-resolved")

	// Clear all asks before deleting every note.
	again.Press("id:review-notes-clear")
	again.WaitFor("id:review-notes-clear-dialog", 3*time.Second)
	again.Settle()
	again.Screenshot("durable-diff-notes/clear-confirm")
	again.Press("id:review-notes-clear-confirm")
	again.WaitForGone("id:review-comment-"+second.ID, 5*time.Second)
	app.WaitForGone("id:review-comment-"+second.ID, 5*time.Second)
	if ns := notes(); len(ns) != 0 {
		t.Fatalf("notes after clear: %+v", ns)
	}
}
