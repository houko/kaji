//go:build !js

package bots

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newTestBotsService(t *testing.T) (*Service, *[]protocol.Schedule) {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var createdSchedules []protocol.Schedule
	svc := NewService(Deps{
		HomeDir: home,
		Store:   st,
		Config: func() protocol.DaemonConfig {
			return protocol.DaemonConfig{DefaultProvider: "demo"}
		},
		BaseURL: func() string { return "http://127.0.0.1:6767" },
		CreateSchedule: func(sc protocol.Schedule) (protocol.Schedule, error) {
			createdSchedules = append(createdSchedules, sc)
			return sc, nil
		},
	})
	return svc, &createdSchedules
}

func TestBuiltinTemplatesCountAndSkills(t *testing.T) {
	templates := BuiltinTemplates()
	if len(templates) != 24 {
		t.Fatalf("len(BuiltinTemplates) = %d, want 24", len(templates))
	}
	seen := make(map[string]bool)
	for _, tmpl := range templates {
		if seen[tmpl.ID] {
			t.Fatalf("duplicate template id %q", tmpl.ID)
		}
		seen[tmpl.ID] = true
		for _, skill := range tmpl.Skills {
			if _, ok := TemplateSkills[skill]; !ok {
				t.Fatalf("template %q references missing skill %q", tmpl.ID, skill)
			}
		}
	}
}

func TestCreateFromTemplateCreatesFilesSkillsAndPausedSchedules(t *testing.T) {
	svc, schedules := newTestBotsService(t)
	bot, err := svc.CreateBot(protocol.BotCreateRequest{
		Name:       "Scout",
		TemplateID: "ci-failures",
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	if bot.Handle != "scout" {
		t.Fatalf("handle = %q, want scout", bot.Handle)
	}
	if len(*schedules) != 1 || !(*schedules)[0].Paused {
		t.Fatalf("expected 1 paused schedule from ci-failures template, got %+v", *schedules)
	}
	snap, err := svc.GetMemory(bot.ID)
	if err != nil {
		t.Fatalf("GetMemory: %v", err)
	}
	if !strings.Contains(snap.Soul, "Scout") || len(snap.Skills) != 1 || snap.Skills[0].Slug != "ci-failure-triage" {
		t.Fatalf("unexpected memory snapshot: %+v", snap)
	}
}

func TestMemoryUpkeepAndUndo(t *testing.T) {
	svc, _ := newTestBotsService(t)
	bot, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Atlas"})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	origSnap, _ := svc.GetMemory(bot.ID)
	_, err = svc.UpsertItem(protocol.BotItem{
		BotID:  bot.ID,
		Title:  "Fix Safari checkout",
		Status: protocol.BotItemNeedsYou,
	})
	if err != nil {
		t.Fatalf("UpsertItem: %v", err)
	}

	res, err := svc.RunMemoryUpkeep(context.Background(), bot.ID)
	if err != nil {
		t.Fatalf("RunMemoryUpkeep: %v", err)
	}
	if !res.Changed || !res.Snapshot.CanUndoMemory {
		t.Fatalf("expected memory change with undo available, got %+v", res)
	}
	if !strings.Contains(res.Snapshot.Memory, "Fix Safari checkout") {
		t.Fatalf("expected upkeep digest in memory, got:\n%s", res.Snapshot.Memory)
	}

	undone, err := svc.UndoMemory(bot.ID)
	if err != nil {
		t.Fatalf("UndoMemory: %v", err)
	}
	if undone.CanUndoMemory {
		t.Fatalf("expected CanUndoMemory=false after undo")
	}
	if strings.TrimSpace(undone.Memory) != strings.TrimSpace(origSnap.Memory) {
		t.Fatalf("memory after undo did not match original:\ngot: %q\nwant: %q", undone.Memory, origSnap.Memory)
	}
}

func TestBotItemsReplyReassignAndLookAround(t *testing.T) {
	svc, _ := newTestBotsService(t)
	scout, _ := svc.CreateBot(protocol.BotCreateRequest{Name: "Scout"})
	fixer, _ := svc.CreateBot(protocol.BotCreateRequest{Name: "Fixer"})

	item, err := svc.UpsertItem(protocol.BotItem{
		BotID:            scout.ID,
		Title:            "Ship feature behind flag?",
		Status:           protocol.BotItemNeedsYou,
		SuggestedReplies: []string{"Ship to 10%", "Hold"},
	})
	if err != nil {
		t.Fatalf("UpsertItem: %v", err)
	}

	replied, err := svc.ReplyItem(context.Background(), protocol.BotItemReplyRequest{
		ItemID: item.ID,
		Reply:  "Ship to 10%",
	})
	if err != nil {
		t.Fatalf("ReplyItem: %v", err)
	}
	if replied.Status != protocol.BotItemInProgress || len(replied.Comments) != 1 {
		t.Fatalf("unexpected replied item: %+v", replied)
	}

	reassigned, err := svc.ReassignItem(context.Background(), protocol.BotItemReassignRequest{
		ItemID:       item.ID,
		AssigneeType: "bot",
		AssigneeID:   fixer.Handle,
		Note:         "Please open the PR",
	})
	if err != nil {
		t.Fatalf("ReassignItem: %v", err)
	}
	if reassigned.BotID != fixer.ID || reassigned.AssigneeID != fixer.ID {
		t.Fatalf("expected item assigned to fixer %s, got %+v", fixer.ID, reassigned)
	}

	// Planned item triggers a read-only Look Around suggestion.
	_, _ = svc.UpsertItem(protocol.BotItem{
		BotID:  scout.ID,
		Title:  "Audit stale worktrees",
		Status: protocol.BotItemPlanned,
	})
	lookRes, err := svc.RunLookAround(context.Background(), scout.ID)
	if err != nil {
		t.Fatalf("RunLookAround: %v", err)
	}
	if len(lookRes.Suggestions) == 0 {
		t.Fatalf("expected at least 1 Look Around suggestion")
	}
	accepted, err := svc.AcceptSuggestion(context.Background(), lookRes.Suggestions[0].ID)
	if err != nil || accepted.Status != protocol.BotItemInProgress {
		t.Fatalf("AcceptSuggestion = %+v, err=%v", accepted, err)
	}
}

func TestWorkerHandoff(t *testing.T) {
	svc, _ := newTestBotsService(t)
	bot, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Dispatch"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		reason string
	}{
		{"failed", "Worker failed"},
		{"canceled", "Worker canceled"},
		{"deleted", "Worker deleted"},
		{"archived", "Worker closed"},
		{"no_final", "Worker ended without a final reply"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := "se-" + tc.name
			item, err := svc.linkWorker(bot, protocol.BotWorkerSpawnRequest{Prompt: "Count inventory"}, "Worker", "ws", id)
			if err != nil || item.SessionID != id || item.Title != "Count inventory" || item.WorkspaceID != "ws" {
				t.Fatalf("worker link: %+v, err=%v", item, err)
			}
			if _, err := svc.linkWorker(bot, protocol.BotWorkerSpawnRequest{ItemID: item.ID}, "Other", "ws", "other"); err == nil {
				t.Fatal("claimed the same task twice")
			}
			a := protocol.SessionSnapshot{
				ID: id, WorkspaceID: "ws", LastError: "provider unavailable", Archived: tc.name == "archived",
				Labels: map[string]string{"kaji.bot_role": "worker", "kaji.bot_id": bot.ID, "kaji.bot_item_id": item.ID},
			}
			_, err = svc.deps.Store.AppendTimelineRow(id, 1, protocol.TimelineItem{
				ID: "previous", Type: protocol.TimelineAssistantMessage, TurnID: "previous", Text: "stale reply",
			})
			if err != nil {
				t.Fatal(err)
			}
			ev := session.TurnSettled{Session: a, TurnID: "latest", Failed: tc.name == "failed", Canceled: tc.name == "canceled", Continues: true}
			svc.handleWorkerTurnSettled(ev)
			if got, err := svc.GetItem(bot.ID, item.ID); err != nil || got.Status != protocol.BotItemInProgress {
				t.Fatalf("published intermediate turn: %+v, err=%v", got, err)
			}
			ev.Continues = false
			if tc.name == "deleted" {
				svc.workerDeleted(id)
			}
			svc.handleWorkerTurnSettled(ev)
			svc.handleWorkerTurnSettled(ev)
			got, err := svc.GetItem(bot.ID, item.ID)
			if err != nil || got.Status != protocol.BotItemNeedsYou || got.SessionID != "" || len(got.Comments) != 2 || got.WaitReason != tc.reason || strings.Contains(got.Comments[1].Body, "stale reply") {
				t.Fatalf("delivery: %+v, err=%v", got, err)
			}
		})
	}
}

