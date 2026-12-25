//go:build !js

package store

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass3ScheduleCacheAndPointLookup(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC()
	sc := protocol.Schedule{
		ID:       "sched-1",
		Name:     "Hourly check",
		Cron:     "0 * * * *",
		Prompt:   "Check status",
		Provider: "claude",
		Webhook: &protocol.ScheduleWebhookTrigger{
			EndpointID: "ep-1",
			Preset:     protocol.WebhookPresetGitHub,
			Events:     []string{"push"},
		},
		Deferred: &protocol.ScheduleDeferral{
			Count:      1,
			LastReason: protocol.ScheduleDeferSessionRunning,
			Since:      now,
			RetryAt:    now.Add(time.Minute),
		},
	}
	if _, err := st.SaveSchedule(sc); err != nil {
		t.Fatal(err)
	}

	got, ok, err := st.GetSchedule("sched-1")
	if err != nil || !ok || got.Name != "Hourly check" {
		t.Fatalf("GetSchedule: got=%+v ok=%v err=%v", got, ok, err)
	}
	// Mutating returned schedule must not corrupt cached copy.
	got.Webhook.Events[0] = "mutated"
	got.Deferred.Count = 99
	got2, ok, err := st.GetSchedule("sched-1")
	if err != nil || !ok || got2.Webhook.Events[0] != "push" || got2.Deferred.Count != 1 {
		t.Fatalf("schedule cache corrupted by caller mutation: %+v", got2)
	}

	// Cold SQLite PK lookup path after clearing cache.
	st.cache.clearAll()
	got3, ok, err := st.GetSchedule("sched-1")
	if err != nil || !ok || got3.ID != "sched-1" {
		t.Fatalf("cold GetSchedule: got=%+v ok=%v err=%v", got3, ok, err)
	}
	if _, ok, err := st.GetSchedule("missing"); err != nil || ok {
		t.Fatalf("missing schedule: ok=%v err=%v", ok, err)
	}

	// ListSchedules caching, isolation, update invalidation, and delete invalidation.
	list1, err := st.ListSchedules()
	if err != nil || len(list1) != 1 {
		t.Fatalf("ListSchedules: len=%d err=%v", len(list1), err)
	}
	list1[0].Webhook.Events[0] = "mutated-list"
	list2, err := st.ListSchedules()
	if err != nil || len(list2) != 1 || list2[0].Webhook.Events[0] != "push" {
		t.Fatalf("schedule list cache corrupted: %+v", list2)
	}

	sc.Name = "Renamed check"
	if _, err := st.SaveSchedule(sc); err != nil {
		t.Fatal(err)
	}
	list3, err := st.ListSchedules()
	if err != nil || len(list3) != 1 || list3[0].Name != "Renamed check" {
		t.Fatalf("ListSchedules after SaveSchedule: %+v err=%v", list3, err)
	}

	if err := st.DeleteSchedule("sched-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetSchedule("sched-1"); err != nil || ok {
		t.Fatalf("deleted schedule still cached: ok=%v err=%v", ok, err)
	}
	if list4, err := st.ListSchedules(); err != nil || len(list4) != 0 {
		t.Fatalf("deleted schedule still in list: len=%d err=%v", len(list4), err)
	}
}

