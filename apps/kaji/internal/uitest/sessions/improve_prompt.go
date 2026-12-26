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
	hastyPrompt    = "same for checkout pls, but declined card is not a failure, no retry for that, and @checkout/retry_test.go needs cases for both, max 3 not 5"
	improvedPrompt = "Add the same retry to the checkout, with these differences:\n- Retry at most 3 times instead of 5.\n- Do not retry a declined card; it is not a failure.\n\nAdd cases for both to @checkout/retry_test.go."
)

// copywriter is a session, and the model that writes its prompts anew. A value in answers lets an answer through; an error fails it. Every other prompt goes to sent.
type copywriter struct {
	answers chan error
	sent    chan string
}

func (copywriter) ID() string { return "recapper" }

func (copywriter) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{
		Provider: "recapper", Label: "Agent", Status: protocol.ProviderStatusReady, Enabled: true,
		Models: []protocol.AgentModelDefinition{{Provider: "recapper", ID: "standard", Label: "Standard", IsDefault: true, IsSelectable: true}},
	}
}

func (copywriter) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}

func (copywriter) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

func (p copywriter) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	reply := "Done."
	if strings.Contains(req.Prompt, "Return JSON only with a single field 'prompt'.") {
		select {
		case err := <-p.answers:
			if err != nil {
				return providers.TurnResult{}, err
			}
		case <-ctx.Done():
			return providers.TurnResult{}, ctx.Err()
		}
		raw, err := json.Marshal(map[string]string{"prompt": improvedPrompt})
		if err != nil {
			return providers.TurnResult{}, err
		}
		reply = string(raw)
	} else {
		p.sent <- req.Prompt
	}
	sink.OnAssistantDelta(reply)
	return providers.TurnResult{LastText: reply}, nil
}

// ImprovePrompt covers the draft that the metadata model writes anew: it is asked on request, the draft waits in the composer, one press brings the user's words back, typing wins over the answer, and nothing is sent by itself.
func ImprovePrompt(t *testing.T) {
	model := copywriter{answers: make(chan error, 1), sent: make(chan string, 4)}
	d, err := server.Start(server.Options{HomeDir: seedRecapHome(t), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{model}})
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
	cfg.MetadataGeneration = protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: "recapper"}}, SkipRecaps: true}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	start := func(size core.Size, idiom core.Idiom) *nsgotest.App {
		return nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(idiom), fixture.EnglishStorage(nil))
	}
	composer := func(app *nsgotest.App, want string) {
		t.Helper()
		app.WaitUntil(10*time.Second, func() bool { return app.Find("id:session-composer-input").Text == want })
	}

	app := start(core.Size{Width: 1280, Height: 820}, core.IdiomDesktop)
	app.WaitFor("id:ws-row-ws-payments", 5*time.Second)
	app.Press("id:ws-row-ws-payments")
	app.WaitFor("id:session-composer-input", 5*time.Second)
	app.WaitFor("text:/declined card/", 5*time.Second)
	app.Type("id:session-composer", hastyPrompt)
	composer(app, hastyPrompt)
	app.Settle()
	app.Screenshot("improve-prompt/draft")
	improve := func() {
		t.Helper()
		app.Press("id:composer-send-options")
		app.WaitFor("id:composer-improve-prompt", 3*time.Second)
		app.Press("id:composer-improve-prompt")
		app.WaitFor("text:Improving the prompt…", 3*time.Second)
	}
	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-improve-prompt", 3*time.Second)
	app.Settle()
	app.Screenshot("improve-prompt/menu")
	app.Key("escape")
	app.WaitForGone("id:composer-improve-prompt", 3*time.Second)

	improve()
	if got := app.Find("id:session-composer-input").Text; got != hastyPrompt {
		t.Fatalf("while the model writes, the composer holds %q", got)
	}
	model.answers <- nil
	composer(app, improvedPrompt)
	app.WaitFor("text:Prompt improved", 3*time.Second)
	app.Settle()
	app.Screenshot("improve-prompt/improved")
	app.Press("id:prompt-improvement-back")
	composer(app, hastyPrompt)
	app.WaitForGone("id:prompt-improvement", 3*time.Second)

	// What is typed while the model writes stays, and its answer goes nowhere.
	improve()
	app.Type("id:session-composer", ".")
	app.WaitForGone("id:prompt-improvement", 3*time.Second)
	typed := app.Find("id:session-composer-input").Text
	model.answers <- nil
	app.WaitUntil(5*time.Second, func() bool { return len(model.answers) == 0 })
	time.Sleep(300 * time.Millisecond)
	app.Settle()
	if got := app.Find("id:session-composer-input").Text; got != typed || typed == hastyPrompt {
		t.Fatalf("the composer holds %q after typing %q", got, typed)
	}
	select {
	case got := <-model.sent:
		t.Fatalf("a prompt was sent: %q", got)
	default:
	}
	improve()
	model.answers <- nil
	composer(app, improvedPrompt)
	app.Focus("id:session-composer-input")
	app.Key("enter")
	composer(app, "")
	app.WaitForGone("id:prompt-improvement", 3*time.Second)
	select {
	case got := <-model.sent:
		if !strings.Contains(got, improvedPrompt) {
			t.Errorf("the session got %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("the improved prompt was not sent")
	}

	phone := start(core.Size{Width: 390, Height: 844}, core.IdiomPhone)
	phone.WaitFor("id:tab-bar", 8*time.Second)
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, "ws-payments")
	phone.Press("id:ws-row-ws-payments")
	phone.WaitFor("id:session-composer-input", 8*time.Second)
	phone.Type("id:session-composer-input", hastyPrompt)
	composer(phone, hastyPrompt)
	ask := func() {
		t.Helper()
		phone.LongPress("id:composer-send")
		phone.WaitFor("id:composer-improve-prompt", 3*time.Second)
	}
	ask()
	phone.Settle()
	phone.Screenshot("improve-prompt/phone-menu")
	phone.Press("id:composer-improve-prompt")
	phone.WaitFor("text:Improving the prompt…", 3*time.Second)
	model.answers <- errors.New("the model is overloaded")
	phone.WaitFor("text:/could not be improved.*overloaded/", 10*time.Second)
	composer(phone, hastyPrompt)
	ask()
	phone.Press("id:composer-improve-prompt")
	model.answers <- nil
	composer(phone, improvedPrompt)
	phone.WaitForGone("id:composer-more-sheet", 3*time.Second)
	phone.WaitFor("text:Prompt improved", 3*time.Second)
	phone.Settle()
	phone.Screenshot("improve-prompt/phone")
	phone.Press("id:prompt-improvement-back")
	composer(phone, hastyPrompt)
}
