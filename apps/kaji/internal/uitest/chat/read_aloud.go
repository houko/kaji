package chat

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReadAloud has a reply read aloud, stops it, goes on to another reply and leaves the conversation, on a computer and on a phone.
func ReadAloud(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("a device would speak out loud")
	}
	t.Run("desktop", func(t *testing.T) {
		// Both turns fit into this window, with the buttons of their replies.
		app, d := fixture.StartTestApp(t, 1280, 2600, nsgotest.Environment(core.Environment{Locale: "en", Speak: true}))
		app.WaitFor("id:welcome-start-demo", 3*time.Second)
		ws := twoReplies(t, fixture.DialTestDaemon(t, d))
		fixture.RevealRow(app, ws)
		app.Press("id:ws-row-" + ws)
		app.WaitUntil(10*time.Second, func() bool { return len(app.Query("id:reply-read")) == 2 })
		app.Settle()
		app.Press("id:reply-read >> nth=0")
		app.WaitFor("id:reply-read-stop", 3*time.Second)
		if app.Speaking() == nil {
			t.Fatal("nothing is said")
		}
		app.Settle()
		app.Press("id:reply-read-stop")
		app.WaitUntil(3*time.Second, func() bool { return len(app.Query("id:reply-read")) == 2 })
		if app.Speaking() != nil {
			t.Fatal("the voice goes on after the press that stops it")
		}

		app.Press("id:reply-read >> nth=0")
		app.WaitFor("id:reply-read-stop", 3*time.Second)
		first := app.Speaking()
		// The first reply has the button that stops now, so the one left is the second's.
		app.Press("id:reply-read")
		app.WaitUntil(3*time.Second, func() bool { return app.Speaking() != nil && app.Speaking() != first })
		if first == nil || !first.Stopped || len(app.Query("id:reply-read-stop")) != 1 {
			t.Fatalf("with the second reply being read, the first is %+v", first)
		}
		app.Settle()
		app.Press("id:nav-home")
		app.WaitUntil(3*time.Second, func() bool { return app.Speaking() == nil })
	})
	t.Run("phone", func(t *testing.T) {
		app, cl, _ := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
		app.SetEnvironment(core.Environment{Locale: "en", Idiom: core.IdiomPhone, Speak: true})
		ws := twoReplies(t, cl)
		fixture.PressMobileTab(app, "tab-spaces")
		fixture.RevealRow(app, ws)
		app.Press("id:ws-row-" + ws)
		app.WaitFor("id:assistant-message >> nth=1", 10*time.Second)
		app.Settle()
		for i, speaks := range []bool{true, false, true} {
			app.LongPress("id:assistant-message >> nth=0")
			app.WaitFor("id:message-speak", 3*time.Second)
			app.Settle()
			app.Press("id:message-speak")
			app.WaitForGone("id:message-speak", 3*time.Second)
			if got := app.Speaking() != nil; got != speaks {
				t.Fatalf("after press %d it speaks: %v, want %v", i+1, got, speaks)
			}
		}
		app.Press("id:btn-mobile-back")
		app.WaitUntil(3*time.Second, func() bool { return app.Speaking() == nil })
	})
}

// twoReplies makes a conversation with two finished turns and returns its workspace.
func twoReplies(t *testing.T, cl *client.Client) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dir := filepath.Join(t.TempDir(), "harbor")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Ferry times", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Ferry times"}, InitialPrompt: "When does the ferry leave?"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.WaitSessionIdle(t, ctx, cl, res.Session.ID)
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: res.Session.ID, Text: "And the one after it?"}); err != nil {
		t.Fatal(err)
	}
	fixture.WaitSessionIdle(t, ctx, cl, res.Session.ID)
	return res.Workspace.ID
}