func TestLateWorkerCannotOverwriteNewerDecision(t *testing.T) {
	svc, _ := newTestBotsService(t)
	bot, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Coordinator"})
	if err != nil {
		t.Fatal(err)
	}
	item, err := svc.UpsertItem(protocol.BotItem{BotID: bot.ID, Title: "Reconcile", Summary: "Original goal", Status: protocol.BotItemPlanned})
	if err != nil {
		t.Fatal(err)
	}
	linked, err := svc.linkWorker(bot, protocol.BotWorkerSpawnRequest{ItemID: item.ID}, "Count", "ws", "worker")
	if err != nil || linked.ID != item.ID || linked.Summary != item.Summary || linked.Number != item.Number {
		t.Fatalf("link: %+v, err=%v", linked, err)
	}
	svc.finishWorker(item.ID, bot.ID, "unrelated", "ignored", "wrong worker")
	assigned, err := svc.ReassignItem(t.Context(), protocol.BotItemReassignRequest{ItemID: item.ID, AssigneeType: "owner"})
	if err != nil || assigned.Status != protocol.BotItemInProgress {
		t.Fatalf("handoff: %+v, err=%v", assigned, err)
	}
	svc.finishWorker(item.ID, bot.ID, "worker", "ignored", "late reply")
	got, err := svc.GetItem(bot.ID, item.ID)
	if err != nil || !got.UpdatedAt.Equal(assigned.UpdatedAt) || got.AssigneeType != "owner" || got.SessionID != "" {
		t.Fatalf("owner decision overwritten: %+v, err=%v", got, err)
	}
}

