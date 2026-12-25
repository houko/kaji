//go:build !js

package sessions

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// heldGoalProvider is the demo agent with the first turn of one goal held until the test releases it, so the test can pause the goal while that turn still runs. The demo agent finishes a goal's three turns in about a second of real time, which under -target the test's own steps (a screenshot alone) outlast, so an unheld goal completes before Pause is pressed.
type heldGoalProvider struct {
	*providers.MockProvider
	objective string
	release   chan struct{}
	once      *sync.Once
}

func (p heldGoalProvider) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if (strings.Contains(r.Prompt, "[Goal] Turn 1.") || strings.Contains(r.Prompt, "[Goal] Turn 1 of")) && strings.Contains(r.Prompt, p.objective) {
		select {
		case <-p.release:
		case <-ctx.Done():
			return providers.TurnResult{}, ctx.Err()
		}
	}
	return p.MockProvider.RunTurn(ctx, r, sink)
}

func (p heldGoalProvider) Release() { p.once.Do(func() { close(p.release) }) }

// GoalModeChip drives the demo agent with /goal: the chip above the composer shows the goal's status, objective and progress, pause and resume control it, a goal the session reports blocked shows why, clear removes it, and a goal the session verifies complete leaves a "Goal achieved" divider in the conversation.
func GoalModeChip(t *testing.T) {
	const pausedObjective = "Make the parser tests pass"
	demo := heldGoalProvider{MockProvider: providers.NewMockProvider(), objective: pausedObjective, release: make(chan struct{}), once: new(sync.Once)}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{demo}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { demo.Release(); d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Storage(map[string]string{
		"kaji.language": `{"version":0,"value":"en"}`,
	}))
	fixture.OpenJournal(app)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	// idle reports that no session runs a turn, so the chip shows where the goal settled.
	idle := func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		sessions, err := cl.ListSessions(ctx, "", false)
		if err != nil {
			return false
		}
		for _, a := range sessions {
			if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
				return false
			}
		}
		return true
	}
	app.WaitUntil(5*time.Second, idle)

	status := func() string { return app.Find("id:goal-chip-status").Text }
	// The goal's chip in the composer tray opens its card.
	sendGoal := func(args string) {
		app.Type("id:session-composer", "/goal "+args)
		app.Key("enter")
		app.WaitFor("id:tray-goal", 5*time.Second)
		app.Press("id:tray-goal")
	}

	// A goal the demo agent cannot finish without a credential stops as blocked, with the session's reason.
	sendGoal("Rotate the signing credential")
	app.WaitFor("id:goal-chip", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return status() == "Goal blocked" })
	app.WaitFor("id:goal-resume", 3*time.Second)
	if got := app.Find("id:goal-chip-note").Text; got != "I need the signing credential, which I am not permitted to read." {
		t.Fatalf("blocked note = %q", got)
	}
	if got := app.Find("id:goal-chip-objective").Text; got != "Rotate the signing credential" {
		t.Fatalf("objective = %q", got)
	}
	app.WaitFor("id:goal-turn-row", 3*time.Second)
	app.Settle()
	app.Screenshot("goal-mode/01-chip-blocked")

	app.Press("id:goal-clear")
	app.WaitForGone("id:goal-chip", 5*time.Second)

	// A goal the session works on for three turns: pause stops it after the running turn, resume continues it to a verified completion. Its first turn is held until Pause was pressed, so the goal pauses after turn 1.
	sendGoal(pausedObjective)
	app.WaitFor("id:goal-pause", 5*time.Second)
	if got := status(); got != "Goal" {
		t.Fatalf("active status = %q", got)
	}
	app.Screenshot("goal-mode/02-chip-active")
	app.Press("id:goal-pause")
	app.WaitUntil(5*time.Second, func() bool { return status() == "Goal paused" })
	demo.Release()
	app.WaitUntil(5*time.Second, idle)
	if got := app.Find("id:goal-chip-progress").Text; !strings.HasPrefix(got, "Turn 1 · ") {
		t.Fatalf("paused progress = %q", got)
	}
	app.Settle()
	app.Screenshot("goal-mode/03-chip-paused")

	app.Press("id:goal-resume")
	app.WaitFor("id:goal-achieved", 10*time.Second)
	app.WaitForGone("id:goal-chip", 5*time.Second)
	if got := app.Find("id:goal-achieved-summary").Text; !strings.HasPrefix(got, "Goal achieved · 3 turns · ") {
		t.Fatalf("divider = %q", got)
	}
	app.WaitUntil(5*time.Second, idle)
	app.Settle()
	app.Screenshot("goal-mode/04-goal-achieved")
}
