//go:build !js

package acceptance

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phoneTools are the tools' pages with the key that opens each, as a hardware keyboard does. Their rows stand on the contact's page.
var phoneTools = []struct{ kind, key, ready string }{
	{"diff", "mod+alt+4", "id:diff-files"},
	{"git", "mod+alt+5", "id:git-branch-select"},
	{"terminal", "mod+alt+2", "id:terminal-keys"},
	{"editor", "mod+alt+3", "id:explorer-entry-README.md"},
	{"browser", "mod+alt+6", "id:browser-url-input"},
	{"scripts", "mod+alt+7", "id:ws-env-section"},
	{"design", "mod+alt+8", "id:design-brief"},
}

// openThread opens the workspace's conversation from Spaces and waits for the session's reply.
func openThread(app *nsgotest.App, workspaceID string) {
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, workspaceID)
	app.Press("id:ws-row-" + workspaceID)
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	app.WaitFor("id:assistant-message", 10*time.Second)
	app.WaitFor("id:thread-diff", 10*time.Second)
}

// smallTargets are the buttons within scope that are less than 44 points high or wide with their slop, off the ids in allowed.
func smallTargets(app *nsgotest.App, scope string, allowed ...string) []string {
	var out []string
next:
	for _, role := range []string{"button", "tab", "switch"} {
		for _, v := range app.Query(scope + " >> role:" + role) {
			for _, a := range allowed {
				if strings.HasPrefix(v.Props.TestID, a) {
					continue next
				}
			}
			f, slop := v.WindowFrame().Size, v.Props.HitSlop
			if f.Width == 0 || f.Height == 0 {
				continue
			}
			if w, h := f.Width+slop.Left+slop.Right, f.Height+slop.Top+slop.Bottom; w < 43.5 || h < 43.5 {
				out = append(out, fmt.Sprintf("%s %q %.0fx%.0f", v.Props.TestID, v.Props.Label, w, h))
			}
		}
	}
	return out
}

// AcceptPhoneThread follows a conversation on a phone: one line for what the session did, which opens its steps and their output; a message's actions on a long press, with a question before a fork and a rewind; a draft that stands beside Stop while the session works and survives a tool's page; an answered request that leaves a line behind; and the changes with a comment and the one button that sends it.
func AcceptPhoneThread(t *testing.T) {
	app, cl, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	openThread(app, ws.Workspace.ID)
	app.Settle()
	app.Screenshot("phone-thread/01-conversation")
	if small := smallTargets(app, "id:workspace-surface"); len(small) > 0 {
		t.Errorf("the conversation has small targets: %q", small)
	}

	// The turn's work is one line. Its sheet lists the steps, and a step's output is a page.
	if n := len(app.Query("id:thread-steps")); n != 1 {
		t.Fatalf("%d lines of work for one turn, want 1", n)
	}
	app.Press("id:thread-steps")
	app.WaitFor("id:thread-steps-sheet >> id:thread-step >> nth=0", 3*time.Second)
	app.Settle()
	app.Screenshot("phone-thread/02-steps")
	app.Back()
	app.WaitForGone("id:thread-steps-sheet >> id:thread-step >> nth=0", 3*time.Second)

	// A long press on the reply offers its actions. A fork asks first.
	app.LongPress("id:assistant-message >> nth=0")
	app.WaitFor("id:message-fork", 3*time.Second)
	for _, id := range []string{"message-copy", "message-select", "message-speak", "message-rewind"} {
		app.WaitFor("id:"+id, 3*time.Second)
	}
	app.Settle()
	app.Screenshot("phone-thread/03-actions")
	app.Press("id:message-fork")
	app.WaitFor("id:thread-fork-cancel", 3*time.Second)
	app.Press("id:thread-fork-cancel")
	app.WaitForGone("id:thread-fork-cancel", 3*time.Second)
	if sessions, err := cl.ListSessions(ctx, "", false); err != nil || len(sessions) != 1 {
		t.Fatalf("a cancelled fork made a session: %v, %d sessions", err, len(sessions))
	}

	// While the session works, a draft leaves Stop where it is. The draft survives a tool's page.
	app.Type("id:session-composer-input", "Tail the log and hang forever")
	app.Press("id:session-composer >> label:Send")
	app.WaitFor("id:session-composer >> label:Stop", 5*time.Second)
	app.WaitFor("id:thread-working", 5*time.Second)
	app.Type("id:session-composer-input", "Wait five seconds at most")
	app.WaitFor("id:session-composer >> label:Stop", 3*time.Second)
	app.Settle()
	app.Screenshot("phone-thread/04-draft-while-running")
	app.Press("id:thread-diff")
	app.WaitFor("id:phone-pane-diff >> id:pane-diff", 5*time.Second)
	app.Back()
	app.WaitFor("id:session-composer-input", 3*time.Second)
	if got := app.Find("id:session-composer-input").Text; got != "Wait five seconds at most" {
		t.Fatalf("the draft after a tool's page is %q", got)
	}
	app.Press("id:session-composer >> label:Stop")
	sessionIdle(ctx, t, cl.GetSession, ws.Session.ID)

	// A permission is answered in the conversation, and leaves a line while its turn goes on.
	app.Clear("id:session-composer-input")
	app.Type("id:session-composer-input", "Run shell verification with permission")
	app.Press("id:session-composer >> label:Send")
	app.WaitFor("id:request-card >> id:request-allow", 10*time.Second)
	app.Settle()
	app.Screenshot("phone-thread/05-request")
	app.Advance(state.CardGuard)
	app.Press("id:request-allow")
	app.WaitForGone("id:request-allow", 5*time.Second)
	sessionIdle(ctx, t, cl.GetSession, ws.Session.ID)
	// The outcome stands in the dock's place for as long as it is held, and a target's clock only moves when told.
	app.Advance(2 * state.AnswerHold)

	// The changes: a comment on the first changed line, then the button that sends it to the session.
	app.Press("id:thread-diff")
	app.WaitFor("id:diff-files", 5*time.Second)
	app.WaitFor("id:pane-diff >> text:README.md >> nth=0", 5*time.Second)
	if small := smallTargets(app, "id:pane-diff"); len(small) > 0 {
		t.Errorf("the changes have small targets: %q", small)
	}
	app.Settle()
	app.Screenshot("phone-thread/06-changes")
	// A line's number opens a comment under it, and so does the menu.
	app.Press("id:diff-viewer >> text:/^3$/")
	app.WaitFor("id:diff-comment-input", 3*time.Second)
	app.Settle()
	app.Screenshot("phone-thread/06-line-tapped")
	app.Press("id:diff-comment-cancel")
	app.WaitForGone("id:diff-comment-input", 3*time.Second)
	app.Press("id:diff-more")
	app.WaitFor("id:btn-diff-add-comment", 3*time.Second)
	app.Press("id:btn-diff-add-comment")
	app.WaitFor("id:diff-comment-input", 3*time.Second)
	app.Type("id:diff-comment-input", "Say what is localised")
	app.Settle()
	app.Screenshot("phone-thread/06-writing")
	app.Press("id:diff-comment-save")
	app.WaitForGone("id:diff-comment-input", 5*time.Second)
	app.WaitFor("id:btn-send-review", 5*time.Second)
	app.Settle()
	app.Screenshot("phone-thread/07-comment")
	app.Press("id:btn-send-review")
	app.WaitForGone("id:btn-send-review", 5*time.Second)
	sessionIdle(ctx, t, cl.GetSession, ws.Session.ID)
}

