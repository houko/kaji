//go:build !js

package main

import (
	"testing"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// TestKajiLeadAgentToolGroupsVisual covers the workspace and pull request tool groups in the agent tools settings: both are listed between the existing groups and switch off in the daemon config.
func TestKajiLeadAgentToolGroupsVisual(t *testing.T) {
	app, d := startTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-screen", 3*time.Second)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-hosts")
	app.WaitFor("id:settings-kaji-tools-switch", 3*time.Second)
	app.WaitFor("id:settings-tool-group-workspace", 3*time.Second)
	app.WaitFor("id:settings-tool-group-pull_requests", 3*time.Second)
	app.WaitFor("text:Workspaces, scripts and terminals", 3*time.Second)

	waitGroupOff := func(group string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for d.Config().KajiToolGroupEnabled(group) {
			if time.Now().After(deadline) {
				t.Fatalf("%s tool group was not disabled in the daemon config", group)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	// The same state as the agent tools settings screenshot on main: the browser group is off.
	app.Press("id:settings-tool-group-browser")
	waitGroupOff(protocol.KajiToolGroupBrowser)
	app.Settle()
	app.Screenshot("lead-agent-orchestration/settings-tool-groups")

	app.Press("id:settings-tool-group-pull_requests")
	waitGroupOff(protocol.KajiToolGroupPullRequests)
	if !d.Config().KajiToolGroupEnabled(protocol.KajiToolGroupWorkspace) {
		t.Fatal("the workspace group should stay on")
	}
}
