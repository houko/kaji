//go:build !js

package mobile

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// MobileLiveActivitySettings covers the Live Activity's two switches: they stand beside the notification settings, approving from the Lock Screen starts off and needs the activity, both need notifications, and the settings search finds them.
func MobileLiveActivitySettings(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true, InitialAppearance: "light"})
		return shell.Root{App: st}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil), nsgotest.LiveActivities(true))
	fixture.PressMobileTab(app, "tab-settings")
	fixture.SelectSettingsSection(app, state.SettingsNotifications)
	app.WaitFor("id:settings-page-"+state.SettingsNotifications, 3*time.Second)
	app.ScrollIntoView("id:settings-live-approvals")
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("settings/phone-live-activity")
	app.Post(func() { _ = st.AppearancePref.Set("dark") })
	app.Settle()
	app.Screenshot("settings/phone-live-activity-dark")

	app.WaitFor("text:"+locales.In("en").LiveApprovalsDetail(), 3*time.Second)

	on := func() (activity, approvals bool) {
		app.Settle()
		return fixture.ReadState(app, st.Live.Enabled.GetUntracked), fixture.ReadState(app, st.Live.Approvals.GetUntracked)
	}
	if activity, approvals := on(); !activity || approvals {
		t.Fatalf("the switches start as %v and %v, want the activity on and approving off", activity, approvals)
	}
	app.Press("id:settings-live-approvals")
	if _, approvals := on(); !approvals {
		t.Fatal("the approvals switch did not turn on")
	}
	app.Press("id:settings-live-activity")
	if activity, _ := on(); activity || app.Enabled("id:settings-live-approvals") {
		t.Fatal("approving stays available without the activity")
	}
	app.ScrollIntoView("id:settings-notify-enabled")
	app.Press("id:settings-notify-enabled")
	app.Settle()
	if app.Enabled("id:settings-live-activity") {
		t.Fatal("the activity stays available while notifications are paused")
	}

	app.Back()
	app.WaitFor("id:settings-search-toggle", 3*time.Second)
	app.Press("id:settings-search-toggle")
	app.Type("id:settings-search", "dynamic island")
	app.WaitFor("id:settings-result-notifications.live-activity", 3*time.Second)
}
