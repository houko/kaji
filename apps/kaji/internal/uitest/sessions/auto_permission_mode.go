//go:build !js

package sessions

import (
	"context"
	"os"
	"path/filepath"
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

// AutoPermissionMode picks the Auto mode from the composer's mode menu, runs a demo turn whose release command no static rule approves while the reviewer model is unusable, and checks that the request reaches the user with the reason and the once-per-session notice, then shows the reviewer model setting.
func AutoPermissionMode(t *testing.T) {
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

	// A reviewer model that is not installed makes every review fail the same way on any machine.
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoReview.Providers = []protocol.MetadataGenerationProvider{{Provider: "reviewer-not-installed"}}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "auto-review-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name": "demo-widgets", "version": "1.2.0"}`+"\n"), 0o644)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Widgets release",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Release helper"},
		InitialPrompt:  "Summarize the package",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	sessionID := res.Session.ID
	if wait, err := cl.WaitForFinish(ctx, sessionID, 20000); err != nil || wait.Session.Status != protocol.SessionStatusIdle {
		t.Fatalf("first turn: %v", err)
	}
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation", 5*time.Second)

	// The mode menu offers Auto between Plan and Full access, each mode with its description.
	app.Press("id:composer-config")
	app.Press("id:composer-mode")
	app.WaitFor("id:composer-mode-auto", 3*time.Second)
	app.WaitFor("text:Approve safe actions, review the rest, ask only when risky", 3*time.Second)
	app.WaitFor("text:Approve every edit and command", 3*time.Second)
	app.Settle()
	app.Screenshot("auto-permission-mode/mode-menu")
	app.Press("id:composer-mode-auto")
	app.WaitForGone("id:composer-mode-auto", 2*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		ag, err := cl.GetSession(ctx, sessionID)
		return err == nil && ag.Mode == protocol.SessionModeAuto
	})

	// The release command needs a review the unusable reviewer cannot give, so it becomes a permission card saying why, with one notice in the chat.
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: sessionID, Text: "Publish the package"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:permission-card", 8*time.Second)
	app.WaitFor("id:permission-card >> text:npm publish --access public", 3*time.Second)
	app.WaitFor("id:perm-auto-review-note >> text:Auto review could not run, so this action needs your confirmation.", 3*time.Second)
	app.WaitFor("id:auto-review-unavailable", 3*time.Second)
	app.Settle()
	app.Screenshot("auto-permission-mode/review-unavailable-card")

	app.Press("id:perm-deny")
	if wait, err := cl.WaitForFinish(ctx, sessionID, 20000); err != nil || wait.Session.Status != protocol.SessionStatusIdle {
		t.Fatalf("denied turn: %v", err)
	}
	app.WaitForGone("id:permission-card", 3*time.Second)

	// A second request in the same session asks again but adds no second notice.
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: sessionID, Text: "Publish it now"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:perm-auto-review-note", 8*time.Second)
	app.Press("id:perm-deny")
	if _, err := cl.WaitForFinish(ctx, sessionID, 20000); err != nil {
		t.Fatal(err)
	}
	tl, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID})
	if err != nil {
		t.Fatal(err)
	}
	notices := 0
	for _, r := range tl.Rows {
		if r.Item.Type == protocol.TimelineAutoReview && r.Item.AutoReview != nil && r.Item.AutoReview.Notice {
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("unavailable notices = %d, want 1", notices)
	}

	// Settings choose the reviewer model; the unusable test model is not a ready provider, so the picker lists the inherited default and ready models.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "models")
	app.WaitFor("id:settings-auto-review-model", 3*time.Second)
	app.WaitFor("id:settings-auto-review >> text:Reviewer model", 3*time.Second)
	app.Settle()
	app.Screenshot("auto-permission-mode/settings-reviewer-model")
}
