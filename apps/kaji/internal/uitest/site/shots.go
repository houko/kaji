//go:build !js

// Package site captures the product images of the website (apps/site) from the running app, with scripted sessions and a sample project. It contacts no account.
package site

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wait is generous because the images are often taken on a machine that is also compiling.
const wait = 90 * time.Second

const (
	askLimit   = "Limit the public API to 60 requests a minute for each key. When the tests pass, ask Codex to review it."
	askReview  = "Review the new rate limiter. Look for races and for ways around it."
	askNotes   = "Write the upgrade note for API customers."
	askMeasure = "Measure how much the limiter slows a request down."
)

// scripted plays a coding agent from a fixed script, under that session's provider ID so the app shows its name and logo.
type scripted struct {
	*providers.MockProvider
	id, label string
}

func (p scripted) ID() string { return p.id }

func (p scripted) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.MockProvider.Snapshot(ctx)
	s.Provider, s.Label, s.Description = p.id, p.label, ""
	s.Models[0].Provider, s.Models[0].Label = p.id, "Default model"
	return s
}

func (p scripted) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	call := 0
	tool := func(name string, d protocol.ToolCallDetail) {
		call++
		time.Sleep(600 * time.Millisecond) // The images show how long a turn took.
		id := r.TurnID + "-" + string(rune('a'+call))
		sink.OnToolCallStart(id, name, &d)
		sink.OnToolCallUpdate(id, protocol.ToolCallCompleted, &d)
	}
	shell := func(command, output string) {
		zero := 0
		tool("Bash", protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command, Output: output, ExitCode: &zero})
	}
	var text string
	switch r.Prompt {
	case askLimit:
		tool("Read", protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "internal/api/router.go", Content: routerBefore})
		for path, content := range map[string]string{"internal/api/router.go": routerAfter, "internal/api/ratelimit.go": limiter, "internal/api/ratelimit_test.go": limiterTest} {
			if err := os.WriteFile(filepath.Join(r.Cwd, path), []byte(content), 0o644); err != nil {
				return providers.TurnResult{}, err
			}
		}
		tool("Write", protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: "internal/api/ratelimit.go", Content: limiter})
		tool("Edit", protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "internal/api/router.go", OldString: "return mux", NewString: "return NewLimiter(60, time.Minute).Wrap(mux)"})
		shell("go test ./...", "ok  \tstorefront/internal/api\t0.412s")
		text = "Every API key now gets **60 requests a minute**. After that the API answers `429` with a `Retry-After` header.\n\n- `ratelimit.go` counts requests for each key.\n- `router.go` puts the limiter in front of every public route.\n- The tests cover the limit, the reset and two keys at once.\n\nAll tests pass. I asked Codex to review it."
	case askReview:
		shell("go test -race ./internal/api", "ok  \tstorefront/internal/api\t1.208s")
		text = "I found one problem.\n\n**Old keys are never removed.** `Limiter.seen` grows with every new API key. Delete a key's entry once its minute has passed.\n\nThe race detector found nothing, and I saw no way around the limit."
	case askNotes:
		tool("Write", protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: "docs/upgrade.md", Content: "# Upgrade note\n"})
		text = "The note is in `docs/upgrade.md`."
	case askMeasure:
		req := protocol.SessionPermissionRequest{ID: "perm-" + r.TurnID, SessionID: r.SessionID, ToolName: "Bash", Title: "Run the benchmark", Description: "Compare response times with and without the limiter", Command: "go test -bench=Router -count=5 ./internal/api", CreatedAt: time.Now().UTC()}
		if _, err := r.AskPermissionDetailed(ctx, req); err != nil {
			return providers.TurnResult{}, err
		}
		text = "The limiter adds less than a microsecond."
	default:
		<-ctx.Done()
		return providers.TurnResult{}, ctx.Err()
	}
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

