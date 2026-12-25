//go:build !js

package sessions

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// LeadSessionToolGroupsVisual covers the workspace and pull request tool groups in the session tools settings: both are listed between the existing groups and switch off in the daemon config.
func LeadSessionToolGroupsVisual(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "session-tools")
	app.WaitFor("id:settings-kaji-tools-switch", 3*time.Second)
	app.WaitFor("id:settings-tool-group-workspace", 3*time.Second)
	app.WaitFor("id:settings-tool-group-pull_requests", 3*time.Second)
	// The switches stay disabled until the daemon's config arrives with the Kaji tools on.
	app.WaitUntil(10*time.Second, func() bool { return app.Enabled("id:settings-tool-group-browser") })

	waitGroupOff := func(group string) {
		t.Helper()
		// WaitUntil runs what the app posts while it polls, which the write to the daemon can go through.
		app.WaitUntil(10*time.Second, func() bool { return !d.Config().KajiToolGroupEnabled(group) })
	}
	// The same state as the session tools settings screenshot on main: the browser group is off.
	app.Press("id:settings-tool-group-browser")
	waitGroupOff(protocol.KajiToolGroupBrowser)
	app.Settle()
	app.Screenshot("lead-session-orchestration/settings-tool-groups")

	app.Press("id:settings-tool-group-pull_requests")
	waitGroupOff(protocol.KajiToolGroupPullRequests)
	if !d.Config().KajiToolGroupEnabled(protocol.KajiToolGroupWorkspace) {
		t.Fatal("the workspace group should stay on")
	}
}
