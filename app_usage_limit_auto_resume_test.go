//go:build !js

package main

import (
	"strings"
	"testing"
	"time"
)

// TestKajiUsageLimitAutoResumeBanner checks the banner above the composer when the demo account hits its usage limit: it says when the turn continues, cancels and re-arms the continuation, shows the raw error behind Details, and "Resume now" records the continuation as an activity row rather than a user message.
func TestKajiUsageLimitAutoResumeBanner(t *testing.T) {
	app, _ := startTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)

	app.Type("id:agent-composer", "Simulate the usage limit")
	app.Key("enter")
	app.WaitFor("id:usage-limit-bar", 5*time.Second)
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

	// The demo account is still limited, so the continuation fails again, but it shows as an activity row.
	app.Press("id:usage-limit-resume-now")
	app.WaitFor("id:usage-limit-resumed-row", 5*time.Second)
	app.WaitFor("id:usage-limit-bar", 5*time.Second)
	app.Settle()
	app.Screenshot("usage-limit/04-resumed-row")
}