// Shots takes the images. apps/site/scripts/shots.sh runs it and converts them.
func Shots(t *testing.T) {
	if os.Getenv("KAJI_SITE_SHOTS") == "" {
		t.Skip("set KAJI_SITE_SHOTS=1 to capture the website's images")
	}
	session := func(id, label string) providers.Provider {
		return scripted{providers.NewMockProvider(), id, label}
	}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{
		session("claude", "Claude Code"), session("codex", "Codex"), session("gemini", "Gemini CLI"), session("opencode", "OpenCode"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)

	// A short neutral path keeps the machine's temp directory out of the images.
	parent, err := os.MkdirTemp("/tmp", "kaji-site-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(parent) })
	repo := filepath.Join(parent, "storefront")
	for path, content := range map[string]string{
		"go.mod": "module storefront\n\ngo 1.27\n", "README.md": "# Storefront\n", "cmd/server/main.go": "package main\n\nfunc main() {}\n",
		"internal/api/router.go": routerBefore, "internal/api/orders.go": "package api\n", "docs/api.md": "# API\n",
	} {
		full := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fixture.RunGitT(t, repo, "init", "-b", "main")
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "Start the storefront API")
	fixture.RunGitT(t, repo, "switch", "-c", "feat/rate-limit")

	project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo, Name: "storefront"})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: project.ID, Cwd: repo, Title: "Limit API requests"})
	if err != nil {
		t.Fatal(err)
	}
	start := func(provider, title, prompt, parent string) string {
		t.Helper()
		a, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Cwd: repo, Prompt: prompt, Config: protocol.SessionConfig{Provider: provider, ParentSessionID: parent, Title: title}})
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	finish := func(id string) {
		t.Helper()
		if _, err := cl.WaitForFinish(ctx, id, int(wait/time.Millisecond)); err != nil {
			t.Fatal(err)
		}
	}
	main := start("claude", "Limit API requests", askLimit, "")
	finish(main)
	review := start("codex", "Review the limiter", askReview, main)
	finish(review)
	finish(start("gemini", "Write the upgrade note", askNotes, main))

	app := fixture.StartShellTestAppOn(t, d, shotsBoot(d), nsgotest.Size(1440, 900), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(app.Dump())
		}
	})
	app.WaitFor("id:ws-row-"+ws.Workspace.ID, wait)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:workspace-surface", wait)
	app.WaitFor("id:task-row-main", wait)
	app.Press("id:task-row-main")
	app.WaitFor("text:/Retry-After/ >> nth=0", wait)
	app.Settle()
	app.Screenshot("site/hero")

	timeline, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: main, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range timeline.Rows {
		if row.Item.EndCheckpointRef != "" {
			chip := "id:turn-diff-chip-" + row.Item.TurnID
			app.WaitFor(chip, wait)
			app.Press(chip)
			break
		}
	}
	app.WaitFor("id:diff-file-internal/api/ratelimit.go", wait)
	app.Settle()
	app.Press("text:Split") // One column fills the narrow pane better than two.
	app.Settle()
	app.Screenshot("site/review")

	app.Press("id:task-row-main")
	app.WaitFor("text:/Retry-After/ >> nth=0", wait)
	measure := start("opencode", "Measure the cost", askMeasure, main)
	app.WaitFor("id:task-row-session-"+measure, wait)
	app.WaitFor("id:task-split-session-"+review, wait)
	app.Press("id:task-split-session-" + review)
	app.WaitFor("id:session-split-title", wait)
	app.WaitFor("text:/Old keys are never removed/ >> nth=0", wait)
	app.Settle()
	app.Screenshot("site/crew")
	app.Press("id:session-split-ungroup")
	app.WaitForGone("id:pane-session-split", wait)

	app.Press("id:task-row-session-" + measure)
	app.WaitFor("id:perm-allow-once", wait)
	app.Settle()
	app.Screenshot("site/control")

	boards, err := cl.ListBoards(ctx, project.ID)
	if err != nil || len(boards) == 0 {
		t.Fatalf("board: %v", err)
	}
	for _, card := range []protocol.BoardCard{
		{Title: "Send receipts in the customer's language", Provider: "claude", Status: protocol.BoardTodo},
		{Title: "Show stock levels on the order page", Provider: "opencode", Status: protocol.BoardTodo},
		{Title: "Update the payment library", Provider: "codex", Status: protocol.BoardTodo},
		{Title: "Speed up product search", Provider: "codex", Status: protocol.BoardInProgress},
		{Title: "Fix rounding in the tax total", Provider: "claude", Status: protocol.BoardInReview},
		{Title: "Remove the old checkout page", Provider: "gemini", Status: protocol.BoardDone},
	} {
		card.BoardID, card.Prompt = boards[0].ID, card.Title
		saved, err := cl.UpsertBoardCard(ctx, card)
		switch {
		case err != nil:
		case card.Status == protocol.BoardInProgress:
			_, err = cl.StartBoardCard(ctx, protocol.BoardCardStartRequest{CardID: saved.ID})
		case card.Status != protocol.BoardTodo:
			_, err = cl.MoveBoardCard(ctx, protocol.BoardCardMoveRequest{CardID: saved.ID, Status: card.Status})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", wait)
	app.Press("id:fleet-tab-kanban")
	app.WaitFor("text:Speed up product search >> nth=0", wait)
	app.Settle()
	app.Screenshot("site/board")
}
