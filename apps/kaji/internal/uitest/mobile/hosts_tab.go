//go:build !js

package mobile

import (
	"context"
	"strings"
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

// hostsLinks are the computers the current one of startHostsTab links to.
type hostsLinks struct{ build, gone string }

// startHostsTab runs a phone on a daemon with two sessions that links to a second one, which is short of memory, and to a third that is gone.
func startHostsTab(t *testing.T, width, height core.Points, options state.BootOptions, stored map[string]string) (*nsgotest.App, *state.AppState, hostsLinks) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	start := func(cpu, load float64, free uint64) *server.Daemon {
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", MachineLoad: func() protocol.MachineStatus {
			total, free := uint64(32<<30), free<<30
			return protocol.MachineStatus{Cores: 8, CPUBusyPercent: &cpu, Load1: &load, MemoryTotal: &total, MemoryAvailable: &free}
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}
	local, build := start(12, 1.2, 20), start(40, 3.5, 1)
	cl := fixture.DialTestDaemon(t, local)
	for _, title := range []string{"Fix the login", "Write the changelog"} {
		if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: "Run shell verification with permission"}); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, url string) string {
		l, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: name, URL: url})
		if err != nil {
			t.Fatal(err)
		}
		return l.ID
	}
	links := hostsLinks{build: link("Build Server", build.WSURL()), gone: link("Old Laptop", "ws://127.0.0.1:1/ws")}
	options.DaemonURL, options.SkipFirstRun = local.WSURL(), true
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, options)
		return shell.Root{App: st}
	}, nsgotest.Size(width, height), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(stored))
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:tab-bar") && app.Enabled("id:compose-key")
	})
	return app, st, links
}

// hostSays waits until the label of selector has want, moving the clock to the next readings.
func hostSays(t *testing.T, app *nsgotest.App, selector, want string) {
	t.Helper()
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists(selector) && strings.Contains(app.Find(selector).Props.Label+app.Find(selector).Text, want)
	})
}

// hostReads waits until each of the three readings under prefix has a number.
func hostReads(app *nsgotest.App, prefix string) {
	for _, reading := range []string{"cpu", "memory", "load"} {
		app.WaitUntil(20*time.Second, func() bool {
			app.Advance(time.Second)
			return app.Exists(prefix+reading) && strings.ContainsAny(app.Find(prefix+reading).Props.Label, "0123456789")
		})
	}
}

