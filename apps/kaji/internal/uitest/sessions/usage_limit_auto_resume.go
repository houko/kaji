//go:build !js

package sessions

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// UsageLimitAutoResumeBanner checks the banner above the composer when the demo account hits its usage limit: it says when the turn continues, cancels and re-arms the continuation, shows the raw error behind Details, and "Resume now" records the continuation as an activity row rather than a user message.
func UsageLimitAutoResumeBanner(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	// English text and the real wall clock, so the banner reads "continues at <time>" for the demo reset two hours from now.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), nsgotest.WallTime(time.Now()), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	app.Type("id:session-composer", "Simulate the usage limit")
	app.Key("enter")
	app.WaitFor("id:usage-limit-card", 5*time.Second)
	app.WaitFor("id:usage-limit-cancel", 3*time.Second)
	summary := func() string { return app.Find("id:usage-limit-summary").Text }
	if got := summary(); !strings.HasPrefix(got, "Account usage limit reached · continues at ") {
		t.Fatalf("summary = %q", got)
	}
	app.Settle()
	app.Screenshot("usage-limit/01-banner-waiting")

	app.Press("id:usage-limit-details")
	app.WaitFor("id:usage-limit-detail", 3*time.Second)
	if got := app.Find("id:usage-limit-detail").Text; !strings.HasPrefix(got, "You've hit your limit") {
		t.Fatalf("detail = %q", got)
	}
	app.Settle()
	app.Screenshot("usage-limit/02-banner-details")

	app.Press("id:usage-limit-cancel")
	app.WaitFor("id:usage-limit-resume-at-reset", 5*time.Second)
	app.WaitForGone("id:usage-limit-cancel", 3*time.Second)
	if got := summary(); !strings.HasPrefix(got, "Account usage limit reached · resets at ") {
		t.Fatalf("summary after cancel = %q", got)
	}
	app.Settle()
	app.Screenshot("usage-limit/03-banner-canceled")

	app.Press("id:usage-limit-resume-at-reset")
	app.WaitFor("id:usage-limit-cancel", 5*time.Second)

	// The demo account is still limited, so the continuation fails again and waits for the same reset, but it shows as an activity row and not as a user message.
	app.Press("id:usage-limit-resume-now")
	app.WaitFor("id:usage-limit-resumed-row", 5*time.Second)
	app.WaitFor("id:usage-limit-cancel", 5*time.Second)
	app.Settle()
	app.Screenshot("usage-limit/04-resumed-row")

	// The default for new limits is a daemon setting.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-automation")
	app.WaitFor("id:settings-usage-limit-auto-resume-switch", 3*time.Second)
	app.Settle()
	app.Screenshot("usage-limit/05-settings")
	app.Press("id:settings-usage-limit-auto-resume-switch")
	app.WaitUntil(5*time.Second, func() bool { return !d.Config().UsageLimitAutoResume })
	if d.Config().UsageLimitAutoResume {
		t.Fatal("the auto-resume setting was not turned off in the daemon config")
	}
}
