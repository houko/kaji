//go:build !js

package mobile

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startHostPage mounts a page of a phone that has paired hosts and is connected to none.
func startHostPage(t *testing.T, hosts []state.HostEntry, page func(*core.Scope, *state.AppState) core.Node) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.CompactLayout.Set(true)
		s.Hosts.Set(hosts)
		return core.View{Style: phone.Fill, Children: []core.Node{page(cx, s)}}
	}, nsgotest.Size(320, 700), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()
	return app, s
}

// The current computer leads whatever its place in the list, and the others keep theirs.
func TestHostOrder(t *testing.T) {
	nodes := []state.Node{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	for current, want := range map[string]string{"": "abc", "a": "abc", "b": "bac", "c": "cab", "gone": "abc"} {
		got := ""
		for _, n := range hostOrder(nodes, current) {
			got += n.ID
		}
		if got != want {
			t.Errorf("with %q current the order is %s, not %s", current, got, want)
		}
	}
	if nodes[0].ID != "a" || nodes[1].ID != "b" || nodes[2].ID != "c" {
		t.Errorf("the order changed the list itself: %v", nodes)
	}
}

func TestHostOnline(t *testing.T) {
	for _, tc := range []struct {
		node state.Node
		want bool
	}{
		{state.Node{Phase: state.NodeActive}, true},
		{state.Node{Phase: state.NodeDraining}, true},
		{state.Node{Phase: state.NodeChecking}, false},
		{state.Node{Phase: state.NodeOffline}, false},
		{state.Node{Phase: state.NodeFailed}, false},
		// It answered, and only its update went wrong.
		{state.Node{Phase: state.NodeFailed, Status: &protocol.DaemonStatus{}}, true},
	} {
		if got := hostOnline(tc.node); got != tc.want {
			t.Errorf("%s with status %v counts as online: %v", tc.node.Phase, tc.node.Status != nil, got)
		}
	}
}

func TestLoadTone(t *testing.T) {
	for _, tc := range []struct {
		cpu  []float64
		want phone.LoadTone
	}{{nil, phone.LoadCalm}, {[]float64{99, 20}, phone.LoadCalm}, {[]float64{75}, phone.LoadHigh}, {[]float64{90}, phone.LoadCritical}} {
		if got := loadTones[hostview.CPU(state.Node{CPU: tc.cpu}).Level()]; got != tc.want {
			t.Errorf("CPU %v has tone %v, not %v", tc.cpu, got, tc.want)
		}
	}
}

// A phone without a computer says what to do, and the same row stays at the end of the list later.
func TestHostsTabWithoutHosts(t *testing.T) {
	app, s := startHostPage(t, nil, hostsTab)
	if !app.Exists("id:hosts-empty") || app.Exists("id:hosts-online") {
		t.Fatal("the tab without computers does not say so")
	}
	app.Press("id:hosts-tab-add")
	if !core.Untracked(s.Scope, s.AddHostOpen.Get) {
		t.Fatal("the button does not add a computer")
	}
	app.Post(func() { s.Hosts.Set([]state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}) })
	app.Settle()
	if app.Exists("id:hosts-empty") || !app.Exists("id:host-card-a") || !app.Exists("id:hosts-tab-add") {
		t.Fatal("the tab does not follow the list of computers")
	}
}

// The page of a computer that is removed while it shows says so, and offers nothing that would fail.
func TestHostPageOfRemovedHost(t *testing.T) {
	app, s := startHostPage(t, []state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}, func(cx *core.Scope, s *state.AppState) core.Node {
		return hostPage(cx, s, "a")
	})
	app.Post(func() { s.Shell.OpenPhoneDetail(state.PhoneHost, "a") })
	app.Settle()
	if !app.Exists("id:host-switch") || !app.Exists("id:host-settings") {
		t.Fatal("the page of another paired computer does not offer to go to it")
	}
	app.Post(func() { s.Hosts.Set(nil) })
	app.Settle()
	if !app.Exists("id:host-gone") || app.Exists("id:host-switch") || app.Exists("id:host-settings") {
		t.Fatal("the page does not say that its computer is gone")
	}
	if !app.Exists("id:host-page >> text:studio") {
		t.Fatal("the page forgot the name of its computer")
	}
}
