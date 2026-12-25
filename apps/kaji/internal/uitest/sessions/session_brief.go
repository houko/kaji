//go:build !js

package sessions

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const briefPrompt = "Check each claim in the release notes against the diff. Do not edit files."

// SessionBrief opens a subagent and reads what it was told at its start, on a desktop and on a phone.
func SessionBrief(t *testing.T) {
	const wait = 6 * time.Second
	subagent := func(t *testing.T, cl *client.Client, root protocol.SessionSnapshot) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		child, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: root.WorkspaceID, Cwd: root.Cwd, Config: protocol.SessionConfig{
			Provider: "demo", ParentSessionID: root.ID, Title: "Review release notes", SystemPrompt: briefPrompt,
			McpServers: map[string]protocol.McpServerConfig{"docs": {Type: "http", URL: "https://example.com/mcp"}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "Summarize the release notes"}); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitForFinish(ctx, child.ID, 15000); err != nil {
			t.Fatal(err)
		}
		return child.ID
	}
	shown := func(app *nsgotest.App, scope string) {
		app.WaitFor(scope+" >> text:Check each claim", wait)
		app.WaitFor(scope+" >> text:docs", wait)
		app.WaitFor(scope+" >> text:CLAUDE.md", wait)
		app.Settle()
	}

	t.Run("desktop", func(t *testing.T) {
		app, cl, root := fixture.StartApprovalsTestApp(t, fixture.FocusingViews())
		if app.Exists("id:task-basis") {
			t.Error("a session the user started without rules or a profile offers its instructions")
		}
		child := subagent(t, cl, root)
		app.WaitFor("id:task-row-session-"+child, wait)
		app.Press("id:task-row-session-" + child)
		app.WaitFor("id:subagent-parent-callout", wait)
		app.WaitFor("id:task-basis", wait)
		app.Press("id:task-basis")
		shown(app, "id:task-basis-content")
		app.Screenshot("session-brief/desktop")
	})
	t.Run("phone", func(t *testing.T) {
		app, cl, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
		child := subagent(t, cl, *ws.Session)
		fixture.PressMobileTab(app, "tab-spaces")
		fixture.RevealRow(app, ws.Workspace.ID)
		app.Press("id:ws-row-" + ws.Workspace.ID)
		app.WaitFor("id:thread-beside", wait)
		app.Press("id:thread-beside")
		app.WaitFor("id:subagent-open-"+child, wait)
		app.Press("id:subagent-open-" + child)
		app.WaitFor("id:task-basis", wait)
		app.Press("id:task-basis")
		shown(app, "id:thread-rules")
		app.Screenshot("session-brief/phone")
	})
}
