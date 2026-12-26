//go:build !js

package acceptance

import (
	"context"
	"strconv"
	"strings"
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

// acceptSchedules lists the daemon's schedules.
func acceptSchedules(t *testing.T, cl *client.Client) []protocol.Schedule {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := cl.ListSchedules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// acceptWorkflows lists the daemon's saved workflows.
func acceptWorkflows(t *testing.T, cl *client.Client) []protocol.WorkflowSpec {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := cl.ListWorkflows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// acceptWaitDaemon polls cond against the daemon until it holds.
func acceptWaitDaemon(t *testing.T, what string, cond func() bool) {
	t.Helper()
	if !fixture.Poll(15*time.Second, cond) {
		t.Fatalf("daemon never reached: %s", what)
	}
}

// pickSelectOption opens the select and presses the option whose label is label.
func pickSelectOption(t *testing.T, app *nsgotest.App, selectID, label string) {
	t.Helper()
	app.Press("id:" + selectID)
	for i := 0; i < 24; i++ {
		sel := "id:" + selectID + "-" + strconv.Itoa(i)
		if !app.Exists(sel) {
			break
		}
		if app.Exists(sel + " >> text:" + label) {
			app.Press(sel)
			return
		}
	}
	t.Fatalf("select %s has no option %q:\n%s", selectID, label, app.Dump())
}

// AcceptAutomations walks Automations end to end against a real daemon: schedules (create, validation, pause/resume, run now, run history, edit, heartbeat target, delete), workflows (author, run, approval gates, state machines, edit, cancel, delete) and the plugin runtime (settings, detail panel, actions, logs, toggle, remove).
func AcceptAutomations(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	fixture.InstallDemoPlugin(t, d.WSURL(), true)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 900), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	cl := fixture.DialTestDaemon(t, d)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// ---- Schedules: empty state ----
	fixture.OpenAutomationsTab(app, "schedules")
	app.WaitFor("text:No schedules yet", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-automations-01-schedules-empty")

	// Only the dial offers creation before the first schedule exists.
	app.WaitFor("id:mill-dial >> id:schedules-new-btn", 3*time.Second)
	if n := len(app.Query("id:automations-surface >> role:button >> text:New schedule")); n != 1 {
		t.Fatalf("expected a single schedule action on the dial, found %d", n)
	}
	app.Press("id:schedules-new-btn")
	app.WaitFor("id:sched-name", 3*time.Second)
	// Name and prompt are required.
	app.Press("id:sched-create-submit")
	app.WaitFor("text:Name and prompt are required", 3*time.Second)
	fixture.ExpireToasts(app)

	// ---- Create an interval schedule on the demo provider ----
	app.Type("id:sched-name", "Nightly triage")
	pickSelectOption(t, app, "sched-cadence", "Fixed interval")
	app.WaitFor("id:sched-interval", 3*time.Second)
	app.WaitForGone("id:sched-timezone", 2*time.Second)
	app.Clear("id:sched-interval")
	app.Type("id:sched-interval", "45m")
	pickSelectOption(t, app, "sched-provider", "demo")
	app.Type("id:sched-max-runs", "5")
	app.Type("id:sched-prompt", "Triage new issues and summarize")
	app.Settle()
	app.Screenshot("accept-automations-02-schedule-form")
	app.Press("id:sched-create-submit")
	app.WaitForGone("id:sched-name", 5*time.Second)

	var sc protocol.Schedule
	acceptWaitDaemon(t, "schedule created", func() bool {
		for _, s := range acceptSchedules(t, cl) {
			if s.Name == "Nightly triage" {
				sc = s
				return true
			}
		}
		return false
	})
	if sc.EveryMs != (45*time.Minute).Milliseconds() || sc.Provider != "demo" || sc.MaxRuns != 5 || sc.Prompt != "Triage new issues and summarize" || sc.Cwd == "" {
		t.Fatalf("created schedule: %+v", sc)
	}
	card := "id:schedule-card-" + sc.ID
	app.WaitFor(card+" >> text:Every 45m", 3*time.Second)
	app.WaitFor(card+" >> text:/Next /", 3*time.Second)

	// ---- Pause and resume ----
	app.Press("id:schedule-pause-" + sc.ID)
	app.WaitFor(card+" >> text:Paused", 3*time.Second)
	app.WaitFor("id:schedule-pause-"+sc.ID+" >> text:Resume", 3*time.Second)
	acceptWaitDaemon(t, "schedule paused", func() bool { return acceptSchedules(t, cl)[0].Paused })
	app.Settle()
	app.Screenshot("accept-automations-03-schedule-paused")
	app.Press("id:schedule-pause-" + sc.ID)
	app.WaitForGone(card+" >> text:Paused", 3*time.Second)
	acceptWaitDaemon(t, "schedule resumed", func() bool { return !acceptSchedules(t, cl)[0].Paused })

	// ---- Run now: the run shows in the history and settles there without reopening it ----
	app.Press(card + " >> text:Run now")
	run := fixture.WaitScheduleRun(t, cl, sc.ID, 1)
	if run.Status != protocol.ScheduleRunCompleted {
		t.Fatalf("run: %+v", run)
	}
	app.WaitFor("id:screen-schedules >> text:/^Completed$/", 5*time.Second)
	app.WaitForGone("id:screen-schedules >> text:/^Running$/", 5*time.Second)
	app.WaitFor(card+" >> text:/1\\/5 runs/", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-automations-04-schedule-run-history")

	// ---- Edit: the form loads the schedule, and saving updates it in place ----
	fixture.ExpireToasts(app)
	app.Press("id:schedule-edit-" + sc.ID)
	app.WaitFor("text:Edit schedule", 3*time.Second)
	if got := app.Find("id:sched-interval").Text; got != "45m" {
		t.Fatalf("edit form interval %q", got)
	}
	app.Clear("id:sched-name")
	app.Type("id:sched-name", "Nightly triage v2")
	app.Settle()
	app.Screenshot("accept-automations-05-schedule-edit")
	app.Press("id:sched-create-submit")
	app.WaitForGone("id:sched-name", 5*time.Second)
	acceptWaitDaemon(t, "schedule renamed", func() bool {
		list := acceptSchedules(t, cl)
		return len(list) == 1 && list[0].Name == "Nightly triage v2" && list[0].ID == sc.ID
	})
	app.WaitFor(card+" >> text:Nightly triage v2", 3*time.Second)

	// ---- Profile: it takes the place of the provider, and clearing it brings a provider back ----
	app.Press("id:schedule-edit-" + sc.ID)
	app.WaitFor("id:sched-profile", 3*time.Second)
	pickSelectOption(t, app, "sched-profile", "Demo Explorer")
	app.WaitForGone("id:sched-provider", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-automations-05-schedule-profile")
	app.Press("id:sched-create-submit")
	app.WaitForGone("id:sched-name", 5*time.Second)
	acceptWaitDaemon(t, "schedule starts from a profile", func() bool {
		list := acceptSchedules(t, cl)
		return len(list) == 1 && list[0].ProfileID != "" && list[0].Provider == ""
	})
	app.WaitFor(card+" >> text:/Demo Explorer/", 3*time.Second)

	// ---- Heartbeat target: an existing session must be chosen ----
	app.Press("id:schedules-new-btn")
	app.Type("id:sched-name", "Heartbeat")
	pickSelectOption(t, app, "sched-target", "Existing session (heartbeat)")
	app.WaitFor("id:sched-session", 3*time.Second)
	app.WaitForGone("id:sched-provider", 2*time.Second)
	app.Type("id:sched-prompt", "Check in")
	app.Press("id:sched-create-submit")
	app.WaitFor("text:Choose the session to send the prompt to", 3*time.Second)
	fixture.ExpireToasts(app)
	app.Press("id:sched-session")
	app.Press("id:sched-session-0")
	app.Press("id:sched-create-submit")
	app.WaitForGone("id:sched-name", 5*time.Second)
	var hb protocol.Schedule
	acceptWaitDaemon(t, "heartbeat created", func() bool {
		for _, s := range acceptSchedules(t, cl) {
			if s.Name == "Heartbeat" {
				hb = s
				return true
			}
		}
		return false
	})
	if !hb.TargetsSession() {
		t.Fatalf("heartbeat: %+v", hb)
	}
	app.WaitFor("id:schedule-card-"+hb.ID+" >> text:/Session: /", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-automations-06-schedules-list")

	// The New schedule button closes an open form again.
	app.Press("id:schedules-new-btn")
	app.WaitFor("id:sched-name", 3*time.Second)
	app.Press("id:schedules-new-btn")
	app.WaitForGone("id:sched-name", 3*time.Second)

	// ---- Delete: the card and its run history go ----
	app.Press(card + " >> text:Sessions")
	app.WaitFor("id:screen-schedules >> text:/^Completed$/", 5*time.Second)
	app.Press(card + " >> label:Delete")
	app.WaitForGone(card, 5*time.Second)
	acceptWaitDaemon(t, "schedule deleted", func() bool { return len(acceptSchedules(t, cl)) == 1 })
	app.WaitForGone("id:screen-schedules >> text:/^Completed$/", 3*time.Second)
	app.Press("id:schedule-card-" + hb.ID + " >> label:Delete")
	app.WaitFor("text:No schedules yet", 5*time.Second)

	// ---- Workflows ----
	fixture.OpenAutomationsTab(app, "workflows")
	app.WaitFor("text:No workflows saved yet. Load a sample or write your own YAML.", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-automations-07-workflows-empty")

	// The step-list sample: save, list, run to completion.
	app.Press("id:workflow-new-btn")
	app.WaitFor("id:workflow-yaml-editor", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-automations-08-workflow-editor")
	app.Press("id:workflow-save-btn")
	app.WaitForGone("id:workflow-yaml-editor", 5*time.Second)
	var pipeline protocol.WorkflowSpec
	acceptWaitDaemon(t, "workflow saved", func() bool {
		list := acceptWorkflows(t, cl)
		if len(list) == 1 {
			pipeline = list[0]
		}
		return len(list) == 1
	})
	app.WaitFor("id:screen-workflows >> text:Review & Test Pipeline", 3*time.Second)
	fixture.ExpireToasts(app)
	app.WaitFor("id:wf-run-"+pipeline.ID, 3*time.Second)
	app.Press("id:wf-run-" + pipeline.ID)
	app.WaitFor("text:Execution History", 5*time.Second)
	// A step's multi-line output reads as one line.
	app.WaitFor("text:/^Session Summary \\(session\\): ### Analysis for \\S+ Received prompt/", 15*time.Second)
	app.WaitFor("text:/^completed$/", 15*time.Second)
	// A run shows when it started on this machine's clock.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	runs, err := cl.ListWorkflowRuns(ctx, "", 10)
	cancel()
	if err != nil || len(runs) != 1 {
		t.Fatalf("workflow runs: %v %+v", err, runs)
	}
	app.WaitFor("text:Review & Test Pipeline · "+runs[0].StartedAt.Local().Format("15:04:05"), 3*time.Second)
	app.Settle()
	app.Screenshot("accept-automations-09-workflow-run")

	// Editing a saved workflow and saving it updates that workflow instead of adding a copy.
	app.Press("id:screen-workflows >> label:YAML Workflow Editor")
	app.WaitFor("id:workflow-yaml-editor", 3*time.Second)
	app.Press("id:workflow-save-btn")
	// The editor closes only once the daemon has replied to the save.
	app.WaitForGone("id:workflow-yaml-editor", 5*time.Second)
	if list := acceptWorkflows(t, cl); len(list) != 1 || list[0].ID != pipeline.ID {
		t.Fatalf("editing saved a copy: %+v", list)
	}

	// The gate sample waits for a human choice; Approve with a note finishes it.
	app.Press("id:workflow-gate-sample-btn")
	app.WaitFor("id:workflow-yaml-editor", 3*time.Second)
	app.Press("id:workflow-save-btn")
	app.WaitForGone("id:workflow-yaml-editor", 5*time.Second)
	var gate protocol.WorkflowSpec
	acceptWaitDaemon(t, "gate workflow saved", func() bool {
		for _, w := range acceptWorkflows(t, cl) {
			if w.Name == "Release with Human Approval" {
				gate = w
				return true
			}
		}
		return false
	})
	fixture.ExpireToasts(app)
	app.Press("id:wf-run-" + gate.ID)
	app.WaitFor("id:workflow-gate-card", 10*time.Second)
	app.WaitFor("text:/Proceed with release/", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-automations-10-workflow-gate")
	app.Type("id:wf-gate-note", "ship it")
	app.Press("id:wf-gate-choice-approve")
	app.WaitForGone("id:workflow-gate-card", 10*time.Second)
	acceptWaitDaemon(t, "gate run finished", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		runs, _ := cl.ListWorkflowRuns(ctx, gate.ID, 5)
		return len(runs) == 1 && runs[0].Status == "completed"
	})
	app.WaitFor("text:/Released after Approve/", 5*time.Second)

	// A run waiting on a gate can be cancelled.
	app.Press("id:wf-run-" + gate.ID)
	app.WaitFor("id:workflow-gate-card", 10*time.Second)
	app.Press("id:screen-workflows >> text:/^Cancel$/")
	app.WaitForGone("id:workflow-gate-card", 10*time.Second)

	// The state machine sample: its gate offers the declared choices.
	app.Press("id:workflow-machine-sample-btn")
	app.WaitFor("id:workflow-yaml-editor", 3*time.Second)
	app.Press("id:workflow-save-btn")
	app.WaitForGone("id:workflow-yaml-editor", 5*time.Second)
	app.WaitFor("id:screen-workflows >> text:Release Review Loop", 5*time.Second)
	fixture.ExpireToasts(app)
	app.WaitFor("text:/2 states/", 3*time.Second)
	app.Press("id:wf-run-release-review")
	app.WaitFor("id:wf-gate-choice-ship", 10*time.Second)
	app.WaitFor("text:/Tests: 128 passed/", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-automations-11-workflow-machine-gate")
	app.Press("id:wf-gate-choice-ship")
	app.WaitFor("text:/Released 1.4.0/", 10*time.Second)

	// Delete removes a workflow.
	n := len(acceptWorkflows(t, cl))
	app.Press("id:screen-workflows >> label:Delete >> nth=0")
	acceptWaitDaemon(t, "workflow deleted", func() bool { return len(acceptWorkflows(t, cl)) == n-1 })
	app.Settle()
	app.Screenshot("accept-automations-12-workflows-list")

	// ---- Plugins runtime ----
	fixture.OpenSettingsSection(app, "plugins")
	app.WaitFor("id:plugins-installed", 5*time.Second)
	app.WaitFor("id:plugins-installed >> text:Running", 10*time.Second)
	app.Press("id:plugin-detail-btn-deploy-helper")
	app.WaitFor("id:plugin-panel-deploy-helper-status", 5*time.Second)
	app.WaitFor("text:demo-app", 5*time.Second)
	// The panel's own button and the manifest's Deploy action both call the plugin.
	app.Press("text:Deploy again")
	app.WaitFor("text:Deploy queued", 5*time.Second)
	fixture.ExpireToasts(app)
	app.Press("id:plugin-button-deploy-helper-deploy")
	app.WaitFor("text:Deploy queued", 5*time.Second)
	fixture.ExpireToasts(app)
	app.Press("id:plugin-logs-refresh-deploy-helper")
	app.WaitFor("id:plugin-logs-deploy-helper >> text:/deploy helper started/", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-automations-13-plugin-detail")
	app.Press("id:plugin-detail-btn-deploy-helper")
	app.WaitForGone("id:plugin-detail-deploy-helper", 3*time.Second)

	// The generated settings form saves to the daemon.
	app.Press("id:plugin-settings-deploy-helper")
	app.WaitFor("id:plugin-settings-form", 5*time.Second)
	pickSelectOption(t, app, "plugin-setting-environment", "production")
	// The select lines up with the text fields of the form.
	if sel, in := app.Find("id:plugin-setting-environment").Frame, app.Find("id:plugin-setting-apiToken").Frame; sel.Size.Width != in.Size.Width {
		t.Fatalf("select width %v, text field width %v", sel.Size.Width, in.Size.Width)
	}
	app.Press("id:plugin-setting-autoDeploy")
	app.Settle()
	app.Screenshot("accept-automations-14-plugin-settings")
	app.Press("id:plugin-settings-save-btn")
	app.WaitForGone("id:plugin-settings-form", 5*time.Second)
	acceptWaitDaemon(t, "plugin settings saved", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		vals, _ := cl.GetPluginSettings(ctx, "deploy-helper")
		return vals["environment"] == "production" && vals["autoDeploy"] == true
	})

	// The row switch turns the plugin off.
	app.Press("id:plugin-toggle-deploy-helper")
	acceptWaitDaemon(t, "plugin disabled", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		list, _ := cl.ListPlugins(ctx)
		for _, p := range list {
			if p.ID == "deploy-helper" {
				return !p.Enabled
			}
		}
		return false
	})
	app.Press("id:plugin-toggle-deploy-helper")
	// Turning it back on must reach the daemon before the removal, or it answers that the plugin is gone.
	acceptWaitDaemon(t, "plugin enabled again", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		list, _ := cl.ListPlugins(ctx)
		for _, p := range list {
			if p.ID == "deploy-helper" {
				return p.Enabled
			}
		}
		return false
	})

	// Removing a plugin whose settings are open closes them along with its row.
	app.Press("id:plugin-settings-deploy-helper")
	app.WaitFor("id:plugin-settings-form", 5*time.Second)
	app.Press("id:plugin-remove-deploy-helper")
	app.WaitForGone("id:plugin-remove-deploy-helper", 5*time.Second)
	app.WaitForGone("id:plugin-settings-form", 3*time.Second)
	app.WaitForGone("id:plugin-settings-binary-input", 3*time.Second)
	if strings.Contains(app.Dump(), "deploy-helper") {
		t.Fatalf("removed plugin still shown:\n%s", app.Dump())
	}
	app.Settle()
	app.Screenshot("accept-automations-15-plugins-removed")
}
