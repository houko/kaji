//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startUsageApp starts an app connected to a daemon that finds no sign-in of any provider, once the first reading of usage is in. It returns the address of a second such daemon.
func startUsageApp(t *testing.T, build func(cx *core.Scope, s *AppState)) (*nsgotest.App, *AppState, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", home)
	for _, k := range []string{"OPENAI_API_KEY", "CURSOR_ACCESS_TOKEN", "CURSOR_TOKEN", "KIMI_TOKEN", "KIMI_API_KEY", "OPENCODE_API_KEY", "OPENCODE_GO_API_KEY", "OPENROUTER_API_KEY", "GROK_API_KEY", "XAI_API_KEY", "MINIMAX_API_KEY", "ZAI_API_KEY", "Z_AI_API_KEY", "GLM_API_KEY"} {
		t.Setenv(k, "")
	}
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	var urls []string
	for range 2 {
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		urls = append(urls, d.WSURL())
	}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: urls[0], SkipFirstRun: true})
		build(cx, s)
		return core.View{}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	app.WaitUntil(15*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && len(s.UsageSnapshots.GetUntracked()) > 0 && !s.UsageRefreshing()
	})
	return app, s, urls[1]
}

func usageResettingAt(reset time.Time) []protocol.UsageSnapshot {
	return []protocol.UsageSnapshot{{Provider: "claude", Label: "Claude Code", Status: "ok", Metrics: []protocol.UsageMetric{
		{ID: "five_hour", UsedPercent: 97, ResetAt: reset.UTC().Format(time.RFC3339), DurationSeconds: 5 * 3600, Summary: true},
	}}}
}

// Usage is read again by itself only after a pinned window reset or on coming back to the app after a while, and never in the background.
func TestKeepUsageFresh(t *testing.T) {
	var minute *core.Signal[time.Time]
	app, s, _ := startUsageApp(t, func(cx *core.Scope, s *AppState) {
		minute = core.NewSignal(cx, cx.Now())
		s.KeepUsageFresh(cx, minute)
	})
	pass := func(d time.Duration) {
		app.FastForward(d)
		minute.Set(s.Scope.Now())
		app.Settle()
	}
	leave := func() { app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground}) }
	comeBack := func() { app.SetEnvironment(core.Environment{}) }
	// expect fails unless usage was asked for this often since the last call, and waits for the answers.
	seen := s.usageAsked.Load()
	expect := func(times int64, when string) {
		t.Helper()
		if got := s.usageAsked.Load() - seen; got != times {
			t.Fatalf("%s: usage was asked for %d times, want %d", when, got, times)
		}
		app.WaitUntil(15*time.Second, func() bool { return !s.UsageRefreshing() })
		seen = s.usageAsked.Load()
	}

	reset := s.Scope.Now().Add(10 * time.Minute)
	s.UsageSnapshots.Set(usageResettingAt(reset))
	pass(9 * time.Minute)
	expect(0, "before the reset")
	pass(70 * time.Second)
	expect(0, "right at the reset, when the provider may still report the old window")
	pass(time.Minute)
	expect(1, "after the reset")
	s.UsageSnapshots.Set(usageResettingAt(reset))
	pass(10 * time.Minute)
	expect(0, "after a reading that followed the reset")

	s.UsageSnapshots.Set(usageResettingAt(s.Scope.Now().Add(5 * time.Minute)))
	leave()
	pass(20 * time.Minute)
	expect(0, "in the background, though a window reset")
	comeBack()
	expect(1, "back after 20 minutes")

	later := s.Scope.Now().Add(24 * time.Hour)
	s.UsageSnapshots.Set(usageResettingAt(later))
	leave()
	pass(time.Minute)
	comeBack()
	expect(0, "back after a minute")
	leave()
	pass(6 * time.Minute)
	// A running session moves the time of its snapshot, not that of the whole reading.
	pushed := usageResettingAt(later)[0]
	pushed.FetchedAt = s.Scope.Now()
	s.UpsertUsageSnapshot(pushed)
	comeBack()
	expect(1, "back after a while, with a window a session just reported")
}

// The usage of one computer's accounts is not shown for another.
func TestUsageFollowsTheHost(t *testing.T) {
	app, s, other := startUsageApp(t, func(*core.Scope, *AppState) {})
	s.UsageSnapshots.Set(usageResettingAt(s.Scope.Now().Add(time.Hour)))
	s.ConnectHost(HostEntry{ID: "other", Name: "Other", URL: other})
	app.WaitUntil(15*time.Second, func() bool {
		return s.ActiveHostID.GetUntracked() == "other" && s.ConnStatus.GetUntracked() == "connected"
	})
	if pinned := s.PinnedUsage(); len(pinned) != 0 {
		t.Fatalf("the other computer shows %+v", pinned)
	}
}
