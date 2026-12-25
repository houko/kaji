//go:build !js

package chat

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MessageActions covers what can be done with a message the user sent: its time and actions show while the pointer is on it without moving it, it can be changed in the composer, whose draft comes back, and sending puts it in the place of the old one. An earlier message asks before it is sent again.
func MessageActions(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 1000)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "message-actions-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Harbor", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Harbor notes"}, InitialPrompt: "Describe the harbor"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.WaitSessionIdle(t, ctx, cl, res.Session.ID)
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: res.Session.ID, Text: "Describe the fery"}); err != nil {
		t.Fatal(err)
	}
	fixture.WaitSessionIdle(t, ctx, cl, res.Session.ID)
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)

	const typo, harbor, input = "id:user-message >> text:Describe the fery", "id:user-message >> text:Describe the harbor", "id:session-composer-input"
	app.WaitFor(typo, 10*time.Second)
	app.Type(input, "And the lighthouse?")
	app.Settle()
	before := app.Find(typo).WindowFrame()
	app.Hover(typo)
	app.WaitFor("id:sent-time", 3*time.Second)
	app.Advance(time.Second)
	app.Settle()
	app.Screenshot("message-actions/hover")
	if now := app.Find(typo).WindowFrame(); now != before {
		t.Fatalf("the actions move the message from %v to %v", before, now)
	}
	app.Press("id:sent-copy")
	if app.Clipboard != "Describe the fery" {
		t.Fatalf("copied %q", app.Clipboard)
	}

	app.RightClick(typo)
	app.Press("id:message-edit")
	app.WaitFor("id:message-editing", 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return app.Find(input).Text == "Describe the fery" })
	app.Settle()
	app.Screenshot("message-actions/editing")
	app.Press("id:message-edit-cancel")
	app.WaitUntil(3*time.Second, func() bool { return app.Find(input).Text == "And the lighthouse?" })

	app.RightClick(typo)
	app.Press("id:message-edit")
	app.WaitFor("id:message-editing", 3*time.Second)
	app.Clear(input)
	app.Type(input, "Describe the ferry")
	app.Key("enter")
	app.WaitFor("id:user-message >> text:Describe the ferry", 15*time.Second)
	app.WaitForGone(typo, 5*time.Second)
	if got := app.Find(input).Text; got != "And the lighthouse?" {
		t.Fatalf("after the edit the composer holds %q", got)
	}
	fixture.WaitSessionIdle(t, ctx, cl, res.Session.ID)
	app.Settle()

	app.RightClick(harbor)
	app.Press("id:message-resend")
	app.WaitFor("id:resend-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("message-actions/asks")
	app.Press("id:resend-confirm")
	app.WaitForGone("id:user-message >> text:Describe the ferry", 15*time.Second)
	app.WaitUntil(15*time.Second, func() bool { return len(app.Query(harbor)) == 1 })
}
