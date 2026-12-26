package mobile

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	mobilepages "github.com/yldm-ai/kaji/apps/kaji/internal/ui/mobile/pages"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startPhone mounts one page of a phone that is connected to a host.
func startPhone(t *testing.T, page func(*core.Scope, *state.AppState) core.Node, opts ...nsgotest.Option) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		cx.Effect(func() {
			if s.ConnStatus.Get() != "connected" {
				cx.Untrack(func() { s.ConnStatus.Set("connected") })
			}
		})
		ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto})
		s.CompactLayout.Set(true)
		s.Hosts.Set([]state.HostEntry{{ID: s.ActiveHostID.Get(), Name: "Mac Studio", URL: "ws://127.0.0.1:1"}})
		s.PushDevices.Set([]protocol.PushDevice{{Token: "webhook-aa", Platform: "webhook", DeviceName: "Family ntfy", EndpointURL: "https://ntfy.sh/kaji-secret"}})
		return core.View{Style: phone.Fill, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node { return page(cx, s) })}}
	}, append([]nsgotest.Option{nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone)}, opts...)...)
	app.Settle()
	return app, s
}

// resume has the user come back to the app from another one.
func resume(app *nsgotest.App) {
	env := core.Environment{Lifecycle: core.LifecycleBackground}
	app.SetEnvironment(env)
	app.Settle()
	env.Lifecycle = core.LifecycleActive
	app.SetEnvironment(env)
	app.Settle()
}

func TestNotifyState(t *testing.T) {
	app, s := startPhone(t, notificationsPage)
	want := func(what, shown string, hidden ...string) {
		t.Helper()
		if !app.Exists("id:notify-state") || shown != "" && !app.Exists("id:"+shown) {
			t.Fatalf("%s: no %s", what, shown)
		}
		for _, id := range hidden {
			if app.Exists("id:" + id) {
				t.Fatalf("%s: shows %s", what, id)
			}
		}
	}

	// 1. The system has not asked yet, and does so from here.
	want("not asked", "notify-allow", "notify-test", "notify-resume")
	app.Press("id:notify-allow")
	app.Settle()
	want("allowed", "notify-test", "notify-allow")

	// 2. The test says whether the system took it.
	app.Press("id:notify-test")
	app.WaitFor("id:notify-tested", 3*time.Second)
	if len(app.Notifications) != 1 {
		t.Fatalf("%d notifications posted, want 1", len(app.Notifications))
	}

	// 3. Paused, the events keep their values and cannot change until it is turned on again.
	kind := "id:notify-event-" + state.NotificationEventKinds[0].ID
	s.UpdateNotifications(func(p *protocol.NotificationPreferences) { p.Enabled = false })
	app.Settle()
	want("paused", "notify-resume", "notify-test")
	if app.Enabled(kind) {
		t.Fatal("an event can change while everything is paused")
	}
	app.Press("id:notify-resume")
	app.Settle()
	want("resumed", "notify-test", "notify-resume")
	if !s.NotificationPreferences().Enabled || !app.Enabled(kind) {
		t.Fatal("still paused")
	}
	before := state.NotificationEventKinds[0].Get(s.NotificationPreferences().Events)
	app.Press(kind)
	if state.NotificationEventKinds[0].Get(s.NotificationPreferences().Events) == before {
		t.Fatal("the switch does not change its event")
	}

	// 4. The user takes the permission back in the system settings, and comes back.
	app.NotificationPermission = core.NotificationsDenied
	resume(app)
	want("denied", "", "notify-test", "notify-allow", "notify-resume")
	app.NotificationPermission = core.NotificationsUnavailable
	resume(app)
	want("unavailable", "", "notify-test", "notify-allow", "notify-resume", "notify-settings")
}

// The page fits the narrowest phone in every language, with very large text too.
func TestNotifyFits(t *testing.T) {
	for _, locale := range []string{"en", "ja", "zh-Hans"} {
		for _, scale := range []float32{1, 1.6} {
			app, _ := startPhone(t, func(cx *core.Scope, s *state.AppState) core.Node {
				cx.SetLocale(locale)
				return notificationsPage(cx, s)
			}, nsgotest.Size(320, 640), nsgotest.Environment(core.Environment{Locale: locale, FontScale: scale}))
			app.Press("id:notify-allow")
			app.Settle()
			remove := "notify-push-remove-" + pushID(protocol.PushDevice{Token: "webhook-aa"})
			for _, id := range []string{"notify-test", "notify-event-" + state.NotificationEventKinds[0].ID, "notify-more", remove, "notify-push-add", "notify-push-test"} {
				app.ScrollIntoView("id:" + id)
				app.Settle()
				if f := app.Find("id:" + id).WindowFrame(); f.Size.Width < phone.Target || f.Size.Height < phone.Target || f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320.5 {
					t.Errorf("%s at %v: %s is clipped or too small: %v", locale, scale, id, f)
				}
			}
			if f := app.Find("id:notify-test").WindowFrame(); f.Origin.X+f.Size.Width > 320-2*phone.Inset+.5 {
				t.Errorf("%s at %v: the button leaves its card: %v", locale, scale, f)
			}
		}
	}
}

