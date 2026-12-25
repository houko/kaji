//go:build !js

package gitops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReviewSessionChecksVisualAcceptance covers the review session: /review starts a separate reviewer that shows a progress chip, its findings arrive as review notes through add_review_note and finish_review, the findings card offers Open in diff, where the notes carry the reviewer as author, the diff's Review menu lists the repository's checks, and Send to session delivers the findings and archives the reviewer.
func ReviewSessionChecksVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })

	// A short neutral path keeps the machine's temp directory out of screenshots.
	repo, err := os.MkdirTemp("/tmp", "review-session-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	const before = "package app\n\nfunc Total(items []int) int {\n\treturn 0\n}\n"
	const after = "package app\n\n// Total sums the items.\nfunc Total(items []int) int {\n\tsum := 0\n\tfor i := 0; i <= len(items); i++ {\n\t\tsum += items[i]\n\t}\n\treturn sum\n}\n"
	fixture.RunGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".agents", "checks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".agents", "checks", "bounds.md"), []byte("---\nname: bounds\ndescription: Index and slice bounds\nseverity: error\nglobs: \"*.go\"\n---\nFlag loops and slicing that can read past the end of a slice.\n"), 0o644); err != nil {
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
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Totals"},
		InitialPrompt:  "Summarize this workspace",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	wsID, sessionID := res.Workspace.ID, res.Session.ID
	if _, err := cl.WaitForFinish(ctx, sessionID, 20000); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:ws-row-"+wsID, 5*time.Second)
	app.Press("id:ws-row-" + wsID)
	app.WaitFor("id:session-composer", 5*time.Second)

	// /review starts a reviewer beside the session; the mock reviewer keeps working while its focus says to hang, so the progress chip stays up.
	app.Type("id:session-composer", "/review hang forever")
	app.Key("enter")
	app.WaitFor("id:review-progress", 5*time.Second)
	var run protocol.ReviewRun
	app.WaitUntil(5*time.Second, func() bool {
		runs, err := cl.ListReviews(ctx, wsID)
		if err != nil || len(runs) == 0 {
			return false
		}
		run = runs[0]
		return true
	})
	if run.SessionID != sessionID || run.Status != protocol.ReviewStatusRunning || !strings.Contains(strings.Join(run.Checks, ","), "bounds") {
		t.Fatalf("review run: %+v", run)
	}
	reviewer, err := cl.GetSession(ctx, run.ReviewerSessionID)
	if err != nil || reviewer.ParentSessionID != sessionID || reviewer.Mode != "plan" {
		t.Fatalf("reviewer: %+v %v", reviewer, err)
	}
	app.Settle()
	app.Screenshot("review-session-checks/progress")

	// The reviewer's findings, written through the Kaji MCP tools as a client outside any session naming the review.
	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "review-test", Version: "1"}, nil).Connect(ctx, &sdkmcp.StreamableClientTransport{Endpoint: "http://" + d.Addr() + "/mcp/sessions"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	call := func(name string, args map[string]any) {
		t.Helper()
		out, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || out.IsError {
			t.Fatalf("%s: %+v %v", name, out, err)
		}
	}
	call("add_review_note", map[string]any{"reviewId": run.ID, "path": "app.go", "startLine": 6, "body": "The loop reads items[len(items)]: use i < len(items).", "check": "bounds"})
	call("add_review_note", map[string]any{"reviewId": run.ID, "path": "app.go", "startLine": 3, "body": "Say what Total returns for an empty slice.", "severity": "info", "check": "general"})
	app.WaitUntil(5*time.Second, func() bool {
		return app.Find("id:review-progress-text").Text == "Reviewing changes · 2 findings so far"
	})
	call("finish_review", map[string]any{"reviewId": run.ID, "summary": "Total reads past the end of the slice.", "verdict": "changes_requested"})
	if err := cl.AbortSession(ctx, reviewer.ID); err != nil {
		t.Fatal(err)
	}

	// The findings card replaces the chip once the reviewer stops.
	app.WaitFor("id:review-card", 10*time.Second)
	if got := app.Find("id:review-card-text").Text; got != "Review: 2 findings (1 error) · changes requested" {
		t.Fatalf("card text = %q", got)
	}
	app.WaitFor("id:review-send", 3*time.Second)
	app.Settle()
	app.Screenshot("review-session-checks/findings-card")

	// Open in diff shows the notes with the reviewer as their author.
	notes, err := cl.ListReviewNotes(ctx, wsID)
	if err != nil || len(notes.Notes) != 2 {
		t.Fatalf("notes: %+v %v", notes, err)
	}
	bounds := notes.Notes[0]
	if bounds.AuthorSessionID != reviewer.ID || bounds.Severity != protocol.ReviewSeverityError || bounds.AnchorText != "\tfor i := 0; i <= len(items); i++ {" {
		t.Fatalf("bounds note: %+v", bounds)
	}
	app.Press("id:review-open-diff")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.WaitFor("id:review-note-author-"+bounds.ID, 5*time.Second)
	if got := app.Find("id:review-note-author-" + bounds.ID).Text; !strings.Contains(got, "Review: Totals") || !strings.Contains(got, "bounds") {
		t.Fatalf("author = %q", got)
	}
	app.Settle()
	app.Screenshot("review-session-checks/notes-in-diff")

	// The diff's Review menu lists the repository's checks to pick from.
	app.Press("id:btn-review-session")
	app.WaitFor("id:review-check-bounds", 5*time.Second)
	app.WaitFor("id:review-check-general", 3*time.Second)
	app.Press("id:review-check-bounds")
	app.Settle()
	app.Screenshot("review-session-checks/review-menu")
	app.Key("escape")
	app.WaitForGone("id:review-check-bounds", 3*time.Second)

	// Send to session delivers the findings from the reviewer, closes the card and archives the reviewer.
	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:review-send", 5*time.Second)
	app.Press("id:review-send")
	app.WaitForGone("id:review-card", 5*time.Second)
	var sent string
	app.WaitUntil(10*time.Second, func() bool {
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID, Direction: protocol.TimelineDirectionTail, Limit: 50})
		if err != nil {
			return false
		}
		for _, r := range page.Rows {
			// A message from another session is kept as a session_message row carrying its text.
			if d := r.Item.Detail; r.Item.ToolName == "session_message" && d != nil && strings.Contains(d.Output, "Please address these review findings:") {
				sent = d.Output
			}
		}
		return sent != ""
	})
	if !strings.Contains(sent, "`app.go:6 (error, check bounds)`: The loop reads items[len(items)]") {
		t.Fatalf("sent findings:\n%s", sent)
	}
	app.WaitUntil(5*time.Second, func() bool {
		r, err := cl.GetSession(ctx, reviewer.ID)
		return err == nil && r.Archived
	})
}
