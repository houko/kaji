//go:build !js

package sessions

import (
	"context"
	"os"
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
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const recapSentence = "I made the webhook sender retry five times and its tests pass. Tell me whether a declined card should count as a failure, then I can finish the checkout."

const recapAsk = "Retry failed webhooks with a growing wait"

// recapProvider is an agent that is done with its work, and the model that sums it up.
type recapProvider struct{}

func (recapProvider) ID() string { return "recapper" }

func (recapProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{
		Provider: "recapper", Label: "Agent", Status: protocol.ProviderStatusReady, Enabled: true,
		Models: []protocol.AgentModelDefinition{{Provider: "recapper", ID: "standard", Label: "Standard", IsDefault: true, IsSelectable: true}},
	}
}

func (recapProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}

func (recapProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

func (recapProvider) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	reply := "A declined card now ends the checkout without a retry."
	if strings.Contains(req.Prompt, "Return JSON only with the fields 'ask' and 'recap'.") {
		reply = `{"ask":"` + recapAsk + `","recap":"` + recapSentence + `"}`
	}
	sink.OnAssistantDelta(reply)
	return providers.TurnResult{LastText: reply}, nil
}

// seedRecapHome writes a daemon home with a session that did some work and waits for an answer.
func seedRecapHome(t *testing.T) string {
	t.Helper()
	return seedConversation(t, "recapper", func(dir string) []protocol.TimelineItem {
		return []protocol.TimelineItem{
			{Type: protocol.TimelineUserMessage, ID: "msg-1", TurnID: "turn-1", Text: "Add a retry with exponential backoff to the webhook sender."},
			{Type: protocol.TimelineToolCall, ID: "tool-1", TurnID: "turn-1", ToolName: "Edit", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: dir + "/sender.go"}},
			{Type: protocol.TimelineAssistantMessage, ID: "reply-1", TurnID: "turn-1", Text: "The sender now retries five times, doubling the wait each time. All tests pass."},
			{Type: protocol.TimelineUserMessage, ID: "msg-2", TurnID: "turn-2", Text: "Good. Do the same for the checkout."},
			{Type: protocol.TimelineAssistantMessage, ID: "reply-2", TurnID: "turn-2", Text: "Before I change it: should a declined card count as a failure, so that the checkout tries it again?"},
		}
	})
}

// seedConversation writes a daemon home with the session "Payment webhooks" of a provider and what was said in it.
func seedConversation(t *testing.T, provider string, items func(dir string) []protocol.TimelineItem) string {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "shop-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = st.SaveProject(protocol.Project{ID: "proj-shop", Name: "Shop", Path: dir})
	must(err)
	_, err = st.SaveWorkspace(protocol.Workspace{ID: "ws-payments", ProjectID: "proj-shop", Title: "Payments", Cwd: dir})
	must(err)
	snap := protocol.SessionSnapshot{ID: "se-webhooks", Title: "Payment webhooks", WorkspaceID: "ws-payments", ProjectID: "proj-shop", Cwd: dir, Provider: provider, Model: "standard", Status: protocol.SessionStatusIdle}
	_, err = st.SaveSession(snap)
	must(err)
	for _, it := range items(dir) {
		row, err := st.AppendTimelineRow(snap.ID, 0, it)
		must(err)
		snap.LastSequence = row.Sequence
	}
	_, err = st.SaveSession(snap)
	must(err)
	return home
}

// SessionRecap covers the recap of a session its user comes back to: it shows above the composer, stays out of the conversation and goes with the next message.
func SessionRecap(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: seedRecapHome(t), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{recapProvider{}}, RecapIdle: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	setSkip := func(skip bool) {
		t.Helper()
		cfg, err := cl.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cfg.MetadataGeneration = protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: "recapper"}}, SkipRecaps: skip}
		if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
			t.Fatal(err)
		}
	}
	setSkip(true)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:ws-row-ws-payments", 5*time.Second)
	app.Press("id:ws-row-ws-payments")
	app.WaitFor("id:session-composer", 5*time.Second)
	app.WaitFor("text:Good. Do the same for the checkout.", 5*time.Second)
	app.Settle()
	if app.Exists("id:session-recap") {
		t.Fatal("recaps are switched off")
	}
	app.Screenshot("session-recap/off")

	// The test's own client stands for the user's device, as the window of a test run may count as hidden.
	setSkip(false)
	if err := cl.SendClientHeartbeat(ctx, protocol.ClientHeartbeat{DeviceType: "desktop", AppVisible: true, LastActivityAt: time.Now().UTC(), FocusedSessionID: "se-webhooks"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:session-recap-text", 10*time.Second)
	if got := app.Find("id:session-recap-text"); got.Text != recapSentence || got.Frame.Size.Height < 13 {
		t.Fatalf("recap = %q, %g high", got.Text, got.Frame.Size.Height)
	}
	if got := app.Find("id:session-recap-ask"); got.Text != "You asked for: "+recapAsk {
		t.Fatalf("the request in the recap = %q", got.Text)
	}
	app.Settle()
	app.Screenshot("session-recap/shown")

	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: "se-webhooks", Text: "No, end it there."}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(ctx, "se-webhooks", 20000); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("text:A declined card now ends the checkout without a retry.", 5*time.Second)
	app.WaitForGone("id:session-recap", 3*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "models")
	app.ScrollIntoView("id:settings-metadata-recaps")
	app.WaitFor("id:settings-metadata-recaps", 3*time.Second)
	app.Settle()
	app.Screenshot("session-recap/setting")
	app.Press("id:settings-metadata-recaps")
	app.WaitUntil(5*time.Second, func() bool {
		cfg, err := cl.GetDaemonConfig(ctx)
		return err == nil && cfg.MetadataGeneration.SkipRecaps
	})
	app.Press("id:settings-metadata-titles-follow")
	app.WaitUntil(5*time.Second, func() bool {
		cfg, err := cl.GetDaemonConfig(ctx)
		return err == nil && cfg.MetadataGeneration.TitlesFollow
	})
	app.Settle()
	app.Screenshot("session-recap/titles-follow")
}