func TestPass3WorkflowCacheInvalidation(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	wf := protocol.WorkflowSpec{
		ID:        "wf-1",
		Name:      "Deploy",
		Variables: map[string]string{"env": "staging"},
		Steps:     []protocol.WorkflowStep{{ID: "s1", Kind: "shell", Command: "echo hi"}},
	}
	if _, err := st.SaveWorkflow(wf); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.GetWorkflow("wf-1")
	if err != nil || !ok || got.Variables["env"] != "staging" {
		t.Fatalf("GetWorkflow: got=%+v ok=%v err=%v", got, ok, err)
	}
	got.Variables["env"] = "mutated"
	got2, ok, err := st.GetWorkflow("wf-1")
	if err != nil || !ok || got2.Variables["env"] != "staging" {
		t.Fatalf("workflow cache corrupted: %+v", got2)
	}

	list1, err := st.ListWorkflows()
	if err != nil || len(list1) != 1 {
		t.Fatalf("ListWorkflows: len=%d err=%v", len(list1), err)
	}
	wf.Name = "Deploy Prod"
	if _, err := st.SaveWorkflow(wf); err != nil {
		t.Fatal(err)
	}
	list2, err := st.ListWorkflows()
	if err != nil || len(list2) != 1 || list2[0].Name != "Deploy Prod" {
		t.Fatalf("ListWorkflows after update: %+v err=%v", list2, err)
	}

	// Verify state-machine workflow fallback path (raw JSON) also isolates caller mutations.
	sm := protocol.WorkflowSpec{
		ID:      "wf-sm",
		Name:    "State Machine",
		Initial: "start",
		States: map[string]protocol.WorkflowStep{
			"start": {ID: "start", Kind: "shell", Command: "echo ok", Env: map[string]string{"K": "v1"}},
		},
	}
	if _, err := st.SaveWorkflow(sm); err != nil {
		t.Fatal(err)
	}
	gotSM, ok, err := st.GetWorkflow("wf-sm")
	if err != nil || !ok || gotSM.States["start"].Env["K"] != "v1" {
		t.Fatalf("GetWorkflow(wf-sm): %+v ok=%v err=%v", gotSM, ok, err)
	}
	gotSM.States["start"].Env["K"] = "mutated"
	gotSM2, _, _ := st.GetWorkflow("wf-sm")
	if gotSM2.States["start"].Env["K"] != "v1" {
		t.Fatalf("state-machine workflow cache corrupted: %+v", gotSM2)
	}
	if listSM, err := st.ListWorkflows(); err != nil || len(listSM) != 2 {
		t.Fatalf("ListWorkflows with state machine: len=%d err=%v", len(listSM), err)
	}

	if err := st.DeleteWorkflow("wf-1"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteWorkflow("wf-sm"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetWorkflow("wf-1"); err != nil || ok {
		t.Fatalf("deleted workflow still cached: ok=%v err=%v", ok, err)
	}
	if list3, err := st.ListWorkflows(); err != nil || len(list3) != 0 {
		t.Fatalf("deleted workflow still in list: len=%d err=%v", len(list3), err)
	}
}

func TestPass3BoardAndCardCacheInvalidation(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.SaveBoard(protocol.Board{ID: "b1", ProjectID: "p1", Name: "Board 1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveBoard(protocol.Board{ID: "b2", ProjectID: "p2", Name: "Board 2"}); err != nil {
		t.Fatal(err)
	}
	if list, err := st.ListBoards("p1"); err != nil || len(list) != 1 || list[0].ID != "b1" {
		t.Fatalf("ListBoards(p1): %+v err=%v", list, err)
	}
	if list, err := st.ListBoards(""); err != nil || len(list) != 2 {
		t.Fatalf("ListBoards(\"\"): len=%d err=%v", len(list), err)
	}

	started := time.Now().UTC()
	card := protocol.BoardCard{
		ID:          "c1",
		BoardID:     "b1",
		SessionID:   "se-1",
		Title:       "Fix bug",
		Status:      protocol.BoardInProgress,
		Attachments: []protocol.SessionAttachment{{Type: "file", Name: "a.go"}},
		StartedAt:   &started,
	}
	if _, err := st.SaveBoardCard(card); err != nil {
		t.Fatal(err)
	}
	gotCard, ok, err := st.GetBoardCard("c1")
	if err != nil || !ok || gotCard.Attachments[0].Name != "a.go" {
		t.Fatalf("GetBoardCard: %+v ok=%v err=%v", gotCard, ok, err)
	}
	gotCard.Attachments[0].Name = "mutated.go"
	gotCard2, _, _ := st.GetBoardCard("c1")
	if gotCard2.Attachments[0].Name != "a.go" {
		t.Fatalf("board card cache corrupted: %+v", gotCard2)
	}
	if cards, err := st.ListBoardCards("b1"); err != nil || len(cards) != 1 {
		t.Fatalf("ListBoardCards: len=%d err=%v", len(cards), err)
	}
	if cards, err := st.BoardCardsForSession("se-1"); err != nil || len(cards) != 1 {
		t.Fatalf("BoardCardsForSession(se-1): len=%d err=%v", len(cards), err)
	}

	// Reassign card to se-2 and verify se-1 cache is invalidated.
	card.SessionID = "se-2"
	if _, err := st.SaveBoardCard(card); err != nil {
		t.Fatal(err)
	}
	if cards, err := st.BoardCardsForSession("se-1"); err != nil || len(cards) != 0 {
		t.Fatalf("stale BoardCardsForSession(se-1): %+v err=%v", cards, err)
	}
	if cards, err := st.BoardCardsForSession("se-2"); err != nil || len(cards) != 1 {
		t.Fatalf("BoardCardsForSession(se-2): %+v err=%v", cards, err)
	}

	// DeleteBoard cascades to board_cards.
	if err := st.DeleteBoard("b1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetBoard("b1"); err != nil || ok {
		t.Fatalf("deleted board still cached: ok=%v err=%v", ok, err)
	}
	if _, ok, err := st.GetBoardCard("c1"); err != nil || ok {
		t.Fatalf("cascaded card still cached: ok=%v err=%v", ok, err)
	}
	if cards, err := st.ListBoardCards("b1"); err != nil || len(cards) != 0 {
		t.Fatalf("cascaded cards still listed: len=%d err=%v", len(cards), err)
	}
	if cards, err := st.BoardCardsForSession("se-2"); err != nil || len(cards) != 0 {
		t.Fatalf("cascaded cards still listed for session: len=%d err=%v", len(cards), err)
	}
}

func TestPass3BotCachesAndCountsInvalidation(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	bot, err := st.SaveBot(protocol.Bot{ID: "bot-1", Handle: "scout", Name: "Scout", Provider: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	// Warm GetBot by handle and ListBots.
	got, ok, err := st.GetBot("@scout")
	if err != nil || !ok || got.ID != "bot-1" || got.OpenItemsCount != 0 || got.OpenSuggestions != 0 {
		t.Fatalf("GetBot(@scout): %+v ok=%v err=%v", got, ok, err)
	}
	if list, err := st.ListBots(); err != nil || len(list) != 1 || list[0].OpenItemsCount != 0 {
		t.Fatalf("ListBots initial: %+v err=%v", list, err)
	}

	// Add items (both flat and Studio) and a suggestion; counts and lists must refresh immediately.
	if _, err := st.SaveBotItem(protocol.BotItem{
		ID:               "it-1",
		BotID:            bot.ID,
		Title:            "Check PR",
		Status:           protocol.BotItemNeedsYou,
		SuggestedReplies: []string{"Approve"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveBotItem(protocol.BotItem{
		ID:     "it-studio",
		BotID:  bot.ID,
		Title:  "Studio mission",
		Status: protocol.BotItemInProgress,
		Studio: &protocol.StudioMission{Room: "engineering", Phase: "working", Resources: []string{"doc.md"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveBotSuggestion(protocol.BotSuggestion{
		ID:     "sug-1",
		BotID:  bot.ID,
		Title:  "Investigate flaky test",
		Status: protocol.BotSuggestionOpen,
	}); err != nil {
		t.Fatal(err)
	}

	got, ok, err = st.GetBot("bot-1")
	if err != nil || !ok || got.NeedsYouCount != 1 || got.OpenItemsCount != 2 || got.OpenSuggestions != 1 {
		t.Fatalf("GetBot counts after inserts: %+v ok=%v err=%v", got, ok, err)
	}
	listBots, err := st.ListBots()
	if err != nil || len(listBots) != 1 || listBots[0].NeedsYouCount != 1 || listBots[0].OpenItemsCount != 2 || listBots[0].OpenSuggestions != 1 {
		t.Fatalf("ListBots counts after inserts: %+v err=%v", listBots, err)
	}

	// Verify ListBotItems mutation isolation for both flat and studio items.
	items, err := st.ListBotItems(protocol.BotItemListRequest{BotID: bot.ID})
	if err != nil || len(items) != 2 {
		t.Fatalf("ListBotItems: len=%d err=%v", len(items), err)
	}
	for i := range items {
		if items[i].ID == "it-1" {
			items[i].SuggestedReplies[0] = "Mutated"
		}
		if items[i].ID == "it-studio" {
			items[i].Studio.Resources[0] = "mutated.md"
		}
	}
	items2, err := st.ListBotItems(protocol.BotItemListRequest{BotID: bot.ID})
	if err != nil || len(items2) != 2 {
		t.Fatalf("ListBotItems second read: len=%d err=%v", len(items2), err)
	}
	for _, it := range items2 {
		if it.ID == "it-1" && it.SuggestedReplies[0] != "Approve" {
			t.Fatalf("flat bot item cache corrupted: %+v", it)
		}
		if it.ID == "it-studio" && it.Studio.Resources[0] != "doc.md" {
			t.Fatalf("studio bot item cache corrupted: %+v", it.Studio)
		}
	}

	// Rename handle via UpdateBot and verify old handle no longer resolves.
	updated, ok, err := st.UpdateBot(bot.ID, func(b *protocol.Bot) { b.Handle = "watcher" })
	if err != nil || !ok || updated.Handle != "watcher" || updated.OpenItemsCount != 2 {
		t.Fatalf("UpdateBot: %+v ok=%v err=%v", updated, ok, err)
	}
	if _, ok, err := st.GetBot("scout"); err != nil || ok {
		t.Fatalf("old handle still resolved: ok=%v err=%v", ok, err)
	}
	if gotNew, ok, err := st.GetBot("watcher"); err != nil || !ok || gotNew.ID != bot.ID {
		t.Fatalf("new handle did not resolve: %+v ok=%v err=%v", gotNew, ok, err)
	}

	// Close item via UpdateBotItem and verify counts drop.
	if _, ok, err := st.UpdateBotItem("it-1", func(it *protocol.BotItem) bool {
		it.Status = protocol.BotItemClosed
		return true
	}); err != nil || !ok {
		t.Fatalf("UpdateBotItem: ok=%v err=%v", ok, err)
	}
	got, _, _ = st.GetBot(bot.ID)
	if got.NeedsYouCount != 0 || got.OpenItemsCount != 1 {
		t.Fatalf("counts not refreshed after closing item: %+v", got)
	}

	// DeleteBot clears bots, items, suggestions caches.
	if err := st.DeleteBot(bot.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetBot(bot.ID); err != nil || ok {
		t.Fatalf("deleted bot still cached: ok=%v err=%v", ok, err)
	}
	if items, err := st.ListBotItems(protocol.BotItemListRequest{BotID: bot.ID, IncludeClosed: true}); err != nil || len(items) != 0 {
		t.Fatalf("deleted bot items still cached: len=%d err=%v", len(items), err)
	}
	if sugs, err := st.ListBotSuggestions(bot.ID, true); err != nil || len(sugs) != 0 {
		t.Fatalf("deleted bot suggestions still cached: len=%d err=%v", len(sugs), err)
	}
}

func TestPass3PluginCacheAndPointLookup(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	p := protocol.PluginManifest{ID: "plug-1", Name: "Lint", Version: "1.0.0", Enabled: true, Hooks: map[string]string{"pre": "pre.sh"}}
	if err := st.SavePlugin(p); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.GetPlugin("plug-1")
	if err != nil || !ok || got.Hooks["pre"] != "pre.sh" {
		t.Fatalf("GetPlugin: %+v ok=%v err=%v", got, ok, err)
	}
	got.Hooks["pre"] = "mutated"
	got2, _, _ := st.GetPlugin("plug-1")
	if got2.Hooks["pre"] != "pre.sh" {
		t.Fatalf("plugin cache corrupted: %+v", got2)
	}
	if list, err := st.ListPlugins(); err != nil || len(list) != 1 {
		t.Fatalf("ListPlugins: len=%d err=%v", len(list), err)
	}
	if err := st.DeletePlugin("plug-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetPlugin("plug-1"); err != nil || ok {
		t.Fatalf("deleted plugin still cached: ok=%v err=%v", ok, err)
	}
}

func TestPass3ConcurrentReadWriteNoRace(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.SaveSchedule(protocol.Schedule{ID: "s-0", Name: "s0", Cron: "* * * * *", Prompt: "p", Provider: "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveWorkflow(protocol.WorkflowSpec{ID: "w-0", Name: "w0", Steps: []protocol.WorkflowStep{{ID: "st", Kind: "shell", Command: "true"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveBoard(protocol.Board{ID: "b-0", ProjectID: "p-0", Name: "b0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveBot(protocol.Bot{ID: "bot-0", Handle: "b0", Name: "Bot 0", Provider: "demo"}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 30 {
				if worker == 0 {
					_, _ = st.SaveSchedule(protocol.Schedule{ID: fmt.Sprintf("s-%d", i%5), Name: fmt.Sprintf("n-%d", i), Cron: "* * * * *", Prompt: "p", Provider: "demo"})
					_, _ = st.SaveWorkflow(protocol.WorkflowSpec{ID: fmt.Sprintf("w-%d", i%5), Name: fmt.Sprintf("w-%d", i), Steps: []protocol.WorkflowStep{{ID: "st", Kind: "shell", Command: "true"}}})
					_, _ = st.SaveBoardCard(protocol.BoardCard{ID: fmt.Sprintf("c-%d", i%5), BoardID: "b-0", Title: fmt.Sprintf("c-%d", i), Status: protocol.BoardTodo})
					_, _ = st.SaveBotItem(protocol.BotItem{ID: fmt.Sprintf("bi-%d", i%5), BotID: "bot-0", Title: fmt.Sprintf("bi-%d", i), Status: protocol.BotItemPlanned})
					_, _ = st.SaveBotSuggestion(protocol.BotSuggestion{ID: fmt.Sprintf("bs-%d", i%5), BotID: "bot-0", Title: fmt.Sprintf("bs-%d", i), Status: protocol.BotSuggestionOpen})
				} else {
					_, _, _ = st.GetSchedule(fmt.Sprintf("s-%d", i%5))
					_, _ = st.ListSchedules()
					_, _, _ = st.GetWorkflow(fmt.Sprintf("w-%d", i%5))
					_, _ = st.ListWorkflows()
					_, _, _ = st.GetBoard("b-0")
					_, _ = st.ListBoardCards("b-0")
					_, _, _ = st.GetBot("bot-0")
					_, _ = st.ListBots()
					_, _ = st.ListBotItems(protocol.BotItemListRequest{BotID: "bot-0"})
					_, _ = st.ListBotSuggestions("bot-0", true)
				}
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkStoreGetSchedule_200(b *testing.B) {
	st := openBenchStore(b)
	seedBenchSchedules(b, st, 200)
	b.Run("Warm", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		i := 0
		for b.Loop() {
			id := fmt.Sprintf("sched-%03d", i%200)
			i++
			sc, ok, err := st.GetSchedule(id)
			if err != nil || !ok || sc.ID != id {
				b.Fatalf("GetSchedule(%s): ok=%v err=%v", id, ok, err)
			}
		}
	})
	b.Run("ColdSQLitePK", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		i := 0
		for b.Loop() {
			st.cache.clearAll()
			id := fmt.Sprintf("sched-%03d", i%200)
			i++
			sc, ok, err := st.GetSchedule(id)
			if err != nil || !ok || sc.ID != id {
				b.Fatalf("GetSchedule(%s): ok=%v err=%v", id, ok, err)
			}
		}
	})
}

func seedBenchSchedules(b *testing.B, st *Store, count int) {
	b.Helper()
	now := time.Now().UTC()
	for i := range count {
		sc := protocol.Schedule{
			ID:       fmt.Sprintf("sched-%03d", i),
			Name:     fmt.Sprintf("Schedule %d", i),
			Cron:     fmt.Sprintf("%d */2 * * *", i%60),
			Timezone: "UTC",
			Prompt:   "Inspect repository state, summarize open pull requests, and flag CI regressions.",
			Provider: "claude",
			Model:    "sonnet",
			Cwd:      "/repo/main",
		}
		if i%5 == 0 {
			sc.Webhook = &protocol.ScheduleWebhookTrigger{
				EndpointID: fmt.Sprintf("wh-%03d", i),
				Preset:     protocol.WebhookPresetGitHub,
				Events:     []string{"pull_request.opened", "check_suite.completed"},
				MaxRuns:    100,
			}
		}
		if i%10 == 0 {
			sc.Deferred = &protocol.ScheduleDeferral{
				Count:      2,
				LastReason: protocol.ScheduleDeferSessionRunning,
				Since:      now.Add(-5 * time.Minute),
				RetryAt:    now.Add(10 * time.Minute),
			}
		}
		if _, err := st.SaveSchedule(sc); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStoreListSchedules_200(b *testing.B) {
	st := openBenchStore(b)
	seedBenchSchedules(b, st, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		list, err := st.ListSchedules()
		if err != nil || len(list) != 200 {
			b.Fatalf("len=%d err=%v", len(list), err)
		}
	}
}

func seedBenchWorkflows(b *testing.B, st *Store, count int) {
	b.Helper()
	for i := range count {
		wf := protocol.WorkflowSpec{
			ID:          fmt.Sprintf("wf-%03d", i),
			Name:        fmt.Sprintf("Workflow %d", i),
			Description: "Automated CI triage and review pipeline",
			Cwd:         "/repo/main",
			Trigger:     fmt.Sprintf("hook:event.%d", i%10),
			Variables:   map[string]string{"env": "prod", "region": "us-east-1"},
			Steps: []protocol.WorkflowStep{
				{ID: "build", Name: "Build", Kind: "shell", Command: "go test ./..."},
				{ID: "review", Name: "Review", Kind: "session", Prompt: "Summarize failures"},
			},
		}
		if _, err := st.SaveWorkflow(wf); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStoreGetWorkflow_100(b *testing.B) {
	st := openBenchStore(b)
	seedBenchWorkflows(b, st, 100)
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		id := fmt.Sprintf("wf-%03d", i%100)
		i++
		wf, ok, err := st.GetWorkflow(id)
		if err != nil || !ok || wf.ID != id {
			b.Fatalf("GetWorkflow(%s): ok=%v err=%v", id, ok, err)
		}
	}
}

func BenchmarkStoreListWorkflows_100(b *testing.B) {
	st := openBenchStore(b)
	seedBenchWorkflows(b, st, 100)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		list, err := st.ListWorkflows()
		if err != nil || len(list) != 100 {
			b.Fatalf("len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkStoreGetBoardAndListCards_200(b *testing.B) {
	st := openBenchStore(b)
	board, err := st.SaveBoard(protocol.Board{
		ID:        "brd-bench",
		ProjectID: "proj-1",
		Name:      "Sprint Board",
		Provider:  "claude",
		AutoRun:   protocol.BoardAutoRun{Enabled: true, Concurrency: 3},
	})
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC()
	for i := range 200 {
		status := protocol.BoardTodo
		if i%4 == 1 {
			status = protocol.BoardInProgress
		} else if i%4 == 2 {
			status = protocol.BoardInReview
		} else if i%4 == 3 {
			status = protocol.BoardDone
		}
		card := protocol.BoardCard{
			ID:      fmt.Sprintf("card-%03d", i),
			BoardID: board.ID,
			Title:   fmt.Sprintf("Implement optimization #%d", i),
			Prompt:  "Profile and eliminate O(N) SQLite scans with regression tests.",
			Status:  status,
			Order:   float64(i) * 100,
		}
		if status != protocol.BoardTodo {
			ts := now
			card.StartedAt = &ts
		}
		if _, err := st.SaveBoardCard(card); err != nil {
			b.Fatal(err)
		}
	}

	b.Run("GetBoard", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got, ok, err := st.GetBoard(board.ID)
			if err != nil || !ok || got.ID != board.ID {
				b.Fatalf("ok=%v err=%v", ok, err)
			}
		}
	})

	b.Run("ListBoardCards_200", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			cards, err := st.ListBoardCards(board.ID)
			if err != nil || len(cards) != 200 {
				b.Fatalf("len=%d err=%v", len(cards), err)
			}
		}
	})
}

func BenchmarkStoreBotReads_200(b *testing.B) {
	st := openBenchStore(b)
	bot, err := st.SaveBot(protocol.Bot{
		ID:       "bot-bench",
		Handle:   "scout",
		Name:     "Scout",
		Provider: "claude",
	})
	if err != nil {
		b.Fatal(err)
	}
	for i := range 200 {
		status := protocol.BotItemPlanned
		if i%5 == 0 {
			status = protocol.BotItemNeedsYou
		} else if i%5 == 1 {
			status = protocol.BotItemInProgress
		} else if i%5 == 4 {
			status = protocol.BotItemClosed
		}
		if _, err := st.SaveBotItem(protocol.BotItem{
			ID:           fmt.Sprintf("item-%03d", i),
			BotID:        bot.ID,
			Title:        fmt.Sprintf("Review task %03d", i),
			Summary:      "Detailed tracking summary for bot item workload",
			Status:       status,
			AssigneeType: "bot",
		}); err != nil {
			b.Fatal(err)
		}
		sugStatus := protocol.BotSuggestionOpen
		if i%3 == 0 {
			sugStatus = protocol.BotSuggestionDismissed
		}
		if _, err := st.SaveBotSuggestion(protocol.BotSuggestion{
			ID:           fmt.Sprintf("sug-%03d", i),
			BotID:        bot.ID,
			Title:        fmt.Sprintf("Follow up on task %03d", i),
			Reason:       "Pending follow-up from look around scan",
			ActionPrompt: "Inspect the task and recommend next steps.",
			Status:       sugStatus,
		}); err != nil {
			b.Fatal(err)
		}
	}

	b.Run("GetBot", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got, ok, err := st.GetBot(bot.ID)
			if err != nil || !ok || got.OpenItemsCount == 0 {
				b.Fatalf("ok=%v open=%d err=%v", ok, got.OpenItemsCount, err)
			}
		}
	})

	b.Run("ListBotItems_Open", func(b *testing.B) {
		req := protocol.BotItemListRequest{BotID: bot.ID}
		b.ReportAllocs()
		for b.Loop() {
			items, err := st.ListBotItems(req)
			if err != nil || len(items) != 160 {
				b.Fatalf("len=%d err=%v", len(items), err)
			}
		}
	})

	b.Run("ListBotSuggestions_All", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			sugs, err := st.ListBotSuggestions(bot.ID, true)
			if err != nil || len(sugs) != 200 {
				b.Fatalf("len=%d err=%v", len(sugs), err)
			}
		}
	})
}
