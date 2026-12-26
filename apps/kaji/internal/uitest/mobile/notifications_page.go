//go:build !js

package mobile

import (
	"io"
	"net/http"
	"net/http/httptest"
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

// MobileNotificationsPage follows the bell on Control: the page asks for the permission, an event changes, the sound's settings lead back to it, and a webhook is added, gets a test push from the host and is removed again. The page then shows in Japanese on the narrowest phone in light colors.
func MobileNotificationsPage(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	got := make(chan string, 8)
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- r.URL.Path + " " + string(body)
	}))
	t.Cleanup(hook.Close)
	var st *state.AppState
	start := func(size core.Size, storage nsgotest.Option) *nsgotest.App {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
			return shell.Root{App: st}
		}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(core.IdiomPhone), storage)
		app.WaitFor("id:tab-bar", 8*time.Second)
		app.WaitUntil(8*time.Second, func() bool { return st.ConnStatus.GetUntracked() == "connected" })
		fixture.PressMobileTab(app, "tab-control")
		return app
	}
	open := func(app *nsgotest.App) {
		app.WaitFor("id:control-notifications", 5*time.Second)
		app.Press("id:control-notifications")
		app.WaitFor("id:notify-push-add", 5*time.Second)
		app.Settle()
	}

	// 1. The bell opens the page, which asks for the permission.
	app := start(core.Size{Width: 390, Height: 844}, fixture.EnglishStorage(nil))
	fits(t, app, 390, "id:home-host", "id:control-search", "id:control-notifications", "id:open-settings")
	app.Settle()
	app.Screenshot("notifications/control")
	open(app)
	if app.Exists("id:notify-allow") {
		app.Press("id:notify-allow")
		app.WaitForGone("id:notify-allow", 3*time.Second)
	}

	// 2. An event changes for this device.
	finished := state.NotificationEventKinds[len(state.NotificationEventKinds)-1]
	for _, kind := range state.NotificationEventKinds {
		if kind.ID == "session-finished" {
			finished = kind
		}
	}
	before := finished.Get(st.NotificationPreferences().Events)
	app.Press("id:notify-event-" + finished.ID)
	fixture.WaitState(t, app, 3*time.Second, func() bool { return finished.Get(st.NotificationPreferences().Events) != before })
	app.Settle()
	app.Screenshot("notifications/page")

	// 3. The sound is in the settings, and back leads here.
	app.ScrollIntoView("id:notify-more")
	app.Settle()
	app.Press("id:notify-more")
	app.WaitFor("id:settings-page-notifications", 5*time.Second)
	app.Settle()
	app.Back()
	app.WaitFor("id:notifications-page", 3*time.Second)

	// 4. An address without a scheme is refused before it is sent, and a right one is kept by the host.
	app.ScrollIntoView("id:notify-push-add")
	app.Settle()
	app.Press("id:notify-push-add")
	app.WaitFor("id:notify-push-address", 3*time.Second)
	app.Type("id:notify-push-name", "Harbor hook")
	app.Type("id:notify-push-address", strings.TrimPrefix(hook.URL, "http://"))
	app.Press("id:notify-push-save")
	app.WaitFor("id:notify-push-bad", 3*time.Second)
	app.Settle()
	app.Screenshot("notifications/add")
	app.Clear("id:notify-push-address")
	app.Type("id:notify-push-address", hook.URL+"/kaji")
	app.Press("id:notify-push-save")
	app.WaitForGone("id:notify-push-sheet", 10*time.Second)
	app.WaitFor("id:notify-push >> text:Harbor hook", 10*time.Second)

	// 5. The host sends the test push to it.
	app.ScrollIntoView("id:notify-push-test")
	app.Settle()
	app.Screenshot("notifications/push")
	app.Press("id:notify-push-test")
	app.WaitUntil(10*time.Second, func() bool { return len(got) > 0 })
	if body := <-got; !strings.HasPrefix(body, "/kaji ") || len(body) < len("/kaji {}") {
		t.Fatalf("the webhook got %q", body)
	}
	fixture.ExpireToasts(app)

	// 6. Removing it asks first.
	app.Press("label:Remove Harbor hook")
	app.WaitFor("id:notify-push-remove-confirm", 3*time.Second)
	app.Settle()
	app.Screenshot("notifications/remove")
	app.Press("id:notify-push-remove-confirm")
	app.WaitFor("id:notify-push-empty", 10*time.Second)
	if n := len(st.PushDevices.GetUntracked()); n != 0 {
		t.Fatalf("%d push devices are left", n)
	}
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitForGone("id:notifications-page", 3*time.Second)
	app.WaitFor("id:control-notifications", 3*time.Second)

	// 7. The narrowest phone, in the longest language and light colors.
	ja := start(core.Size{Width: 320, Height: 640}, fixture.EnglishStorage(map[string]string{"kaji.language": `{"version":0,"value":"ja"}`, "kaji.appearance": `{"version":0,"value":"light"}`}))
	fits(t, ja, 320, "id:home-host", "id:control-search", "id:control-notifications", "id:open-settings")
	ja.Settle()
	ja.Screenshot("notifications/ja-control")
	open(ja)
	ja.Screenshot("notifications/ja-page")
	for _, id := range []string{"notify-event-" + finished.ID, "notify-more", "notify-push-add"} {
		ja.ScrollIntoView("id:" + id)
		ja.Settle()
		fits(t, ja, 320, "id:"+id)
	}
	ja.Screenshot("notifications/ja-push")
}
