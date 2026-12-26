package chat

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ToolPictures looks at the screenshots an agent took: small beside the call that took them, and large in the viewer.
func ToolPictures(t *testing.T) {
	t.Run("desktop", func(t *testing.T) {
		app, d := fixture.StartTestApp(t, 1280, 900)
		app.WaitFor("id:welcome-start-demo", 3*time.Second)
		ws := screenshotConversation(t, fixture.DialTestDaemon(t, d))
		fixture.RevealRow(app, ws)
		app.Press("id:ws-row-" + ws)
		app.WaitFor("id:session-conversation >> id:turn-summary", 10*time.Second)
		app.Press("id:session-conversation >> id:turn-summary")
		app.Settle()
		if !app.Exists("id:tool-picture") {
			app.Press("id:session-conversation >> id:tool-group >> nth=0")
		}
		app.WaitFor("id:tool-picture >> nth=1 >> role:image", 5*time.Second)
		app.ScrollIntoView("id:tool-picture >> nth=1")
		app.Settle()
		app.Screenshot("tool-pictures/desktop")
		app.Press("id:tool-picture >> nth=0")
		app.WaitFor("id:picture-viewer >> text:1 / 2", 5*time.Second)
		app.WaitFor("id:picture-scale", 5*time.Second)
		app.Key("right")
		app.WaitFor("id:picture-viewer >> text:2 / 2", 3*time.Second)
		app.Key("escape")
		app.WaitForGone("id:picture-viewer", 3*time.Second)
	})
	t.Run("phone", func(t *testing.T) {
		app, cl, _ := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
		ws := screenshotConversation(t, cl)
		fixture.PressMobileTab(app, "tab-spaces")
		fixture.RevealRow(app, ws)
		app.Press("id:ws-row-" + ws)
		app.WaitFor("id:thread-steps", 10*time.Second)
		app.Press("id:thread-steps")
		app.WaitFor("id:thread-steps-sheet >> id:tool-picture >> nth=1 >> role:image", 5*time.Second)
		app.Settle()
		app.Screenshot("tool-pictures/phone")
		app.Press("id:thread-steps-sheet >> id:tool-picture >> nth=1")
		app.WaitFor("id:picture-viewer >> text:2 / 2", 5*time.Second)
		app.Press("id:picture-close")
		app.WaitForGone("id:picture-viewer", 3*time.Second)
	})
}

// screenshotConversation makes a conversation in which the agent took two screenshots. It returns its workspace.
func screenshotConversation(t *testing.T, cl *client.Client) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "screenshots-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Landing page", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Landing page"}})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: res.Session.ID, Text: "Take screenshots of the page on a computer and on a phone."}); err != nil {
		t.Fatal(err)
	}
	fixture.WaitSessionIdle(t, ctx, cl, res.Session.ID)
	return res.Workspace.ID
}
