//go:build !js

package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/protocol"
)

func signBotWebhook(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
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

	// Verify MCP enforces read-only tools for look_around bot agents.
	laAgent, err := d.agents.Create(protocol.CreateAgentRequest{
		Cwd: reviewer.Dir,
		Config: protocol.AgentConfig{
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
	laTools := d.mcp.ToolNames(laAgent.ID)
	if !slices.Contains(laTools, "bot_read_memory") {
		t.Fatalf("expected look_around agent to have bot_read_memory, got %v", laTools)
	}
	if slices.Contains(laTools, "bot_write_memory") || slices.Contains(laTools, "bot_spawn_worker") {
		t.Fatalf("look_around agent must not receive mutating bot tools: %v", laTools)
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

	// 10. Bot template schedule carries BotID and dispatches through Bot.Chat (HomeAgentID + kaji.bot_id).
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
	if run.AgentID == "" {
		t.Fatalf("expected RunScheduleOnce to launch bot home agent, got %+v", run)
	}
	updatedDepBot, err := cl.GetBot(ctx, depBot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedDepBot.HomeAgentID != run.AgentID {
		t.Fatalf("expected schedule run to route through Bot.Chat (HomeAgentID=%s), got run.AgentID=%s", updatedDepBot.HomeAgentID, run.AgentID)
	}
	agSnap, err := cl.GetAgent(ctx, run.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	if agSnap.Labels["kaji.bot_id"] != depBot.ID {
		t.Fatalf("expected schedule-dispatched bot agent to have kaji.bot_id=%s, got %+v", depBot.ID, agSnap.Labels)
	}

	// 11. Updating a bot's permission mode rotates its HomeAgent on the next Chat instead of reusing the stale mode.
	fullMode := protocol.BotPermFull
	if _, err := cl.UpdateBot(ctx, protocol.BotUpdateRequest{BotID: depBot.ID, PermissionMode: &fullMode}); err != nil {
		t.Fatalf("UpdateBot(full): %v", err)
	}
	rotatedChat, err := cl.ChatBot(ctx, protocol.BotChatRequest{BotID: depBot.ID, Prompt: "verify new permission mode"})
	if err != nil {
		t.Fatalf("ChatBot after mode update: %v", err)
	}
	if rotatedChat.Agent.ID == run.AgentID {
		t.Fatalf("expected ChatBot to rotate HomeAgent when permission mode changed, still got %s", rotatedChat.Agent.ID)
	}
	if rotatedChat.Agent.Mode != "full-access" {
		t.Fatalf("expected rotated HomeAgent mode=full-access, got %q", rotatedChat.Agent.Mode)
	}
}
