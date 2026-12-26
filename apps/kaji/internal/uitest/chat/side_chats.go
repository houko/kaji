//go:build !js

package chat

import (
	"context"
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

// SideChats lists the daemon's side chats, archived ones included.
func sideChats(t *testing.T, cl *client.Client) []protocol.SessionSnapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	all, err := cl.ListSessions(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	var out []protocol.SessionSnapshot
	for _, a := range all {
		if a.SideChatOf != "" {
			out = append(out, a)
		}
	}
	return out
}

// SideChats covers side chats: /btw opens one beside the session without adding a session tab or a subagent, Add to chat brings its answer into the parent's composer as a chip, the parent lists it in a composer track, and closing an empty side chat deletes it.
func SideChats(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, nsgotest.Size(1440, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Storage(map[string]string{
		"kaji.language": `{"version":0,"value":"en"}`,
	}))
	fixture.OpenJournal(app)
	cl := fixture.DialTestDaemon(t, d)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	// The session tabs and the chat header's ⋯ are in the tools, so the check that a side chat gets no session tab looks at a shown strip.
	fixture.ShowTools(app)

	// 1. /btw opens the side chat in the split pane and sends the question there.
	app.Type("id:session-composer", "/btw Which files did you inspect?")
	app.Key("enter")
	app.WaitFor("id:split-pane-host >> id:pane-side-chat", 5*time.Second)
	app.WaitFor("id:side-chat-conversation >> text:Which files did you inspect? >> nth=0", 5*time.Second)
	app.WaitFor("id:side-chat-conversation >> text:/Analysis for/ >> nth=0", 10*time.Second)
	var side protocol.SessionSnapshot
	app.WaitUntil(5*time.Second, func() bool {
		list := sideChats(t, cl)
		if len(list) == 1 {
			side = list[0]
		}
		return len(list) == 1
	})
	if side.ID == "" || side.ParentSessionID != side.SideChatOf {
		t.Fatalf("unexpected side chat: %+v", side)
	}

	// It is neither a session tab nor a subagent; the parent lists it in its own track.
	if app.Exists("id:session-tab-" + side.ID) {
		t.Fatal("the side chat got a session tab")
	}
	if app.Exists("id:track-pill-subagents") {
		t.Fatal("the side chat is listed as a subagent")
	}
	app.WaitFor("id:track-pill-side-chats", 3*time.Second)
	app.Settle()
	app.Screenshot("side-chats/01-side-pane")

	// It only reads until the switch under its message box allows more, for this side chat alone.
	readOnly := func(want bool) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool {
			list := sideChats(t, cl)
			return len(list) == 1 && list[0].ReadOnly == want
		})
	}
	readOnly(true)
	app.Press("id:side-chat-allow-changes")
	readOnly(false)
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:side-chat-allow-changes").Props.Checked })
	app.Settle()
	app.Screenshot("side-chats/01b-may-change")
	app.Press("id:side-chat-allow-changes")
	readOnly(true)

	// 2. Add to chat, enabled once the answer has finished streaming, puts it into the parent's composer as a quoted chip.
	app.WaitUntil(10*time.Second, func() bool { return app.Enabled("id:side-chat-add-to-chat") })
	app.Press("id:side-chat-add-to-chat")
	app.WaitFor("id:session-composer >> id:composer-context-attachment-side_chat_result", 3*time.Second)
	app.Settle()
	app.Screenshot("side-chats/02-add-to-chat")

	// 3. Closing a side chat that got a question keeps it under its parent, where it opens again.
	app.Press("id:side-chat-close")
	app.WaitForGone("id:pane-side-chat", 3*time.Second)
	app.Press("id:track-pill-side-chats")
	app.WaitFor("id:side-chat-row-"+side.ID, 3*time.Second)
	app.Settle()
	app.Screenshot("side-chats/03-side-chats-track")
	app.Press("id:side-chat-row-" + side.ID)
	app.WaitFor("id:pane-side-chat", 3*time.Second)
	app.Press("id:side-chat-close")
	app.WaitForGone("id:pane-side-chat", 3*time.Second)
	if n := len(sideChats(t, cl)); n != 1 {
		t.Fatalf("closing a used side chat changed the side chats to %d", n)
	}

	// 4. An empty side chat from the header waits for a question; closing it unused deletes it.
	app.Press("id:chat-more")
	app.Press("id:chat-more-side-chat")
	app.WaitFor("id:pane-side-chat", 5*time.Second)
	app.WaitFor("text:Ask a quick question while the session keeps working.", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return len(sideChats(t, cl)) == 2 })
	app.Press("id:side-chat-close")
	app.WaitForGone("id:pane-side-chat", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return len(sideChats(t, cl)) == 1 })
	if n := len(sideChats(t, cl)); n != 1 {
		t.Fatalf("closing an unused side chat left %d side chats", n)
	}
}
