//go:build !js

package chat

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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

// seedLongConversation creates a demo workspace through the daemon RPC surface and runs turns prompts on its session, so the conversation holds far more rows than one timeline page.
func seedLongConversation(t *testing.T, d *server.Daemon, turns int) protocol.CreateWorkspaceResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "long-session-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Long session demo\n"), 0o644)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Long session",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Release review"},
		InitialPrompt:  "Follow-up 01",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
		t.Fatal(err)
	}
	for i := 2; i <= turns; i++ {
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: res.Session.ID, Text: fmt.Sprintf("Follow-up %02d", i)}); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
			t.Fatal(err)
		}
	}
	return res
}

// transcriptKeepsItsPlace grows the message box under a transcript that is at its end, whose last line must stay in view, and under one scrolled up, which must not move.
func transcriptKeepsItsPlace(t *testing.T, app *nsgotest.App) {
	t.Helper()
	const transcript, box = "id:session-conversation", "id:session-composer-input"
	bottom := func(v *nsgotest.View) core.Points {
		f := v.WindowFrame()
		return f.Origin.Y + f.Size.Height
	}
	lines := strings.Repeat("One more line\n", 6)
	last := func() *nsgotest.View {
		rows := app.Query(transcript + " >> text:/./")
		return rows[len(rows)-1]
	}
	height := app.Find(transcript).WindowFrame().Size.Height
	app.Paste(box, core.PasteEvent{Text: lines})
	app.WaitUntil(3*time.Second, func() bool { return app.Find(transcript).WindowFrame().Size.Height < height })
	app.Settle()
	if at, end := bottom(last()), bottom(app.Find(transcript)); at > end {
		t.Fatalf("the last line ends at %v, below the transcript's end at %v", at, end)
	}
	app.Screenshot("timeline-end-with-tall-message-box")
	app.Clear(box)
	app.WaitUntil(3*time.Second, func() bool { return app.Find(transcript).WindowFrame().Size.Height == height })

	app.Scroll(transcript, -600)
	app.Settle()
	const read = transcript + " >> text:Follow-up 39 >> nth=0"
	at := app.Find(read).WindowFrame().Origin.Y
	app.Paste(box, core.PasteEvent{Text: lines})
	app.WaitUntil(3*time.Second, func() bool { return app.Find(transcript).WindowFrame().Size.Height < height })
	app.Settle()
	if now := app.Find(read).WindowFrame().Origin.Y; now != at {
		t.Fatalf("the line being read moved from %v to %v", at, now)
	}
	app.Clear(box)
	app.Scroll(transcript, 600)
	app.Settle()
}

func TimelineHistoryWindow(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	res := seedLongConversation(t, d, 40)

	// Opening a long conversation shows its latest whole turns, with older history one press away.
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("text:Follow-up 40") })
	app.WaitFor("id:timeline-load-older", 5*time.Second)
	if app.Exists("text:Follow-up 01") {
		t.Fatal("the first turn should not load until older history is requested")
	}
	app.Settle()
	app.Screenshot("timeline-open-long-conversation")
	transcriptKeepsItsPlace(t, app)

	// Export copies the whole conversation, not only the turns the chat holds, and leaves the chat's window as it was.
	app.Press("id:chat-more")
	app.Press("id:chat-more-export")
	app.WaitUntil(10*time.Second, func() bool {
		return strings.Contains(app.Clipboard, "Follow-up 01") && strings.Contains(app.Clipboard, "Follow-up 40")
	})
	if app.Exists("text:Follow-up 01") {
		t.Fatal("exporting should not mount older history in the chat")
	}

	// Saved as a file it is the same conversation under the session's title. A native run would open the system's dialog.
	if fixture.Headless() {
		saved := filepath.Join(t.TempDir(), "saved.md")
		app.SaveFile = func(nsgotest.FileSave) string { return saved }
		app.Press("id:chat-more")
		app.Press("id:chat-more-save")
		app.WaitFor("text:/^Saved .+\\.md$/", 10*time.Second)
		if len(app.Saves) != 1 || !strings.HasSuffix(app.Saves[0].Name, ".md") {
			t.Fatalf("the app asked where to save with %v", app.Saves)
		}
		if got, err := os.ReadFile(saved); err != nil || strings.TrimSpace(string(got)) != strings.TrimSpace(app.Clipboard) {
			t.Fatalf("the saved file has %d bytes, the copied conversation %d: %v", len(got), len(app.Clipboard), err)
		}
	}

	// Scrolling to the start of the transcript loads the older turns by itself.
	app.ScrollIntoView("id:timeline-load-older")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("text:Follow-up 33") })
	app.Settle()
	app.Screenshot("timeline-history-start")

	// The prompt outline jumps straight back to the first prompt.
	app.Press("id:chat-more")
	app.Press("id:chat-more-timeline")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("text:Follow-up 01") })
	app.Settle()
	app.Screenshot("timeline-prompt-outline")
	app.Press("id:timeline-prompt-1")
	app.WaitForGone("id:timeline-load-older", 5*time.Second)
	app.Settle()
	app.Screenshot("timeline-jumped-to-first-prompt")
}

