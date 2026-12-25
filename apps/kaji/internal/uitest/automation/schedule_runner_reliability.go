//go:build !js

package automation

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startScheduleRunnerApp starts the app with its locale pinned to English, so the runtime line and badges read the same on every target.
func startScheduleRunnerApp(t *testing.T) (*nsgotest.App, *server.Daemon) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 900), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language": `{"version":0,"value":"en"}`,
	}))
	fixture.OpenJournal(app)
	return app, d
}

// waitScheduleRuntime polls the daemon's schedule runtime until cond holds.
func waitScheduleRuntime(t *testing.T, cl *client.Client, cond func(protocol.ScheduleRuntimeSnapshot) bool) protocol.ScheduleRuntimeSnapshot {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		snap, err := cl.ScheduleRuntime(ctx)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if cond(snap) {
			return snap
		}
		if time.Now().After(deadline) {
			t.Fatalf("schedule runtime did not reach the expected state: %+v", snap)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func ScheduleRunnerReliabilityVisual(t *testing.T) {
	app, d := startScheduleRunnerApp(t)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cl := fixture.DialTestDaemon(t, d)
	call := func(fn func(ctx context.Context) error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := fn(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// One run slot, so the second due run waits.
	call(func(ctx context.Context) error {
		cfg, err := cl.GetDaemonConfig(ctx)
		if err != nil {
			return err
		}
		cfg.Schedules.MaxConcurrentRuns = 1
		_, err = cl.SetDaemonConfig(ctx, cfg)
		return err
	})
	var ws protocol.Workspace
	call(func(ctx context.Context) error {
		list, err := cl.ListWorkspaces(ctx, false)
		if len(list) > 0 {
			ws = list[0]
		}
		return err
	})
	create := func(sc protocol.Schedule) protocol.Schedule {
		t.Helper()
		sc.WorkspaceID, sc.Cwd = ws.ID, ws.Cwd
		if !sc.TargetsSession() {
			sc.Provider = "demo"
		}
		call(func(ctx context.Context) (err error) { sc, err = cl.CreateSchedule(ctx, sc); return err })
		return sc
	}
	slow := func(sc protocol.Schedule) {
		t.Helper()
		sc.EveryMs = int64(6 * time.Hour / time.Millisecond)
		call(func(ctx context.Context) error { _, err := cl.UpdateSchedule(ctx, sc); return err })
	}

	// The nightly build holds the only slot: its demo turn never finishes.
	build := create(protocol.Schedule{Name: "Nightly build", Prompt: "Build and hang forever", EveryMs: int64(6 * time.Hour / time.Millisecond)})
	var run protocol.ScheduleRun
	call(func(ctx context.Context) (err error) { run, err = cl.RunScheduleOnce(ctx, build.ID); return err })

	// The audit comes due within a second and waits for the slot.
	audit := create(protocol.Schedule{Name: "Dependency audit", Prompt: "Check outdated dependencies", EveryMs: 1000})
	waitScheduleRuntime(t, cl, func(s protocol.ScheduleRuntimeSnapshot) bool { return slices.Contains(s.Waiting, audit.ID) })
	slow(audit)

	// The check-in targets the busy build session, so its due run is deferred instead of failing.
	checkIn := create(protocol.Schedule{Name: "Build check-in", Prompt: "How is the build going?", TargetSessionID: run.SessionID, EveryMs: 1000})
	waitScheduleRuntime(t, cl, func(s protocol.ScheduleRuntimeSnapshot) bool { return slices.Contains(s.Deferred, checkIn.ID) })
	slow(checkIn)
	call(func(ctx context.Context) error {
		runs, err := cl.ScheduleRuns(ctx, checkIn.ID, 10)
		if err == nil && len(runs) != 0 {
			t.Fatalf("a deferred heartbeat recorded runs: %+v", runs)
		}
		return err
	})

	fixture.OpenAutomationsTab(app, "schedules")
	app.WaitFor(`text:"1/1 running · 1 waiting · 1 deferred"`, 5*time.Second)
	app.WaitFor("id:schedule-card-"+checkIn.ID+" >> text:/Deferred ×\\d+/", 5*time.Second)
	app.WaitFor("text:/Session: .* · Session busy, retry \\d\\d:\\d\\d · Next/", 5*time.Second)
	app.Settle()
	app.Screenshot("schedule-runtime-deferred")

	// The month-end preset saves a cron on the 31st, which the daemon runs on each month's last day.
	app.Press("id:schedules-new-btn")
	app.Type("id:sched-name", "Monthly report")
	app.Press("id:sched-cadence")
	app.WaitFor("id:sched-cadence-6 >> text:Last day of each month 9:00", 3*time.Second)
	app.Settle()
	app.Screenshot("schedule-monthly-presets")
	app.Press("id:sched-cadence-6")
	app.Type("id:sched-prompt", "Summarize this month's merged changes")
	app.Press("id:sched-create-submit")
	app.WaitFor("text:Monthly report", 3*time.Second)
	call(func(ctx context.Context) error {
		list, err := cl.ListSchedules(ctx)
		for _, sc := range list {
			if sc.Name == "Monthly report" && sc.Cron != "0 9 31 * *" {
				t.Fatalf("month-end preset saved cron %q", sc.Cron)
			}
		}
		return err
	})
}
