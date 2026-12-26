//go:build !js

package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func signBotWebhook(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

type scaledSwarmProvider struct {
	shipScriptProvider
	started chan string
	resume  chan struct{}
	drain   chan struct{}
}

func (p *scaledSwarmProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	text := "done"
	switch {
	case strings.HasPrefix(req.Prompt, "[Studio plan "):
		var members []map[string]string
		for i := range protocol.MaxSwarmMembers {
			group := "Client"
			if i >= 41 {
				group = "QA"
			}
			members = append(members, map[string]string{"role": "Worker", "task": fmt.Sprintf("Test %d", i), "group": group})
		}
		encoded, err := json.Marshal(members)
		if err != nil {
			return providers.TurnResult{}, err
		}
		text = string(encoded)
	case strings.HasPrefix(req.Prompt, "[Studio work "):
		if !strings.Contains(req.Prompt, "Independently review") {
			p.started <- req.Cwd
			select {
			case <-ctx.Done():
				return providers.TurnResult{}, ctx.Err()
			case <-p.resume:
			case <-p.drain:
			}
		}
	case strings.HasPrefix(req.Prompt, "[Studio review]"):
	default:
		return providers.TurnResult{}, fmt.Errorf("unexpected turn")
	}
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

func TestNativeSwarmScale(t *testing.T) {
	p := &scaledSwarmProvider{started: make(chan string, 128), resume: make(chan struct{}, 1), drain: make(chan struct{})}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	var once sync.Once
	drain := func() { once.Do(func() { close(p.drain) }) }
	defer drain()
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Lead", Provider: p.ID(), Model: "script", PermissionMode: protocol.BotPermAsk})
	if err != nil {
		t.Fatal(err)
	}
	order := protocol.StudioOrder{BotID: b.ID, Room: "product", Seats: 64, Parallelism: 8, NativeSwarm: true, Brief: "Scale"}
	for _, bad := range []protocol.StudioOrder{
		{BotID: b.ID, Room: "product", Seats: 4, Brief: "ordinary"},
		{BotID: b.ID, Room: "product", NativeSwarm: true, Seats: 65, Brief: "large"},
		{BotID: b.ID, Room: "product", NativeSwarm: true, Seats: 4, Parallelism: 5, Brief: "limit"},
	} {
		if _, err := cl.StudioOrder(ctx, bad); err == nil {
			t.Fatal("invalid order accepted")
		}
	}
	it, err := cl.StudioOrder(ctx, order)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() protocol.BotItem {
		items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{BotID: b.ID})
		if err != nil || len(items) != 1 || items[0].ID != it.ID {
			t.Fatal(err)
		}
		if items[0].Studio.Phase == "stopped" {
			t.Fatal(items[0].WaitReason)
		}
		return items[0]
	}
	waitFor(t, 20*time.Second, "eight concurrent members", func() bool { snapshot(); return len(p.started) >= 8 })
	p.resume <- struct{}{}
	waitFor(t, 20*time.Second, "one replacement", func() bool { return len(p.started) >= 9 })
	running := 0
	for _, task := range snapshot().Studio.Tasks {
		if task.Status == "running" {
			running++
		}
	}
	if running != 8 || len(p.started) != 9 {
		t.Fatalf("running %d, started %d", running, len(p.started))
	}
	drain()
	waitFor(t, 70*time.Second, "all members reviewed", func() bool { return snapshot().Studio.Phase == "review" })
	m := snapshot().Studio
	ids := map[string]bool{}
	dirs := map[string]bool{}
	if len(m.Tasks) != 64 || len(p.started) != 64 || m.Hires[40].Group != "Client" || m.Hires[41].Group != "QA" {
		t.Fatal("incorrect roster")
	}
	for _, task := range m.Tasks {
		dir := <-p.started
		if ids[task.EmployeeID] || dirs[dir] || task.SessionID == "" || task.PeerReview == "" || task.Status != "integrated" {
			t.Fatal(task)
		}
		ids[task.EmployeeID], dirs[dir] = true, true
	}
}

type nativeSwarmProvider struct {
	shipScriptProvider
	started   chan string
	release   chan struct{}
	interrupt bool
	once      sync.Once
}

func (p *nativeSwarmProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	var text string
	if err := studioPromptLanguage(req.Prompt); err != nil {
		return providers.TurnResult{}, err
	}
	switch {
	case strings.HasPrefix(req.Prompt, "[Studio plan "):
		text = `[{"role":"Client","task":"Create client.txt"},{"role":"Server","task":"Create server.txt"}]`
	case strings.HasPrefix(req.Prompt, "[Studio work "):
		name := "client"
		if strings.Contains(req.Prompt, "Your role: Server\n") {
			name = "server"
		}
		if strings.Contains(req.Prompt, "Independently review") {
			if !strings.Contains(req.Prompt, "posted client") || !strings.Contains(req.Prompt, "posted server") {
				return providers.TurnResult{}, fmt.Errorf("missing peer report")
			}
			if p.interrupt && name == "server" {
				fail := false
				p.once.Do(func() { fail = true })
				if fail {
					return providers.TurnResult{}, fmt.Errorf("review interrupted")
				}
			}
			text = "checked by " + name
		} else {
			select {
			case p.started <- req.Cwd:
			case <-ctx.Done():
				return providers.TurnResult{}, ctx.Err()
			}
			select {
			case <-p.release:
			case <-ctx.Done():
				return providers.TurnResult{}, ctx.Err()
			}
			if err := os.WriteFile(filepath.Join(req.Cwd, name+".txt"), []byte(name), 0600); err != nil {
				return providers.TurnResult{}, err
			}
			text = "posted " + name
		}
	case strings.HasPrefix(req.Prompt, "[Studio review]"):
		for _, name := range []string{"client", "server"} {
			data, err := os.ReadFile(filepath.Join(req.Cwd, name+".txt"))
			if err != nil || string(data) != name || !strings.Contains(req.Prompt, "checked by "+name) {
				return providers.TurnResult{}, fmt.Errorf("missing integration or review for %s", name)
			}
		}
		text = "verified"
	default:
		return providers.TurnResult{}, fmt.Errorf("unexpected turn")
	}
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

func TestNativeSwarmParallelIntegration(t *testing.T) {
	t.Run("direct", func(t *testing.T) { testNativeSwarm(t, false) })
	t.Run("resume", func(t *testing.T) { testNativeSwarm(t, true) })
}

func testNativeSwarm(t *testing.T, interrupt bool) {
	repo := t.TempDir()
	shipGit(t, repo, "init", "-q", "-b", "main")
	shipGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-qm", "initial")
	p := &nativeSwarmProvider{interrupt: interrupt, started: make(chan string, 2), release: make(chan struct{})}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Coordinator", Provider: p.ID(), Model: "script", PermissionMode: protocol.BotPermAsk})
	if err != nil {
		t.Fatal(err)
	}
	order := protocol.StudioOrder{BotID: b.ID, ProjectID: project.ID, Room: "product", Seats: 2, NativeSwarm: true, Brief: "Create client and server"}
	it, err := cl.StudioOrder(ctx, order)
	if err != nil {
		t.Fatal(err)
	}
	current := func() protocol.BotItem {
		items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{BotID: b.ID})
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range items {
			if v.ID == it.ID {
				return v
			}
		}
		t.Fatal("missing order")
		return protocol.BotItem{}
	}
	var release sync.Once
	unblock := func() { release.Do(func() { close(p.release) }) }
	defer unblock()
	waitFor(t, 12*time.Second, "concurrent member turns", func() bool {
		if item := current(); item.Status != protocol.BotItemInProgress {
			t.Fatal(item.WaitReason)
		}
		return len(p.started) == 2
	})
	a, bdir := <-p.started, <-p.started
	if a == bdir || a == repo || bdir == repo {
		t.Fatal("shared checkout")
	}
	unblock()
	waitFor(t, 12*time.Second, "swarm review", func() bool { return current().Status != protocol.BotItemInProgress })
	result := current()
	if interrupt {
		if result.Studio.Phase != "stopped" || result.Studio.Tasks[0].PeerReview == "" {
			t.Fatalf("missing checkpoint: %s", result.WaitReason)
		}
		if _, err := cl.StudioControl(ctx, protocol.StudioControl{ItemID: it.ID, UpdatedAt: result.UpdatedAt, Action: "resume"}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 12*time.Second, "resumed review", func() bool { return current().Status != protocol.BotItemInProgress })
		result = current()
		if len(p.started) != 0 {
			t.Fatal("replayed completed work")
		}
	}
	if !result.Studio.NativeSwarm || result.Summary != "verified" || result.Studio.Phase != "review" || len(result.Studio.Tasks) != 2 {
		t.Fatalf("incomplete swarm: %s %s", result.WaitReason, result.Summary)
	}
	for _, task := range result.Studio.Tasks {
		if task.SessionID == "" || task.Status != "integrated" || task.PeerReview == "" {
			t.Fatal(task)
		}
	}
	if shipGit(t, repo, "status", "--porcelain") != "" {
		t.Fatal("changed original checkout")
	}
}

type swarmTestProvider struct{ shipScriptProvider }

func (*swarmTestProvider) ID() string { return "antigravity" }
func (p *swarmTestProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	snap := p.shipScriptProvider.Snapshot(ctx)
	snap.Provider = p.ID()
	snap.Models[0].Provider = p.ID()
	return snap
}

func TestStudioSwarmDispatchAndRevision(t *testing.T) {
	p := &swarmTestProvider{}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Swarm", Provider: p.ID(), Model: "script", PermissionMode: protocol.BotPermAsk})
	if err != nil {
		t.Fatal(err)
	}
	order := protocol.StudioOrder{BotID: b.ID, Room: "product", Brief: "Plan release", Criteria: "Cover rollback", Seats: 3, Delivery: true, Swarm: true}
	if _, err = cl.StudioOrder(ctx, order); err == nil {
		t.Fatal("accepted conflicting delivery modes")
	}
	order.Seats, order.Delivery = 1, false
	for i := 1; i <= 2; i++ {
		it, err := cl.StudioOrder(ctx, order)
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, 10*time.Second, "swarm report", func() bool {
			items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{BotID: b.ID})
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range items {
				if item.ID == it.ID && item.Status != protocol.BotItemInProgress {
					if !item.Studio.Swarm || item.Studio.Phase != "review" || len(item.Studio.Hires) != 0 || item.Summary != "Done." {
						t.Fatalf("unexpected report: %+v %s", item.Studio, item.Summary)
					}
					return true
				}
			}
			return false
		})
		prompt := p.lastPrompt()
		p.mu.Lock()
		count := len(p.prompts)
		p.mu.Unlock()
		if count != i || !strings.HasPrefix(prompt, "/swarm ") || !strings.Contains(prompt, "Cover rollback") || !strings.Contains(prompt, order.Feedback) {
			t.Fatalf("turn %d: %q", count, prompt)
		}
		order = protocol.StudioOrder{BotID: b.ID, ContinueFrom: it.ID, Feedback: "Add deadlines"}
	}
}