func RewindRestoresPrompt(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// Rewinding the conversation at the last prompt removes that prompt and hands it back to the composer.
	app.Press("id:chat-more")
	app.Press("id:chat-more-rewind")
	app.WaitFor("id:rewind-modal-dialog", 3*time.Second)
	app.Press("id:rewind-mode-conversation")
	app.Press("id:rewind-confirm-btn")
	app.WaitForGone("id:rewind-modal-dialog", 3*time.Second)
	app.WaitForGone("text:Analysis for", 5*time.Second)
	const prompt = "Inspect the demo workspace and summarize the files."
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:session-composer-input").Text == prompt })
	app.Screenshot("38-desktop-rewind-restores-prompt")
}

// RewindShowsFiles opens the ways back on a message with a file checkpoint, which name the files that go back, and on one without, which leaves only the conversation.
func RewindShowsFiles(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "rewind-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "# Trip\n\nThree days.\n")
	write("notes.md", "Pack light.\n")
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd: dir, Title: "Kyoto in spring",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Travel plan"},
		InitialPrompt:  "Say hello",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	turn := func() {
		t.Helper()
		if wait, err := cl.WaitForFinish(ctx, res.Session.ID, int(time.Minute.Milliseconds())); err != nil || wait.TimedOut {
			t.Fatalf("the demo turn did not end: %v", err)
		}
	}
	turn()
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation", 5*time.Second)

	// The first turn ran outside a repository, so there is no checkpoint to go back to.
	app.Press("id:chat-more")
	app.Press("id:chat-more-rewind")
	app.WaitFor("id:rewind-modal-dialog >> text:/no checkpoint/", 5*time.Second)
	if !app.Find("id:rewind-mode-both").Props.Disabled || !app.Find("id:rewind-mode-files").Props.Disabled || app.Find("id:rewind-mode-conversation").Props.Disabled {
		t.Fatal("a message without a checkpoint offers to take the files back")
	}
	app.Settle()
	app.Screenshot("rewind-files/01-no-checkpoint")
	app.Key("escape")
	app.WaitForGone("id:rewind-modal-dialog", 3*time.Second)

	if out, err := exec.Command("git", "init", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s (%v)", out, err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: res.Session.ID, Text: "Write the trip guide"}); err != nil {
		t.Fatal(err)
	}
	turn()
	write("README.md", "# Trip\n\nFour days.\nBook early.\n")
	if err := os.Remove(filepath.Join(dir, "notes.md")); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("text:Write the trip guide") })
	app.Press("id:chat-more")
	app.Press("id:chat-more-rewind")
	app.WaitFor("id:rewind-modal-dialog >> text:/2 files go back/", 5*time.Second)
	app.WaitFor("id:rewind-file-README.md >> text:−2", 3*time.Second)
	app.WaitFor("id:rewind-file-notes.md >> text:comes back", 3*time.Second)
	app.Settle()
	app.Screenshot("rewind-files/02-files")
	app.Press("id:rewind-mode-conversation")
	app.WaitForGone("id:rewind-files-summary", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:rewind-modal-dialog", 3*time.Second)

	phone := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, res.Workspace.ID)
	phone.Press("id:ws-row-" + res.Workspace.ID)
	phone.WaitFor("id:mobile-workspace-header", 5*time.Second)
	phone.WaitFor("id:assistant-message >> nth=0", 5*time.Second)
	phone.LongPress("id:assistant-message >> nth=0")
	phone.Press("id:message-rewind")
	phone.WaitFor("id:rewind-file-README.md", 5*time.Second)
	phone.Settle()
	phone.Screenshot("rewind-files/03-phone")
	phone.Press("id:thread-rewind-files")
	phone.WaitUntil(10*time.Second, func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "notes.md"))
		return err == nil && string(b) == "Pack light.\n"
	})
}

// A provider snapshot refresh (RefreshAll after a workspace is created, a catalog refresh) that lands while a composer submenu is open must not close it: the submenus are keyed by render order, so rebuilding one on an unchanged snapshot dropped the open submenu and the user's click with it.
func ComposerSubmenuSurvivesProviderRefresh(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("HOME", t.TempDir())
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	resetProviders := func() {
		app.Post(func() { st.Providers.Set(slices.Clone(st.Providers.GetUntracked())) })
		app.Settle()
	}
	for _, sub := range []struct{ trigger, item string }{
		{"id:composer-model", "id:composer-model-kaji-fast"},
		{"id:composer-mode", "id:composer-mode-plan"},
		{"id:composer-thinking", "id:composer-thinking-high"},
	} {
		app.Press("id:composer-config")
		app.Press(sub.trigger)
		app.WaitFor(sub.item, 3*time.Second)
		resetProviders()
		if !app.Exists(sub.item) {
			t.Fatalf("%s closed when the provider snapshot was refreshed", sub.trigger)
		}
		app.Press(sub.item)
		app.WaitForGone(sub.item, 2*time.Second)
	}
}

