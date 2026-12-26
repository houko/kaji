//go:build !js

package chat

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// UnreadLine covers a session that works on while another one is on screen: opened again, its conversation has a line below the prompt that went in meanwhile and above the work and the answer, which stays there through a next turn, and is gone the next time the session opens without news.
func UnreadLine(t *testing.T) {
	finish := make(chan struct{})
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{longTurns{providers.NewMockProvider(), finish}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.Root{App: state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "unread-line-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	config := func(title string) protocol.SessionConfig {
		return protocol.SessionConfig{Provider: "long-turns", Title: title}
	}
	first := config("Speed up the import")
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Faster import", InitialSession: &first, InitialPrompt: "Parsing"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	session := res.Session.ID
	other, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: res.Workspace.ID, Cwd: dir, Config: config("Review the import")})
	if err != nil {
		t.Fatal(err)
	}
	// turn lets the turn of prompt answer, after sending it when send holds.
	turn := func(prompt string, send bool) {
		t.Helper()
		if send {
			if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: session, Text: prompt}); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case finish <- struct{}{}:
		case <-time.After(20 * time.Second):
			t.Fatal("no turn waits to finish")
		}
		if _, err := cl.WaitForFinish(ctx, session, 20000); err != nil {
			t.Fatal(err)
		}
	}
	const chat = "id:session-conversation"
	open := func(id, text string) {
		t.Helper()
		app.WaitFor("id:session-tab-"+id, 10*time.Second)
		app.Press("id:session-tab-" + id)
		if text != "" {
			app.WaitFor(chat+" >> text:"+text, 10*time.Second)
		}
		app.Settle()
	}
	y := func(selector string) core.Points { return app.Find(chat + " >> " + selector).WindowFrame().Origin.Y }
	below := func(when string) {
		t.Helper()
		if n := len(app.Query("id:unread-line")); n != 1 {
			t.Fatalf("%s: %d lines, want one", when, n)
		}
		if line := y("id:unread-line"); y("text:/^Writing$/") > line || y("text:Writing is done.") < line {
			t.Fatalf("%s: the line stands at %v, the prompt at %v and the answer at %v", when, line, y("text:/^Writing$/"), y("text:Writing is done."))
		}
		if v := app.Find(chat).Children[0]; v.Offset.Y+v.Frame.Size.Height < v.Content.Height-2 {
			t.Fatalf("%s: the transcript does not rest at its end", when)
		}
	}

	turn("Parsing", false)
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	open(session, "Parsing is done.")
	if app.Exists("id:unread-line") {
		t.Fatal("a conversation opened for the first time has a line")
	}
	open(other.ID, "")
	turn("Writing", true)
	open(session, "Writing is done.")
	app.Screenshot("unread-line/opened-with-news")
	below("opened with news")

	turn("Indexing", true)
	app.WaitFor(chat+" >> text:Indexing is done.", 10*time.Second)
	app.Settle()
	below("after a turn on screen")

	open(other.ID, "")
	open(session, "Indexing is done.")
	if app.Exists("id:unread-line") {
		t.Fatal("the session has nothing new and still a line")
	}
}
