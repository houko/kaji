//go:build !js

package settings

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoUsageHistory is a month of made-up turns, quiet on weekends.
func demoUsageHistory(starts []time.Time) *state.UsageHistoryView {
	since := starts[0].AddDate(0, 0, -20)
	v := &state.UsageHistoryView{Starts: starts, History: protocol.UsageHistory{Since: &since}}
	for i, at := range starts {
		if d := at.Weekday(); d == time.Saturday || d == time.Sunday {
			continue
		}
		wave := int64(40 + 13*(i*7%11))
		v.History.Rows = append(v.History.Rows,
			protocol.UsageHistoryRow{Start: at, Provider: "claude", Model: "claude-opus-5-6", ProjectID: "p1", Project: "payments-api", Turns: 6, InputTokens: wave * 9_000, CachedInputTokens: wave * 210_000, OutputTokens: wave * 1_100, CostUSD: float64(wave) * .13},
			protocol.UsageHistoryRow{Start: at, Provider: "codex", ProjectID: "p2", Project: "storefront", Turns: 4, InputTokens: wave * 3_500, CachedInputTokens: wave * 95_000, OutputTokens: wave * 420},
		)
		if i%3 == 0 {
			v.History.Rows = append(v.History.Rows, protocol.UsageHistoryRow{Start: at, Provider: "claude", Model: "claude-haiku-5-5", Turns: 2, InputTokens: wave * 900, CachedInputTokens: wave * 8_000, OutputTokens: wave * 150, CostUSD: float64(wave) * .004})
		}
	}
	return v
}

// UsageHistory covers the History tab of the Usage window: a finished turn shows by model and by project, the period changes the number of bars, and a bar says its day.
func UsageHistory(t *testing.T) {
	isolateUsageSources(t)
	d := fixture.StartTestDaemon(t)
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	// The app's state belongs to its own goroutine on a target, so a condition asks there and gets the answer on a later look.
	holds := func(cond func() bool) func() bool {
		var ok atomic.Bool
		return func() bool {
			app.Post(func() { ok.Store(cond()) })
			return ok.Load()
		}
	}
	var project atomic.Value
	app.WaitUntil(30*time.Second, holds(func() bool {
		sessions, projects := st.Sessions.Get(), st.Projects.Get()
		if len(sessions) == 0 || sessions[0].Status != protocol.SessionStatusIdle || sessions[0].Usage == nil || len(projects) == 0 {
			return false
		}
		project.Store(projects[0].Name)
		return true
	}))

	fixture.OpenUsage(app)
	app.Press("id:usage-tab-history")
	app.WaitFor("id:usage-history-row", 5*time.Second)
	if n := len(app.Query("id:usage-history-row")); n != 1 {
		t.Fatalf("%d models after one turn, want 1", n)
	}
	today := "id:usage-history-day-" + time.Now().Format(time.DateOnly)
	if got := app.Find(today).WindowFrame().Size.Height; got < 100 {
		t.Fatalf("a day takes the pointer over %v points of the chart, want its whole height", got)
	}
	app.Hover(today)
	// The tooltip's delay runs on the test clock, which a target moves only here.
	app.Advance(time.Second)
	app.WaitFor("text:/ · .* Tokens/", 3*time.Second)
	app.HoverOut()
	app.Press("id:usage-history-by-project")
	app.WaitFor("id:usage-history-row >> text:"+project.Load().(string), 3*time.Second)
	bars := func(want int) {
		t.Helper()
		app.WaitUntil(5*time.Second, holds(func() bool { return len(st.Resources.History.View.Get().Starts) == want }))
		app.Settle()
	}
	bars(30)
	app.Press("id:usage-history-days-7")
	bars(7)
	app.WaitForGone("id:usage-history-day-"+time.Now().AddDate(0, 0, -20).Format(time.DateOnly), 3*time.Second)
	app.Press("id:usage-history-days-30")
	bars(30)

	app.Post(func() {
		st.Resources.History.View.Set(demoUsageHistory(protocol.UsageHistoryDays(time.Now(), 30)))
		st.Resources.History.By.Set(state.UsageByModel)
	})
	app.WaitUntil(3*time.Second, func() bool { return len(app.Query("id:usage-history-row")) == 3 })
	fixture.ExpireToasts(app)
	app.Screenshot("usage-history/after")
}
