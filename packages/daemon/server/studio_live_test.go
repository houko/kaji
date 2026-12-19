//go:build !js

package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/providers"
	"github.com/yldm/kaji/packages/protocol"
)

// Only the isolated opt-in acceptance test can use this wrapper. Reserve before starting a turn, including failures.
type studioSubscription struct {
	*providers.CodexProvider
	turns atomic.Int32
	limit int32
	dir   string
	log   func(string, ...any)
}

func (p *studioSubscription) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	n := p.turns.Add(1)
	if n > p.limit {
		return providers.TurnResult{}, errors.New("acceptance turn limit reached")
	}
	f, err := os.OpenFile(filepath.Join(p.dir, fmt.Sprintf("turn-%02d", n)), os.O_EXCL|os.O_WRONLY|os.O_CREATE, 0600)
	if err != nil {
		return providers.TurnResult{}, err
	}
	if err = f.Close(); err != nil {
		return providers.TurnResult{}, err
	}
	req.Launch = providers.LaunchOverride{Command: []string{"codex", "-c", `model_provider="openai"`, "-c", `forced_login_method="chatgpt"`, "-c", `model_reasoning_effort="low"`}}
	req.McpServers = nil
	req.Options = nil
	req.Env = nil
	req.LaunchEnv = nil
	if req.Mode == "full-access" {
		return providers.TurnResult{}, errors.New("unexpected unrestricted turn")
	}
	label, _, _ := strings.Cut(req.Prompt, "\n")
	p.log("subscription turn %d %s", n, label)
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	return p.CodexProvider.RunTurn(ctx, req, sink)
}

func TestStudioLiveCompany(t *testing.T) {
	if os.Getenv("KAJI_LIVE_COMPANY") != "1" {
		t.Skip("opt in with KAJI_LIVE_COMPANY=1 to spend ChatGPT subscription quota")
	}
	for _, key := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL", "OPENAI_ORG_ID", "OPENAI_PROJECT_ID"} {
		t.Setenv(key, "")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 42*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "codex", "-c", `model_provider="openai"`, "-c", `forced_login_method="chatgpt"`, "login", "status").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Logged in using ChatGPT") {
		t.Fatal("ChatGPT subscription sign-in required")
	}
	p := &studioSubscription{CodexProvider: providers.NewCodexProvider(protocol.ProviderUserConf{}), limit: 40, dir: os.Getenv("KAJI_TURN_LEDGER"), log: t.Logf}
	if !filepath.IsAbs(p.dir) {
		t.Fatal("set KAJI_TURN_LEDGER to a fresh absolute directory")
	}
	if err := os.Mkdir(p.dir, 0700); err != nil {
		t.Fatalf("new turn ledger required: %v", err)
	}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	dir := t.TempDir()
	shipGit(t, dir, "init", "-q", "-b", "main")
	shipGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "initial")
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := cl.SetStudioLimits(ctx, protocol.StudioLimits{DailyTurns: int(p.limit)}); err != nil {
		t.Fatal(err)
	}
	project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	off := false
	lead, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Acceptance", Provider: "codex", PermissionMode: protocol.BotPermAsk, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff})
	if err != nil {
		t.Fatal(err)
	}
	order := protocol.StudioOrder{Managed: true, Company: true, Enqueue: true, RecruitHeads: true, Room: "product", Seats: 1, ProjectID: project.ID, BotID: lead.ID, BudgetUSD: 10,
		Brief:     "Local rehearsal only. Build just index.html containing the single line <h1>Launch day</h1>. Engineering implements it as one task. All other departments deliver short text reports only and never edit files. Do not use external services, publish, commit or install anything. No external data is required. Keep reports to two short sentences.",
		Criteria:  "For engineering and QA only, index.html contains the literal <h1>Launch day</h1>. For other stages a concise local rehearsal note with any limitations is enough.",
		Objective: "Make this local static launch page ready for internal review.", Check: `test -f index.html && grep -Fq '<h1>Launch day</h1>' index.html`}
	first, err := cl.StudioOrder(ctx, order)
	if err != nil {
		t.Fatal(err)
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	last := ""
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-tick.C:
		}
		items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil || len(items) != 10 {
			t.Fatalf("unexpected cycle size %d: %v", len(items), err)
		}
		closed := 0
		for _, it := range items {
			m := it.Studio
			if m == nil || m.Cycle != first.Studio.Cycle {
				t.Fatal("unexpected project")
			}
			if it.Status == protocol.BotItemClosed {
				closed++
				continue
			}
			if it.Status == protocol.BotItemPlanned {
				continue
			}
			state := fmt.Sprintf("stage %d %s", m.Stage+1, m.Phase)
			if state != last {
				t.Log(state)
				last = state
			}
			if it.Status != protocol.BotItemNeedsYou {
				continue
			}
			if m.Phase != "review" || m.Evidence == nil || m.Evidence.Failure != "" || m.Check != "" && !m.Evidence.Passed() || it.Summary == "" || m.BudgetReached() {
				t.Fatalf("stopped at %s: %.250s %.200s", state, it.WaitReason, m.DecisionReason)
			}
			if m.Stage != 5 && m.Stage != 9 {
				t.Fatalf("unexpected owner escalation at stage %d: %.180s", m.Stage+1, m.DecisionReason)
			}
			if m.Stage == 9 && m.Strategy == nil {
				t.Fatalf("missing strategy: %.180s", m.DecisionReason)
			}
			if m.Stage == 9 {
				t.Logf("final strategy: %s", m.Strategy.Action)
			}
			it.Status = protocol.BotItemClosed
			saved, err := cl.UpsertBotItem(ctx, it)
			if err != nil {
				t.Fatal(err)
			}
			if m.Stage == 5 {
				pkg, err := cl.StudioPackage(ctx, saved)
				if err != nil || pkg.Bytes <= 0 || pkg.Commit != m.Evidence.Checkpoint {
					t.Fatalf("release package verification: %v", err)
				}
				t.Logf("approved release package verified: %d bytes", pkg.Bytes)
			}
		}
		if closed == 10 {
			break
		}
	}
	if shipGit(t, dir, "status", "--porcelain") != "" {
		t.Fatal("original checkout changed")
	}
	op, err := cl.StudioOperations(ctx)
	if err != nil || op.Ledger.Total.Turns != int(p.turns.Load()) || p.turns.Load() > p.limit || len(op.Minutes) != 0 {
		t.Fatalf("unexpected final ledger: %d calls, %d recorded, %d active: %v", p.turns.Load(), op.Ledger.Total.Turns, len(op.Minutes), err)
	}
	t.Logf("ten stages complete in %d subscription turns", p.turns.Load())
}
