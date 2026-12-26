//go:build !js

package chat

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ComposerPowerTools covers the composer power tools: the prompt stash and its restore confirmation, starting a session in the background, quoting a selected response, referencing another session, the send options menu and large pastes.
func ComposerPowerTools(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	composerText := func() string { return app.Find("id:session-composer-input").Text }
	waitComposer := func(want string) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool { return composerText() == want })
		if got := composerText(); got != want {
			t.Fatalf("composer = %q, want %q", got, want)
		}
	}

	// 1. Stash: the shortcut sets the draft aside, and Send's ▾ lists it.
	app.Type("id:session-composer", "Draft the release notes for 2.0")
	app.Focus("id:session-composer-input")
	app.Key("mod+shift+s")
	waitComposer("")
	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-stash-entry-0", 3*time.Second)
	app.Settle()
	app.Screenshot("composer-power/02-stash-menu")

	// 2. Restoring over a draft asks first, then replaces it and empties the stash.
	app.Key("escape")
	app.WaitForGone("id:composer-stash-entry-0", 3*time.Second)
	app.Type("id:session-composer", "Something else")
	app.Press("id:composer-send-options")
	app.Press("id:composer-stash-entry-0")
	app.WaitFor("id:replace-draft-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("composer-power/03-replace-draft")
	app.Press("id:replace-draft-confirm")
	waitComposer("Draft the release notes for 2.0")
	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-stash-prompt", 3*time.Second)
	if app.Exists("id:composer-stash-entry-0") {
		t.Fatal("the restored prompt stays in the stash")
	}
	// A quick reply asks too before it takes the place of what was typed.
	app.ScrollIntoView("id:composer-quick-reply-Continue")
	app.Press("id:composer-quick-reply-Continue")
	app.WaitFor("id:replace-draft-dialog", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:replace-draft-dialog", 3*time.Second)
	waitComposer("Draft the release notes for 2.0")
	app.Clear("id:session-composer")
	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-quick-reply-Continue", 3*time.Second)
	app.ScrollIntoView("id:composer-quick-reply-Continue")
	app.Press("id:composer-quick-reply-Continue")
	waitComposer("Continue")
	app.Clear("id:session-composer")

	// 3. Start in background: the session is created and started while the composer stays on a fresh new-session draft.
	fixture.NewSessionDraft(app)
	waitComposer("")
	app.Type("id:session-composer", "Background task: list the TODO comments")
	app.Focus("id:session-composer-input")
	app.Key("mod+shift+enter")
	waitComposer("")
	// The new session's tab and the toast name it, while the composer stays on the new-session draft.
	app.WaitFor("text:/Background task: list the TODO/ >> nth=0", 5*time.Second)
	if app.Exists("id:chat-more") {
		t.Fatal("a background start opened the new session")
	}
	app.Settle()
	app.Screenshot("composer-power/04-background-started")
	app.Press("id:composer-background-start-close")
	// The closing toast, over Send's ▾ until its exit ends on the test clock, would take the press below on a platform target.
	fixture.ExpireToasts(app)
	app.WaitForGone("id:composer-background-start", 3*time.Second)

	// 4. @session: a suggestion references another session by identity.
	app.Press("text:Inspect the demo")
	app.WaitFor("id:chat-more", 3*time.Second)
	app.Type("id:session-composer", "Compare with @Background")
	app.WaitFor("text:@Background task: list the TODO comments", 3*time.Second)
	app.Press("text:@Background task: list the TODO comments")
	app.WaitFor("id:composer-context-attachment-session_ref", 3*time.Second)
	if !strings.Contains(composerText(), "@session:se-") {
		t.Fatalf("composer = %q, want the session mention", composerText())
	}
	app.Settle()
	app.Screenshot("composer-power/05-session-ref")

	// 5. Send's ▾ beside Send.
	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-send-and-new", 3*time.Second)
	app.WaitFor("id:composer-stash-prompt", 3*time.Second)
	app.Settle()
	app.Screenshot("composer-power/06-send-options")
	app.Press("id:composer-send-options")
	app.WaitForGone("id:composer-send-and-new", 3*time.Second)

	// 6. Quote: selecting part of a response floats a Quote button that cites it in the composer. A target reports real selections only, so this step and the next run headless.
	app.WaitFor("id:assistant-message", 5*time.Second)
	app.SelectTextRange("id:assistant-message >> nth=0", "text:/Analysis for/", 0, "text:/Analysis for/", 12)
	app.WaitFor("id:quote-selection", 3*time.Second)
	app.Press("id:quote-selection")
	app.WaitFor("id:composer-context-attachment-response_quote", 3*time.Second)

	// 7. A large paste becomes a text file attachment and stays out of the draft.
	app.Clear("id:session-composer")
	big := strings.Repeat("2026-12-01T10:00:00Z INFO demo log line\n", 1000)
	app.Paste("id:session-composer-input", core.PasteEvent{Text: big})
	app.WaitFor("text:/pasted-[0-9a-f]+\\.txt/ >> nth=0", 5*time.Second)
	if got := composerText(); got != "" {
		t.Fatalf("a large paste reached the draft (%d bytes)", len(got))
	}
	app.WaitFor("text:/^pasted-[0-9a-f]+\\.txt$/", 5*time.Second)
}

// AttachmentsSentAlone covers a prompt that is only a file: Send takes it from an existing session's composer and from a new session's, which is named after the file, and Send's ▾ starts one in the background.
func AttachmentsSentAlone(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	attach := func(name string) {
		t.Helper()
		app.Paste("id:session-composer-input", core.PasteEvent{Files: []core.PastedFile{{Name: name, MIME: "text/plain", Data: []byte("exit status 1\n")}}})
		app.WaitFor("id:session-composer >> text:"+name, 5*time.Second)
	}
	paste := func(name string) {
		t.Helper()
		attach(name)
		app.Focus("id:session-composer-input")
		app.Key("enter")
		app.WaitFor("id:user-message >> text:"+name, 8*time.Second)
		app.WaitForGone("id:session-composer >> text:"+name, 3*time.Second)
	}

	paste("build-log.txt")
	app.Settle()
	app.Screenshot("attachments-alone/01-sent")

	fixture.NewSessionDraft(app)
	paste("crash-report.txt")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sessions, err := fixture.DialTestDaemon(t, d).ListSessions(ctx, "", false)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(sessions, func(a protocol.SessionSnapshot) bool { return a.Title == "crash-report.txt" })
	if i < 0 {
		t.Fatalf("no session is named after its file: %+v", sessions)
	}
	app.WaitFor("id:session-tab-"+sessions[i].ID, 5*time.Second)
	app.Settle()
	app.Screenshot("attachments-alone/02-new-session")

	// Send's ▾ takes a file alone too.
	fixture.NewSessionDraft(app)
	attach("trace.txt")
	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-send-background", 3*time.Second)
	app.Press("id:composer-send-background")
	app.WaitForGone("id:session-composer >> text:trace.txt", 3*time.Second)
	app.WaitFor("id:composer-background-start", 5*time.Second)
}

// ComposerPromptLinks covers prompt links, Paste as text and copying a prompt link from a sent message. It runs headless: nsgotest delivers links and its own clipboard only there on desktop.
func ComposerPromptLinks(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	composerText := func() string { return app.Find("id:session-composer-input").Text }
	waitComposer := func(want string) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool { return composerText() == want })
		if got := composerText(); got != want {
			t.Fatalf("composer = %q, want %q", got, want)
		}
	}

	// A session link with a prompt prefills that session's composer, asking before it replaces a draft.
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	sessions, err := cl.ListSessions(ctx, "", false)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions = %+v, %v; want the demo agent", sessions, err)
	}
	app.WaitFor("id:chat-more", 3*time.Second)
	app.Type("id:session-composer", "my own notes")
	app.OpenLinks(state.BuildPromptLink(state.PromptLink{ServerID: cl.ServerInfo().ServerID, SessionID: sessions[0].ID, Prompt: "Also check CI"}))
	app.WaitFor("id:replace-draft-dialog", 3*time.Second)
	if got := composerText(); got != "my own notes" {
		t.Fatalf("the link replaced the draft before asking: %q", got)
	}
	app.Press("id:replace-draft-confirm")
	waitComposer("Also check CI")
	app.Clear("id:session-composer")
	fixture.NewSessionDraft(app)
	waitComposer("")

	// A new-session link prefills the draft without sending it, stripped of a hidden character; an unknown provider leaves the composer's own. The link opens once: a second handling would offer its draft again after it is cleared below.
	app.OpenLinks("kaji://new?prompt=Review%20the%20README%E2%80%8D%20for%20typos&provider=nonexistent")
	waitComposer("Review the README for typos")
	if app.Exists("id:chat-more") {
		t.Fatal("a prompt link opened a session")
	}
	stripped := 0
	for _, text := range app.Texts() {
		if text == "Removed 1 hidden character from the linked prompt" {
			stripped++
		}
	}
	if stripped != 1 {
		t.Fatalf("the hidden character notice shows %d times, want once", stripped)
	}
	app.Clear("id:session-composer")

	// Each link is handled once: a link handled twice offered its prompt again after the composer was cleared.
	refused := func() int { return len(app.Query("text:This link names a repository Kaji cannot read")) }
	app.OpenLinks("kaji://new?prompt=x&repo=%20%2F%2F")
	app.WaitUntil(3*time.Second, func() bool { return refused() > 0 })
	app.Settle()
	if n := refused(); n != 1 {
		t.Fatalf("a refused link showed %d notices, want 1", n)
	}

	// Paste as text inserts the clipboard however large it is.
	app.Clipboard = "inline text"
	app.Focus("id:session-composer-input")
	app.Key("mod+shift+v")
	waitComposer("inline text")
	app.Clear("id:session-composer")

	// A sent message's menu copies a prompt link for it.
	app.Press("text:Inspect the demo")
	app.WaitFor("id:chat-more", 3*time.Second)
	app.RightClick("id:user-message >> nth=0 >> text:/Inspect the demo workspace/")
	app.Press("id:message-copy-prompt-link")
	app.WaitUntil(3*time.Second, func() bool { return strings.HasPrefix(app.Clipboard, "kaji://new?") })
	if !strings.Contains(app.Clipboard, "prompt=") {
		t.Fatalf("clipboard = %q, want a prompt link", app.Clipboard)
	}
}
