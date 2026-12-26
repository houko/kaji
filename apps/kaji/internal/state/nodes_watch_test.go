package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// The daemons are asked at once and then every second while anything shows them, by one timer for all, and never while nothing does.
func TestNodesWatch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var s *AppState
	var first, second *core.Signal[bool]
	var page *core.Scope
	asked := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		first, second = core.NewSignal(cx, false), core.NewSignal(cx, false)
		page = cx.Child()
		s.Nodes.Watch(cx, first.Get)
		page.Run(func() { s.Nodes.Watch(page, second.Get) })
		// Every round writes the readings once, and with no daemon in reach nothing else does.
		cx.Effect(func() { s.Nodes.readings.Get(); asked++ })
		return core.View{}
	}, nsgotest.Idiom(core.IdiomPhone))
	asked = 0
	expect := func(want int, when string) {
		t.Helper()
		if asked != want {
			t.Fatalf("%s: the daemons were asked %d times, want %d", when, asked, want)
		}
		asked = 0
	}
	set := func(sig *core.Signal[bool], v bool) { sig.Set(v); app.Settle() }

	app.Advance(3 * time.Second)
	expect(0, "nothing shows them")
	set(first, true)
	expect(1, "one page shows")
	// The clock moves in display frames, so half a second keeps the rounds away from the edges.
	app.Advance(3500 * time.Millisecond)
	expect(3, "three seconds later")

	set(second, true)
	expect(0, "a second page joins the first")
	app.Advance(3 * time.Second)
	expect(3, "three seconds with two pages")
	set(first, false)
	app.Advance(2 * time.Second)
	expect(2, "the page that started the timer hides")

	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	asked = 0
	app.Advance(5 * time.Second)
	expect(0, "in the background")
	set(first, true)
	app.Advance(2 * time.Second)
	expect(0, "a page that shows in the background")
	set(first, false)
	app.SetEnvironment(core.Environment{})
	expect(1, "back in the app")
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleInactive})
	expect(0, "another window in front")
	app.Advance(1500 * time.Millisecond)
	expect(1, "still visible behind it")

	page.Dispose()
	app.Settle()
	app.Advance(5 * time.Second)
	expect(0, "the last page is gone")
	if s.Nodes.watch.watchers != 0 || s.Nodes.watch.stop != nil {
		t.Fatalf("the watch is not over: %+v", s.Nodes.watch)
	}
}

func TestNodesNode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var s *AppState
	var name string
	var known bool
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		cx.Effect(func() {
			var n Node
			n, known = s.Nodes.Node("b")
			name = n.Name
		})
		return core.View{}
	})
	for _, tc := range []struct {
		hosts []HostEntry
		want  string
	}{
		{[]HostEntry{{ID: "a", Name: "Studio"}, {ID: "b", Name: "Server"}}, "Server"},
		{[]HostEntry{{ID: "a", Name: "Studio"}, {ID: "b", Name: "Attic"}}, "Attic"},
		{[]HostEntry{{ID: "a", Name: "Studio"}}, ""},
	} {
		s.Hosts.Set(tc.hosts)
		app.Settle()
		if name != tc.want || known != (tc.want != "") {
			t.Errorf("Node = %q, %v, want %q", name, known, tc.want)
		}
	}
}

// Charts go on over a short pause and start over after a long one, while the last answer stays.
func TestNodesHistoryAfterPause(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var s *AppState
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{}
	})
	for _, pause := range []time.Duration{time.Second, time.Minute} {
		s.Nodes.readings.Set(map[string]nodeReading{"a": {outdated: true, cpu: []float64{1, 2}}})
		s.Nodes.watch.left = time.Now().Add(-pause)
		s.Nodes.resumeHistory()
		if r := s.Nodes.readings.GetUntracked()["a"]; (len(r.cpu) == 0) != (pause > nodesPause) || !r.outdated {
			t.Errorf("after %v: %+v", pause, r)
		}
	}
}
