//go:build !js

package automation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func SchedulePreRunSilentVisual(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 900)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	fixture.OpenAutomationsTab(app, "schedules")
	app.Press("id:schedules-new-btn")
	app.Type("id:sched-name", "CI watch")
	app.WaitForGone("id:sched-pre-run-timeout", 2*time.Second)
	// Typing a pre-run check makes the new schedule a silent check.
	app.Type("id:sched-pre-run", "[ -f .ci-red ] || exit 2")
	app.WaitFor("id:sched-pre-run-timeout", 3*time.Second)
	app.Type("id:sched-pre-run-timeout", "1m")
	app.Type("id:sched-prompt", "Fix the failing CI checks")
	app.Settle()
	app.Screenshot("schedule-prerun-form")
	app.Press("id:sched-create-submit")
	// The form closes once the daemon has saved the schedule; "CI watch" alone also matches the form's own name field while the save is still in flight.
	app.WaitForGone("id:sched-create-submit", 10*time.Second)

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	list, err := cl.ListSchedules(ctx)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	var sc protocol.Schedule
	for _, s := range list {
		if s.Name == "CI watch" {
			sc = s
		}
	}
	if sc.PreRun == nil || sc.PreRun.Command != "[ -f .ci-red ] || exit 2" || sc.PreRun.TimeoutMs != 60000 || !sc.Silent {
		t.Fatalf("saved schedule: %+v pre-run %+v", sc, sc.PreRun)
	}
	// Runs use the demo provider whatever provider the form defaulted to on this machine.
	sc.Provider, sc.Model = "demo", ""
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	sc, err = cl.UpdateSchedule(ctx, sc)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	card := "id:schedule-card-" + sc.ID
	// "CI watch" above also matches the form's name field, so the card may not be listed yet.
	app.WaitFor(card, 5*time.Second)

	// Nothing to do: the check exits 2 and the run is skipped without a session.
	app.Press(card + " >> text:/Run now/")
	if run := fixture.WaitScheduleRun(t, cl, sc.ID, 1); run.Status != protocol.ScheduleRunSkipped || run.SessionID != "" {
		t.Fatalf("first run: %+v", run)
	}

	// CI turns red: the check passes, the session runs, and the silent round ends quietly.
	if err := os.WriteFile(filepath.Join(sc.Cwd, ".ci-red"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	app.Press(card + " >> text:/Run now/")
	run := fixture.WaitScheduleRun(t, cl, sc.ID, 2)
	if !run.Quiet() {
		t.Fatalf("second run: %+v", run)
	}
	if a := fixture.SessionAttention(t, cl, run.SessionID); a.AttentionRequired || !a.Archived {
		t.Fatalf("quiet round session: attention=%v archived=%v", a.AttentionRequired, a.Archived)
	}

	app.Press(card + " >> text:/Sessions/")
	app.WaitFor("text:/Skipped/", 5*time.Second)
	app.WaitFor("text:/Quiet$/", 5*time.Second)
	app.Settle()
	app.Screenshot("schedule-run-badges")

	// Editing loads the check and the switch state back into the form.
	app.Press(card + " >> id:schedule-edit-" + sc.ID)
	app.WaitFor("id:sched-pre-run-timeout", 3*time.Second)
	app.WaitFor(`text:"1m"`, 3*time.Second)
	app.WaitFor(`text:"[ -f .ci-red ] || exit 2"`, 3*time.Second)
}
