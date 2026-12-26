//go:build !js

package automation

import (
	"context"
	"os"
	"path/filepath"
	"slices"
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

func SchedulesAndScriptsVisual(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	started := time.Now().Add(-time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	kajiYAML := "scripts:\n  - id: web\n    type: service\n    command: python3 web.py\n  - id: worker\n    type: service\n    command: sleep 600\n  - id: test\n    command: go test ./...\n"
	// `python3 -m http.server` looks up its own host name before it listens, which takes longer than the health wait on a machine with slow reverse DNS. A plain TCPServer skips the lookup.
	webPy := "import http.server, os, socketserver\nsocketserver.TCPServer((\"127.0.0.1\", int(os.environ[\"PORT\"])), http.server.SimpleHTTPRequestHandler).serve_forever()\n"
	for _, dir := range fixture.DemoWorkspaceDirs(t, started) {
		if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte(kajiYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "web.py"), []byte(webPy), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fixture.ShowToolPane(app, "scripts")
	app.WaitFor("id:pane-scripts", 3*time.Second)
	app.WaitFor("text:worker", 5*time.Second)
	app.Screenshot("scripts-pane")

	// A service probes healthy once its port accepts connections.
	app.Press("id:script-run-web")
	app.WaitFor("id:script-health-web", 5*time.Second)
	app.WaitFor("id:script-health-web >> text:/Healthy/", 20*time.Second)
	app.Press("id:script-run-worker")
	app.WaitFor("id:script-health-worker", 5*time.Second)
	app.Settle()
	app.Screenshot("scripts-pane-health")

	fixture.OpenAutomationsTab(app, "schedules")
	app.Press("id:schedules-new-btn")
	app.Type("id:sched-name", "Nightly audit")
	app.Type("id:sched-timezone", "Asia/Tokyo")
	app.Type("id:sched-max-runs", "10")
	app.Type("id:sched-prompt", "Check dependencies and report outdated modules")
	app.Settle()
	app.Screenshot("schedule-form")
	app.Press("id:sched-create-submit")
	app.WaitFor("text:Nightly audit", 3*time.Second)
	app.WaitFor("text:/0\\/10/", 3*time.Second)

	// Heartbeat: re-prompt the demo agent on a fixed interval.
	app.Press("id:schedules-new-btn")
	app.Type("id:sched-name", "Session check-in")
	app.Press("id:sched-target")
	app.Press("id:sched-target-1")
	app.WaitFor("id:sched-session", 3*time.Second)
	app.Type("id:sched-prompt", "Reassess progress and continue")
	// Submitting without a session must not fall back to a new-session schedule.
	app.Press("id:sched-create-submit")
	app.WaitFor("text:/Choose the session to send the prompt to/", 3*time.Second)
	app.Press("id:sched-session")
	app.Press("id:sched-session-0")
	app.Press("id:sched-cadence")
	app.Press("id:sched-cadence-8")
	app.WaitFor("id:sched-interval", 3*time.Second)
	app.WaitForGone("id:sched-isolation", 2*time.Second)
	app.Press("id:sched-create-submit")
	app.WaitFor("text:Session check-in", 3*time.Second)
	app.WaitFor("text:/30m/", 3*time.Second)
	app.Settle()
	app.Screenshot("schedules-list")

	// Edit the heartbeat's interval in place. Its row is found by ID: the list's order follows the daemon's last write to each schedule, and the nightly one can be written after the heartbeat.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	scheds, err := fixture.DialTestDaemon(t, d).ListSchedules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	heartbeat := ""
	for _, sc := range scheds {
		if sc.Name == "Session check-in" {
			heartbeat = sc.ID
		}
	}
	if heartbeat == "" {
		t.Fatalf("no Session check-in schedule in %+v", scheds)
	}
	// "Session check-in" above also matches the form's name field, so the card may not be listed yet.
	app.WaitFor("id:schedule-edit-"+heartbeat, 5*time.Second)
	app.Press("id:schedule-edit-" + heartbeat)
	app.WaitFor("id:sched-interval", 3*time.Second)
	app.Type("id:sched-name", " v2")
	app.Press("id:sched-create-submit")
	app.WaitFor("text:Session check-in v2", 3*time.Second)

	// Once at a time: the time the form starts with is the next full hour, and neither a trigger nor a run limit is offered.
	app.Press("id:schedules-new-btn")
	app.WaitFor("id:sched-name", 3*time.Second)
	app.Type("id:sched-name", "Release check")
	app.Type("id:sched-prompt", "Check that the release is out")
	app.Press("id:sched-cadence")
	app.WaitFor("id:sched-cadence-10 >> text:Once, at a set time", 3*time.Second)
	app.Press("id:sched-cadence-10")
	app.WaitFor("id:sched-at", 3*time.Second)
	app.WaitForGone("id:sched-max-runs", 2*time.Second)
	app.Type("id:sched-time-limit", "45m")
	app.Settle()
	app.Screenshot("schedule-once")
	app.Press("id:sched-create-submit")
	var once protocol.Schedule
	app.WaitUntil(5*time.Second, func() bool {
		scheds, err := fixture.DialTestDaemon(t, d).ListSchedules(ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(scheds, func(sc protocol.Schedule) bool { return sc.Name == "Release check" })
		if i >= 0 {
			once = scheds[i]
		}
		return i >= 0
	})
	if once.At == nil || once.At.Minute() != 0 || time.Until(*once.At) > time.Hour+time.Minute || once.TimeLimitMinutes != 45 || once.Cron != "" {
		t.Fatalf("saved %+v", once)
	}
	app.WaitFor("text:/^Once · /", 3*time.Second)
}

func WorkflowsSkillsVisualAcceptance(t *testing.T) {
	// Keep any skill installer reads and writes inside the test's own home directory.
	t.Setenv("HOME", t.TempDir())
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:home-surface", 3*time.Second)

	fixture.OpenAutomationsTab(app, "workflows")
	app.Press("id:workflow-gate-sample-btn")
	app.WaitFor("id:workflow-yaml-editor", 3*time.Second)
	app.Press("id:workflow-save-btn")
	app.WaitFor("text:3 steps", 5*time.Second)

	// A state-machine workflow: its run stops at a gate with labeled choices, a summary, and a note.
	app.Press("id:workflow-machine-sample-btn")
	app.WaitFor("id:workflow-yaml-editor", 3*time.Second)
	app.Press("id:workflow-save-btn")
	app.WaitFor("text:2 states", 5*time.Second)
	app.Press("id:wf-run-release-review")
	app.WaitFor("id:workflow-gate-card", 5*time.Second)
	app.WaitFor("text:Tests: 128 passed", 5*time.Second)
	app.WaitFor("text:Request changes", 3*time.Second)
	app.Screenshot("after-workflows")
	app.Type("id:wf-gate-note", "Looks good")
	app.Press("id:wf-gate-choice-ship")
	app.WaitFor("text:Released 1.4.0", 5*time.Second)
	app.Screenshot("after-workflows-done")

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "profiles")
	app.WaitFor("id:settings-bundled-skills", 3*time.Second)
	app.ScrollIntoView("id:settings-bundled-skills")
	app.WaitFor("text:Not installed", 5*time.Second)
	app.WaitFor("id:skills-bundle-toggle-kaji-handoff", 3*time.Second)
	app.Screenshot("after-settings-skills")

	// The workflows' saved toasts sit over Install.
	fixture.ExpireToasts(app)
	app.Press("id:skills-bundle-install")
	app.WaitFor("text:Up to date", 5*time.Second)
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".claude", "skills", "kaji-handoff", "SKILL.md")); err != nil {
		t.Fatalf("bundled skill not installed: %v", err)
	}
	app.Press("id:skills-bundle-toggle-kaji-plugin")
	app.WaitFor("id:skills-bundle-confirm", 5*time.Second)
	app.ScrollIntoView("id:settings-bundled-skills")
	app.Screenshot("after-settings-skills-confirm")
	app.Press("id:skills-bundle-confirm-remove")
	app.WaitForGone("id:skills-bundle-confirm", 5*time.Second)
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".claude", "skills", "kaji-plugin")); !os.IsNotExist(err) {
		t.Fatalf("deselected skill still installed: %v", err)
	}
}
