//go:build !js

package automation

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startEnglishTestApp is startTestApp with the locale pinned to English, so the test reads one set of strings on every target.
func startEnglishTestApp(t *testing.T, w, h core.Points) (*nsgotest.App, *server.Daemon) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(w, h), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language": `{"version":0,"value":"en"}`,
	}))
	fixture.OpenJournal(app)
	return app, d
}

func ScheduleWebhookTriggersVisual(t *testing.T) {
	app, d := startEnglishTestApp(t, 1280, 1000)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	fixture.OpenAutomationsTab(app, "schedules")
	app.Press("id:schedules-new-btn")
	app.Type("id:sched-name", "Review new PRs")
	// "Only on events" is the last cadence choice; it drops the cron and time zone rows.
	app.Press("id:sched-cadence")
	app.Press("id:sched-cadence-9")
	app.WaitForGone("id:sched-timezone", 2*time.Second)
	app.WaitForGone("id:sched-webhook-events", 2*time.Second)
	app.Press("id:sched-webhook")
	app.Press("id:sched-webhook-1")
	app.WaitFor("id:sched-webhook-events", 3*time.Second)
	// A new schedule has no address or secret yet.
	app.WaitForGone("id:sched-webhook-url", 2*time.Second)
	app.Type("id:sched-webhook-events", "pull_request.opened")
	app.Type("id:sched-webhook-max-runs", "50")
	app.WaitForGone("id:sched-pr-change", 2*time.Second)
	app.Type("id:sched-pr-url", "https://git.example.test/acme/widgets/pulls/7")
	app.WaitFor("id:sched-pr-change", 3*time.Second)
	app.Press("id:sched-pr-change")
	app.Press("id:sched-pr-change-1")
	app.Type("id:sched-prompt", "Review the pull request that opened")
	app.Settle()
	app.Screenshot("schedule-webhook-form")

	// Saving keeps the dialog open on the saved schedule to show the address and the one-time secret.
	app.Press("id:sched-create-submit")
	// The address row shows before the saved endpoint loads; its text arrives with the endpoint.
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:sched-webhook-url") && app.Find("id:sched-webhook-url").Text != "" })
	app.WaitFor("text:Show once", 5*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	list, err := cl.ListSchedules(ctx)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	var sc protocol.Schedule
	for _, s := range list {
		if s.Name == "Review new PRs" {
			sc = s
		}
	}
	if !sc.EventOnly() || sc.Webhook == nil || sc.Webhook.Preset != protocol.WebhookPresetGitHub || !slices.Equal(sc.Webhook.Events, []string{"pull_request.opened"}) || sc.Webhook.MaxRuns != 50 || sc.Webhook.EndpointID == "" {
		t.Fatalf("saved schedule: %+v webhook %+v", sc, sc.Webhook)
	}
	if sc.PRTrigger == nil || sc.PRTrigger.URL != "https://git.example.test/acme/widgets/pulls/7" || sc.PRTrigger.Change != protocol.PRChangeMerged {
		t.Fatalf("PR trigger: %+v", sc.PRTrigger)
	}
	url := app.Find("id:sched-webhook-url").Text
	if want := "http://" + d.Addr() + protocol.WebhookPathPrefix + sc.Webhook.EndpointID; url != want {
		t.Fatalf("shown URL %q, want %q", url, want)
	}
	app.WaitFor("text:Local only; open a daemon tunnel for outside senders", 3*time.Second)

	app.Press("id:sched-webhook-secret-btn")
	app.WaitFor("id:sched-webhook-secret", 5*time.Second)
	app.WaitFor("text:Rotate", 3*time.Second)
	app.WaitFor("text:Copy it now; it is not shown again", 3*time.Second)
	secret := app.Find("id:sched-webhook-secret").Text
	if len(secret) < 32 {
		t.Fatalf("shown secret %q", secret)
	}
	app.Press("id:sched-webhook-secret-copy")
	app.WaitFor("text:Copied", 3*time.Second)
	app.Settle()
	app.Screenshot("schedule-webhook-secret")

	// Runs use the demo provider whatever provider the form defaulted to on this machine.
	sc.Provider, sc.Model = "demo", ""
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	sc, err = cl.UpdateSchedule(ctx, sc)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	app.Press("id:schedules-new-btn")
	card := "id:schedule-card-" + sc.ID
	app.WaitFor(card+" >> text:On events", 3*time.Second)
	app.WaitFor(card+" >> text:/Webhook: GitHub · PR: git.example.test\\/acme\\/widgets/", 3*time.Second)

	// A delivery signed with the secret the dialog showed starts a run.
	payload := []byte(`{"action":"opened","number":7,"pull_request":{"number":7,"head":{"sha":"4f2a9c1"}},"repository":{"full_name":"acme/widgets"},"sender":{"login":"octocat"}}`)
	name, value := schedule.SignWebhook(protocol.WebhookPresetGitHub, secret, payload, 0)
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
	req.Header.Set(name, value)
	req.Header.Set("X-GitHub-Event", "pull_request")
	req.Header.Set("X-GitHub-Delivery", "delivery-1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("delivery: status %d", resp.StatusCode)
	}
	run := fixture.WaitScheduleRun(t, cl, sc.ID, 1)
	if run.Trigger == nil || run.Trigger.Label() != "pull_request.opened · acme/widgets #7" || run.Status != protocol.ScheduleRunCompleted {
		t.Fatalf("run: %+v trigger %+v", run, run.Trigger)
	}
	app.Press(card + " >> text:Sessions")
	app.WaitFor("text:/^pull_request.opened · acme\\/widgets #7/", 5*time.Second)
	app.Settle()
	app.Screenshot("schedule-webhook-run")

	// Editing again offers only a rotation: the secret was already shown.
	app.Press(card + " >> id:schedule-edit-" + sc.ID)
	app.WaitFor("text:Already shown; rotating replaces it", 5*time.Second)
	app.WaitForGone("id:sched-webhook-secret", 2*time.Second)
	if got := app.Find("id:sched-webhook-events").Text; !strings.Contains(got, "pull_request.opened") {
		t.Fatalf("events row %q", got)
	}

	// The log shows what became of the delivery, and a test goes the same way without starting a run.
	app.WaitFor("id:sched-webhook-deliveries >> text:Started", 5*time.Second)
	app.WaitFor("id:sched-webhook-deliveries >> text:pull_request.opened · acme/widgets #7", 3*time.Second)
	app.Press("id:sched-webhook-test")
	app.WaitFor("id:sched-webhook-deliveries >> text:Test passed", 10*time.Second)
	app.Settle()
	app.Screenshot("schedule-webhook-deliveries")

	// Turning the webhook off drops its endpoint and closes the dialog; turning it back on for the saved schedule keeps the dialog open on the new endpoint's address and secret.
	app.Press("id:sched-webhook")
	app.Press("id:sched-webhook-0")
	app.WaitForGone("id:sched-webhook-events", 2*time.Second)
	app.Press("id:sched-create-submit")
	app.WaitForGone("id:sched-name", 5*time.Second)
	app.WaitForGone(card+" >> text:/Webhook: GitHub/", 5*time.Second)
	app.Press(card + " >> id:schedule-edit-" + sc.ID)
	app.WaitFor("id:sched-webhook", 3*time.Second)
	app.Press("id:sched-webhook")
	app.Press("id:sched-webhook-1")
	app.WaitFor("text:Appears once the schedule is saved", 3*time.Second)
	// The longer dialog puts Save under the "Copied" toast.
	fixture.ExpireToasts(app)
	app.Press("id:sched-create-submit")
	// "Show once" labels the secret button before the endpoint loads too, so wait for the new endpoint's address itself.
	app.WaitUntil(5*time.Second, func() bool {
		got := app.Find("id:sched-webhook-url").Text
		return got != "" && got != url
	})
	app.WaitFor("text:Show once", 5*time.Second)
	if got := app.Find("id:sched-webhook-url").Text; got == url || !strings.HasPrefix(got, "http://"+d.Addr()+protocol.WebhookPathPrefix) {
		t.Fatalf("re-enabled webhook URL %q (old %q)", got, url)
	}

	// Stripe makes the secret itself: it is pasted into the dialog and stored with the schedule, and no test can be signed before.
	fixture.ExpireToasts(app)
	app.Press("id:sched-webhook")
	app.Press("id:sched-webhook-3")
	app.WaitForGone("id:sched-webhook-secret-btn", 3*time.Second)
	app.WaitFor("text:From Stripe's settings", 3*time.Second)
	app.Type("id:sched-webhook-sender-secret", "whsec_example")
	app.Press("id:sched-create-submit")
	ctx, cancel = context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	app.WaitUntil(10*time.Second, func() bool {
		hooks, err := cl.ScheduleHooks(ctx)
		return err == nil && len(hooks) == 1 && hooks[0].Preset == protocol.WebhookPresetStripe && hooks[0].SecretRevealed
	})
	app.WaitFor("text:None in the last week", 5*time.Second)
	fixture.ExpireToasts(app)
	app.Press("id:sched-webhook-test")
	app.WaitFor("id:sched-webhook-deliveries >> text:Test passed", 10*time.Second)
}
