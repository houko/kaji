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
	case strings.HasPrefix(r.Prompt, "[Studio work product]"):
		text = "Acceptance: calendar title"
	case strings.HasPrefix(r.Prompt, "[Studio work meeting]"):
		if !strings.Contains(r.Prompt, "Acceptance: calendar title") {
			return providers.TurnResult{}, errors.New("missing product brief")
		}
		text = "Agreed scope: calendar"
	case strings.HasPrefix(r.Prompt, "[Studio work design]"):
		if !strings.Contains(r.Prompt, "Agreed scope: calendar") {
			return providers.TurnResult{}, errors.New("missing meeting decision")
		}
		if err := os.WriteFile(filepath.Join(r.Cwd, "design.txt"), []byte("Tiny Calendar"), 0644); err != nil {
			return providers.TurnResult{}, err
		}
		text = "Prototype in design.txt"
	case strings.HasPrefix(r.Prompt, "[Studio work engineering]") && strings.Contains(r.Prompt, "Prototype in design.txt"):
		data, err := os.ReadFile(filepath.Join(r.Cwd, "design.txt"))
		if err != nil {
			return providers.TurnResult{}, err
		}
		if err := os.WriteFile(filepath.Join(r.Cwd, "index.html"), []byte("<h1>"+string(data)+"</h1>"), 0644); err != nil {
			return providers.TurnResult{}, err
		}
		text = "Built index.html"
	case strings.HasPrefix(r.Prompt, "[Studio work launch]") && strings.Contains(r.Prompt, "Built index.html"):
		data, err := os.ReadFile(filepath.Join(r.Cwd, "index.html"))
		if err != nil || string(data) != "<h1>Tiny Calendar</h1>" {
			return providers.TurnResult{}, errors.New("missing implementation")
		}
		text = "Inspected heading"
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
			items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{})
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
	second, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Other Lead", Provider: provider.ID()})
	if err != nil {
		t.Fatal(err)
	}
	concurrent := protocol.StudioOrder{BotID: second.ID, Room: "engineering", Brief: "Second calendar", Seats: 2, ContinueFrom: item.ID}
	if _, err := cl.StudioOrder(ctx, concurrent); err == nil {
		t.Fatal("second manager entered a busy workspace")
	}
	concurrent.ContinueFrom = ""
	other, err := cl.StudioOrder(ctx, concurrent)
	if err != nil || other.WorkspaceID == item.WorkspaceID {
		t.Fatal("independent commission blocked", err)
	}
	if done := wait(other.ID); done.Summary != "Verified Tiny Calendar" {
		t.Fatal("independent team did not finish during the first assignment", done)
	}
	if a, err := cl.GetAgent(ctx, item.AgentID); err != nil || a.Status != protocol.AgentStatusRunning {
		t.Fatal("first assignment was interrupted", err)
	}
	if err := cl.AbortAgent(ctx, item.AgentID); err != nil {
		t.Fatal(err)
	}
	if stopped := wait(item.ID); stopped.Studio.Phase != "stopped" || len(stopped.Studio.Hires) != 0 {
		t.Fatal("hired after cancellation")
	}
	employee, err := cl.Employ(ctx, protocol.StudioEmployee{Room: "design", Name: "Ada", Skill: "Prototyping", Look: 11})
	if err != nil || employee.ID == "" || employee.Seat != 1 {
		t.Fatal("hire", employee, err)
	}
	item, err = cl.StudioOrder(ctx, protocol.StudioOrder{BotID: b.ID, Room: "product", Seats: 3, Brief: "Calendar workflow", Delivery: true})
	if err != nil {
		t.Fatal(err)
	}
	delivered := wait(item.ID)
	m := delivered.Studio
	if m == nil || m.Phase != "review" || delivered.Summary != "Verified Tiny Calendar" || len(m.Steps) != 8 || len(m.Hires) != 3 || m.Hires[0].EmployeeID != employee.ID {
		t.Fatalf("workflow failed: %+v %s", m, delivered.WaitReason)
	}
	for i, room := range []string{"product", "meeting", "meeting", "meeting", "meeting", "design", "engineering", "launch"} {
		step := m.Steps[i]
		if step.Room != room || step.AgentID == "" || step.Report == "" {
			t.Fatalf("step %d %+v", i, step)
		}
	}
	for i, h := range m.Hires {
		if h.AgentID != m.Steps[i+1].AgentID || h.AgentID != m.Steps[i+5].AgentID {
			t.Fatalf("participant changed after meeting: %+v", h)
		}
	}
	employee.Room = "marketing"
	employee.Seat = 0
	moved, err := cl.Employ(ctx, employee)
	if err != nil || moved.Room != "marketing" || moved.ID != employee.ID || moved.HiredAt != employee.HiredAt {
		t.Fatal("transfer", moved, err)
	}
	if _, err := cl.Employ(ctx, employee); err == nil {
		t.Fatal("stale transfer overwrote employee")
	}

}
