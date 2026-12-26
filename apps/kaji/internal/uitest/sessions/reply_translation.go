//go:build !js

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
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

const (
	checkoutPrompt  = "Do the same in the checkout."
	foreignReply    = "## 変更点\n\n送信処理は `sender.go` で**5回まで**再試行します。待ち時間は毎回2倍になります。\n\n```go\nwait *= 2 // 待ち時間を2倍にする\n```\n\n- `go test ./sender` はすべて通りました。\n- 決済側も同じように変えますか？"
	translatedReply = "## What changed\n\nThe sender in `sender.go` now retries **up to five times**, and each wait is twice as long as the one before.\n\n```go\nwait *= 2 // 待ち時間を2倍にする\n```\n\n- `go test ./sender` passes.\n- Should I change the checkout in the same way?"
)

// interpreter is a session that answers in Japanese, and the model that translates it. A value in answers lets a translation through; an error fails it.
type interpreter struct{ answers chan error }

func (interpreter) ID() string { return "interpreter" }

func (interpreter) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{
		Provider: "interpreter", Label: "Agent", Status: protocol.ProviderStatusReady, Enabled: true,
		Models: []protocol.AgentModelDefinition{{Provider: "interpreter", ID: "standard", Label: "Standard", IsDefault: true, IsSelectable: true}},
	}
}

func (interpreter) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}

func (interpreter) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

func (p interpreter) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	reply := "Done."
	if strings.Contains(req.Prompt, checkoutPrompt) {
		reply = foreignReply
	}
	if strings.Contains(req.Prompt, "Return JSON only with a single field 'translations'.") {
		select {
		case err := <-p.answers:
			if err != nil {
				return providers.TurnResult{}, err
			}
		case <-ctx.Done():
			return providers.TurnResult{}, ctx.Err()
		}
		var prose []string
		for _, block := range strings.Split(translatedReply, "\n\n") {
			if !strings.HasPrefix(block, "```") {
				prose = append(prose, block)
			}
		}
		raw, err := json.Marshal(map[string][]string{"translations": prose})
		if err != nil {
			return providers.TurnResult{}, err
		}
		reply = string(raw)
	}
	sink.OnAssistantDelta(reply)
	return providers.TurnResult{LastText: reply}, nil
}

// ReplyTranslation covers a reply in another language: it is translated on request, its code stays, the original is one press away, and the conversation keeps what the session wrote.
func ReplyTranslation(t *testing.T) {
	answers := make(chan error, 1)
	home := seedConversation(t, "interpreter", func(string) []protocol.TimelineItem {
		return []protocol.TimelineItem{
			{Type: protocol.TimelineUserMessage, ID: "msg-1", TurnID: "turn-1", Text: "Add a retry with exponential backoff to the webhook sender."},
			{Type: protocol.TimelineAssistantMessage, ID: "reply-1", TurnID: "turn-1", Text: foreignReply},
		}
	})
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{interpreter{answers}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MetadataGeneration = protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: "interpreter"}}, SkipRecaps: true}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	start := func(size core.Size, idiom core.Idiom, stored map[string]string) *nsgotest.App {
		return nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(idiom), fixture.EnglishStorage(stored))
	}
	const original, translated = "text:/送信処理は/", "text:/now retries/"

	app := start(core.Size{Width: 1280, Height: 820}, core.IdiomDesktop, nil)
	app.WaitFor("id:ws-row-ws-payments", 5*time.Second)
	app.Press("id:ws-row-ws-payments")
	app.WaitFor(original, 5*time.Second)
	app.WaitFor("id:reply-translate", 5*time.Second)
	app.Settle()
	app.Screenshot("reply-translation/original")

	app.Press("id:reply-translate")
	app.WaitFor("text:Translating…", 3*time.Second)
	if !app.Exists(original) {
		t.Fatal("the original is gone before its translation is there")
	}
	// Stopped, it asks again from the start.
	app.Press("id:reply-translation-toggle")
	app.WaitForGone("id:reply-translation", 3*time.Second)
	app.Press("id:reply-translate")
	app.WaitFor("text:Translating…", 3*time.Second)
	// The daemon finishes the first request too, for nobody.
	answers <- nil
	answers <- nil
	app.WaitFor(translated, 10*time.Second)
	if app.Exists(original) || !app.Exists("text:/待ち時間を2倍にする/") {
		t.Fatal("the translation does not stand in the place of the reply, with its code as it was")
	}
	app.Settle()
	app.Screenshot("reply-translation/translated")
	app.Press("id:reply-copy")
	if got := app.Clipboard; got != translatedReply {
		t.Errorf("copied %q", got)
	}

	app.Press("id:reply-translation-toggle")
	app.WaitFor(original, 3*time.Second)
	app.WaitForGone("id:reply-translation", 3*time.Second)
	// It is known by now, so it comes back without the model.
	app.Press("id:reply-translate")
	app.WaitFor(translated, 3*time.Second)
	rows, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: "se-webhooks"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows.Rows {
		if r.Item.ID == "reply-1" && r.Item.Text != foreignReply {
			t.Errorf("the conversation keeps %q", r.Item.Text)
		}
	}

	phone := start(core.Size{Width: 390, Height: 844}, core.IdiomPhone, nil)
	phone.WaitFor("id:tab-bar", 8*time.Second)
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, "ws-payments")
	phone.Press("id:ws-row-ws-payments")
	phone.WaitFor("id:assistant-message", 8*time.Second)
	phone.LongPress("id:assistant-message")
	phone.WaitFor("id:message-translate", 3*time.Second)
	phone.Settle()
	phone.Screenshot("reply-translation/phone-actions")
	answers <- errors.New("the model is overloaded")
	phone.Press("id:message-translate")
	const failure = "label:/could not be translated.*overloaded/"
	phone.WaitFor(failure, 10*time.Second)
	phone.Press(failure + " >> role:button")
	fixture.ExpireToasts(phone)
	phone.WaitForGone(failure, 3*time.Second)
	phone.LongPress("id:assistant-message")
	phone.WaitFor("id:message-translate", 3*time.Second)
	answers <- nil
	phone.Press("id:message-translate")
	phone.WaitFor(translated, 10*time.Second)
	// The words fade in one after the other.
	phone.Advance(2 * time.Second)
	phone.Screenshot("reply-translation/phone")
	phone.Press("id:reply-translation-toggle")
	phone.WaitFor(original, 3*time.Second)

	// With the switch in Settings the reply that ends a turn is translated without a press: the one a conversation opens with, and each new one.
	following := start(core.Size{Width: 1280, Height: 820}, core.IdiomDesktop, map[string]string{"kaji.translateReplies": `{"version":0,"value":true}`})
	following.WaitFor("id:ws-row-ws-payments", 5*time.Second)
	following.Press("id:ws-row-ws-payments")
	following.WaitFor("text:Translating…", 5*time.Second)
	answers <- nil
	following.WaitFor(translated, 10*time.Second)
	following.Press("id:reply-translation-toggle")
	following.WaitFor(original, 3*time.Second)
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: "se-webhooks", Text: checkoutPrompt}); err != nil {
		t.Fatal(err)
	}
	following.WaitFor("text:Translating…", 10*time.Second)
	answers <- nil
	following.WaitFor(translated, 10*time.Second)
	if !following.Exists(original) {
		t.Error("the reply whose original the reader wanted is translated again")
	}
	following.Settle()
	following.Screenshot("reply-translation/as-it-arrives")
}
