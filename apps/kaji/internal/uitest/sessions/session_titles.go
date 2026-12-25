//go:build !js

package sessions

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// titleWriterProvider stands in for the metadata generation model: it answers session title prompts with the next title in line and workspace naming prompts with a fixed name.
type titleWriterProvider struct {
	mu     sync.Mutex
	titles []string
}

func (p *titleWriterProvider) ID() string { return "titlewriter" }

func (p *titleWriterProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{
		Provider: "titlewriter", Label: "Title Writer", Status: protocol.ProviderStatusReady, Enabled: true,
		Models: []protocol.AgentModelDefinition{{Provider: "titlewriter", ID: "small", Label: "Small", IsDefault: true}},
	}
}

func (p *titleWriterProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}

func (p *titleWriterProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

func (p *titleWriterProvider) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	reply := `{"title":"Invoice retry backoff","branch":"feat/invoice-retry"}`
	if strings.Contains(req.Prompt, "Return JSON only with a single field 'title'.") {
		p.mu.Lock()
		reply = `{"title":"` + p.titles[0] + `"}`
		if len(p.titles) > 1 {
			p.titles = p.titles[1:]
		}
		p.mu.Unlock()
	}
	sink.OnAssistantDelta(reply)
	return providers.TurnResult{LastText: reply}, nil
}

func SessionTitlesVisualAcceptance(t *testing.T) {
	writer := &titleWriterProvider{titles: []string{"Retry failed invoices with backoff", "Log every invoice retry attempt"}}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{writer}})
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
	cfg.MetadataGeneration.Providers = []protocol.MetadataGenerationProvider{{Provider: "titlewriter"}}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "billing-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"},
		InitialPrompt:  "invoices that fail to charge are never retried, can you add retries with backoff?",
	})
	if err != nil || created.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	wsID, sessionID := created.Workspace.ID, created.Session.ID
	if _, err := cl.WaitForFinish(ctx, sessionID, 20000); err != nil {
		t.Fatal(err)
	}
	// The demo agent keeps the title cut from its prompt until it is regenerated.
	cut := created.Session.Title
	waitSessionTitle(t, cl, sessionID, cut, protocol.TitleSourceAuto)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	tab := "id:session-tab-" + sessionID
	app.WaitFor("id:ws-row-"+wsID+" >> text:Invoice retry backoff", 10*time.Second)
	app.Press("id:ws-row-" + wsID)
	app.WaitFor(tab+" >> text:"+cut, 5*time.Second)

	// Regenerate title on an auto title replaces it at once.
	app.RightClick(tab)
	app.WaitFor("id:session-tab-regenerate-title-"+sessionID, 3*time.Second)
	app.Settle()
	app.Screenshot("session-titles/session-menu")
	app.Press("id:session-tab-regenerate-title-" + sessionID)
	app.WaitFor(tab+" >> text:Retry failed invoices with backoff", 10*time.Second)
	app.Settle()
	app.Screenshot("session-titles/regenerated")

	// A title the user chose asks before it is replaced.
	if _, err := cl.UpdateSession(ctx, protocol.UpdateSessionRequest{SessionID: sessionID, Title: "My invoice notes"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor(tab+" >> text:My invoice notes", 5*time.Second)
	app.RightClick(tab)
	app.Press("id:session-tab-regenerate-title-" + sessionID)
	app.WaitFor("id:title-regenerate-dialog", 3*time.Second)
	app.WaitFor("text:Replace “My invoice notes”?", 3*time.Second)
	app.Settle()
	app.Screenshot("session-titles/confirm-user-title")
	app.Press("id:title-regenerate-confirm")
	app.WaitForGone("id:title-regenerate-dialog", 3*time.Second)
	waitSessionTitle(t, cl, sessionID, "Log every invoice retry attempt", protocol.TitleSourceAuto)
	app.WaitFor(tab+" >> text:Log every invoice retry attempt", 10*time.Second)

	// The sidebar row menu regenerates a renamed workspace title after the same confirmation; the folder keeps its name.
	if _, err := cl.RenameWorkspace(ctx, wsID, "Billing chores"); err != nil {
		t.Fatal(err)
	}
	row := "id:ws-row-" + wsID
	app.WaitFor(row+" >> text:Billing chores", 5*time.Second)
	app.RightClick(row)
	app.Press("id:ws-menu-more-" + wsID)
	app.WaitFor("id:ws-menu-regenerate-title-"+wsID, 3*time.Second)
	app.Settle()
	app.Screenshot("session-titles/workspace-menu")
	app.Press("id:ws-menu-regenerate-title-" + wsID)
	app.WaitFor("text:Replace “Billing chores”?", 3*time.Second)
	app.Press("id:title-regenerate-confirm")
	app.WaitFor(row+" >> text:Invoice retry backoff", 10*time.Second)
	app.Settle()
	app.Screenshot("session-titles/workspace-regenerated")
}

// waitSessionTitle waits until the daemon reports the session's title and title source.
func waitSessionTitle(t *testing.T, cl *client.Client, sessionID, title string, source protocol.TitleSource) {
	t.Helper()
	var (
		lastAg  protocol.SessionSnapshot
		lastErr error
	)
	if !fixture.Poll(20*time.Second, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		lastAg, lastErr = cl.GetSession(ctx, sessionID)
		cancel()
		return lastErr == nil && lastAg.Title == title && lastAg.TitleSource == source
	}) {
		t.Fatalf("session title = %q (%s), %v; want %q (%s)", lastAg.Title, lastAg.TitleSource, lastErr, title, source)
	}
}
