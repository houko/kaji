//go:build !js

package navigation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm/kaji/packages/daemon/providers"
	"github.com/yldm/kaji/packages/daemon/server"
	"github.com/yldm/kaji/packages/protocol"
)

// A local test provider exercises the normal provider contract, including
// the file and message handoff. It never contacts an external account.
type deliveryProvider struct{ *providers.MockProvider }

func (deliveryProvider) ID() string { return "studio-fixture" }
func (p deliveryProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.MockProvider.Snapshot(ctx)
	s.Provider = p.ID()
	return s
}
func (deliveryProvider) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	var text string
	switch {
	case strings.Contains(r.Prompt, "[Studio plan"):
		text = `[{"role":"Builder","task":"Build a landing page"},{"role":"Inspector","task":"Inspect the page"}]`
		if strings.Contains(r.Prompt, "Cancel me") {
			<-ctx.Done()
			return providers.TurnResult{}, ctx.Err()
		}
	case strings.Contains(r.Prompt, "Your role: Builder"):
		if err := os.WriteFile(filepath.Join(r.Cwd, "index.html"), []byte("<h1>Tiny Calendar</h1>"), 0644); err != nil {
			return providers.TurnResult{}, err
		}
		text = "Built index.html"
	case strings.Contains(r.Prompt, "Your role: Inspector"):
		data, err := os.ReadFile(filepath.Join(r.Cwd, "index.html"))
		if err != nil || string(data) != "<h1>Tiny Calendar</h1>" || !strings.Contains(r.Prompt, "Built index.html") {
			return providers.TurnResult{}, errors.New("missing handoff")
		}
		text = "Inspected heading"
	case strings.Contains(r.Prompt, "[Studio review]") && strings.Contains(r.Prompt, "Inspected heading"):
		text = "Verified Tiny Calendar"
	default:
		return providers.TurnResult{}, errors.New("unexpected turn")
	}
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

func StudioDelivery(t *testing.T) {
	provider := deliveryProvider{providers.NewMockProvider()}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{provider}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 32*time.Second)
	defer cancel()
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Product Lead", Provider: provider.ID()})
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.StudioOrder{BotID: b.ID, Room: "engineering", Brief: "Tiny calendar", Seats: 2}
	wait := func(id string) protocol.BotItem {
		t.Helper()
		for ctx.Err() == nil {
			items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{BotID: b.ID})
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range items {
				if item.ID == id && item.Status != protocol.BotItemInProgress {
					return item
				}
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatal("team did not settle")
		return protocol.BotItem{}
	}
	item, err := cl.StudioOrder(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	result := wait(item.ID)
	if result.Summary != "Verified Tiny Calendar" {
		t.Fatalf("handoff failed: %+v", result)
	}
	lead, err := cl.GetAgent(ctx, item.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(lead.Cwd, "index.html")); err != nil || string(data) != "<h1>Tiny Calendar</h1>" {
		t.Fatal("product missing", err)
	}
	req.Seats = 1
	item, err = cl.StudioOrder(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if stopped := wait(item.ID); stopped.Studio.Phase != "stopped" || len(stopped.Studio.Hires) != 0 {
		t.Fatal("accepted excess hires")
	}
	req.Brief = "Cancel me"
	item, err = cl.StudioOrder(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	for ctx.Err() == nil {
		a, err := cl.GetAgent(ctx, item.AgentID)
		if err != nil {
			t.Fatal(err)
		}
		if a.Status == protocol.AgentStatusRunning {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := cl.AbortAgent(ctx, item.AgentID); err != nil {
		t.Fatal(err)
	}
	if stopped := wait(item.ID); stopped.Studio.Phase != "stopped" || len(stopped.Studio.Hires) != 0 {
		t.Fatal("hired after cancellation")
	}
}
