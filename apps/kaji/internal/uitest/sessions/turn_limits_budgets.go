//go:build !js

package sessions

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnLimitCard gives the demo agent a one-turn budget: once the turn uses it up, the conversation shows the budget card, a new message waits in the queue, and raising the limit from the card runs the queued message. The Limits settings edit the daemon's turn time limit.
func TurnLimitCard(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cl := fixture.DialTestDaemon(t, d)
	demo := func() protocol.SessionSnapshot {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		sessions, err := cl.ListSessions(ctx, "", false)
		if err != nil || len(sessions) != 1 {
			t.Fatalf("sessions = %d, %v", len(sessions), err)
		}
		return sessions[0]
	}
	idle := func() bool { return demo().Status == protocol.SessionStatusIdle }
	app.WaitUntil(5*time.Second, idle)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := cl.SetSessionLimits(ctx, protocol.SessionLimitsSetRequest{SessionID: demo().ID, Budget: &protocol.ChildBudget{Turns: 1}}); err != nil {
		t.Fatal(err)
	}

	app.Type("id:session-composer", "Check the build")
	app.Key("enter")
	app.WaitFor("id:turn-limit-card", 10*time.Second)
	if got := app.Find("id:turn-limit-title").Text; got != "Budget used up: 1 turn" {
		t.Fatalf("card title = %q", got)
	}
	app.WaitFor("id:turn-limit-card >> text:New messages wait in the queue until the limit is raised.", 3*time.Second)

	// A message sent while the budget is used up waits in the queue.
	app.Type("id:session-composer", "Summarize the failures")
	app.Key("enter")
	// The tray offers the queue once the daemon has queued the message and pushed the session back.
	app.WaitFor("id:tray-queue", 5*time.Second)
	app.Press("id:tray-queue")
	app.WaitFor("id:session-queue-drawer", 5*time.Second)
	if got := len(demo().QueuedMessages); got != 1 {
		t.Fatalf("queued = %d, want 1", got)
	}
	app.WaitFor("id:turn-limit-continue", 3*time.Second)
	app.Settle()
	app.Screenshot("turn-limits/01-budget-card")

	app.Press("id:turn-limit-raise")
	app.WaitFor("id:turn-limit-raise-input", 3*time.Second)
	app.Settle()
	app.Screenshot("turn-limits/02-raise-limit")

	// The editor starts at twice the limit; saving it runs the queued message.
	app.Press("id:turn-limit-raise-save")
	app.WaitForGone("id:session-queue-drawer", 10*time.Second)
	app.WaitFor("text:Received prompt: Summarize the failures", 10*time.Second)
	app.WaitUntil(10*time.Second, func() bool {
		a := demo()
		return a.Status == protocol.SessionStatusIdle && a.Limits != nil && a.Limits.Budget.TurnsUsed == 2
	})
	if b := demo().Limits.Budget; b.Turns != 2 {
		t.Fatalf("budget = %+v, want 2 turns", b)
	}
	app.Settle()
	app.Screenshot("turn-limits/03-raised")

	// The daemon's limits live in settings.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "models")
	app.ScrollIntoView("id:settings-limits-turn-minutes")
	app.WaitFor("id:settings-limits >> text:Turn time limit", 3*time.Second)
	app.Press("id:settings-limits-turn-minutes")
	app.Press("id:settings-limits-turn-minutes-2")
	app.WaitUntil(5*time.Second, func() bool { return d.Config().TurnMaxMinutes == 30 })
	app.WaitFor("id:settings-limits >> text:30 minutes", 3*time.Second)
	app.WaitFor("text:Time spent waiting for your answer", 3*time.Second)
	app.Settle()
	app.Screenshot("turn-limits/04-settings")

	// Swarms are limited before anyone sets it, and only here or on the command line does that change.
	app.ScrollIntoView("id:settings-limits-swarm-workers")
	app.WaitFor("id:settings-limits >> text:32 tasks", 3*time.Second)
	app.WaitFor("id:settings-limits >> text:8 workers", 3*time.Second)
	app.Press("id:settings-limits-swarm-workers")
	app.Press("id:settings-limits-swarm-workers-3")
	app.WaitUntil(5*time.Second, func() bool { return d.Config().SwarmMaxWorkers == 16 })
	app.WaitFor("id:settings-limits >> text:16 workers", 3*time.Second)
	app.ScrollIntoView("id:settings-limits-swarm-minutes")
	app.WaitFor("id:settings-limits >> text:$10", 3*time.Second)
	app.WaitFor("id:settings-limits >> text:120 minutes", 3*time.Second)
	app.Press("id:settings-limits-swarm-cost")
	app.Press("id:settings-limits-swarm-cost-3")
	app.WaitUntil(5*time.Second, func() bool { return d.Config().SwarmMaxCostUSD == 20 })
	app.Settle()
	app.Screenshot("turn-limits/05-swarm")
}
