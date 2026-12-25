//go:build !js

package settings

import (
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

// isolateUsageSources keeps the daemon's usage probes from reading the machine's real logins, so the views show only the demo snapshots the test sets.
func isolateUsageSources(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", home)
	for _, k := range []string{"OPENAI_API_KEY", "CURSOR_ACCESS_TOKEN", "CURSOR_TOKEN", "KIMI_TOKEN", "KIMI_API_KEY", "OPENCODE_API_KEY", "OPENROUTER_API_KEY", "GROK_API_KEY", "XAI_API_KEY", "MINIMAX_API_KEY", "ZAI_API_KEY"} {
		t.Setenv(k, "")
	}
}

// demoUsageSnapshots are account usage snapshots with demo values only, timed relative to now.
func demoUsageSnapshots(now time.Time) []protocol.UsageSnapshot {
	iso := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339) }
	return []protocol.UsageSnapshot{
		{
			Provider: "claude", Label: "Claude Code", Status: "ok", Plan: "Max", UsedPercent: 62, ResetAt: iso(2 * time.Hour), FetchedAt: now,
			Metrics: []protocol.UsageMetric{
				{ID: "five_hour", Label: "5-hour window", ShortLabel: "5h", UsedPercent: 62, ResetAt: iso(2 * time.Hour), DurationSeconds: 5 * 3600, Summary: true},
				{ID: "weekly", Label: "7-day window", ShortLabel: "wk", UsedPercent: 38, ResetAt: iso(4*24*time.Hour + 6*time.Hour), DurationSeconds: 7 * 86400, Summary: true},
			},
		},
		{
			Provider: "codex", Label: "OpenAI Codex", Status: "ok", Plan: "pro", UsedPercent: 18, ResetAt: iso(3*time.Hour + 40*time.Minute), FetchedAt: now,
			Metrics: []protocol.UsageMetric{
				{ID: "five_hour", Label: "5-hour", ShortLabel: "5h", UsedPercent: 18, ResetAt: iso(3*time.Hour + 40*time.Minute), DurationSeconds: 5 * 3600, Summary: true},
				{ID: "weekly", Label: "Weekly", ShortLabel: "wk", UsedPercent: 71, ResetAt: iso(5 * 24 * time.Hour), DurationSeconds: 7 * 86400, Summary: true},
				{ID: "credits", Label: "Credits balance", Used: 24.5, Unit: "credits"},
			},
		},
		{
			Provider: "demo", Label: "Demo (Local)", Status: "ok", Plan: "Local offline", UsedPercent: 46, ResetAt: iso(90 * time.Minute), FetchedAt: now,
			Metrics: []protocol.UsageMetric{
				{ID: "five_hour", Label: "5-hour window", ShortLabel: "5h", UsedPercent: 46, ResetAt: iso(90 * time.Minute), DurationSeconds: 5 * 3600},
				{ID: "weekly", Label: "7-day window", ShortLabel: "wk", UsedPercent: 23, ResetAt: iso(3 * 24 * time.Hour), DurationSeconds: 7 * 86400},
				{Label: "Sessions", Used: 1, Unit: "sessions"},
			},
		},
	}
}

func UsagePaceAndPinsVisualAcceptance(t *testing.T) {
	isolateUsageSources(t)
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// The first usage refresh lands with the probes' empty results; demo snapshots replace them.
	fixture.OpenUsage(app)
	app.WaitFor("id:usage-card-claude", 5*time.Second)
	// Connecting and opening Usage each ask for usage; one answering after the demo snapshots would replace them.
	app.WaitUntil(15*time.Second, func() bool { return !st.UsageRefreshing() })
	app.Post(func() { st.UsageSnapshots.Set(demoUsageSnapshots(st.Scope.Now())) })
	app.WaitFor("id:usage-window-claude-five_hour", 3*time.Second)
	app.WaitFor("id:sidebar-usage-summary", 3*time.Second)
	// 62% of a 5h window after 3h projects about 103%, so the forecast raises the window to danger.
	var pace state.UsagePace
	app.Post(func() {
		m := demoUsageSnapshots(st.Scope.Now())[0].Metrics[0]
		pace = state.ComputeUsagePace(m, st.Scope.Now(), st.Scope.Now())
	})
	app.Settle()
	if pace.Kind != state.UsagePaceRunsOut {
		t.Fatalf("want a runs-out forecast for the demo 5h window, got %+v", pace)
	}
	app.Screenshot("after-usage-pace-pins")

	// Unpinning Codex weekly takes it out of the sidebar summary and keeps the rest.
	app.Press("id:usage-window-codex-weekly")
	app.Settle()
	var pinned []state.PinnedUsageWindow
	app.Post(func() { pinned = st.PinnedUsage() })
	app.Settle()
	if len(pinned) != 3 {
		t.Fatalf("want 3 pinned windows after unpinning codex weekly, got %+v", pinned)
	}
	for _, w := range pinned {
		if w.Key == "codex/weekly" {
			t.Fatal("codex weekly is still pinned")
		}
	}
	// A single pinned window expands its meter across the row instead of collapsing to a narrow stub on the left.
	if groupW, chipW := app.Find("id:sidebar-usage-group-codex").WindowFrame().Size.Width, app.Find("id:sidebar-usage-chip-codex/five_hour").WindowFrame().Size.Width; chipW < groupW-28 {
		t.Fatalf("single pinned window chip width %v did not expand across group width %v", chipW, groupW)
	}

	// A live usage push replaces the provider's snapshot in place.
	app.Post(func() {
		next := demoUsageSnapshots(st.Scope.Now())[0]
		next.Metrics[0].UsedPercent = 81
		st.UpsertUsageSnapshot(next)
	})
	app.Settle()
	app.Post(func() { pinned = st.PinnedUsage() })
	app.Settle()
	if len(pinned) == 0 || pinned[0].Key != "claude/five_hour" || pinned[0].Metric.UsedPercent != 81 {
		t.Fatalf("the sidebar summary did not take the pushed snapshot: %+v", pinned)
	}

	// The context window details show the account usage of the session's provider.
	app.Post(func() {
		st.UsageOpen.Set(false)
		st.ActiveNav.Set(state.NavWorkspace)
		st.ContextWindowOpen.Set(true)
	})
	app.WaitFor("id:context-window-dialog", 3*time.Second)
	app.WaitFor("id:context-account-usage", 3*time.Second)
	app.WaitFor("id:usage-window-demo-five_hour", 3*time.Second)
	app.Screenshot("after-context-account-usage")
}

