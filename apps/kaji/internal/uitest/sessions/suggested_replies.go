//go:build !js

package sessions

import (
	"context"
	"strings"
	"sync/atomic"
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

// prompter is a session, and the model that suggests replies to it; asked counts what the latter was asked.
type prompter struct{ asked *atomic.Int32 }

func (prompter) ID() string { return "prompter" }

func (prompter) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{
		Provider: "prompter", Label: "Agent", Status: protocol.ProviderStatusReady, Enabled: true,
		Models: []protocol.AgentModelDefinition{{Provider: "prompter", ID: "standard", Label: "Standard", IsDefault: true, IsSelectable: true}},
	}
}

func (prompter) Capabilities() protocol.AgentCapabilityFlags { return protocol.AgentCapabilityFlags{} }

func (prompter) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

func (p prompter) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	reply := "The checkout retries too now."
	if strings.Contains(req.Prompt, "Return JSON only with the field 'replies'.") {
		p.asked.Add(1)
		reply = `{"replies":["Yes, change the checkout too","No, leave the checkout as it is"]}`
		if strings.Contains(req.Prompt, "The checkout retries too now.") {
			reply = `{"replies":[]}`
		}
	}
	sink.OnAssistantDelta(reply)
	return providers.TurnResult{LastText: reply}, nil
}

// SuggestedReplies switches the suggestions on, takes one with Tab, on a phone with a press, and sends it, which is the only way it gets to the session.
func SuggestedReplies(t *testing.T) {
	asked := new(atomic.Int32)
	home := seedConversation(t, "prompter", func(string) []protocol.TimelineItem {
		return []protocol.TimelineItem{
			{Type: protocol.TimelineUserMessage, ID: "msg-1", TurnID: "turn-1", Text: "Add a retry with exponential backoff to the webhook sender."},
			{Type: protocol.TimelineAssistantMessage, ID: "reply-1", TurnID: "turn-1", Text: "The sender now retries up to five times. Should I change the checkout in the same way?"},
		}
	})
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{prompter{asked}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.MetadataGeneration = protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: "prompter"}}, SkipRecaps: true}
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	start := func(size core.Size, idiom core.Idiom) *nsgotest.App {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(idiom), fixture.EnglishStorage(nil))
		if idiom == core.IdiomPhone {
			fixture.PressMobileTab(app, "tab-spaces")
		}
		app.WaitFor("id:ws-row-ws-payments", 5*time.Second)
		return app
	}
	const first = "id:suggested-replies >> text:Yes, change the checkout too"

	app := start(core.Size{Width: 1280, Height: 820}, core.IdiomDesktop)
	app.Press("id:ws-row-ws-payments")
	app.WaitFor("text:/Should I change the checkout/", 5*time.Second)
	app.Settle()
	if app.Exists("id:suggested-replies") || asked.Load() != 0 {
		t.Fatalf("switched off, the model was asked %d times", asked.Load())
	}
	fixture.OpenSettingsSection(app, state.SettingsModels)
	app.WaitFor("id:settings-metadata-suggest-replies", 5*time.Second)
	app.ScrollIntoView("id:settings-metadata-suggest-replies")
	app.Settle()
	app.Screenshot("suggested-replies/settings")
	app.Press("id:settings-metadata-suggest-replies")
	app.WaitUntil(5*time.Second, func() bool {
		cfg, err := cl.GetDaemonConfig(t.Context())
		return err == nil && cfg.MetadataGeneration.SuggestReplies
	})
	app.Press("id:btn-settings-back")
	app.WaitFor(first, 5*time.Second)
	app.Focus("id:session-composer-input")
	app.Settle()
	app.Screenshot("suggested-replies/desktop")
	app.Key("tab")
	app.WaitUntil(3*time.Second, func() bool {
		return app.Find("id:session-composer-input").Text == "Yes, change the checkout too"
	})
	app.WaitForGone("id:suggested-replies", 3*time.Second)
	app.Clear("id:session-composer")
	app.WaitFor(first, 3*time.Second)
	if app.Exists("text:The checkout retries too now.") {
		t.Fatal("a suggestion was sent by itself")
	}

	small := start(core.Size{Width: 390, Height: 844}, core.IdiomPhone)
	small.Press("id:ws-row-ws-payments")
	small.WaitFor("id:session-composer-input", 5*time.Second)
	small.Focus("id:session-composer-input")
	small.WaitFor("id:composer-quick-replies >> id:suggested-reply >> nth=1", 5*time.Second)
	small.Settle()
	small.Screenshot("suggested-replies/phone")
	// The row is there while the message box has the focus, which a press in the native Linux window takes away. A finger does not.
	if fixture.Headless() {
		small.Press("id:composer-quick-replies >> id:suggested-reply >> nth=0")
		small.WaitUntil(3*time.Second, func() bool {
			return small.Find("id:session-composer-input").Text == "Yes, change the checkout too"
		})
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("two devices that show one turn asked the model %d times", n)
	}

	// A turn after which nothing follows has no row.
	app.Press("id:suggested-reply >> nth=0")
	app.Focus("id:session-composer-input")
	app.Key("enter")
	app.WaitFor("text:The checkout retries too now.", 10*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return asked.Load() == 2 })
	app.Settle()
	if app.Exists("id:suggested-replies") {
		t.Error("the suggestions of the turn before are still there")
	}
}
