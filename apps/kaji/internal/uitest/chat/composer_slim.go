//go:build !js

package chat

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ComposerSlim covers the slim chat header and composer: the header keeps the call, find, the context ring and ⋯, whose menu holds the chat's other actions; the composer keeps attach, the session configuration chip, the microphone and Send, whose ▾ stashes the draft; mod+shift+m opens the configuration, whose model choice the chip follows; and a long press on the microphone opens the voice conversation.
func ComposerSlim(t *testing.T) {
	// Keep the host's own provider settings out of the test, and give it a provider with two models.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	fixture.InstallFakeCodex(t)
	app, cl, session := fixture.StartApprovalsTestApp(t, fixture.FocusingViews())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	app.WaitUntil(10*time.Second, func() bool {
		a, err := cl.GetSession(ctx, session.ID)
		return err == nil && a.Status == protocol.SessionStatusIdle
	})
	buttons := func(selector string) map[string]int {
		out := map[string]int{}
		for _, v := range app.Query(selector + " >> role:button") {
			out[v.Props.TestID]++
		}
		return out
	}

	// 1. The chat header has four buttons: a call, find, the context ring and ⋯.
	if got, want := buttons("id:chat-header"), map[string]int{"btn-call": 1, "btn-chat-find": 1, "context-meter": 1, "chat-more": 1}; !maps.Equal(got, want) {
		t.Fatalf("chat header buttons %v, want %v", got, want)
	}
	app.WaitFor("id:context-meter-face >> text:/^[0-9]+%$/", 3*time.Second)
	app.Settle()
	app.Screenshot("chat-header/after")

	// 2. ⋯ holds the chat's other actions, the session's shared ones among them.
	app.Press("id:chat-more")
	for _, item := range []string{"search", "export", "import", "side-chat", "fork", "rewind", "timeline", "regenerate-title", "move", "copy-link", "archive"} {
		app.WaitFor("id:chat-more-"+item, 3*time.Second)
	}
	app.Settle()
	app.Screenshot("chat-header/after-more")
	app.Press("id:chat-more-fork")
	app.WaitUntil(10*time.Second, func() bool {
		sessions, err := cl.ListSessions(ctx, session.WorkspaceID, false)
		return err == nil && len(sessions) == 2
	})
	// The fork selects itself and toasts once the daemon answers, which can land after the daemon lists it: wait for it before going back, or it takes the composer mid-typing.
	app.WaitFor("id:toast-1", 5*time.Second)
	app.Press("id:session-tab-" + session.ID)
	app.WaitFor("id:chat-more", 3*time.Second)
	// The fork's toast covers Send's ▾ until it times out.
	fixture.ExpireToasts(app)
	app.WaitForGone("id:toast-1", 3*time.Second)

	// 3. The composer keeps attach, the session configuration chip, the microphone, the button for a large message box and Send with its ▾; the context ring is the header's alone.
	app.Type("id:session-composer", "Add an offline queue to the share sheet")
	if got, want := buttons("id:session-composer"), map[string]int{"btn-attach-file": 1, "composer-config": 1, "composer-large": 1, "composer-mic": 1, "composer-send-options": 1, "": 1}; !maps.Equal(got, want) {
		t.Fatalf("composer buttons %v, want %v and Send", got, want)
	}
	if app.Exists("id:session-composer >> id:context-meter") {
		t.Fatal("the composer repeats the header's context ring")
	}
	app.Settle()
	app.Screenshot("composer/after")

	// 4. Send's ▾ stashes the draft, and lists it to restore.
	app.Press("id:composer-send-options")
	for _, item := range []string{"composer-send-and-new", "composer-stash-prompt", "composer-send-more"} {
		app.WaitFor("id:"+item, 3*time.Second)
	}
	app.Press("id:composer-stash-prompt")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:session-composer-input").Text == "" })
	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-stash-entry-0 >> text:/Add an offline queue/", 3*time.Second)
	// More… opens the command center on the composer's commands.
	app.Press("id:composer-send-more")
	app.WaitFor("id:command-center-dialog", 3*time.Second)
	app.WaitFor("id:command-center-dialog >> text:Session configuration", 3*time.Second)
	if app.Exists("id:command-center-dialog >> text:Session Fleet") {
		t.Fatal("More… lists the whole command center")
	}
	app.Key("escape")
	app.WaitForGone("id:command-center-dialog", 3*time.Second)

	// 5. mod+shift+m opens the session configuration on a new session's draft; choosing another model updates the chip.
	fixture.NewSessionDraft(app)
	app.WaitFor("text:Start a conversation", 5*time.Second)
	app.Key("mod+shift+m")
	app.WaitFor("id:composer-provider-codex", 3*time.Second)
	app.Settle()
	app.Screenshot("composer/after-config-popover")
	app.Press("id:composer-provider-codex")
	app.WaitFor("id:composer-config-face >> text:/^Codex · GPT-6\\.3-Astra/", 3*time.Second)
	app.Key("mod+shift+m")
	app.Press("id:composer-model")
	app.WaitFor("id:composer-model-gpt-6-luna", 3*time.Second)
	app.Settle()
	app.Screenshot("composer/after-config-model")
	app.Press("id:composer-model-gpt-6-luna")
	app.WaitFor("id:composer-config-face >> text:/^Codex · GPT-6-Luna/", 3*time.Second)
	app.Key("mod+shift+m")
	app.WaitFor("id:composer-model >> text:Model: GPT-6-Luna", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:composer-provider-codex", 3*time.Second)

	// 6. A long press on the microphone opens the voice conversation.
	app.LongPress("id:composer-mic")
	app.WaitFor("id:realtime-voice-overlay", 3*time.Second)
	app.Press("id:voice-overlay-end")
	app.WaitForGone("id:realtime-voice-overlay", 3*time.Second)
}
