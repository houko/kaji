//go:build !js

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/pkg/daemon/providers"
	"github.com/yldm/kaji/pkg/daemon/server"
	"github.com/yldm/kaji/pkg/protocol"
)

// completionTriggerFiles are the workspace's top-level files; all but README.md match "ma".
var completionTriggerFiles = []string{"main.go", "main_test.go", "Makefile", "manifest.json", "mapper.go", "marshal.go", "manual.md", "format.go", "schema.sql", "README.md"}

// startCompletionTriggersApp starts a daemon with a non-demo provider beside the demo one, saved prompts whose names crowd "ma", and two workspaces over a folder of "ma" files: Checkout with a demo agent and Billing with the other provider's agent. It returns the app and the two workspace IDs.
func startCompletionTriggersApp(t *testing.T) (*nsgotest.App, string, string) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{&titleWriterProvider{titles: []string{"Billing"}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := dialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// The oldest of the four is the one the empty conversation leaves out.
	for _, p := range []protocol.SavedPrompt{
		{Name: "map-dependencies", Title: "Map the dependencies", Body: "Map the dependencies of {{workspace}}."},
		{Name: "main-summary", Title: "Summarize main", Body: "Summarize what main does."},
		{Name: "make-release", Title: "Make a release", Body: "Prepare the release notes and tag."},
		{Name: "status-check", Title: "Status check", Body: "Report where the work in {{workspace}} stands."},
	} {
		if _, err := cl.UpsertPrompt(ctx, p); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "completion-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	for _, name := range completionTriggerFiles {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("package main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	workspace := func(title, provider, model string) string {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: title, InitialAgent: &protocol.AgentConfig{Provider: provider, Model: model, Mode: "default", Title: title + " agent"}})
		if err != nil || res.Agent == nil {
			t.Fatalf("create workspace %s: %v", title, err)
		}
		return res.Workspace.ID
	}
	checkout := workspace("Checkout", "demo", "kaji-fast")
	billing := workspace("Billing", "titlewriter", "small")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), englishStorage(nil))
	return app, checkout, billing
}

// TestKajiCompletionTriggers covers the composer's completions by prefix: "@" lists files before agents and no commands or prompts, "/" commands and saved prompts, "$" skills, with the keys of a suggestion list; and the empty conversation's suggestions: the demo provider's example prompts, or the latest saved prompts for any other provider.
func TestKajiCompletionTriggers(t *testing.T) {
	app, checkout, billing := startCompletionTriggersApp(t)
	app.WaitFor("id:ws-row-"+checkout, 10*time.Second)
	app.Press("id:ws-row-" + checkout)
	app.WaitFor("id:agent-composer", 5*time.Second)
	composerText := func() string { return app.Find("id:agent-composer >> id:composer").Text }
	waitComposer := func(want string) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool { return composerText() == want })
		if got := composerText(); got != want {
			t.Fatalf("composer = %q, want %q", got, want)
		}
	}

	// 1. The demo agent's empty conversation offers the example prompts.
	app.WaitFor("text:Test permission flow", 5*time.Second)

	// 2. "@" lists the workspace's files before agents, and no commands or saved prompts.
	app.Type("id:agent-composer", "@ma")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:composer-suggestions >> text:main.go") })
	for _, name := range completionTriggerFiles[:9] {
		if !app.Exists("id:composer-suggestions >> text:" + name) {
			t.Fatalf("@ma lacks the file %s", name)
		}
	}
	for _, other := range []string{"text:/make-release", "text:/main-summary", "text:/map-dependencies", "text:mode", "text:/mode"} {
		if app.Exists("id:composer-suggestions >> " + other) {
			t.Fatalf("@ma lists %s, which belongs to /", other)
		}
	}
	app.Settle()
	app.Screenshot("completion/after-at-files")
	app.Clear("id:agent-composer")
	app.WaitForGone("id:composer-suggestions", 3*time.Second)

	// 3. "/" lists slash commands and saved prompts, and no files.
	app.Type("id:agent-composer", "/re")
	app.WaitFor("id:composer-trigger-suggestions", 5*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return app.Exists("id:composer-trigger-suggestions >> text:/rewind") })
	for _, row := range []string{"text:/rewind", "text:/make-release", "text:Make a release · This host"} {
		if !app.Exists("id:composer-trigger-suggestions >> " + row) {
			t.Fatalf("/re lacks %s", row)
		}
	}
	if app.Exists("id:composer-trigger-suggestions >> text:README.md") || app.Exists("id:composer-suggestions") {
		t.Fatal("/re lists files")
	}
	app.Settle()
	app.Screenshot("completion/after-slash")
	// Escape closes the list and keeps the draft.
	app.Key("escape")
	app.WaitForGone("id:composer-trigger-suggestions", 3*time.Second)
	waitComposer("/re")
	app.Clear("id:agent-composer")
	// Return chooses the highlighted row, inserting the command as the composer sends it.
	app.Type("id:agent-composer", "/rewi")
	app.WaitFor("id:composer-trigger-suggestions", 5*time.Second)
	app.Key("enter")
	waitComposer("/rewind ")
	app.WaitForGone("id:composer-trigger-suggestions", 3*time.Second)
	app.Clear("id:agent-composer")

	// 4. "$" lists skills; choosing one inserts the skill instruction.
	// The host's own skills come first and vary by machine, so only the skill rows are counted here.
	skillRows := func() []*nsgotest.View { return app.Query("id:composer-trigger-suggestions >> role:button") }
	app.Type("id:agent-composer", "$")
	app.WaitUntil(5*time.Second, func() bool { return len(skillRows()) > 0 })
	for _, row := range skillRows() {
		if !strings.HasPrefix(row.Props.Label, "$") {
			t.Fatalf("$ lists %q, which is not a skill", row.Props.Label)
		}
	}
	if app.Exists("id:composer-trigger-suggestions >> text:/rewind") || app.Exists("id:composer-trigger-suggestions >> text:main.go") {
		t.Fatal("$ lists commands or files")
	}
	app.Type("id:agent-composer", "orch")
	app.WaitUntil(3*time.Second, func() bool { return app.Exists("id:composer-trigger-suggestions >> text:$orchestrate-agents") })
	app.Settle()
	app.Screenshot("completion/after-skills")
	app.Press("id:composer-trigger-suggestions >> text:$orchestrate-agents")
	waitComposer("Use skill `orchestrate-agents`: ")
	app.Clear("id:agent-composer")

	// 5. Another provider's empty conversation offers the latest three saved prompts, not the demo's examples.
	app.Press("id:ws-row-" + billing)
	app.WaitFor("id:empty-chat-prompt-status-check", 5*time.Second)
	for _, name := range []string{"make-release", "main-summary"} {
		app.WaitFor("id:empty-chat-prompt-"+name, 3*time.Second)
	}
	if app.Exists("text:Test permission flow") || app.Exists("id:empty-chat-prompt-map-dependencies") {
		t.Fatal("the non-demo agent offers the demo's examples or a fourth saved prompt")
	}
	app.Settle()
	app.Screenshot("empty-chat/after-non-demo")
	// A chip runs its prompt in the agent on screen.
	app.Press("id:empty-chat-prompt-make-release")
	app.WaitFor("text:Prepare the release notes and tag. >> nth=0", 5*time.Second)
}