// failedUsageSnapshots are snapshots after readings that failed: Claude keeps what it read three hours ago, though its 5-hour window has reset since, Cursor has nothing to keep, and Codex was read.
func failedUsageSnapshots(now time.Time) []protocol.UsageSnapshot {
	demo := demoUsageSnapshots(now)
	claude := demo[0]
	claude.Status, claude.ErrorCode, claude.Error, claude.FetchedAt = "error", protocol.UsageErrorRateLimited, "The provider is limiting usage requests", now.Add(-3*time.Hour)
	claude.Metrics[0].UsedPercent, claude.Metrics[0].ResetAt = 97, now.Add(-10*time.Minute).UTC().Format(time.RFC3339)
	return []protocol.UsageSnapshot{claude, demo[1], {
		Provider: "cursor", Label: "Cursor", Status: "error", ErrorCode: protocol.UsageErrorExpired, Error: "The sign-in has expired", FetchedAt: now,
		Metrics: []protocol.UsageMetric{{Label: "Sessions", Used: 2, Unit: "sessions"}},
	}}
}

// startUsageFailures opens the app. show puts failedUsageSnapshots in place of what the daemon found, which is nothing; a view that reads usage as it opens needs it again.
func startUsageFailures(t *testing.T, opts ...nsgotest.Option) (app *nsgotest.App, show func()) {
	t.Helper()
	isolateUsageSources(t)
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, append(opts, fixture.EnglishStorage(nil))...)
	app.WaitUntil(15*time.Second, func() bool {
		return fixture.ReadState(app, func() bool {
			return st.ConnStatus.GetUntracked() == "connected" && len(st.UsageSnapshots.GetUntracked()) > 0
		})
	})
	return app, func() {
		app.WaitUntil(15*time.Second, func() bool { return !st.UsageRefreshing() })
		app.Post(func() { st.UsageSnapshots.Set(failedUsageSnapshots(st.Scope.Now())) })
		app.Settle()
	}
}

// UsageKeptAfterFailedReading checks that a failed reading leaves the windows read before it in the sidebar and the Usage dialog, with when they were read and what went wrong, and that a window that has reset no longer shows its old share.
func UsageKeptAfterFailedReading(t *testing.T) {
	app, show := startUsageFailures(t, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	show()
	app.WaitFor("id:sidebar-usage-chip-claude/five_hour >> text:Reset", 3*time.Second)
	app.WaitFor("id:sidebar-usage-chip-claude/weekly >> text:38%", 3*time.Second)
	app.WaitFor("id:sidebar-usage-chip-codex/five_hour >> text:18%", 3*time.Second)
	app.Hover("id:sidebar-usage-group-claude")
	app.WaitFor("text:limiting how often usage can be read", 3*time.Second)
	app.Screenshot("usage-kept-sidebar")
	app.HoverOut()
	app.WaitForGone("text:limiting how often usage can be read", 3*time.Second)

	fixture.OpenUsage(app)
	show()
	app.WaitFor("id:usage-card-claude >> id:usage-window-claude-five_hour >> text:Reset", 3*time.Second)
	app.WaitFor("id:usage-card-claude >> text:limiting how often usage can be read", 3*time.Second)
	app.WaitFor("id:usage-card-cursor >> text:Sign-in expired", 3*time.Second)
	if app.Exists("text:97%") {
		t.Fatal("a window that has reset still shows its old share")
	}
	app.Screenshot("usage-kept-dialog")
}

// UsageKeptAfterFailedReadingPhone is UsageKeptAfterFailedReading on a phone: the card on the settings page and the page about usage.
func UsageKeptAfterFailedReadingPhone(t *testing.T) {
	app, show := startUsageFailures(t, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	fixture.PressMobileTab(app, "tab-settings")
	app.WaitFor("id:more-usage", 5*time.Second)
	show()
	// Of Claude's windows the 5-hour one has reset, so the 7-day one is used up furthest.
	app.WaitFor("id:settings-usage-claude >> text:38%", 3*time.Second)
	app.Screenshot("usage-kept-phone-settings")
	app.Press("id:more-usage")
	app.WaitFor("id:usage-modal >> id:screen-usage", 3*time.Second)
	show()
	app.WaitFor("id:usage-window-claude-five_hour >> text:Reset", 3*time.Second)
	app.WaitFor("id:usage-card-claude >> text:limiting how often usage can be read", 3*time.Second)
	app.WaitFor("id:usage-card-cursor >> text:Sign-in expired", 3*time.Second)
	app.Screenshot("usage-kept-phone")
}