func TestNotifyPush(t *testing.T) {
	app, s := startPhone(t, notificationsPage)
	app.ScrollIntoView("id:notify-push-add")
	app.Settle()
	app.Press("id:notify-push-add")
	app.WaitFor("id:notify-push-address", 3*time.Second)
	if app.Enabled("id:notify-push-save") {
		t.Fatal("an empty address can be sent")
	}
	app.Type("id:notify-push-address", "ntfy.sh/x")
	if app.Exists("id:notify-push-bad") {
		t.Fatal("the address is called bad while it is typed")
	}
	app.Press("id:notify-push-save")
	app.WaitFor("id:notify-push-bad", 3*time.Second)
	app.Clear("id:notify-push-address")
	app.Type("id:notify-push-address", "https://ntfy.sh/x")
	app.WaitForGone("id:notify-push-bad", 3*time.Second)

	// No daemon answers here, and a list that could not be read is not called empty.
	s.PushDevices.Set(nil)
	app.Settle()
	if app.Exists("id:notify-push-test") || app.Exists("id:notify-push-empty") || !app.Exists("id:notify-push-unread") {
		t.Fatal("the page does not say that it could not read the push devices")
	}
}

func TestPushSheet(t *testing.T) {
	var s *pushSheet
	nsgotest.Start(t, func(cx *core.Scope) core.Node { s = newPushSheet(cx); return core.View{} })
	var answer func(error)
	send := func() { s.send(func(done func(error)) { answer = done }) }
	s.show()
	send()
	if !s.busy.Get() {
		t.Fatal("not busy while the host answers")
	}
	answer(errors.New("no room"))
	if !s.open.Get() || s.busy.Get() || s.failed.Get() != "no room" {
		t.Fatal("the sheet does not stay open with the reason")
	}
	// The answer to a sheet that was closed must not close the next one.
	send()
	late := answer
	s.close()
	s.show()
	late(nil)
	if !s.open.Get() {
		t.Fatal("a late answer closed another sheet")
	}
	send()
	answer(nil)
	if s.open.Get() {
		t.Fatal("still open once the host has taken it")
	}
}

func TestPushDetail(t *testing.T) {
	for _, c := range []struct {
		d    protocol.PushDevice
		want string
	}{
		{protocol.PushDevice{Platform: "webhook", DeviceName: "Home", EndpointURL: "https://ntfy.sh/kaji-secret"}, "ntfy.sh · Webhook"},
		{protocol.PushDevice{Platform: "ios", DeviceName: "Phone"}, "iOS"},
		{protocol.PushDevice{Platform: "toaster", DeviceName: "Kitchen"}, "toaster"},
	} {
		if got := pushDetail(c.d); got != c.want {
			t.Errorf("%+v: %q, want %q", c.d, got, c.want)
		}
	}
	if id := pushID(protocol.PushDevice{Token: "webhook-aa"}); strings.Contains(id, "webhook") || id == pushID(protocol.PushDevice{Token: "webhook-ab"}) {
		t.Errorf("test id %q", id)
	}
}

// Control's bell says when this device keeps silent, and a host in trouble stands between the decisions and the conversations.
func TestControlBellAndPressure(t *testing.T) {
	app, s := startPhone(t, func(cx *core.Scope, s *state.AppState) core.Node {
		s.Workspaces.Set([]protocol.Workspace{{ID: "a", Title: "Fix auth"}, {ID: "b", Title: "Relay"}})
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "sa", WorkspaceID: "a", Provider: "claude", Status: protocol.SessionStatusIdle, UpdatedAt: time.Now(), PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p", ToolName: "Bash"}}},
			{ID: "sb", WorkspaceID: "b", Provider: "claude", Status: protocol.SessionStatusIdle, UpdatedAt: time.Now()},
		})
		s.Resources.Pressure.Set(&protocol.HostPressure{Kind: protocol.PressureMemory, Heaviest: []protocol.ResourceUsage{{ID: "x", Kind: "terminal", Name: "npm run dev", MemoryBytes: 6 << 30}}})
		return mobilepages.PhoneControl(cx, s, nil)
	}, nsgotest.Size(320, 640))
	silent := app.Find("id:control-notifications").Props.Label
	app.NotificationPermission = core.NotificationsGranted
	resume(app)
	told := app.Find("id:control-notifications").Props.Label
	if told == "" || silent == told || !strings.HasPrefix(silent, told) {
		t.Fatalf("the bell says %q while silent and %q otherwise", silent, told)
	}
	// A device without notifications has nothing to turn on, so the bell does not ask for it.
	app.NotificationPermission = core.NotificationsUnavailable
	resume(app)
	if got := app.Find("id:control-notifications").Props.Label; got != told {
		t.Fatalf("the bell says %q on a device without notifications", got)
	}

	y := func(sel string) core.Points { return app.Find(sel).WindowFrame().Origin.Y }
	pressure, row := y("text:npm run dev"), y("id:control-row-workspace:b")
	if card := y("text:Fix auth"); card >= pressure || pressure >= row {
		t.Fatalf("card at %v, pressure at %v, row at %v", card, pressure, row)
	}

	app.Press("id:control-notifications")
	if top := s.Shell.PhoneTop(); top.Page != state.PhoneNotifications {
		t.Fatalf("the bell opened %q", top.Page)
	}
}