func ChatUXVisualAcceptance(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	sessions, err := cl.ListSessions(ctx, "", false)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("demo agent: %v %+v", err, sessions)
	}
	demoSessionID := sessions[0].ID
	composerText := func() string { return app.Find("id:session-composer-input").Text }
	waitComposer := func(want string) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool { return composerText() == want })
		if got := composerText(); got != want {
			t.Fatalf("composer = %q, want %q", got, want)
		}
	}
	app.Type("id:session-composer", "Summarize the README")
	app.Key("enter")
	waitComposer("")
	app.WaitFor("text:Summarize the README >> nth=0", 5*time.Second)
	if _, err := cl.WaitForFinish(ctx, demoSessionID, 15000); err != nil {
		t.Fatal(err)
	}
	app.Settle()

	// 1. Answered turns fold into summary rows; the outline rail lists the prompts.
	app.WaitFor("id:turn-summary >> nth=0", 3*time.Second)
	app.WaitFor("id:chat-outline-rail", 3*time.Second)
	app.Screenshot("chat-ux/01-chat-timeline")

	// 2. Opening a turn reveals its tool calls beneath it; the outline jumps to a prompt.
	app.Press("id:turn-summary >> nth=0")
	app.Press("id:chat-outline-tick >> nth=0")
	app.Settle()
	app.Screenshot("chat-ux/02-turn-expanded")

	// 3. Find highlights matches in the transcript, prompts included; the Find button gives the focus back to the composer as the bar closes, as Mod+F does.
	app.Focus("id:session-composer-input")
	app.Press("id:btn-chat-find")
	app.WaitFor("id:chat-find", 3*time.Second)
	app.Type("id:chat-find-input", "README")
	app.Settle()
	app.Screenshot("chat-ux/03-chat-find")
	app.Press("id:btn-chat-find")
	app.WaitForGone("id:chat-find", 2*time.Second)
	if !app.Find("id:session-composer-input").Focused {
		t.Fatal("closing Find from its button should give the focus back to the composer")
	}
	app.Press("id:btn-chat-find")
	app.WaitFor("id:chat-find", 3*time.Second)
	app.Press("id:chat-find-close")
	app.WaitForGone("id:chat-find", 2*time.Second)

	// 4. A message queued behind a running turn can be edited back into the composer.
	app.Type("id:session-composer", "Run shell verification with permission")
	app.Key("enter")
	app.WaitFor("id:perm-allow-once", 5*time.Second)
	// While a permission waits, sending from the composer denies it with a reason, so the follow-up is queued from another client; the tray counts it and opens the queue.
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: demoSessionID, Text: "Queued follow-up"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:tray-queue", 5*time.Second)
	app.Press("id:tray-queue")
	app.WaitFor("id:session-queue-drawer", 5*time.Second)
	app.Screenshot("chat-ux/04-queue")
	app.Press("id:queue-edit >> nth=0")
	app.WaitForGone("id:session-queue-drawer", 5*time.Second)
	waitComposer("Queued follow-up")
	app.Settle()
	app.Screenshot("chat-ux/05-queue-edited")
	app.Press("id:perm-allow-once")
	app.WaitForGone("id:permission-card", 8*time.Second)
	app.Key("enter")
	waitComposer("")
	app.WaitFor("text:Queued follow-up >> nth=0", 5*time.Second)
	if _, err := cl.WaitForFinish(ctx, demoSessionID, 15000); err != nil {
		t.Fatal(err)
	}
	app.Settle()

	// 5. Up from an empty composer recalls the last prompt sent.
	waitComposer("")
	app.Focus("id:session-composer-input")
	app.Key("up")
	waitComposer("Queued follow-up")
	app.Settle()
	app.Screenshot("chat-ux/06-recall")
	app.Key("down")
	waitComposer("")
	app.Settle()

	// 6. Each session keeps its own draft: a new-session draft starts empty and the session's text comes back.
	app.Type("id:session-composer", "draft for the demo agent")
	fixture.NewSessionDraft(app)
	waitComposer("")
	app.Settle()
	app.Screenshot("chat-ux/07-new-session-draft")
	app.Press("text:Inspect the demo")
	app.WaitFor("id:chat-more", 3*time.Second)
	waitComposer("draft for the demo agent")
	app.Settle()
	app.Screenshot("chat-ux/08-draft-restored")

	// 7. /exit archives the session and leaves a fresh draft.
	app.Key("enter")
	waitComposer("")
	app.WaitFor("text:draft for the demo agent >> nth=0", 5*time.Second)
	if _, err := cl.WaitForFinish(ctx, demoSessionID, 15000); err != nil {
		t.Fatal(err)
	}
	app.Type("id:session-composer", "/exit")
	app.Key("enter")
	app.WaitForGone("id:chat-more", 5*time.Second)
	app.Settle()
	app.Screenshot("chat-ux/09-session-archived")

	// 8. Chat display and outline settings.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-appearance")
	app.WaitFor("id:settings-chat-display-select", 3*time.Second)
	app.WaitFor("id:settings-chat-outline-switch", 3*time.Second)
	app.Screenshot("chat-ux/10-settings-appearance")
}
