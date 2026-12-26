//go:build !js

package acceptance

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AcceptChatComposer walks the session conversation and its composer end to end against a real daemon and the demo provider: composer completions, the attention cards (permission, question, plan), tool calls, visual replies, the composer tray, the send menu, the stash, the goal chip, compaction, the turn and usage limits, the chat header's ⋯, side chats, chat search, and the session pill's menu with mute and split.
func AcceptChatComposer(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	sessions := func() []protocol.SessionSnapshot {
		c, done := context.WithTimeout(ctx, 3*time.Second)
		defer done()
		list, err := cl.ListSessions(c, "", false)
		if err != nil {
			return nil
		}
		return list
	}
	sessionByID := func(id string) protocol.SessionSnapshot {
		for _, a := range sessions() {
			if a.ID == id {
				return a
			}
		}
		return protocol.SessionSnapshot{}
	}
	idle := func() bool {
		for _, a := range sessions() {
			if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
				return false
			}
		}
		return true
	}
	app.WaitUntil(10*time.Second, idle)
	list := sessions()
	if len(list) != 1 {
		t.Fatalf("demo agents = %d", len(list))
	}
	demo := list[0]
	composerText := func() string { return app.Find("id:session-composer-input").Text }
	waitComposer := func(want string) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool { return composerText() == want })
		if got := composerText(); got != want {
			t.Fatalf("composer = %q, want %q", got, want)
		}
	}
	send := func(text string) {
		t.Helper()
		app.Type("id:session-composer", text)
		app.Focus("id:session-composer-input")
		app.Key("enter")
	}
	app.Settle()
	app.Screenshot("accept-chat/01-first-turn")

	// 1. Completions: "/" lists the slash commands, "@" the workspace's files.
	app.Type("id:session-composer", "/")
	for _, name := range []string{"/goal", "/loop", "/compact", "/btw", "/export"} {
		app.WaitFor("id:session-composer-suggestions >> text:"+name, 3*time.Second)
	}
	app.Settle()
	app.Screenshot("accept-chat/02-slash-completions")
	app.Clear("id:session-composer")
	// The built-in saved prompts are listed as well once they load, below the rows that the bare list renders.
	app.Type("id:session-composer", "/rest")
	app.WaitFor("id:session-composer-suggestions >> text:/restack", 3*time.Second)
	// "/rev" lists /review once: the built-in review prompt behind the command showed a second "/review" row. The bare list renders only its first rows, which leave the prompt out, so the query narrows it to the two candidates.
	app.Clear("id:session-composer")
	app.Type("id:session-composer", "/rev")
	app.WaitForGone("id:session-composer-suggestions >> text:/restack", 3*time.Second)
	app.WaitFor("id:session-composer-suggestions >> text:/review >> nth=0", 3*time.Second)
	if n := len(app.Query("id:session-composer-suggestions >> text:/review")); n != 1 {
		t.Fatalf("the slash list shows /review %d times, want once", n)
	}
	app.Clear("id:session-composer")
	app.Type("id:session-composer", "@")
	app.WaitFor("text:/README/ >> nth=0", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/03-mention-completions")
	app.Key("escape")
	app.Clear("id:session-composer")

	// 2. Tool calls: a turn's summary row opens to its tool calls, each inspectable.
	app.Press("id:turn-summary >> nth=0")
	app.WaitFor("text:/main\\.go/ >> nth=0", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/04-tool-calls")

	// 3. Permission: the card waits in the attention slot; Deny ends the turn with the denial.
	send("Run shell verification with permission")
	app.WaitFor("id:perm-deny", 8*time.Second)
	app.WaitFor("id:perm-allow-always", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/05-permission-card")
	app.Press("id:perm-deny")
	app.WaitForGone("id:permission-card", 8*time.Second)
	app.WaitFor("text:/Permission was denied/ >> nth=0", 8*time.Second)
	app.WaitUntil(10*time.Second, idle)

	// 4. Question: an option and a note answer it.
	send("Ask me a question about storage")
	app.WaitFor("id:question-form-card", 8*time.Second)
	app.Press("id:question-opt-sqlite-wal")
	app.Settle()
	app.Screenshot("accept-chat/06-question-card")
	app.Press("id:question-submit-btn")
	app.WaitForGone("id:question-form-card", 8*time.Second)
	app.WaitFor("text:/SQLite WAL/ >> nth=0", 8*time.Second)
	app.WaitUntil(10*time.Second, idle)

	// 5. Plan: Revise with feedback sends it back to the session.
	send("Make a plan for the handler")
	app.WaitFor("id:plan-approval-card", 8*time.Second)
	app.Type("id:plan-feedback-input", "Add a migration step")
	app.Settle()
	app.Screenshot("accept-chat/07-plan-card")
	app.Press("id:plan-revise-btn")
	app.WaitForGone("id:plan-approval-card", 8*time.Second)
	app.WaitFor("text:/Feedback noted: Add a migration step/ >> nth=0", 8*time.Second)
	app.WaitUntil(10*time.Second, idle)

	// 6. Visual reply: a chart turn publishes a visual card.
	send("Draw a chart of the test timings")
	// Earlier turns already contain "Analysis for" and can still report idle before the new request reaches the daemon.
	app.WaitFor("text:Test time by package", 15*time.Second)
	app.WaitUntil(15*time.Second, idle)
	page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: demo.ID, Direction: protocol.TimelineDirectionTail, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	visualID := ""
	for _, r := range page.Rows {
		if r.Item.Type == protocol.TimelineVisual {
			visualID = r.Item.VisualID
		}
	}
	if visualID == "" {
		t.Fatal("the chart turn published no visual")
	}
	app.WaitFor("id:timeline-visual-"+visualID, 8*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/08-visual-reply")
	app.Press("id:visual-expand-" + visualID)
	app.WaitFor("id:visual-expanded-"+visualID, 3*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/08b-visual-expanded")
	app.Key("escape")
	app.WaitForGone("id:visual-expanded-"+visualID, 3*time.Second)

	// 7. Send ▾: the stash sets the draft aside and restores it.
	app.Type("id:session-composer", "Draft the changelog")
	app.Focus("id:session-composer-input")
	app.Key("mod+shift+s")
	waitComposer("")
	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-stash-entry-0", 3*time.Second)
	app.WaitFor("id:composer-send-and-new", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/09-send-menu")
	app.Press("id:composer-stash-entry-0")
	waitComposer("Draft the changelog")
	app.Clear("id:session-composer")

	// 8. Composer config: the mode, model and thinking pickers.
	app.Press("id:composer-config")
	app.WaitFor("id:composer-mode", 3*time.Second)
	app.WaitFor("id:composer-model", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/10-composer-config")
	app.Key("escape")
	app.WaitForGone("id:composer-mode", 3*time.Second)

	// 9. Queue: a message sent behind a running turn waits in the tray's queue.
	send("Run shell verification with permission")
	app.WaitFor("id:perm-allow-once", 8*time.Second)
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: demo.ID, Text: "Queued follow-up"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:tray-queue", 5*time.Second)
	app.Press("id:tray-queue")
	app.WaitFor("id:session-queue-drawer", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/11-queue-drawer")
	app.Press("id:perm-allow-once")
	app.WaitForGone("id:permission-card", 8*time.Second)
	app.WaitFor("text:/Received prompt: Queued follow-up/ >> nth=0", 15*time.Second)
	app.WaitUntil(15*time.Second, idle)
	app.WaitForGone("id:tray-queue", 5*time.Second)

	// 10. Goal: the chip shows a blocked goal and clears.
	send("/goal Rotate the signing credential")
	app.WaitFor("id:tray-goal", 5*time.Second)
	app.Press("id:tray-goal")
	app.WaitFor("id:goal-chip", 5*time.Second)
	app.WaitUntil(10*time.Second, func() bool { return app.Find("id:goal-chip-status").Text == "Goal blocked" })
	app.WaitUntil(10*time.Second, idle)
	app.Settle()
	app.Screenshot("accept-chat/12-goal-chip")
	app.Press("id:goal-clear")
	app.WaitForGone("id:goal-chip", 5*time.Second)
	app.WaitForGone("id:tray-goal", 5*time.Second)

	// 11. Compaction: /compact leaves a divider; the context ring's menu sets auto-compact.
	send("/compact keep the API decisions")
	app.WaitFor("id:compaction-card", 8*time.Second)
	app.WaitUntil(10*time.Second, func() bool { return sessionByID(demo.ID).CompactionCount == 1 && idle() })
	app.Press("id:context-meter")
	app.WaitFor("id:auto-compact-95", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/13-compaction")
	app.Press("id:auto-compact-95")
	app.WaitUntil(5*time.Second, func() bool {
		ac := sessionByID(demo.ID).AutoCompact
		return ac != nil && ac.Enabled && ac.ThresholdPercent == 95
	})
	app.WaitForGone("id:auto-compact-95", 3*time.Second)

	// 12. Chat header ⋯: timeline, search, side chat.
	app.Press("id:chat-more")
	app.WaitFor("id:chat-more-timeline", 3*time.Second)
	app.WaitFor("id:chat-more-export", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/14-chat-more")
	app.Press("id:chat-more-export")
	app.WaitForGone("id:chat-more-export", 3*time.Second)
	// nsgotest keeps its own clipboard headless only.
	if nsgotest.Target() == "" {
		app.WaitUntil(3*time.Second, func() bool { return strings.Contains(app.Clipboard, "Queued follow-up") })
	}

	// The timeline submenu lists the prompts sent; choosing one jumps back to it.
	app.Press("id:chat-more")
	app.Press("id:chat-more-timeline")
	app.WaitFor("role:menuitem Make a plan for the handler", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/14b-timeline-prompts")
	app.Press("role:menuitem Make a plan for the handler")
	app.WaitForGone("id:chat-more-timeline", 3*time.Second)

	app.Press("id:chat-more")
	app.Press("id:chat-more-search")
	app.WaitFor("id:chat-search-dialog", 3*time.Second)
	app.Type("id:chat-search-input", "Queued")
	app.WaitFor("id:chat-search-dialog >> text:Queued follow-up >> nth=0", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/15-chat-search")
	app.Press("id:chat-search-dialog >> text:Queued follow-up >> nth=0")
	app.WaitForGone("id:chat-search-dialog", 3*time.Second)
	app.WaitFor("id:session-conversation >> text:Queued follow-up >> nth=0", 3*time.Second)

	app.Press("id:chat-more")
	app.Press("id:chat-more-side-chat")
	app.WaitFor("id:pane-side-chat", 5*time.Second)
	app.Type("id:side-chat-composer", "Which files did you inspect?")
	app.Key("enter")
	app.WaitFor("id:side-chat-conversation >> text:/Analysis for/ >> nth=0", 10*time.Second)
	app.WaitUntil(10*time.Second, func() bool { return app.Enabled("id:side-chat-add-to-chat") })
	app.Settle()
	app.Screenshot("accept-chat/16-side-chat")
	app.Press("id:side-chat-add-to-chat")
	app.WaitFor("id:session-composer >> id:composer-context-attachment-side_chat_result", 3*time.Second)
	app.Press("id:side-chat-close")
	app.WaitForGone("id:pane-side-chat", 3*time.Second)
	app.Clear("id:session-composer")

	// 13. Turn limit: a used-up budget shows its card, and Continue runs on.
	if _, err := cl.SetSessionLimits(ctx, protocol.SessionLimitsSetRequest{SessionID: demo.ID, Budget: &protocol.ChildBudget{Turns: 1}}); err != nil {
		t.Fatal(err)
	}
	send("Check the build")
	app.WaitFor("id:turn-limit-card", 10*time.Second)
	app.WaitUntil(10*time.Second, idle)
	app.Settle()
	app.Screenshot("accept-chat/17-turn-limit")
	app.Press("id:turn-limit-raise")
	app.WaitFor("id:turn-limit-raise-input", 3*time.Second)
	app.Press("id:turn-limit-raise-cancel")
	app.WaitForGone("id:turn-limit-raise-input", 3*time.Second)
	if _, err := cl.SetSessionLimits(ctx, protocol.SessionLimitsSetRequest{SessionID: demo.ID, Budget: &protocol.ChildBudget{}}); err != nil {
		t.Fatal(err)
	}

	// 14. A second session: the pill's menu mutes it, opens it in a split and archives it.
	fixture.NewSessionDraft(app)
	app.WaitFor("text:Start a conversation", 5*time.Second)
	app.Press("id:composer-config")
	app.WaitFor("id:composer-provider-demo", 3*time.Second)
	app.Press("id:composer-provider-demo")
	app.WaitForGone("id:composer-provider-demo", 3*time.Second)
	send("Simulate the usage limit")
	app.WaitFor("id:usage-limit-card", 8*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/18-usage-limit")
	app.Press("id:usage-limit-cancel")
	app.WaitFor("id:usage-limit-resume-at-reset", 5*time.Second)
	var second protocol.SessionSnapshot
	for _, a := range sessions() {
		if a.ID != demo.ID && a.SideChatOf == "" { // the side chat asked above is listed too
			second = a
		}
	}
	if second.ID == "" {
		t.Fatal("the new session was not created")
	}
	app.RightClick("id:session-tab-" + demo.ID)
	app.WaitFor("id:session-tab-split-"+demo.ID, 3*time.Second)
	app.WaitFor("id:session-tab-reference-"+demo.ID, 3*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/19-session-pill-menu")
	// Mute silences this session alone: the pill shows the bell-off glyph until it is unmuted.
	app.Press("id:session-tab-mute-" + demo.ID)
	app.WaitFor("id:session-tab-mute-"+demo.ID+"-1h", 3*time.Second)
	app.Press("id:session-tab-mute-" + demo.ID + "-1h")
	app.WaitFor("id:session-muted-"+demo.ID, 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return sessionByID(demo.ID).IsMuted(time.Now()) })
	app.Settle()
	app.Screenshot("accept-chat/19b-session-muted")
	app.RightClick("id:session-tab-" + demo.ID)
	app.Press("id:session-tab-mute-" + demo.ID + "-off")
	app.WaitForGone("id:session-muted-"+demo.ID, 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !sessionByID(demo.ID).IsMuted(time.Now()) })

	app.RightClick("id:session-tab-" + demo.ID)
	app.Press("id:session-tab-split-" + demo.ID)
	app.WaitFor("id:split-pane-host >> id:pane-session-split", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-chat/20-session-split")
	app.Press("id:session-split-ungroup")
	app.WaitForGone("id:pane-session-split", 3*time.Second)

	// The pill row scrolls sideways, so the pill is brought into view first.
	fixture.ExpireToasts(app)
	app.ScrollIntoView("id:session-tab-" + second.ID)
	app.RightClick("id:session-tab-" + second.ID)
	app.Press("id:session-tab-archive-" + second.ID)
	app.WaitForGone("id:session-tab-"+second.ID, 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return sessionByID(second.ID).ID == "" })
}
