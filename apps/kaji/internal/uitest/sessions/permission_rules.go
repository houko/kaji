//go:build !js

package sessions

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
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PermissionRules allows one command for the rest of a session from the permission card, sees the next request of that command pass without a card, and takes the permission back from the composer's menu, after which the card returns.
func PermissionRules(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		core.NewPersisted(cx, "kaji.language", "", core.PersistOptions{}).Set("en")
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	fixture.OpenJournal(app)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "permission-rules-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Widgets release",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Release helper"},
		InitialPrompt:  "Summarize the package",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	id := res.Session.ID
	idle := func() {
		t.Helper()
		if wait, err := cl.WaitForFinish(ctx, id, 20000); err != nil || wait.Session.Status != protocol.SessionStatusIdle {
			t.Fatalf("the turn did not end: %+v %v", wait, err)
		}
	}
	idle()
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation", 5*time.Second)

	send := func(text string) {
		t.Helper()
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: id, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	// The card says what each "always" covers: this command, or everything the tool runs.
	send("Run shell verification with permission")
	app.WaitFor("id:perm-allow-always >> text:Always allow git status", 8*time.Second)
	app.WaitFor("id:perm-allow-always-tool >> text:Always allow any Bash", 3*time.Second)
	app.Settle()
	app.Screenshot("permission-rules/card")
	app.Press("id:perm-allow-always")
	app.WaitForGone("id:permission-card", 5*time.Second)
	idle()

	// The same command no longer waits for the user.
	send("Run shell verification with permission again")
	idle()

	app.Press("id:composer-config")
	app.WaitFor("id:composer-allowed >> text:Always allowed: git status", 5*time.Second)
	app.Press("id:composer-allowed")
	app.WaitFor("text:Ask again", 3*time.Second)
	app.Settle()
	app.Screenshot("permission-rules/allowed-list")
	snap, err := cl.GetSession(ctx, id)
	if err != nil || len(snap.PermissionRules) != 1 {
		t.Fatalf("rules = %+v, %v", snap.PermissionRules, err)
	}
	app.Press("id:composer-allowed-" + snap.PermissionRules[0].ID)
	app.WaitUntil(5*time.Second, func() bool {
		s, err := cl.GetSession(ctx, id)
		return err == nil && len(s.PermissionRules) == 0
	})

	send("Run shell verification with permission once more")
	app.WaitFor("id:permission-card", 8*time.Second)
	app.Press("id:perm-deny")
	idle()
}