// sessionIdle waits until the session's turn has started and ended.
func sessionIdle(ctx context.Context, t *testing.T, get func(context.Context, string) (protocol.SessionSnapshot, error), id string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if a, err := get(ctx, id); err == nil && a.Status != protocol.SessionStatusRunning && a.Status != protocol.SessionStatusInitializing && len(a.QueuedMessages) == 0 {
			return
		}
	}
	t.Fatal("the session kept running")
}

// AcceptPhoneTools opens every tool as a page of the narrowest phone, in each language with large text, and checks that nothing leaves the screen, that every target is big enough and that back returns to the conversation. The terminal must not bring the keyboard up by itself.
func AcceptPhoneTools(t *testing.T) {
	const w = 320
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		t.Run(lang, func(t *testing.T) {
			app, _, ws := fixture.AcceptI18nApp(t, lang, w, 640, core.IdiomPhone)
			app.SetEnvironment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, FontScale: 1.3, SafeArea: core.Edges{Top: 20}, HasWebView: true})
			openThread(app, ws.Workspace.ID)
			app.Settle()
			app.Screenshot("phone-thread/tools-" + lang + "-chat")
			if of := overflowing(app, w); len(of) > 0 {
				t.Errorf("the conversation overflows: %q", of)
			}
			for _, tool := range phoneTools {
				app.Key(tool.key)
				app.WaitFor("id:phone-pane-"+tool.kind, 5*time.Second)
				app.WaitFor(tool.ready, 10*time.Second)
				app.Settle()
				app.Screenshot("phone-thread/tools-" + lang + "-" + tool.kind)
				if of := overflowing(app, w); len(of) > 0 {
					t.Errorf("%s: texts overflow %d points: %q", tool.kind, w, of)
				}
				// The Design studio is the desktop's, which is laid out for a narrow pane with small controls.
				if small := smallTargets(app, "id:phone-pane-"+tool.kind); tool.kind != "design" && len(small) > 0 {
					t.Errorf("%s has small targets: %q", tool.kind, small)
				}
				if tool.kind == "terminal" && !app.Exists("id:terminal-keyboard") {
					t.Error("the terminal took the keyboard before it was tapped")
				}
				app.Back()
				app.WaitFor("id:session-composer", 5*time.Second)
			}
		})
	}
}
