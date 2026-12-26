//go:build !js

package chat

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Loops repeats a prompt in a session with /loop: a dialog asks what ends the loop and keeps the command when it is left, the tray shows how far the loop is with a stop beside it, a loop ends by itself once the session finds its condition to hold, and /loop stop ends the rest.
func Loops(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	// schedule waits for the n-th schedule of the host to be as ok says.
	schedule := func(n int, what string, ok func(protocol.Schedule) bool) protocol.Schedule {
		t.Helper()
		var got []protocol.Schedule
		found := protocol.Schedule{}
		app.WaitUntil(20*time.Second, func() bool {
			list, err := cl.ListSchedules(ctx)
			if err != nil {
				return false
			}
			got = list
			for _, sc := range list {
				if len(list) == n && ok(sc) {
					found = sc
					return true
				}
			}
			return false
		})
		if found.ID == "" {
			t.Fatalf("no schedule %s among %d wanted: %+v", what, n, got)
		}
		return found
	}
	command := func(text string) {
		t.Helper()
		app.Type("id:session-composer", text)
		app.Key("enter")
	}

	// Leaving the dialog puts the command back.
	command("/loop 5m Check the build")
	app.WaitFor("id:loop-dialog", 3*time.Second)
	if every, prompt := app.Find("id:loop-every").Text, app.Find("id:loop-prompt").Text; every != "5m" || prompt != "Check the build" {
		t.Fatalf("the dialog opens with %q every %q", prompt, every)
	}
	app.Press("id:loop-cancel")
	app.WaitForGone("id:loop-dialog", 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool {
		return app.Find("id:session-composer-input").Text == "/loop 5m Check the build"
	})
	if got := app.Find("id:session-composer-input").Text; got != "/loop 5m Check the build" {
		t.Fatalf("composer = %q", got)
	}
	app.Clear("id:session-composer")

	// A loop that ends on a condition: the demo agent finds it to hold on its second run.
	command("/loop 1s Check the build")
	app.WaitFor("id:loop-dialog", 3*time.Second)
	app.Type("id:loop-until", "the build is green")
	app.Settle()
	app.Screenshot("loops/01-dialog")
	app.Press("id:loop-start")
	app.WaitForGone("id:loop-dialog", 5*time.Second)
	app.WaitFor("id:tray-loop", 5*time.Second)
	first := schedule(1, "that ended on its condition", func(sc protocol.Schedule) bool { return sc.Completed })
	if first.RunCount != 2 || first.MaxRuns != protocol.DefaultLoopRuns || first.Until != "the build is green" {
		t.Fatalf("loop = %+v", first)
	}
	app.WaitForGone("id:tray-loop", 5*time.Second)

	// A loop always has an end: without a run limit it needs a time.
	command("/loop 1h Look for new issues")
	app.WaitFor("id:loop-dialog", 3*time.Second)
	app.Clear("id:loop-runs")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:loop-start").Props.Disabled })
	if !app.Find("id:loop-start").Props.Disabled {
		t.Fatal("a loop without an end can start")
	}
	app.Type("id:loop-for", "3h")
	app.Press("id:loop-start")
	app.WaitForGone("id:loop-dialog", 5*time.Second)
	open := func(sc protocol.Schedule) bool { return !sc.Completed && sc.RunCount == 1 }
	second := schedule(2, "with its first run done", open)
	if second.MaxRuns != 0 || second.ExpiresAt == nil {
		t.Fatalf("loop = %+v", second)
	}
	app.WaitUntil(5*time.Second, func() bool { return strings.HasPrefix(app.Find("id:tray-loop").Text, "1 run") })
	app.Press("id:tray-loop")
	app.WaitFor("id:loop-row-"+second.ID, 3*time.Second)
	if got := app.Find("id:loop-detail-" + second.ID).Text; !strings.HasPrefix(got, "1 run · Next ") || !strings.Contains(got, " · ends ") {
		t.Fatalf("detail = %q", got)
	}
	app.Settle()
	app.Screenshot("loops/02-drawer")
	app.Press("id:loop-pause-" + second.ID)
	schedule(2, "that is paused", func(sc protocol.Schedule) bool { return sc.ID == second.ID && sc.Paused })
	app.WaitUntil(5*time.Second, func() bool { return strings.Contains(app.Find("id:loop-detail-"+second.ID).Text, "Paused") })
	app.Press("id:tray-loop-stop")
	schedule(2, "that was stopped", func(sc protocol.Schedule) bool { return sc.ID == second.ID && sc.Completed })
	app.WaitForGone("id:tray-loop", 5*time.Second)

	// The command ends it as well.
	command("/loop Look again")
	app.WaitFor("id:loop-dialog", 3*time.Second)
	app.Press("id:loop-start")
	app.WaitFor("id:tray-loop", 5*time.Second)
	third := schedule(3, "with its first run done", open)
	if third.Every() != protocol.DefaultLoopEvery {
		t.Fatalf("every = %v", third.Every())
	}
	command("/loop stop")
	schedule(3, "that was stopped", func(sc protocol.Schedule) bool { return sc.ID == third.ID && sc.Completed })
	app.WaitForGone("id:tray-loop", 5*time.Second)
}