func TestOrcaBotsEndToEnd(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	// 1. All 24 built-in templates are exposed via RPC.
	tpls, err := cl.ListBotTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tpls) != 24 {
		t.Fatalf("expected 24 built-in templates, got %d", len(tpls))
	}

	// 2. Create a bot from a template (schedules created paused) and a second custom bot.
	reviewer, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		TemplateID: "pr-review",
		Provider:   "demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	if reviewer.Handle != "pr-review" {
		t.Fatalf("unexpected handle: %q", reviewer.Handle)
	}
	triage, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:     "Bug Triage",
		Handle:   "triage",
		Purpose:  "Triage incoming bugs",
		Provider: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 3. Soul & Memory editing + Upkeep + Undo.
	if _, err := cl.SetBotSoul(ctx, reviewer.ID, "# Soul\nBe crisp and factual."); err != nil {
		t.Fatal(err)
	}
	snap1, err := cl.SetBotMemory(ctx, reviewer.ID, "# Memory\n- Rule 1\n- Rule 1\n")
	if err != nil {
		t.Fatal(err)
	}
	if !snap1.CanUndoMemory {
		t.Fatal("expected undo to be available after memory edit")
	}
	upkeep, err := cl.RunBotMemoryUpkeep(ctx, reviewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !upkeep.Changed {
		t.Fatalf("expected memory upkeep to tidy duplicate line, summary=%q", upkeep.Summary)
	}
	undone, err := cl.UndoBotMemory(ctx, reviewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(undone.Memory, "Rule 1") {
		t.Fatalf("unexpected undone memory: %q", undone.Memory)
	}

	// 4. Work items: create Needs You, reply (wakes bot), reassign to another bot & owner.
	item, err := cl.UpsertBotItem(ctx, protocol.BotItem{
		BotID:            reviewer.ID,
		Title:            "Check retry backoff",
		Summary:          "Should max backoff be 30s?",
		Status:           protocol.BotItemNeedsYou,
		SuggestedReplies: []string{"Use 30s", "Keep 10s"},
	})
	if err != nil {
		t.Fatal(err)
	}
	replied, err := cl.ReplyBotItem(ctx, protocol.BotItemReplyRequest{
		ItemID: item.ID,
		Reply:  "Use 30s",
	})
	if err != nil {
		t.Fatal(err)
	}
	if replied.Status != protocol.BotItemInProgress {
		t.Fatalf("expected item to move to in_progress after reply, got %s", replied.Status)
	}
	handed, err := cl.ReassignBotItem(ctx, protocol.BotItemReassignRequest{
		ItemID:       item.ID,
		AssigneeType: "bot",
		AssigneeID:   triage.Handle,
		Note:         "Handing over to triage",
	})
	if err != nil {
		t.Fatal(err)
	}
	if handed.BotID != triage.ID {
		t.Fatalf("expected item reassigned to triage (%s), got %s", triage.ID, handed.BotID)
	}

	// 5. Look Around read-only scan + MCP read-only guard.
	if _, err := cl.UpsertBotItem(ctx, protocol.BotItem{
		BotID:   reviewer.ID,
		Title:   "Audit flaky integration tests",
		Summary: "Check timeout paths",
		Status:  protocol.BotItemPlanned,
	}); err != nil {
		t.Fatal(err)
	}
	la, err := cl.RunBotLookAround(ctx, reviewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(la.Suggestions) == 0 {
		t.Fatal("expected at least one Look Around suggestion")
	}
	accepted, err := cl.AcceptBotSuggestion(ctx, la.Suggestions[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if accepted.ID == "" {
		t.Fatal("expected accepted suggestion to create work item")
	}

	// Verify MCP enforces read-only tools for look_around bot sessions.
	laSession, err := d.sessions.Create(protocol.CreateSessionRequest{
		Cwd: reviewer.Dir,
		Config: protocol.SessionConfig{
			Provider: "demo",
			Labels: map[string]string{
				"kaji.bot_id":     reviewer.ID,
				"kaji.bot_handle": reviewer.Handle,
				"kaji.bot_role":   "look_around",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	laTools := d.mcp.ToolNames(laSession.ID)
	if !slices.Contains(laTools, "bot_read_memory") {
		t.Fatalf("expected look_around session to have bot_read_memory, got %v", laTools)
	}
	if slices.Contains(laTools, "bot_write_memory") || slices.Contains(laTools, "bot_spawn_worker") {
		t.Fatalf("look_around session must not receive mutating bot tools: %v", laTools)
	}
	homeTools := d.mcp.ToolNames("")
	if !slices.Contains(homeTools, "bot_ask_owner") || !slices.Contains(homeTools, "bot_write_memory") {
		t.Fatalf("expected full MCP session to expose bot_ask_owner and bot_write_memory, got %v", homeTools)
	}

	// 6. Bot Group + @mention wake routing.
	grp, err := cl.UpsertBotGroup(ctx, protocol.BotGroup{
		Name:         "Release Desk",
		MemberBotIDs: []string{reviewer.ID, triage.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := cl.SendBotGroupMessage(ctx, protocol.BotGroupSendRequest{
		GroupID: grp.ID,
		Content: "Hey @triage please inspect the latest regression",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sent.WokenBots) != 1 || sent.WokenBots[0] != triage.Handle {
		t.Fatalf("expected only @triage to wake, got %v", sent.WokenBots)
	}

	// 7. Who Can Ask + Keep Only Me.
	if _, err := cl.AddBotAccessRule(ctx, protocol.BotAccessRule{
		BotID:       reviewer.ID,
		Source:      protocol.BotConnectorSlack,
		Principal:   "U-ALICE",
		DisplayName: "Alice",
	}); err != nil {
		t.Fatal(err)
	}
	if err := cl.KeepBotOwnerOnly(ctx, reviewer.ID); err != nil {
		t.Fatal(err)
	}
	rules, err := cl.ListBotAccessRules(ctx, reviewer.ID)
	if err != nil || len(rules) != 0 {
		t.Fatalf("expected 0 rules after KeepBotOwnerOnly, got %v (err=%v)", rules, err)
	}

	// 8. Signed HTTP webhook route /hooks/bots/<botId>/<connectorId>.
	conn, err := cl.UpsertBotConnector(ctx, protocol.BotConnector{
		BotID:   reviewer.ID,
		Kind:    protocol.BotConnectorWebhook,
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	rot, err := cl.RotateBotConnectorKey(ctx, conn.ID)
	if err != nil || rot.WebhookSecret == "" {
		t.Fatalf("RotateBotConnectorKey failed: %+v %v", rot, err)
	}
	payload := []byte(`{"event":"pr.opened","title":"Fix retry loop"}`)
	badReq, _ := http.NewRequest(http.MethodPost, rot.Connector.WebhookURL, bytes.NewReader(payload))
	badReq.Header.Set("X-Kaji-Signature-256", "sha256=deadbeef")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on invalid bot webhook signature, got %d", badResp.StatusCode)
	}

	goodReq, _ := http.NewRequest(http.MethodPost, rot.Connector.WebhookURL, bytes.NewReader(payload))
	goodReq.Header.Set("X-Kaji-Signature-256", signBotWebhook(rot.WebhookSecret, payload))
	goodResp, err := http.DefaultClient.Do(goodReq)
	if err != nil {
		t.Fatal(err)
	}
	goodResp.Body.Close()
	if goodResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on signed bot webhook, got %d", goodResp.StatusCode)
	}

	// 404 on unknown bot/connector webhook path.
	nfReq, _ := http.NewRequest(http.MethodPost, "http://"+d.Addr()+"/hooks/bots/bot-nope/conn-nope", bytes.NewReader(payload))
	nfResp, err := http.DefaultClient.Do(nfReq)
	if err != nil {
		t.Fatal(err)
	}
	nfResp.Body.Close()
	if nfResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on unknown bot webhook, got %d", nfResp.StatusCode)
	}

	// 403 when connector is paused.
	pausedConn := rot.Connector
	pausedConn.Enabled = false
	if _, err := cl.UpsertBotConnector(ctx, pausedConn); err != nil {
		t.Fatal(err)
	}
	pausedReq, _ := http.NewRequest(http.MethodPost, rot.Connector.WebhookURL, bytes.NewReader(payload))
	pausedReq.Header.Set("X-Kaji-Signature-256", signBotWebhook(rot.WebhookSecret, payload))
	pausedResp, err := http.DefaultClient.Do(pausedReq)
	if err != nil {
		t.Fatal(err)
	}
	pausedResp.Body.Close()
	if pausedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on paused bot webhook, got %d", pausedResp.StatusCode)
	}

	// 9. Safe Import: skips secrets, redacts inline keys, pauses imported schedules.
	srcDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(srcDir, "SOUL.md"), []byte("# Ops Bot\nKeep deploys boring.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "MEMORY.md"), []byte("API_KEY=sk-1234567890abcdef1234567890\nDeploy window: Tue/Thu\n"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, ".env"), []byte("SECRET_TOKEN=never-import\n"), 0o600)
	plan, err := cl.ScanBotImport(ctx, protocol.BotImportScanRequest{SourceDir: srcDir})
	if err != nil {
		t.Fatal(err)
	}
	if plan.SkippedSecrets == 0 || plan.RedactedLines == 0 {
		t.Fatalf("expected secret file skip and line redaction, got %+v", plan)
	}
	applied, err := cl.ApplyBotImport(ctx, protocol.BotImportApplyRequest{
		SourceDir: srcDir,
		Name:      "Imported Ops",
		Handle:    "imported-ops",
		Provider:  "demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(applied.Memory.Memory, "sk-1234567890") {
		t.Fatal("secret leaked into imported MEMORY.md")
	}

	// 10. Bot template schedule carries BotID and dispatches through Bot.Chat (HomeSessionID + kaji.bot_id).
	depBot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		TemplateID: "dependency-updates",
		Name:       "Deps Watcher",
		Handle:     "deps-watcher",
		Provider:   "demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	scheds, err := cl.ListSchedules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var botSchedID string
	for _, sc := range scheds {
		if sc.BotID == depBot.ID {
			botSchedID = sc.ID
			break
		}
	}
	if botSchedID == "" {
		t.Fatalf("expected dependency-updates bot %s to create a schedule with BotID set, got %+v", depBot.ID, scheds)
	}
	run, err := cl.RunScheduleOnce(ctx, botSchedID)
	if err != nil {
		t.Fatalf("RunScheduleOnce(%s): %v", botSchedID, err)
	}
	if run.SessionID == "" {
		t.Fatalf("expected RunScheduleOnce to launch bot home session, got %+v", run)
	}
	updatedDepBot, err := cl.GetBot(ctx, depBot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedDepBot.HomeSessionID != run.SessionID {
		t.Fatalf("expected schedule run to route through Bot.Chat (HomeSessionID=%s), got run.SessionID=%s", updatedDepBot.HomeSessionID, run.SessionID)
	}
	agSnap, err := cl.GetSession(ctx, run.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if agSnap.Labels["kaji.bot_id"] != depBot.ID {
		t.Fatalf("expected schedule-dispatched bot session to have kaji.bot_id=%s, got %+v", depBot.ID, agSnap.Labels)
	}

	// 11. Updating a bot's permission mode rotates its HomeSession on the next Chat instead of reusing the stale mode.
	fullMode := protocol.BotPermFull
	if _, err := cl.UpdateBot(ctx, protocol.BotUpdateRequest{BotID: depBot.ID, PermissionMode: &fullMode}); err != nil {
		t.Fatalf("UpdateBot(full): %v", err)
	}
	rotatedChat, err := cl.ChatBot(ctx, protocol.BotChatRequest{BotID: depBot.ID, Prompt: "verify new permission mode"})
	if err != nil {
		t.Fatalf("ChatBot after mode update: %v", err)
	}
	if rotatedChat.Session.ID == run.SessionID {
		t.Fatalf("expected ChatBot to rotate HomeSession when permission mode changed, still got %s", rotatedChat.Session.ID)
	}
	if rotatedChat.Session.Mode != "full-access" {
		t.Fatalf("expected rotated HomeSession mode=full-access, got %q", rotatedChat.Session.Mode)
	}

	// 12. Real read-only LLM Look Around spawns and archives an ephemeral plan-mode look_around session.
	laRes, err := cl.RunBotLookAround(ctx, depBot.ID)
	if err != nil {
		t.Fatalf("RunBotLookAround: %v", err)
	}
	if laRes.SessionID == "" {
		t.Fatalf("expected LLM Look Around to spawn a read-only session, got %+v", laRes)
	}
	laSnap, err := cl.GetSession(ctx, laRes.SessionID)
	if err != nil {
		t.Fatalf("GetSession(look_around %s): %v", laRes.SessionID, err)
	}
	if laSnap.Mode != "plan" || laSnap.Labels["kaji.bot_role"] != "look_around" || !laSnap.Archived {
		t.Fatalf("expected archived plan-mode look_around session, got mode=%q labels=%v archived=%v", laSnap.Mode, laSnap.Labels, laSnap.Archived)
	}

	// 13. Real external connectors: GitHub, Slack (url_verification + Who Can Ask), and Linear.
	// 13a. GitHub connector (ping + signed PR event + repo filter).
	ghConn, err := cl.UpsertBotConnector(ctx, protocol.BotConnector{
		BotID:         reviewer.ID,
		Kind:          protocol.BotConnectorGitHub,
		Enabled:       true,
		ChannelOrRepo: "yldm-ai/kaji",
		SigningSecret: "gh-secret-123",
	})
	if err != nil {
		t.Fatalf("UpsertBotConnector(github): %v", err)
	}
	if ghConn.WebhookURL == "" || !ghConn.SigningEnabled {
		t.Fatalf("expected GitHub connector to auto-provision signed webhook URL, got %+v", ghConn)
	}
	ghPing := []byte(`{"zen":"Keep it logically awesome."}`)
	pingReq, _ := http.NewRequest(http.MethodPost, ghConn.WebhookURL, bytes.NewReader(ghPing))
	pingReq.Header.Set("X-GitHub-Event", "ping")
	pingReq.Header.Set("X-Hub-Signature-256", signBotWebhook("gh-secret-123", ghPing))
	pingResp, err := http.DefaultClient.Do(pingReq)
	if err != nil {
		t.Fatal(err)
	}
	pingResp.Body.Close()
	if pingResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on GitHub ping, got %d", pingResp.StatusCode)
	}

	ghPR := []byte(`{"action":"opened","repository":{"full_name":"yldm-ai/kaji"},"sender":{"login":"octocat"},"pull_request":{"number":99,"title":"Harden auth","body":"Adds JWT check","html_url":"https://github.com/yldm-ai/kaji/pull/99"}}`)
	prReq, _ := http.NewRequest(http.MethodPost, ghConn.WebhookURL, bytes.NewReader(ghPR))
	prReq.Header.Set("X-GitHub-Event", "pull_request")
	prReq.Header.Set("X-Hub-Signature-256", signBotWebhook("gh-secret-123", ghPR))
	prResp, err := http.DefaultClient.Do(prReq)
	if err != nil {
		t.Fatal(err)
	}
	prResp.Body.Close()
	if prResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on signed GitHub PR webhook, got %d", prResp.StatusCode)
	}

	// 13b. Slack connector (v0 signature, url_verification challenge, Who Can Ask ignored -> allow -> chat).
	slackConn, err := cl.UpsertBotConnector(ctx, protocol.BotConnector{
		BotID:         reviewer.ID,
		Kind:          protocol.BotConnectorSlack,
		Enabled:       true,
		ChannelOrRepo: "C12345",
		SigningSecret: "slack-secret-xyz",
	})
	if err != nil {
		t.Fatalf("UpsertBotConnector(slack): %v", err)
	}
	signSlack := func(ts string, body []byte) string {
		mac := hmac.New(sha256.New, []byte("slack-secret-xyz"))
		mac.Write([]byte("v0:" + ts + ":"))
		mac.Write(body)
		return "v0=" + hex.EncodeToString(mac.Sum(nil))
	}
	nowTS := strconv.FormatInt(time.Now().Unix(), 10)
	challengeBody := []byte(`{"type":"url_verification","challenge":"chal-999"}`)
	chReq, _ := http.NewRequest(http.MethodPost, slackConn.WebhookURL, bytes.NewReader(challengeBody))
	chReq.Header.Set("X-Slack-Request-Timestamp", nowTS)
	chReq.Header.Set("X-Slack-Signature", signSlack(nowTS, challengeBody))
	chResp, err := http.DefaultClient.Do(chReq)
	if err != nil {
		t.Fatal(err)
	}
	var chOut map[string]string
	_ = json.NewDecoder(chResp.Body).Decode(&chOut)
	chResp.Body.Close()
	if chResp.StatusCode != http.StatusOK || chOut["challenge"] != "chal-999" {
		t.Fatalf("expected Slack url_verification challenge echo, got status=%d body=%v", chResp.StatusCode, chOut)
	}

	slackMention := []byte(`{"type":"event_callback","event":{"type":"app_mention","user":"U_MAYA","channel":"C12345","text":"<@BOT> please review PR #99","ts":"1700000001.000100"}}`)
	// Before adding U_MAYA to Who Can Ask, a Slack mention is acknowledged, or Slack would repeat it, and does not reach the bot.
	unauthReq, _ := http.NewRequest(http.MethodPost, slackConn.WebhookURL, bytes.NewReader(slackMention))
	unauthReq.Header.Set("X-Slack-Request-Timestamp", nowTS)
	unauthReq.Header.Set("X-Slack-Signature", signSlack(nowTS, slackMention))
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	var ignored struct {
		Ignored bool   `json:"ignored"`
		Reason  string `json:"reason"`
	}
	_ = json.NewDecoder(unauthResp.Body).Decode(&ignored)
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusOK || !ignored.Ignored || !strings.Contains(ignored.Reason, "Who Can Ask") {
		t.Fatalf("unlisted Slack user: status %d, %+v, want an acknowledged delivery that is ignored", unauthResp.StatusCode, ignored)
	}
	// After adding U_MAYA to Who Can Ask, Slack mention succeeds with 200.
	if _, err := cl.AddBotAccessRule(ctx, protocol.BotAccessRule{
		BotID:       reviewer.ID,
		Source:      protocol.BotConnectorSlack,
		Principal:   "U_MAYA",
		DisplayName: "Maya",
	}); err != nil {
		t.Fatal(err)
	}
	authReq, _ := http.NewRequest(http.MethodPost, slackConn.WebhookURL, bytes.NewReader(slackMention))
	authReq.Header.Set("X-Slack-Request-Timestamp", nowTS)
	authReq.Header.Set("X-Slack-Signature", signSlack(nowTS, slackMention))
	authResp, err := http.DefaultClient.Do(authReq)
	if err != nil {
		t.Fatal(err)
	}
	authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for allowed Slack user, got %d", authResp.StatusCode)
	}

	// 13c. Linear connector (raw hex Linear-Signature HMAC-SHA256).
	linConn, err := cl.UpsertBotConnector(ctx, protocol.BotConnector{
		BotID:         reviewer.ID,
		Kind:          protocol.BotConnectorLinear,
		Enabled:       true,
		ChannelOrRepo: "ENG",
		SigningSecret: "linear-secret-456",
	})
	if err != nil {
		t.Fatalf("UpsertBotConnector(linear): %v", err)
	}
	linBody := []byte(`{"action":"create","type":"Issue","actor":{"name":"Alex","email":"alex@example.com"},"data":{"identifier":"ENG-42","title":"Fix Safari crash","description":"Crashes on resize","url":"https://linear.app/acme/issue/ENG-42","team":{"key":"ENG","name":"Engineering"}}}`)
	linMac := hmac.New(sha256.New, []byte("linear-secret-456"))
	linMac.Write(linBody)
	linSig := hex.EncodeToString(linMac.Sum(nil))
	linReq, _ := http.NewRequest(http.MethodPost, linConn.WebhookURL, bytes.NewReader(linBody))
	linReq.Header.Set("Linear-Signature", linSig)
	linResp, err := http.DefaultClient.Do(linReq)
	if err != nil {
		t.Fatal(err)
	}
	linResp.Body.Close()
	if linResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on signed Linear webhook, got %d", linResp.StatusCode)
	}
	_ = fmt.Sprint(linSig)
}

func TestBotGroupChatEndToEndAutoRepliesAndHandoffs(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())

	var (
		evMu        sync.Mutex
		groupMsgs   []protocol.BotGroupMessage
		groupEvents []protocol.BotGroupChangedEvent
	)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnBotGroupMessage: func(msg protocol.BotGroupMessage) {
			evMu.Lock()
			groupMsgs = append(groupMsgs, msg)
			evMu.Unlock()
		},
		OnBotGroupChanged: func(ev protocol.BotGroupChangedEvent) {
			evMu.Lock()
			groupEvents = append(groupEvents, ev)
			evMu.Unlock()
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	scout, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:     "Scout",
		Purpose:  "Lead planner and architecture coordinator",
		Provider: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	ops, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:     "Ops",
		Purpose:  "Deployment and rollback specialist",
		Provider: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}

	grp, err := cl.UpsertBotGroup(ctx, protocol.BotGroup{
		Name:         "Launch Squad",
		Description:  "Coordinate production launch",
		MemberBotIDs: []string{scout.ID, ops.ID},
		RoutingMode:  protocol.BotGroupRoutingLead,
		LeadBotID:    scout.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Plain owner message in Lead mode wakes Lead bot (Scout) in a dedicated group session
	// and automatically captures Scout's assistant reply back into the group transcript!
	sent, err := cl.SendBotGroupMessage(ctx, protocol.BotGroupSendRequest{
		GroupID: grp.ID,
		Content: "Draft our release checklist",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sent.WokenBots) != 1 || sent.WokenBots[0] != scout.Handle {
		t.Fatalf("expected lead @scout to wake, got %v", sent.WokenBots)
	}

	waitForBotReplyCount := func(minBotMsgs int) []protocol.BotGroupMessage {
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			msgs, err := cl.ListBotGroupMessages(ctx, grp.ID, 50)
			if err == nil {
				botCount := 0
				for _, m := range msgs {
					if m.SenderType == "bot" {
						botCount++
					}
				}
				if botCount >= minBotMsgs {
					return msgs
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		msgs, _ := cl.ListBotGroupMessages(ctx, grp.ID, 50)
		t.Fatalf("timed out waiting for %d bot group replies, got %d messages: %+v", minBotMsgs, len(msgs), msgs)
		return nil
	}

	msgs := waitForBotReplyCount(1)
	var scoutReply protocol.BotGroupMessage
	for _, m := range msgs {
		if m.SenderType == "bot" && m.SenderID == scout.ID {
			scoutReply = m
		}
	}
	if scoutReply.ID == "" || strings.TrimSpace(scoutReply.Content) == "" {
		t.Fatalf("expected auto-captured Scout reply in group transcript, got %+v", msgs)
	}
	if scoutReply.ReplyToID != sent.Message.ID {
		t.Fatalf("expected bot reply ReplyToID=%q, got %q", sent.Message.ID, scoutReply.ReplyToID)
	}

	// Group chat must NOT pollute Scout's 1-on-1 HomeSessionID.
	refreshedScout, err := cl.GetBot(ctx, scout.ID)
	if err != nil {
		t.Fatal(err)
	}
	if refreshedScout.HomeSessionID != "" {
		t.Fatalf("expected group chat to stay isolated from HomeSessionID, got %q", refreshedScout.HomeSessionID)
	}

	// 2. @all broadcast wakes BOTH Scout and Ops, and both replies appear automatically in the group!
	allSent, err := cl.SendBotGroupMessage(ctx, protocol.BotGroupSendRequest{
		GroupID: grp.ID,
		Content: "@all confirm launch readiness",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(allSent.WokenBots) != 2 {
		t.Fatalf("expected @all to wake 2 bots, got %v", allSent.WokenBots)
	}
	msgs = waitForBotReplyCount(3)
	var opsReply protocol.BotGroupMessage
	for _, m := range msgs {
		if m.SenderType == "bot" && m.SenderID == ops.ID {
			opsReply = m
		}
	}
	if opsReply.ID == "" {
		t.Fatalf("expected Ops auto-captured reply after @all, got %+v", msgs)
	}

	// 3. Shared Group Memory & Files over WebSocket RPC.
	memSnap, err := cl.SetBotGroupMemory(ctx, protocol.BotGroupMemoryUpdateRequest{
		GroupID: grp.ID,
		Content: "Shared rule: always run smoke tests before tagging.",
		Mode:    "append",
	})
	if err != nil || !strings.Contains(memSnap.SharedMemory, "smoke tests") {
		t.Fatalf("SetBotGroupMemory: %+v err=%v", memSnap, err)
	}
	fileSnap, err := cl.WriteBotGroupFile(ctx, protocol.BotGroupFileWriteRequest{
		GroupID: grp.ID,
		Name:    "checklist.md",
		Content: "# Launch Checklist\n- Verify metrics\n",
	})
	if err != nil || len(fileSnap.Files) != 1 {
		t.Fatalf("WriteBotGroupFile: %+v err=%v", fileSnap, err)
	}

	// 4. Continue 1-on-1 transfers group context into Ops's private HomeSession session.
	cont, err := cl.ContinueBotGroupWithBot(ctx, protocol.BotGroupContinueRequest{
		GroupID: grp.ID,
		BotID:   ops.ID,
		Prompt:  "Let's finalize the rollback script privately.",
	})
	if err != nil {
		t.Fatalf("ContinueBotGroupWithBot: %v", err)
	}
	if cont.Bot.HomeSessionID == "" || cont.Session.ID == "" {
		t.Fatalf("expected private HomeSession created on ContinueBotGroupWithBot, got %+v", cont)
	}

	// 4. Stop & Clear group resets transcript and rotates MemberSessions.
	if _, err := cl.StopBotGroup(ctx, grp.ID); err != nil {
		t.Fatalf("StopBotGroup: %v", err)
	}
	cleared, err := cl.ClearBotGroupMessages(ctx, grp.ID)
	if err != nil {
		t.Fatalf("ClearBotGroupMessages: %v", err)
	}
	if len(cleared.MemberSessions) != 0 {
		t.Fatalf("expected MemberSessions cleared after ClearBotGroupMessages, got %+v", cleared.MemberSessions)
	}
	afterClear, err := cl.ListBotGroupMessages(ctx, grp.ID, 50)
	if err != nil || len(afterClear) != 0 {
		t.Fatalf("expected 0 messages after ClearBotGroupMessages, got %d (err=%v)", len(afterClear), err)
	}
	evMu.Lock()
	gotEvCount := len(groupEvents)
	gotMsgCount := len(groupMsgs)
	evMu.Unlock()
	if gotEvCount == 0 || gotMsgCount < 3 {
		t.Fatalf("expected real-time group events & messages broadcast, got events=%d msgs=%d", gotEvCount, gotMsgCount)
	}
}

func TestPrimaryBotRPCAndEvents(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())

	var (
		mu        sync.Mutex
		botEvents []protocol.BotChangedEvent
	)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnBotChanged: func(ev protocol.BotChangedEvent) {
			mu.Lock()
			botEvents = append(botEvents, ev)
			mu.Unlock()
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	chief, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:      "Chief",
		Handle:    "chief",
		Provider:  "demo",
		IsPrimary: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !chief.IsPrimary {
		t.Fatalf("expected created bot with IsPrimary=true to report IsPrimary=true, got %+v", chief)
	}
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil || cfg.Bots.PrimaryBotID != chief.ID {
		t.Fatalf("expected daemon config Bots.PrimaryBotID=%q, got %q (err=%v)", chief.ID, cfg.Bots.PrimaryBotID, err)
	}

	helper, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		Name:     "Helper",
		Handle:   "helper",
		Provider: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	if helper.IsPrimary {
		t.Fatalf("expected helper not primary initially")
	}

	// Switch primary via RPC using @handle.
	promoted, err := cl.SetPrimaryBot(ctx, "@helper")
	if err != nil || promoted == nil || promoted.ID != helper.ID || !promoted.IsPrimary {
		t.Fatalf("SetPrimaryBot(@helper): bot=%+v err=%v", promoted, err)
	}
	cfg, err = cl.GetDaemonConfig(ctx)
	if err != nil || cfg.Bots.PrimaryBotID != helper.ID {
		t.Fatalf("expected daemon config Bots.PrimaryBotID=%q after switch, got %q (err=%v)", helper.ID, cfg.Bots.PrimaryBotID, err)
	}
	list, err := cl.ListBots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		if b.ID == helper.ID && !b.IsPrimary {
			t.Fatalf("expected helper IsPrimary=true in ListBots")
		}
		if b.ID == chief.ID && b.IsPrimary {
			t.Fatalf("expected chief IsPrimary=false after switch")
		}
	}

	// Clear primary via RPC.
	cleared, err := cl.SetPrimaryBot(ctx, "")
	if err != nil || cleared != nil {
		t.Fatalf("SetPrimaryBot(clear): bot=%+v err=%v", cleared, err)
	}
	cfg, err = cl.GetDaemonConfig(ctx)
	if err != nil || cfg.Bots.PrimaryBotID != "" {
		t.Fatalf("expected daemon config Bots.PrimaryBotID cleared, got %q (err=%v)", cfg.Bots.PrimaryBotID, err)
	}

	mu.Lock()
	evCount := len(botEvents)
	mu.Unlock()
	if evCount < 4 {
		t.Fatalf("expected real-time bot.changed events for primary switches, got %d", evCount)
	}
}

func TestStudioCompanyQueue(t *testing.T) {
	p := &swarmTestProvider{}
	home := t.TempDir()
	start := func() (*Daemon, *client.Client) {
		d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
		if err != nil {
			t.Fatal(err)
		}
		cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
		if err = cl.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
		return d, cl
	}
	d, cl := start()
	defer func() { cl.Close(); d.Close() }()
	ctx := t.Context()
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Manager", Provider: p.ID(), Model: "script", PermissionMode: protocol.BotPermAsk})
	if err != nil {
		t.Fatal(err)
	}
	order := protocol.StudioOrder{BotID: b.ID, Room: "product", Brief: "Define the milestone", Seats: 1, Swarm: true, Enqueue: true, Hold: true}
	first, err := cl.StudioOrder(ctx, order)
	if err != nil || first.Status != protocol.BotItemPlanned || first.SessionID != "" || first.WorkspaceID != "" {
		t.Fatalf("hold: %+v %v", first, err)
	}
	order.Hold = false
	order.Brief = "Design from requirements"
	order.Room = "design"
	order.ContinueFrom = first.ID
	next, err := cl.StudioOrder(ctx, order)
	if err != nil {
		t.Fatal(err)
	}
	next, err = cl.StudioControl(ctx, protocol.StudioControl{Action: "note", ItemID: next.ID, UpdatedAt: next.UpdatedAt, Assignment: "Use the approved calendar palette"})
	if err != nil {
		t.Fatal(err)
	}
	cl.Close()
	d.Close()
	d, cl = start()
	control := func(it protocol.BotItem, action string) (protocol.BotItem, error) {
		return cl.StudioControl(ctx, protocol.StudioControl{Action: action, ItemID: it.ID, UpdatedAt: it.UpdatedAt})
	}
	changed, err := control(first, "expedite")
	if err != nil || changed.Studio.Priority != 2 {
		t.Fatalf("expedite: %v", err)
	}
	if _, err = control(first, "unhold"); err == nil {
		t.Fatal("stale change accepted")
	}
	if _, err = control(changed, "unhold"); err != nil {
		t.Fatal(err)
	}
	get := func(id string) protocol.BotItem {
		items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil || len(items) != 2 {
			t.Fatalf("expected two stable records, got %d, %v", len(items), err)
		}
		for _, it := range items {
			if it.ID == id {
				return it
			}
		}
		t.Fatal("lost ticket")
		return protocol.BotItem{}
	}
	waitFor(t, 15*time.Second, "first review", func() bool { first = get(first.ID); return first.Studio.Phase == "review" })
	if it := get(next.ID); it.Status != protocol.BotItemPlanned || it.WorkspaceID != "" {
		t.Fatal("dependency ran before approval")
	}
	first.Status = protocol.BotItemClosed
	if _, err = cl.UpsertBotItem(ctx, first); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 15*time.Second, "automatic handoff", func() bool { next = get(next.ID); return next.Studio.Phase == "review" })
	if next.WorkspaceID != first.WorkspaceID || first.WorkspaceID == "" {
		t.Fatal("wrong handoff workspace")
	}
	if len(next.Comments) != 1 || !strings.Contains(p.lastPrompt(), "approved calendar palette") {
		t.Fatal("handoff note missing after restart")
	}
}

func TestStudioCompanyLifecycle(t *testing.T) {
	p := &swarmTestProvider{}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := t.Context()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err = cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Executive", Provider: p.ID(), Model: "script", PermissionMode: protocol.BotPermAsk})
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
	first, err := cl.StudioOrder(ctx, protocol.StudioOrder{BotID: b.ID, ProjectID: project.ID, Check: "test -f game.txt", Brief: "Ship a puzzle game", Room: "product", Level: 1, Upper: true, Seats: 1, Swarm: true, Company: true, RecruitHeads: true, Enqueue: true})
	if err != nil {
		t.Fatal(err)
	}
	var ws string
	for stage, room := range []string{"meeting", "product", "design", "engineering", "product", "launch", "ops", "data"} {
		var it protocol.BotItem
		waitFor(t, 8*time.Second, room, func() bool {
			list, e := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
			if e != nil || len(list) != len(protocol.StudioCycle) {
				t.Fatalf("cycle not atomic: %d %v", len(list), e)
			}
			for _, v := range list {
				m := v.Studio
				if m.Cycle != first.Studio.Cycle || m.Stage > stage && v.Status != protocol.BotItemPlanned {
					t.Fatal("approval bypassed")
				}
				if m.Stage == stage {
					it = v
					if v.WaitReason != "" {
						t.Fatal(v.WaitReason)
					}
				}
			}
			return it.Studio.Phase == "review"
		})
		if stage == 0 {
			ws = it.WorkspaceID
		}
		wantLevel := [...]int{0, 1, 3, 2, 4, 4, 4, 0}[stage]
		if it.Studio.Level != wantLevel || it.Studio.Upper != (wantLevel > 0) {
			t.Fatalf("stage %d assigned to level %d, want %d", stage, it.Studio.Level, wantLevel)
		}
		if stage > 0 && it.BotID == b.ID {
			t.Fatal("missing department owner")
		}
		if ws == "" || it.WorkspaceID != ws || it.Studio.Room != room || len(it.Studio.Resources) < stage {
			t.Fatalf("stage %d lost context", stage)
		}
		if stage == 2 {
			p.setScript(func(cwd string) error {
				if cwd == repo {
					return fmt.Errorf("original checkout")
				}
				return os.WriteFile(filepath.Join(cwd, "game.txt"), []byte("puzzle"), 0600)
			})
		}
		if stage == 3 {
			p.setScript(nil)
		}
		if stage >= 3 && stage <= 5 && (it.Studio.Evidence == nil || !it.Studio.Evidence.Passed()) {
			t.Fatalf("unverified stage %d: %+v", stage, it.Studio.Evidence)
		}
		it.Status = protocol.BotItemClosed
		if _, err = cl.UpsertBotItem(ctx, it); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStudioCompanyCheckpoint(t *testing.T) {
	home := t.TempDir()
	start := func() *Daemon {
		d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := start()
	defer func() { d.Close() }()
	b, err := d.bots.CreateBot(protocol.BotCreateRequest{Name: "Manager", Provider: "demo", Model: "kaji-fast", PermissionMode: protocol.BotPermAsk})
	if err != nil {
		t.Fatal(err)
	}
	it, err := d.bots.StudioOrder(t.Context(), protocol.StudioOrder{BotID: b.ID, Room: "design", Seats: 1, Brief: "Design a calendar", Enqueue: true, AutoResume: true})
	if err != nil {
		t.Fatal(err)
	}
	review := func() {
		waitFor(t, 15*time.Second, "review", func() bool {
			v, ok, e := d.store.GetBotItem(it.ID)
			if e != nil || !ok {
				t.Fatalf("lost assignment: %v", e)
			}
			it = v
			if it.Studio.Phase == "stopped" {
				t.Fatal(it.WaitReason)
			}
			return it.Studio.Phase == "review"
		})
	}
	review()
	// Reopen the exact boundary after the specialist's persisted report and before manager review.
	m := it.Studio
	if len(m.Hires) != 1 || m.Hires[0].Report == "" || len(m.Charges) < 2 {
		t.Fatal("missing specialist report")
	}
	turns := len(m.Charges)
	m.Charges = m.Charges[:turns-1]
	m.CheckpointReady, m.Phase, m.ActiveID = true, "building", ""
	it.Summary, it.Status = "", protocol.BotItemInProgress
	if _, err = d.store.SaveBotItem(it); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d = start()
	review()
	if it.Studio.Recoveries != 1 || len(it.Studio.Charges) != turns || it.Studio.Hires[0].Report != m.Hires[0].Report {
		t.Fatal("specialist work replayed or checkpoint lost")
	}
}