// MobileHostsTab opens the Hosts tab of a phone whose computer links to two others: the current one stands first with live readings, its page has the last minute and starts a session, and a linked one offers neither a session nor settings.
func MobileHostsTab(t *testing.T) {
	for _, tc := range []struct {
		appearance string
		width      core.Points
	}{{"dark", 390}, {"light", 320}} {
		t.Run(tc.appearance, func(t *testing.T) {
			app, st, links := startHostsTab(t, tc.width, 844, state.BootOptions{InitialAppearance: tc.appearance}, nil)
			current := core.Untracked(st.Scope, st.ActiveHostID.Get)
			card := func(id string) string { return "id:host-card-" + id }
			shot := func(name string) {
				app.Settle()
				app.Screenshot("hosts-tab/" + name + "-" + tc.appearance)
			}
			fixture.PressMobileTab(app, "tab-hosts")
			fixture.TabSelected(t, app, "tab-hosts")

			// 1. The current computer is first and says so, and the one out of reach is a short card.
			hostSays(t, app, "id:hosts-online", "2 of 3 online")
			hostReads(app, card(current)+"-")
			hostReads(app, card(links.build)+"-")
			hostSays(t, app, card(current), "Current host")
			hostSays(t, app, card(current), "2 sessions")
			hostSays(t, app, card(links.build), "Linked by")
			hostSays(t, app, card(links.gone), "Offline")
			hostSays(t, app, card(links.build), "No automatic tasks: no memory left below")
			if app.Exists(card(links.gone) + "-cpu") {
				t.Error("a computer out of reach shows a load")
			}
			frame := func(sel string) core.Bounds { return app.Find(sel).WindowFrame() }
			if frame(card(current)).Origin.Y >= frame(card(links.build)).Origin.Y || frame(card(links.gone)).Size.Height >= frame(card(current)).Size.Height {
				t.Errorf("the cards stand at %v, %v and %v", frame(card(current)), frame(card(links.build)), frame(card(links.gone)))
			}
			fits(t, app, tc.width, card(current), card(links.build), card(links.gone), "id:tab-bar >> id:tab-hosts")
			shot("list")
			app.ScrollIntoView("id:hosts-tab-add")
			fits(t, app, tc.width, "id:hosts-tab-add")
			app.PullToRefresh("id:hosts-list")
			app.ScrollTo("id:hosts-list", core.Point{})
			app.Settle()

			// 2. Its page has the readings large, and the session starts on it.
			app.Press(card(current))
			app.WaitFor("id:host-page", 3*time.Second)
			hostSays(t, app, "id:host-status", "")
			hostReads(app, "id:host-chart-")
			for range 3 {
				app.Advance(time.Second)
				app.Settle()
			}
			fits(t, app, tc.width, "id:host-start", "id:host-settings", "id:btn-mobile-back")
			for _, sel := range []string{"id:host-switch", "id:host-reconnect", "id:host-gone"} {
				if app.Exists(sel) {
					t.Errorf("the page of the current computer has %s", sel)
				}
			}
			shot("page")
			app.ScrollIntoView("id:host-tasks-queued")
			hostSays(t, app, "id:host-tasks-running", "of 8 sessions")
			shot("page-tasks")
			app.ScrollIntoView("id:host-terminals")
			shot("page-work")
			app.ScrollTo("id:host-page-list", core.Point{})
			app.Settle()
			app.Press("id:host-start")
			app.WaitUntil(5*time.Second, func() bool { return core.Untracked(st.Scope, st.Shell.ComposeOpen.Get) })
			app.Settle()
			app.Back()
			app.WaitUntil(5*time.Second, func() bool { return !core.Untracked(st.Scope, st.Shell.ComposeOpen.Get) })

			// 3. The gear opens how it is connected, and back leads through the page to the tab.
			app.Press("id:host-settings")
			app.WaitForGone("id:host-page >> id:host-start", 5*time.Second)
			app.Back()
			app.WaitFor("id:host-start", 5*time.Second)
			app.Back()
			app.WaitFor("id:tab-bar", 5*time.Second)
			fixture.TabSelected(t, app, "tab-hosts")

			// 4. The app cannot work on a linked computer, so its page only tells.
			app.Press(card(links.build))
			app.WaitFor("id:host-page", 3*time.Second)
			hostReads(app, "id:host-chart-")
			for _, sel := range []string{"id:host-start", "id:host-switch", "id:host-settings"} {
				if app.Exists(sel) {
					t.Errorf("the page of a linked computer has %s", sel)
				}
			}
			shot("linked")
			app.Back()
			app.WaitFor("id:tab-bar", 5*time.Second)
			app.Press(card(links.gone))
			app.WaitFor("id:host-page", 3*time.Second)
			if app.Exists("id:host-chart-cpu") {
				t.Error("the page of a computer out of reach shows a load")
			}
			shot("offline")
		})
	}
}

// MobileHostSwitch leaves the current computer for another paired one from its page, and tells of one that is removed while its page shows.
func MobileHostSwitch(t *testing.T) {
	app, st, _ := startHostsTab(t, 390, 844, state.BootOptions{}, nil)
	studio, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { studio.Close() })
	pair := func(hosts ...state.HostEntry) {
		app.Post(func() { st.Hosts.Set(append(append([]state.HostEntry(nil), st.Hosts.GetUntracked()...), hosts...)) })
		app.Settle()
	}
	pair(state.HostEntry{ID: "studio", Name: "Studio", URL: studio.WSURL()}, state.HostEntry{ID: "attic", Name: "Attic", URL: "ws://127.0.0.1:1/ws"})
	fixture.PressMobileTab(app, "tab-hosts")
	app.WaitFor("id:host-card-attic", 5*time.Second)
	app.ScrollIntoView("id:host-card-attic")
	app.Press("id:host-card-attic")
	app.WaitFor("id:host-switch", 5*time.Second)
	app.Settle()
	app.Screenshot("hosts-tab/other")
	app.Post(func() {
		hosts := st.Hosts.GetUntracked()
		st.Hosts.Set(append([]state.HostEntry(nil), hosts[:len(hosts)-1]...))
	})
	app.WaitFor("id:host-gone", 5*time.Second)
	app.Screenshot("hosts-tab/gone")
	app.Back()
	app.WaitFor("id:tab-bar", 5*time.Second)

	app.ScrollIntoView("id:host-card-studio")
	app.Press("id:host-card-studio")
	app.WaitFor("id:host-switch", 5*time.Second)
	app.Press("id:host-switch")
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return core.Untracked(st.Scope, func() bool { return st.ActiveHostID.Get() == "studio" && st.ConnStatus.Get() == "connected" })
	})
}