func TestRecoverWorkerDelivery(t *testing.T) {
	svc, _ := newTestBotsService(t)
	bot, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Stock"})
	if err != nil {
		t.Fatal(err)
	}
	item, err := svc.UpsertItem(protocol.BotItem{
		BotID: bot.ID, Title: "Count stock", Summary: "Keep the original goal", Status: protocol.BotItemInProgress, SessionID: "se-stock",
		Comments: []protocol.BotItemComment{{Body: "Only count available units"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := svc.deps.Store.SaveSession(protocol.SessionSnapshot{
		ID: item.SessionID, Epoch: 1, Status: protocol.SessionStatusIdle,
		Labels: map[string]string{"kaji.bot_role": "worker", "kaji.bot_id": bot.ID, "kaji.bot_item_id": item.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.deps.Store.AppendTimelineRow(worker.ID, worker.Epoch, protocol.TimelineItem{
		ID: "reply", TurnID: "stock", Type: protocol.TimelineAssistantMessage, Text: "47 + 23 = 70\nAPI_KEY=sk-1234567890abcdef1234567890",
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.Start()
	defer svc.Close()
	svc.recoverWorkers()
	got, err := svc.GetItem(bot.ID, item.ID)
	if err != nil || got.Status != protocol.BotItemNeedsYou || got.SessionID != "" || got.Number != item.Number || got.Summary != item.Summary || len(got.Comments) != 2 {
		t.Fatalf("recovered item = %+v, err=%v", got, err)
	}
	if body := got.Comments[1].Body; !strings.Contains(body, "47 + 23 = 70") || strings.Contains(body, "1234567890") {
		t.Fatalf("unexpected delivery %q", body)
	}
}

func TestPrimaryBotWorkContext(t *testing.T) {
	svc, _ := newTestBotsService(t)
	b, _ := svc.CreateBot(protocol.BotCreateRequest{Name: "Scout"})
	b.IsPrimary = true
	other, _ := svc.CreateBot(protocol.BotCreateRequest{Name: "Other"})
	save := func(item protocol.BotItem) string {
		t.Helper()
		got, err := svc.UpsertItem(item)
		if err != nil {
			t.Fatal(err)
		}
		return got.ID
	}
	foreign := save(protocol.BotItem{BotID: other.ID, Title: "foreign"})
	save(protocol.BotItem{BotID: b.ID, Title: "group-only", GroupID: "group"})
	done := save(protocol.BotItem{BotID: b.ID, Title: "archived", Status: protocol.BotItemClosed, Comments: []protocol.BotItemComment{{AuthorType: "owner", Body: "choice B"}}})
	for range 8 {
		save(protocol.BotItem{BotID: b.ID, Title: "backlog", Summary: strings.Repeat("测", 2000)})
	}
	id := save(protocol.BotItem{BotID: b.ID, Title: "delivery", Status: protocol.BotItemNeedsYou, WaitReason: "A or B?"})
	brief, err := svc.workContext(b, protocol.BotChatRequest{})
	if err != nil || !strings.Contains(brief, id) || !strings.Contains(brief, "A or B?") || strings.Count(brief, "backlog") != 5 || !utf8.ValidString(brief) || len(brief) > 6000 {
		t.Fatalf("unexpected live work context, length=%d err=%v", len(brief), err)
	}
	for _, excluded := range []string{"archived", "foreign", "group-only"} {
		if strings.Contains(brief, excluded) {
			t.Fatalf("included %s", excluded)
		}
	}
	for _, req := range []protocol.BotChatRequest{{UntrustedInput: true}, {Source: "bot:another"}} {
		if got, err := svc.workContext(b, req); got != "" || err != nil {
			t.Fatalf("unexpected context for incoming message: %q, %v", got, err)
		}
	}
	for _, req := range []protocol.BotChatRequest{{ItemID: foreign}, {ItemID: id, UntrustedInput: true}, {ItemID: "missing"}} {
		if _, err := svc.workContext(b, req); err == nil {
			t.Fatalf("accepted invalid focus %+v", req)
		}
	}
	b.IsPrimary = false
	got, err := svc.workContext(b, protocol.BotChatRequest{ItemID: done})
	if err != nil || !strings.Contains(got, "owner: choice B") || strings.Contains(got, "backlog") {
		t.Fatalf("focused context: %q, %v", got, err)
	}
}

func TestPrimaryBotRechecksBlockersOnlyAfterOwnerAcceptance(t *testing.T) {
	svc, _ := newTestBotsService(t)
	b, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Scout"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetPrimaryBot(b.ID); err != nil {
		t.Fatal(err)
	}
	blocked, err := svc.UpsertItem(protocol.BotItem{BotID: b.ID, Title: "Prepare receipt", Status: protocol.BotItemWaiting, WaitReason: "Invoice pending"})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []protocol.BotItem{
		{BotID: b.ID, Title: "Decision", Status: protocol.BotItemNeedsYou},
		{BotID: b.ID, Title: "Personal", Status: protocol.BotItemWaiting, AssigneeType: "owner", AssigneeID: "owner"},
		{BotID: b.ID, Title: "Active", Status: protocol.BotItemPlanned, SessionID: "running"},
	} {
		if _, err := svc.UpsertItem(it); err != nil {
			t.Fatal(err)
		}
	}
	check := func(after time.Duration, want int) []protocol.BotSuggestion {
		t.Helper()
		res, err := svc.runLookAround(context.Background(), b.ID, blocked.UpdatedAt.Add(after))
		if err != nil || res.NewSuggestions != want {
			t.Fatalf("check after %s: %+v, err=%v", after, res, err)
		}
		return res.Suggestions
	}
	check(time.Minute, 0)
	due := time.Duration(b.LookAroundHours) * time.Hour
	suggestions := check(due, 1)
	check(due*2, 0)
	got, err := svc.GetItem(b.ID, blocked.ID)
	if err != nil || got.Status != protocol.BotItemWaiting || len(suggestions) != 1 || suggestions[0].Reason != blocked.WaitReason {
		t.Fatalf("unexpected check: %+v, suggestions=%+v, err=%v", got, suggestions, err)
	}
	started, err := svc.AcceptSuggestion(context.Background(), suggestions[0].ID)
	if err != nil || started.ID != blocked.ID || started.Status != protocol.BotItemInProgress || len(started.Comments) != 1 || started.Comments[0].Body != blocked.WaitReason {
		t.Fatalf("lost blocker: %+v, err=%v", started, err)
	}
}

func TestBotDecisionAndFollowThrough(t *testing.T) {
	svc, _ := newTestBotsService(t)
	b, _ := svc.CreateBot(protocol.BotCreateRequest{Name: "Scout"})
	other, _ := svc.CreateBot(protocol.BotCreateRequest{Name: "Other"})
	// Legacy bot_ask_owner set owner without an assignee ID. An explicit reassignment records "owner".
	for _, assignment := range []string{"", "owner"} {
		item, err := svc.UpsertItem(protocol.BotItem{
			BotID: b.ID, Title: "Delivery", Summary: "Budget 65", Status: protocol.BotItemNeedsYou,
			AssigneeType: "owner", AssigneeID: assignment, WaitReason: "A 49 or B 31?", SuggestedReplies: []string{"A", "B"},
		})
		if err != nil {
			t.Fatal(err)
		}
		got, err := svc.ReplyItem(context.Background(), protocol.BotItemReplyRequest{ItemID: item.ID, Reply: "B"})
		if err != nil || got.WaitReason != "" || len(got.SuggestedReplies) != 0 {
			t.Fatalf("decision = %+v, err=%v", got, err)
		}
		if assignment == "" && (got.AssigneeType != "bot" || got.AssigneeID != b.ID) || assignment != "" && got.AssigneeType != "owner" {
			t.Fatalf("wrong assignee after decision: %+v", got)
		}
	}
	planned, err := svc.UpsertItem(protocol.BotItem{BotID: b.ID, Title: "Prepare manifest", Summary: "Keep the tracking reference", Status: protocol.BotItemPlanned, Comments: []protocol.BotItemComment{{Body: "PINE-793"}}})
	if err != nil {
		t.Fatal(err)
	}
	look, err := svc.RunLookAround(context.Background(), b.ID)
	if err != nil || len(look.Suggestions) != 1 {
		t.Fatalf("look around = %+v, err=%v", look, err)
	}
	got, err := svc.AcceptSuggestion(context.Background(), look.Suggestions[0].ID)
	if err != nil || got.ID != planned.ID || got.Title != planned.Title || got.Summary != planned.Summary || got.Number != planned.Number || len(got.Comments) != 1 {
		t.Fatalf("lost original work: %+v, err=%v", got, err)
	}
	if _, err := svc.AcceptSuggestion(context.Background(), look.Suggestions[0].ID); err == nil {
		t.Fatal("accepted the same suggestion twice")
	}
	wrong, _, err := svc.AddSuggestion(protocol.BotSuggestion{BotID: other.ID, Title: "Wrong bot", ItemID: planned.ID})
	if err == nil {
		if _, err := svc.AcceptSuggestion(context.Background(), wrong.ID); err == nil {
			t.Fatal("accepted another bot's work")
		}
	}
}

// Models belong to a provider, so another provider starts on its default one unless the change names a model too.
func TestUpdateBotClearsTheModelOfTheOldProvider(t *testing.T) {
	svc, _ := newTestBotsService(t)
	b, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Scout", Provider: "claude", Model: "opus"})
	if err != nil {
		t.Fatal(err)
	}
	claude, codex, luna := "claude", "codex", "gpt-6-luna"
	for _, step := range []struct {
		provider, model *string
		want            string
	}{
		{&claude, nil, "claude/opus"},
		{&codex, nil, "codex/"},
		{nil, &luna, "codex/gpt-6-luna"},
		{&claude, nil, "claude/"},
		{&codex, &luna, "codex/gpt-6-luna"},
	} {
		if b, err = svc.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, Provider: step.provider, Model: step.model}); err != nil || b.Provider+"/"+b.Model != step.want {
			t.Fatalf("the bot runs %s/%s, want %s: %v", b.Provider, b.Model, step.want, err)
		}
	}
}

// A Look Around takes as long as its session does, and the owner keeps using the bot meanwhile.
func TestLookAroundKeepsChangesMadeWhileItRuns(t *testing.T) {
	svc, _ := newTestBotsService(t)
	b, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Scout"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertItem(protocol.BotItem{BotID: b.ID, Title: "Audit retries", Status: protocol.BotItemPlanned}); err != nil {
		t.Fatal(err)
	}
	during := 0
	svc.deps.OnSuggestion = func(protocol.BotSuggestion) {
		during++
		paused := true
		if _, err := svc.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, Paused: &paused}); err != nil {
			t.Error(err)
		}
		if _, err := svc.updateBot(b.ID, func(b *protocol.Bot) { b.HomeSessionID = "se-home" }); err != nil {
			t.Error(err)
		}
	}
	if _, err := svc.RunLookAround(context.Background(), b.ID); err != nil {
		t.Fatal(err)
	}
	got, err := svc.GetBot(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if during != 1 || !got.Paused || got.HomeSessionID != "se-home" || got.LastLookAroundAt == nil {
		t.Fatalf("after %d changes: paused=%v home=%q lookedAround=%v", during, got.Paused, got.HomeSessionID, got.LastLookAroundAt)
	}
}

func TestBotGroupMentionsAndDistinctNames(t *testing.T) {
	svc, _ := newTestBotsService(t)
	scout, _ := svc.CreateBot(protocol.BotCreateRequest{Name: "Scout"})
	ops, _ := svc.CreateBot(protocol.BotCreateRequest{Name: "Ops"})

	grp, err := svc.UpsertGroup(protocol.BotGroup{
		Name:         "Release War Room",
		MemberBotIDs: []string{scout.Handle, ops.Handle},
	})
	if err != nil {
		t.Fatalf("UpsertGroup: %v", err)
	}

	sent, err := svc.SendGroupMessage(context.Background(), protocol.BotGroupSendRequest{
		GroupID: grp.ID,
		Content: "@scout check failing tests and @ops prepare rollback notes",
	})
	if err != nil {
		t.Fatalf("SendGroupMessage: %v", err)
	}
	if len(sent.WokenBots) != 2 {
		t.Fatalf("WokenBots = %v, want 2 bots", sent.WokenBots)
	}
}

func TestWhoCanAskAndWebhookSignatureVerification(t *testing.T) {
	svc, _ := newTestBotsService(t)
	bot, _ := svc.CreateBot(protocol.BotCreateRequest{Name: "Guard"})

	allowed, err := svc.CheckCallerAllowed(bot.ID, protocol.BotConnectorSlack, "maya", false)
	if err != nil || allowed {
		t.Fatalf("expected non-owner caller refused by default, allowed=%v err=%v", allowed, err)
	}
	_, err = svc.AddAccessRule(protocol.BotAccessRule{
		BotID:     bot.ID,
		Source:    protocol.BotConnectorSlack,
		Principal: "maya",
	})
	if err != nil {
		t.Fatalf("AddAccessRule: %v", err)
	}
	allowed, _ = svc.CheckCallerAllowed(bot.ID, protocol.BotConnectorSlack, "maya", false)
	if !allowed {
		t.Fatalf("expected allowlisted caller maya to be permitted")
	}
	if err := svc.KeepOnlyMe(bot.ID); err != nil {
		t.Fatalf("KeepOnlyMe: %v", err)
	}
	allowed, _ = svc.CheckCallerAllowed(bot.ID, protocol.BotConnectorSlack, "maya", false)
	if allowed {
		t.Fatalf("expected KeepOnlyMe to revoke maya")
	}

	conn, err := svc.UpsertConnector(protocol.BotConnector{
		BotID:   bot.ID,
		Kind:    protocol.BotConnectorWebhook,
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("UpsertConnector: %v", err)
	}
	rot, err := svc.RotateConnectorKey(conn.ID)
	if err != nil || !strings.HasPrefix(rot.WebhookSecret, "kaji_wh_") {
		t.Fatalf("RotateConnectorKey: %+v err=%v", rot, err)
	}
	body := []byte(`{"deploy":"failed"}`)
	mac := hmac.New(sha256.New, []byte(rot.WebhookSecret))
	mac.Write(body)
	goodSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !verifyHMACSHA256(rot.WebhookSecret, body, goodSig) {
		t.Fatalf("expected valid HMAC signature to verify")
	}
	if verifyHMACSHA256(rot.WebhookSecret, body, "sha256=deadbeef") {
		t.Fatalf("expected invalid HMAC signature to fail")
	}
}

func TestSafeImportSkipsSecretsAndPausesSchedules(t *testing.T) {
	svc, schedules := newTestBotsService(t)
	src := t.TempDir()
	_ = os.WriteFile(filepath.Join(src, "SOUL.md"), []byte("# Legacy Helper\nAPI_KEY=sk-1234567890abcdef123456\nHelps triage Telegram messages."), 0o600)
	_ = os.WriteFile(filepath.Join(src, "MEMORY.md"), []byte("Owner prefers Go.\nSLACK_TOKEN=xoxb-123456789012-abcdef"), 0o600)
	_ = os.WriteFile(filepath.Join(src, ".env"), []byte("OPENAI_API_KEY=sk-secret"), 0o600)
	_ = os.WriteFile(filepath.Join(src, "auth.json"), []byte(`{"token":"secret"}`), 0o600)
	_ = os.WriteFile(filepath.Join(src, "schedules.txt"), []byte("0 9 * * 1-5 Check open PRs\n"), 0o600)
	_ = os.WriteFile(filepath.Join(src, "schedules.json"), []byte(`[{"name":"nightly","cron":"0 2 * * *","prompt":"audit health"}]`), 0o600)

	plan, err := svc.ScanImport(protocol.BotImportScanRequest{SourceDir: src})
	if err != nil {
		t.Fatalf("ScanImport: %v", err)
	}
	if plan.SkippedSecrets < 2 {
		t.Fatalf("expected at least 2 skipped secret files (.env, auth.json), got %d", plan.SkippedSecrets)
	}
	if plan.RedactedLines < 2 {
		t.Fatalf("expected at least 2 redacted secret lines, got %d", plan.RedactedLines)
	}

	res, err := svc.ApplyImport(protocol.BotImportApplyRequest{
		SourceDir: src,
		Name:      "Migrated",
	})
	if err != nil {
		t.Fatalf("ApplyImport: %v", err)
	}
	if strings.Contains(res.Memory.Soul, "sk-123456") || strings.Contains(res.Memory.Memory, "xoxb-") {
		t.Fatalf("secret leaked into imported bot files: %+v", res.Memory)
	}
	if res.PausedSchedules != 2 || len(*schedules) != 2 || !(*schedules)[0].Paused || !(*schedules)[1].Paused {
		t.Fatalf("expected 2 paused imported schedules, got pausedSchedules=%d schedules=%+v", res.PausedSchedules, *schedules)
	}
	for _, sc := range *schedules {
		if sc.BotID != res.Bot.ID {
			t.Fatalf("expected imported schedule BotID=%s, got %+v", res.Bot.ID, sc)
		}
	}
	if got := mapBotPermToSessionMode(protocol.BotPermFull); got != "full-access" {
		t.Fatalf("expected BotPermFull -> full-access, got %q", got)
	}
	if got := mapBotPermToSessionMode(protocol.BotPermAsk); got != "default" {
		t.Fatalf("expected BotPermAsk -> default, got %q", got)
	}
}

func TestCreateBotCJKAndDuplicateTemplateHandles(t *testing.T) {
	svc, _ := newTestBotsService(t)

	// Pure CJK name with blank handle must auto-generate a valid fallback handle.
	cjkBot, err := svc.CreateBot(protocol.BotCreateRequest{
		Name:    "发布助手",
		Purpose: "跟踪发版流程",
	})
	if err != nil {
		t.Fatalf("CreateBot CJK: %v", err)
	}
	if !strings.HasPrefix(cjkBot.Handle, "bot-") {
		t.Fatalf("expected fallback bot- handle for CJK name, got %q", cjkBot.Handle)
	}

	// Creating two bots from the same template with localized names must derive pr-review and pr-review-2.
	first, err := svc.CreateBot(protocol.BotCreateRequest{
		TemplateID: "pr-review",
		Name:       "PR 代码审查",
		Purpose:    "自动审查待你审阅的 PR",
	})
	if err != nil {
		t.Fatalf("CreateBot first template: %v", err)
	}
	if first.Handle != "pr-review" {
		t.Fatalf("expected handle pr-review, got %q", first.Handle)
	}

	second, err := svc.CreateBot(protocol.BotCreateRequest{
		TemplateID: "pr-review",
		Name:       "PR 代码审查",
	})
	if err != nil {
		t.Fatalf("CreateBot second template: %v", err)
	}
	if second.Handle != "pr-review-2" {
		t.Fatalf("expected handle pr-review-2, got %q", second.Handle)
	}

	// Explicit duplicate handle must still fail.
	if _, err := svc.CreateBot(protocol.BotCreateRequest{
		Name:   "Duplicate",
		Handle: "pr-review",
	}); err == nil {
		t.Fatal("expected explicit duplicate handle to fail")
	}
}

func TestBotGroupRoutingModesReplyAndHopLimit(t *testing.T) {
	svc, _ := newTestBotsService(t)
	lead, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Scout", Purpose: "Lead planner and coordinator"})
	if err != nil {
		t.Fatal(err)
	}
	sec, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Security", Purpose: "Audit SQL injection and auth"})
	if err != nil {
		t.Fatal(err)
	}
	pausedBot, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Docs", Purpose: "Documentation upkeep"})
	if err != nil {
		t.Fatal(err)
	}
	pTrue := true
	if _, err := svc.UpdateBot(protocol.BotUpdateRequest{BotID: pausedBot.ID, Paused: &pTrue}); err != nil {
		t.Fatal(err)
	}

	// 1. Lead mode: plain message wakes LeadBotID; @all wakes all active (skipping paused); @name wakes specific bot.
	grp, err := svc.UpsertGroup(protocol.BotGroup{
		Name:         "War Room",
		Description:  "Coordinate release checks",
		MemberBotIDs: []string{lead.ID, sec.ID, pausedBot.ID},
		RoutingMode:  protocol.BotGroupRoutingLead,
		LeadBotID:    lead.ID,
		MaxAutoHops:  2,
	})
	if err != nil {
		t.Fatalf("UpsertGroup: %v", err)
	}
	if grp.Dir == "" {
		t.Fatal("expected shared group Dir to be created")
	}
	if _, err := os.Stat(filepath.Join(grp.Dir, "GROUP.md")); err != nil {
		t.Fatalf("expected GROUP.md in shared dir: %v", err)
	}

	plainRes, err := svc.SendGroupMessage(context.Background(), protocol.BotGroupSendRequest{
		GroupID: grp.ID,
		Content: "Let's plan today's release",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plainRes.WokenBots) != 1 || plainRes.WokenBots[0] != lead.Handle {
		t.Fatalf("lead mode plain msg woke %v, want [%s]", plainRes.WokenBots, lead.Handle)
	}

	allRes, err := svc.SendGroupMessage(context.Background(), protocol.BotGroupSendRequest{
		GroupID: grp.ID,
		Content: "@all report status",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(allRes.WokenBots) != 2 || allRes.WokenBots[0] != lead.Handle || allRes.WokenBots[1] != sec.Handle {
		t.Fatalf("@all woke %v, want [%s %s] (skipping paused)", allRes.WokenBots, lead.Handle, sec.Handle)
	}

	// 2. ReplyToID targeting a bot message wakes that bot directly even without @mention.
	botMsgRes, err := svc.SendGroupMessage(context.Background(), protocol.BotGroupSendRequest{
		GroupID:    grp.ID,
		SenderType: "bot",
		SenderID:   sec.ID,
		Content:    "Found 1 open auth check; @scout please verify",
		Hop:        1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(botMsgRes.WokenBots) != 1 || botMsgRes.WokenBots[0] != lead.Handle {
		t.Fatalf("bot handoff hop=1 woke %v, want [%s]", botMsgRes.WokenBots, lead.Handle)
	}
	// Exceeding MaxAutoHops (2) must stop autonomous bot-to-bot handoffs.
	hopCapRes, err := svc.SendGroupMessage(context.Background(), protocol.BotGroupSendRequest{
		GroupID:    grp.ID,
		SenderType: "bot",
		SenderID:   lead.ID,
		Content:    "@security please double-check again",
		Hop:        2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hopCapRes.WokenBots) != 0 {
		t.Fatalf("expected hop=2 >= MaxAutoHops(2) to wake 0 bots, got %v", hopCapRes.WokenBots)
	}

	replyRes, err := svc.SendGroupMessage(context.Background(), protocol.BotGroupSendRequest{
		GroupID:   grp.ID,
		Content:   "Tell me more about that finding",
		ReplyToID: botMsgRes.Message.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(replyRes.WokenBots) != 1 || replyRes.WokenBots[0] != sec.Handle {
		t.Fatalf("ReplyToID woke %v, want [%s]", replyRes.WokenBots, sec.Handle)
	}
	if replyRes.Message.ReplyToSender != sec.Name || replyRes.Message.ReplyToSnippet == "" {
		t.Fatalf("expected ReplyTo metadata populated, got %+v", replyRes.Message)
	}

	// 3. All mode wakes all active members on plain message; mention_only wakes 0 on plain message.
	grp.RoutingMode = protocol.BotGroupRoutingAll
	if _, err := svc.UpsertGroup(grp); err != nil {
		t.Fatal(err)
	}
	allModeRes, err := svc.SendGroupMessage(context.Background(), protocol.BotGroupSendRequest{
		GroupID: grp.ID,
		Content: "Everyone chime in",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(allModeRes.WokenBots) != 2 {
		t.Fatalf("all mode plain msg woke %v, want 2 active bots", allModeRes.WokenBots)
	}

	grp.RoutingMode = protocol.BotGroupRoutingMentionOnly
	if _, err := svc.UpsertGroup(grp); err != nil {
		t.Fatal(err)
	}
	silentRes, err := svc.SendGroupMessage(context.Background(), protocol.BotGroupSendRequest{
		GroupID: grp.ID,
		Content: "Just a note for the log",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(silentRes.WokenBots) != 0 {
		t.Fatalf("mention_only plain msg woke %v, want 0", silentRes.WokenBots)
	}

	// 4. Auto mode wakes all active members with allowPass enabled when >1 active bot.
	grp.RoutingMode = protocol.BotGroupRoutingAuto
	grp, err = svc.UpsertGroup(grp)
	if err != nil {
		t.Fatal(err)
	}
	autoTargets, allowPass := resolveGroupTargets(grp, svc.loadGroupMembers(grp), "How should we index the table?", nil, "owner", "", 0, false)
	if len(autoTargets) != 2 || !allowPass {
		t.Fatalf("auto mode targets=%d allowPass=%v, want 2, true", len(autoTargets), allowPass)
	}

	// 5. Shared Group Memory & Files + secret redaction + path traversal guard.
	memSnap, err := svc.SetGroupMemory(protocol.BotGroupMemoryUpdateRequest{
		GroupID: grp.ID,
		Content: "Always ship on Tuesdays 10:00 JST.",
		Mode:    "append",
	})
	if err != nil || !strings.Contains(memSnap.SharedMemory, "Tuesdays") {
		t.Fatalf("SetGroupMemory: %+v err=%v", memSnap, err)
	}
	if _, err := svc.SetGroupMemory(protocol.BotGroupMemoryUpdateRequest{
		GroupID: grp.ID,
		Content: "OPENAI_API_KEY=sk-proj-1234567890abcdef1234567890abcdef",
		Mode:    "append",
	}); err == nil {
		t.Fatal("expected SetGroupMemory to refuse credentials")
	}
	fileSnap, err := svc.WriteGroupFile(protocol.BotGroupFileWriteRequest{
		GroupID: grp.ID,
		Name:    "release-plan",
		Content: "# Release Plan\n- Verify migrations\n",
	})
	if err != nil || len(fileSnap.Files) != 1 || fileSnap.Files[0].Name != "release-plan.md" {
		t.Fatalf("WriteGroupFile: %+v err=%v", fileSnap.Files, err)
	}
	if _, err := svc.WriteGroupFile(protocol.BotGroupFileWriteRequest{
		GroupID: grp.ID,
		Name:    "../escape.md",
		Content: "nope",
	}); err == nil {
		t.Fatal("expected WriteGroupFile to block path traversal")
	}
	delSnap, err := svc.DeleteGroupFile(protocol.BotGroupFileDeleteRequest{
		GroupID: grp.ID,
		Name:    "release-plan.md",
	})
	if err != nil || len(delSnap.Files) != 0 {
		t.Fatalf("DeleteGroupFile: %+v err=%v", delSnap.Files, err)
	}

	// 6. Read-only archive rejects new group messages while preserving transcript.
	grp.ReadOnly = true
	if _, err := svc.UpsertGroup(grp); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendGroupMessage(context.Background(), protocol.BotGroupSendRequest{
		GroupID: grp.ID,
		Content: "Should be rejected when archived",
	}); err == nil {
		t.Fatal("expected SendGroupMessage to fail on read-only archived group")
	}
}
func TestTruncateExcerptUTF8(t *testing.T) {
	input := strings.Repeat("中文测试", 10) // 40 runes, 120 bytes
	got := truncateExcerpt(input, 5)
	if !utf8.ValidString(got) {
		t.Fatalf("truncateExcerpt produced invalid UTF-8: %q", got)
	}
	if want := "中文测试中…"; got != want {
		t.Fatalf("truncateExcerpt = %q, want %q", got, want)
	}
	if got := truncateExcerpt("hello", 0); got != "" {
		t.Fatalf("truncateExcerpt(_, 0) = %q, want empty", got)
	}
}

func TestPrimaryBotSetClearDeleteAndKickoffRouting(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var primaryID string
	svc := NewService(Deps{
		HomeDir: home,
		Store:   st,
		Config: func() protocol.DaemonConfig {
			return protocol.DaemonConfig{
				Bots: protocol.BotsConfig{PrimaryBotID: primaryID},
			}
		},
		SetPrimaryBotID: func(botID string) error {
			primaryID = botID
			return nil
		},
	})

	chief, err := svc.CreateBot(protocol.BotCreateRequest{
		Name:      "Chief",
		Handle:    "chief",
		Purpose:   "Global chief of staff",
		IsPrimary: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !chief.IsPrimary || primaryID != chief.ID {
		t.Fatalf("expected chief to be primary, got bot=%+v primaryID=%q", chief, primaryID)
	}

	rev, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Reviewer", Handle: "reviewer"})
	if err != nil {
		t.Fatal(err)
	}
	sec, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Security", Handle: "security"})
	if err != nil {
		t.Fatal(err)
	}

	// Switch primary by @handle and verify old primary is demoted.
	promoted, err := svc.SetPrimaryBot("@reviewer")
	if err != nil || promoted == nil || promoted.ID != rev.ID || !promoted.IsPrimary {
		t.Fatalf("SetPrimaryBot(@reviewer): bot=%+v err=%v", promoted, err)
	}
	chiefAfter, err := svc.GetBot(chief.ID)
	if err != nil || chiefAfter.IsPrimary {
		t.Fatalf("expected chief demoted after switch, got %+v err=%v", chiefAfter, err)
	}

	// Deleting the current primary bot automatically clears PrimaryBotID.
	if err := svc.DeleteBot(rev.ID, false); err != nil {
		t.Fatal(err)
	}
	if primaryID != "" {
		t.Fatalf("expected primaryID cleared after deleting primary bot, got %q", primaryID)
	}

	// Re-promote chief and verify prompt + live roster + kickoff routing.
	if _, err := svc.SetPrimaryBot(chief.ID); err != nil {
		t.Fatal(err)
	}
	chiefRefreshed, err := svc.GetBot(chief.ID)
	if err != nil {
		t.Fatal(err)
	}
	sysPrompt := BuildBotSystemPrompt(chiefRefreshed, protocol.BotMemorySnapshot{})
	if !strings.Contains(sysPrompt, "Primary Bot (Chief-of-Staff)") || !strings.Contains(sysPrompt, "bot_group_create") {
		t.Fatalf("expected primary bot orchestration instructions in system prompt, got:\n%s", sysPrompt)
	}

	grp, err := svc.UpsertGroup(protocol.BotGroup{
		Name:         "Audit Squad",
		MemberBotIDs: []string{chief.ID, sec.ID},
		RoutingMode:  protocol.BotGroupRoutingAll,
	})
	if err != nil {
		t.Fatal(err)
	}
	botsList, _ := svc.ListBots()
	groupsList, _ := svc.ListGroups()
	roster := BuildPrimaryBotLiveRoster(chiefRefreshed, botsList, groupsList)
	if !strings.Contains(roster, "@security") || !strings.Contains(roster, "Audit Squad") {
		t.Fatalf("expected live roster to include @security and Audit Squad, got:\n%s", roster)
	}

	// Kickoff message sent by chief wakes non-sender active members without waking chief itself.
	targets, allowPass := resolveGroupTargets(grp, svc.loadGroupMembers(grp), "Start security review now", nil, "bot", chief.ID, 0, true)
	if len(targets) != 1 || targets[0].ID != sec.ID || allowPass {
		t.Fatalf("expected kickoff routing to wake only @security, got targets=%+v allowPass=%v", targets, allowPass)
	}

	// Clearing primary bot leaves none selected.
	cleared, err := svc.SetPrimaryBot("")
	if err != nil || cleared != nil || primaryID != "" {
		t.Fatalf("SetPrimaryBot(clear): bot=%+v primaryID=%q err=%v", cleared, primaryID, err)
	}
}

func TestStudioChargeCountsOnlySettledIncrement(t *testing.T) {
	first := protocol.SessionSnapshot{ID: "lead", Limits: &protocol.SessionLimits{CostUsedUSD: 1.25}}
	next := protocol.SessionSnapshot{ID: "lead", Limits: &protocol.SessionLimits{CostUsedUSD: 2.75}}
	if got := studioCharge(first, next); got != 1.5 {
		t.Fatalf("charged %v instead of the settled delta", got)
	}
	if studioCharge(next, first) != 0 || studioCharge(first, protocol.SessionSnapshot{ID: "lead"}) != 0 || studioCharge(protocol.SessionSnapshot{ID: "worker"}, next) != 0 {
		t.Fatal("counted missing, stale or unrelated usage")
	}
	if got := studioCharge(protocol.SessionSnapshot{ID: "lead"}, first); got != 1.25 {
		t.Fatalf("first charged turn = %v", got)
	}
}

func TestStudioStaffSurvivesRestart(t *testing.T) {
	home := t.TempDir()
	open := func() (*Service, *store.Store) {
		db, err := store.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		service := NewService(Deps{HomeDir: home, Store: db, Config: func() protocol.DaemonConfig { return protocol.DaemonConfig{DefaultProvider: "demo"} }})
		service.Start()
		return service, db
	}
	s, db := open()
	hire := protocol.StudioEmployee{Room: "design", Name: "Ari", Skill: "Interaction design", Look: 19}
	original, err := s.Employ(hire)
	if err != nil || original.ID == "" || original.Seat != 1 {
		t.Fatal(original, err)
	}
	hire.Seat = 1
	if _, err = s.Employ(hire); err == nil {
		t.Fatal("duplicate seat")
	}
	s.Close()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, db = open()
	defer db.Close()
	defer s.Close()
	staff, err := s.StudioStaff()
	if err != nil || len(staff) != 1 || staff[0] != original {
		t.Fatal(staff, err)
	}
	duplicate := original
	duplicate.ID = "other"
	extra := protocol.StudioEmployee{ID: "first", Room: "design", Seat: 2}
	if err := db.SaveStudioEmployees([]protocol.StudioEmployee{extra, duplicate}); err == nil {
		t.Fatal("overbooked hiring round")
	}
	if after, err := s.StudioStaff(); err != nil || len(after) != 1 || after[0] != original {
		t.Fatal("partial hire persisted", after, err)
	}
	manager := protocol.StudioEmployee{ID: "lead", Room: "design", Name: "Manager"}
	if err := db.SaveStudioEmployee(manager); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteBot(manager.ID); err != nil {
		t.Fatal(err)
	}
	if after, err := s.StudioStaff(); err != nil || len(after) != 1 || after[0] != original {
		t.Fatal("manager seat not released", after, err)
	}
	moved := original
	moved.Room = "engineering"
	moved.OffDuty = true
	updated, err := s.Employ(moved)
	if err != nil || updated.ID != original.ID || !updated.OffDuty {
		t.Fatal(updated, err)
	}
	hire.Room = "design"
	if _, err = s.Employ(hire); err != nil {
		t.Fatalf("vacated seat still occupied: %v", err)
	}
}

func TestStudioSeatsByStorey(t *testing.T) {
	home := t.TempDir()
	db, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := NewService(Deps{HomeDir: home, Store: db, Config: func() protocol.DaemonConfig { return protocol.DaemonConfig{DefaultProvider: "demo"} }})
	svc.Start()
	defer svc.Close()
	for _, upper := range []bool{false, true} {
		hire := protocol.StudioEmployee{Upper: upper, Room: "design", Name: "Ari", Skill: "Concept art", Seat: 1}
		if _, err := svc.Employ(hire); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Employ(hire); err == nil {
			t.Fatal("duplicate seat on same floor")
		}
	}
	staff, err := svc.StudioStaff()
	if err != nil || len(staff) != 2 || staff[0].Upper == staff[1].Upper || staff[0].Room != staff[1].Room {
		t.Fatal(staff, err)
	}
	for room := range studios {
		if room != "ops" && stationBrief(&protocol.StudioMission{Room: room, Upper: true}) == stationBrief(&protocol.StudioMission{Room: room}) {
			t.Fatal(room)
		}
	}
}

func TestStudioLeadInitialLook(t *testing.T) {
	home := t.TempDir()
	db, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewService(Deps{HomeDir: home, Store: db, Config: func() protocol.DaemonConfig { return protocol.DaemonConfig{DefaultProvider: "demo"} }})
	s.Start()
	defer s.Close()
	b := protocol.Bot{ID: "first-lead", Name: "Ken"}
	if err := s.registerLead(b, "engineering", 0, nil); err != nil {
		t.Fatal(err)
	}
	roster, err := s.StudioStaff()
	if err != nil || len(roster) != 1 || roster[0].Look != 7 {
		t.Fatalf("Ken preview changed on first assignment: %+v %v", roster, err)
	}
	roster[0].Look = 21
	if err := db.SaveStudioEmployee(roster[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.registerLead(b, "design", 0, roster); err != nil {
		t.Fatal(err)
	}
	if staff, err := s.StudioStaff(); err != nil || len(staff) != 1 || staff[0].Look != 21 || staff[0].Room != "engineering" {
		t.Fatal(staff, err)
	}
}

// A worker's session may compact itself after the reply, and the end of the work is reported only then.
func TestWorkerReplyBeforeACompactionIsDelivered(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status protocol.SessionStatus
		turnID string
	}{
		{"compacted", protocol.SessionStatusIdle, "count"},
		{"compaction failed", protocol.SessionStatusError, "count"},
		{"recovered", protocol.SessionStatusIdle, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newTestBotsService(t)
			bot, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Stock"})
			if err != nil {
				t.Fatal(err)
			}
			item, err := svc.linkWorker(bot, protocol.BotWorkerSpawnRequest{Prompt: "Count stock"}, "Worker", "ws", "se-stock")
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range []protocol.TimelineItem{
				{ID: "reply", TurnID: "count", Type: protocol.TimelineAssistantMessage, Text: "47 + 23 = 70"},
				{ID: "compaction", TurnID: "compact-1", Type: protocol.TimelineCompaction, Compaction: &protocol.CompactionDetail{Trigger: protocol.CompactionAuto}},
			} {
				if _, err := svc.deps.Store.AppendTimelineRow("se-stock", 1, row); err != nil {
					t.Fatal(err)
				}
			}
			svc.handleWorkerTurnSettled(session.TurnSettled{TurnID: tc.turnID, Session: protocol.SessionSnapshot{
				ID: "se-stock", WorkspaceID: "ws", Status: tc.status, LastError: "compacting failed",
				Labels: map[string]string{"kaji.bot_role": "worker", "kaji.bot_id": bot.ID, "kaji.bot_item_id": item.ID},
			}})
			got, err := svc.GetItem(bot.ID, item.ID)
			if err != nil || got.WaitReason != "Review the worker result" || !strings.Contains(got.Comments[len(got.Comments)-1].Body, "47 + 23 = 70") {
				t.Fatalf("delivery: %+v, err=%v", got, err)
			}
		})
	}
}
