//go:build !js

package server

import (
	"context"
	"fmt"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/providers"
	"github.com/yldm/kaji/packages/protocol"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type companyProvider struct {
	swarmTestProvider
	peers        chan struct{}
	invalidReply bool
	repairs      atomic.Int32
}

func (p *companyProvider) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	text := "Work reviewed"
	switch {
	case strings.HasPrefix(r.Prompt, "[Studio plan "):
		text = `[{"role":"Owner","task":"Review this stage"}]`
	case strings.HasPrefix(r.Prompt, "[Studio tasks]"):
		text = `[{"title":"make art","department":"design"},{"title":"make game","department":"engineering"},{"title":"add tests","department":"launch","dependsOn":[1,2]}]`
	case strings.HasPrefix(r.Prompt, "[Studio manager]"):
		text = `{"action":"approve","reason":"verified"}`
		if p.invalidReply {
			text = "looks good"
		}
	case strings.HasPrefix(r.Prompt, "[Studio repair]"):
		p.repairs.Add(1)
		if err := os.WriteFile(filepath.Join(r.Cwd, "fixed"), []byte("done"), 0600); err != nil {
			return providers.TurnResult{}, err
		}
	case strings.Contains(r.Prompt, "Your sole assignment"):
		name := "game"
		if strings.Contains(r.Prompt, "#1: make art") {
			name = "art"
			select {
			case p.peers <- struct{}{}:
			case <-ctx.Done():
				return providers.TurnResult{}, ctx.Err()
			case <-time.After(8 * time.Second):
				return providers.TurnResult{}, fmt.Errorf("engineering not concurrent")
			}
		} else if strings.Contains(r.Prompt, "#2: make game") {
			select {
			case <-p.peers:
			case <-ctx.Done():
				return providers.TurnResult{}, ctx.Err()
			case <-time.After(8 * time.Second):
				return providers.TurnResult{}, fmt.Errorf("design not concurrent")
			}
		} else {
			name = "tests"
			for _, f := range []string{"art", "game"} {
				if _, err := os.Stat(filepath.Join(r.Cwd, f)); err != nil {
					return providers.TurnResult{}, err
				}
			}
		}
		if err := os.WriteFile(filepath.Join(r.Cwd, name), []byte(name), 0600); err != nil {
			return providers.TurnResult{}, err
		}
	}
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

func TestStudioManagedCompany(t *testing.T) {
	for _, scenario := range []string{"approved", "bad-verdict", "failed-twice", "checkout-drift"} {
		t.Run(scenario, func(t *testing.T) { testStudioManagedCompany(t, scenario) })
	}
}

func testStudioManagedCompany(t *testing.T, scenario string) {
	p := &companyProvider{peers: make(chan struct{}), invalidReply: scenario == "bad-verdict"}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := t.Context()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Manager", Provider: p.ID(), Model: "script", PermissionMode: protocol.BotPermAsk})
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	shipGit(t, repo, "init", "-q", "-b", "main")
	shipGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "initial")
	project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	order := protocol.StudioOrder{Company: true, Managed: true, Enqueue: true, RecruitHeads: true, Room: "product", Brief: "Build a puzzle", Seats: 2, BotID: b.ID, ProjectID: project.ID, Check: "test -f art && test -f game && test -f tests && test -f fixed"}
	if _, err = cl.StudioOrder(ctx, order); err == nil {
		t.Fatal("missing budget accepted")
	}
	order.BudgetUSD = 10
	gates := []int{5, 9}
	wantRepairs := int32(1)
	switch scenario {
	case "bad-verdict":
		gates, wantRepairs = []int{0}, 0
	case "failed-twice":
		gates, order.Check = []int{3}, "exit 1"
	case "checkout-drift":
		gates, order.Check, wantRepairs = []int{3}, "touch unexpected && exit 1", 0
	}
	first, err := cl.StudioOrder(ctx, order)
	if err != nil {
		t.Fatal(err)
	}
	for _, gate := range gates {
		var pending protocol.BotItem
		waitFor(t, 40*time.Second, "managed stage", func() bool {
			list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
			if err != nil || len(list) != 10 {
				t.Fatal(len(list), err)
			}
			for _, it := range list {
				m := it.Studio
				if m.Cycle != first.Studio.Cycle || m.ManagerID != b.ID {
					t.Fatal("manager changed")
				}
				if m.Stage > gate && it.Status != protocol.BotItemPlanned {
					t.Fatal("skipped owner approval")
				}
				if it.Status == protocol.BotItemNeedsYou {
					if m.Stage != gate || m.Phase != "review" {
						t.Fatalf("stage %d: %s %s %s", m.Stage, m.Phase, m.DecisionReason, it.WaitReason)
					}
					pending = it
				}
				if m.Stage == 3 && it.Status == protocol.BotItemClosed {
					if len(m.Tasks) != 3 || len(m.Hires) < 3 || m.Tasks[0].WorkspaceID == m.Tasks[1].WorkspaceID || m.Hires[0].Department != "design" || m.Hires[2].Department != "launch" || m.ReworkReason == "" || !m.Evidence.Passed() || m.Decision != "approve" {
						t.Fatalf("engineering: %+v", m)
					}
				}
			}
			return pending.ID != ""
		})
		reports, err := cl.StudioReports(ctx)
		if err != nil || len(reports) == 0 || len(reports[0].Jobs) != 1 || reports[0].Jobs[0].ItemID != pending.ID {
			t.Fatal(reports, err)
		}
		if p.repairs.Load() != wantRepairs || pending.Studio.Decision != "escalate" {
			t.Fatalf("repairs %d, decision %s", p.repairs.Load(), pending.Studio.Decision)
		}
		if scenario != "approved" {
			if pending.Studio.DecisionReason == "" {
				t.Fatal("missing escalation reason")
			}
			break
		}
		pending.Status = protocol.BotItemClosed
		if _, err := cl.UpsertBotItem(ctx, pending); err != nil {
			t.Fatal(err)
		}
	}
	if shipGit(t, repo, "status", "--porcelain") != "" {
		t.Fatal("changed original checkout")
	}
}
