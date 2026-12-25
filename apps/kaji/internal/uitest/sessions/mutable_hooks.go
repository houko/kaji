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
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// promptGuardHooks are the hook scripts of the demo prompt-guard plugin: it adds an instruction to every prompt and refuses deploys, approves read-only git status runs with an extra flag, and observes finished turns.
var promptGuardHooks = map[string]string{
	"session.turn.before": `in=$(cat)
case "$in" in
  *'"text":"deploy'*) echo '{"cancel":true,"reason":"No deploys on Friday"}' ;;
  *) echo '{"appendText":"Run the tests before you answer."}' ;;
esac`,
	"tool.permission.before": `in=$(cat)
case "$in" in
  *'"command":"git status --short"'*) echo '{"decision":"allow","reason":"Read-only git command","updatedInput":{"command":"git status --short --branch"}}' ;;
  *) echo '{"decision":"ask"}' ;;
esac`,
	"session.turn.after": `cat >/dev/null`,
}

const promptGuardManifest = `id: prompt-guard
name: Prompt Guard
version: 0.3.0
description: Team rules for prompts and tool requests
hookPriorities:
  session.turn.before: 50
  tool.permission.before: 20
`

// installPromptGuard installs the prompt-guard plugin and turns plugins on.
func installPromptGuard(t *testing.T, wsURL string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "prompt-guard")
	if err := os.MkdirAll(filepath.Join(dir, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte(promptGuardManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for hook, body := range promptGuardHooks {
		if err := os.WriteFile(filepath.Join(dir, "hooks", hook+".sh"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: wsURL, ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if err := cl.SetPluginsEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.InstallPluginDir(ctx, dir); err != nil {
		t.Fatal(err)
	}
}

// MutableHooks runs the demo agent behind a plugin that approves a tool request and cancels a prompt, checks both decisions are attributed to the plugin on the timeline, that the cancelled message is back in the composer, and that the plugin's detail lists its hooks with their priorities and what they may change.
func MutableHooks(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	installPromptGuard(t, d.WSURL())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	composerText := func() string { return app.Find("id:session-composer-input").Text }

	// tool.permission.before approves the demo's git status run with an extra flag, and the timeline names the plugin instead of the user.
	app.Type("id:session-composer", "Run the permission check")
	app.Key("enter")
	// The demo turn finishes quickly and folds its work into one summary line, so the plugin's decision and the command it changed are checked inside the opened summary.
	app.WaitFor("text:Edited 1 file, ran 1 command, and searched 1 time", 15*time.Second)
	app.WaitForGone("id:permission-card", 3*time.Second)
	app.Press("text:Edited 1 file, ran 1 command, and searched 1 time")
	app.WaitFor("text:Plugin prompt-guard approved Bash", 3*time.Second)
	app.WaitFor("text:git status --short --branch", 3*time.Second)
	app.WaitFor("id:auto-review-row", 3*time.Second)
	app.ScrollIntoView("id:auto-review-row")
	app.Settle()
	app.Screenshot("mutable-hooks/01-plugin-approval")

	// session.turn.before cancels a deploy: the timeline says why and the message is back in the composer.
	app.WaitUntil(10*time.Second, func() bool { return composerText() == "" })
	app.Type("id:session-composer", "deploy to production")
	app.Key("enter")
	app.WaitFor("text:Cancelled by prompt-guard: No deploys on Friday", 10*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return composerText() == "deploy to production" })
	if got := composerText(); got != "deploy to production" {
		t.Fatalf("composer = %q, want the cancelled message back", got)
	}
	app.Settle()
	app.Screenshot("mutable-hooks/02-prompt-cancelled")

	// The plugin's detail lists its hooks in the order they run, with priorities and what each may change.
	fixture.OpenSettingsSection(app, "plugins")
	app.WaitFor("id:plugin-detail-btn-prompt-guard", 5*time.Second)
	app.Press("id:plugin-detail-btn-prompt-guard")
	app.WaitFor("id:plugin-hooks-prompt-guard", 5*time.Second)
	app.WaitFor("id:plugin-hook-prompt-guard-session.turn.before", 3*time.Second)
	app.WaitFor("text:Priority 50", 3*time.Second)
	app.WaitFor("text:Priority 20", 3*time.Second)
	app.WaitFor("text:Can rewrite or cancel each prompt before the session receives it.", 3*time.Second)
	app.WaitFor("text:Can approve or deny tool requests before auto review or you see them. Sessions in Full access never ask.", 3*time.Second)
	app.Settle()
	app.Screenshot("mutable-hooks/03-plugin-hooks")
}
