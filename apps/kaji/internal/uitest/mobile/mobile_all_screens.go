//go:build !js

package mobile

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// MobileAllScreensVisualAcceptance interactively walks every primary
// and secondary screen, sheet, and dialog on a 390x844 phone viewport to verify
// compact responsive layouts and navigation flows.
func MobileAllScreensVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))

	// Start a demo workspace so Projects, Fleet, Spaces, and the workspace's tools have real data.
	fixture.StartPhoneDemo(app)
	app.WaitFor("id:mobile-workspace-header", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 8*time.Second)
	app.Settle()

	// 1. The page of who does the work, and the workspace's tools it opens: commits and scripts.
	app.Press("id:thread-contact")
	app.WaitFor("id:phone-contact", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/15b-workspace-contact")
	app.ScrollIntoView("id:contact-pane-git")
	app.Press("id:contact-pane-git")
	app.WaitFor("id:phone-pane-git", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/16-workspace-git")
	app.Back()
	app.WaitForGone("id:phone-pane-git", 3*time.Second)

	app.ScrollIntoView("id:contact-pane-scripts")
	app.Press("id:contact-pane-scripts")
	app.WaitFor("id:phone-pane-scripts", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/18-workspace-scripts")
	app.Back()
	app.WaitForGone("id:phone-pane-scripts", 3*time.Second)

	// Find, back in the conversation, and from there to the tab it was opened from.
	app.WaitFor("id:contact-find", 3*time.Second)
	app.Press("id:contact-find")
	app.WaitFor("id:thread-find-input", 3*time.Second)
	app.Back()
	app.WaitForGone("id:thread-find-input", 3*time.Second)
	app.Press("id:btn-mobile-back")
	app.WaitFor("id:tabbar", 3*time.Second)
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:tabbar", 3*time.Second)

	// 2. Spaces tab.
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:sidebar-list", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/01-spaces")

	// 3. The board and the parallel attempts, beside the list.
	app.Press("id:spaces-view-board")
	// Both concurrency steppers show whole; a desktop width clipped the + on touch.
	app.WaitFor("id:board-concurrency", 5*time.Second)
	app.Settle()
	input := app.Find("id:board-concurrency")
	field := input.WindowFrame()
	for _, part := range input.Children {
		if f := part.WindowFrame(); f.Origin.X+f.Size.Width > field.Origin.X+field.Size.Width+0.5 {
			t.Fatalf("concurrency input part %v runs past the input %v", f, field)
		}
	}
	app.Screenshot("mobile-all/03-spaces-board")
	app.Press("id:spaces-view-compare")
	app.WaitFor("id:spaces-arena-new", 3*time.Second)
	app.Press("id:spaces-arena-new")
	app.WaitFor("id:arena-launcher-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/04-arena-launcher")
	app.Back() // a phone has no Escape key; its back dismisses the dialog
	app.WaitForGone("id:arena-launcher-dialog", 3*time.Second)
	app.Press("id:spaces-view-all")
	fixture.PressMobileTab(app, "tab-settings")
	app.WaitFor("id:more-surface", 3*time.Second)

	// 4. Settings -> Automations (Schedules + Workflows).
	app.Press("id:more-automations")
	app.WaitFor("id:automations-surface", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/05-automations-schedules")
	app.Press("id:automations-tab-workflows")
	app.WaitFor("id:screen-workflows", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/06-automations-workflows")
	app.Back()
	app.WaitFor("id:more-surface", 3*time.Second)

	// 5. Settings -> Projects (List + Cleanup).
	app.Press("id:more-projects")
	app.WaitFor("id:screen-projects", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/07-projects-list")
	app.Press("text:/^kaji-demo-/")
	app.WaitFor("id:projects-shared-paths", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/07b-project-detail")
	app.Back()
	app.WaitFor("id:projects-tab-cleanup", 3*time.Second)
	app.Press("id:projects-tab-cleanup")
	app.WaitFor("id:cleanup-run-rules", 3*time.Second)
	app.Settle()
	if runBtn := app.Find("id:cleanup-run-rules").WindowFrame(); runBtn.Origin.X+runBtn.Size.Width > 390 {
		t.Fatalf("cleanup-run-rules overflows 390px viewport: %+v", runBtn)
	}
	if selBtn := app.Find("id:cleanup-selected").WindowFrame(); selBtn.Origin.X+selBtn.Size.Width > 390 {
		t.Fatalf("cleanup-selected overflows 390px viewport: %+v", selBtn)
	}
	app.Screenshot("mobile-all/08-projects-cleanup")
	app.Back()
	app.WaitFor("id:more-surface", 3*time.Second)

	// 6. Settings -> Usage (Quotas + Resources).
	app.Press("id:more-usage")
	app.WaitFor("id:usage-modal >> id:screen-usage", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/09-usage-quotas")
	app.Press("id:usage-tab-resources")
	app.WaitFor("id:usage-resources-empty", 5*time.Second)
	if app.Exists("id:usage-resources-error") {
		t.Fatalf("resources snapshot failed: %q", app.Find("id:usage-resources-error").Text)
	}
	app.Settle()
	app.Screenshot("mobile-all/10-usage-resources")
	app.Back()
	app.WaitForGone("id:usage-modal", 3*time.Second)

	// 7. The list opens each section's page, those of a group from the group's (General + Providers + Daemon).
	app.WaitFor("id:more-list", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/10b-settings-list")
	// The header names the open page, so its first card does not repeat the name above itself.
	pageTitles := map[string]string{"general": "通用", "providers": "提供商", "daemon": "守护进程", "hosts": "主机"}
	titledOnce := func(sec string) {
		t.Helper()
		if n := len(app.Query(`text:"` + pageTitles[sec] + `"`)); n != 1 {
			t.Fatalf("settings page %s shows its title %q %d times, want once (the header)", sec, pageTitles[sec], n)
		}
	}
	for i, sec := range []string{"general", "providers", "daemon"} {
		fixture.SelectSettingsSection(app, sec)
		app.WaitFor("id:settings-page-"+sec, 3*time.Second)
		app.Settle()
		titledOnce(sec)
		app.Screenshot(fmt.Sprintf("mobile-all/%d-settings-%s", 11+i, sec))
		if sec == "providers" {
			// A phone row opens the provider's details, which carry its install and custom-path actions.
			app.Press("id:provider-open-codex")
			app.WaitFor("id:provider-detail-dialog", 3*time.Second)
			app.WaitFor("id:provider-detail-binary-btn", 3*time.Second)
			app.Settle()
			app.Screenshot("mobile-all/12b-provider-detail")
			app.Back()
			app.WaitForGone("id:provider-detail-dialog", 3*time.Second)
		}
		app.Back()
		if sec != "general" {
			app.WaitFor("id:settings-group", 3*time.Second)
			app.Back()
		}
		app.WaitFor("id:more-list", 3*time.Second)
	}

	// 8. Settings -> Hosts: Pair Device & Add Host modals.
	fixture.SelectSettingsSection(app, "hosts")
	app.WaitFor("id:settings-pair", 3*time.Second)
	titledOnce("hosts")
	app.Press("id:settings-pair")
	app.WaitFor("id:pair-device-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/14-pair-dialog")
	app.Back() // a phone has no Escape key; its back dismisses the dialog
	app.WaitForGone("id:pair-device-dialog", 3*time.Second)

	app.Press("id:settings-add-host")
	app.WaitFor("id:add-host-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile-all/15-add-host-dialog")
	app.Back() // a phone has no Escape key; its back dismisses the dialog
	app.WaitForGone("id:add-host-dialog", 3*time.Second)
}
