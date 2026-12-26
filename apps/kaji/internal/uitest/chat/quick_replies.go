//go:build !js

package chat

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// QuickReplies goes from the menu beside Send to the list of quick replies, writes a list of its own there, picks one of it, and brings the built-in ones back.
func QuickReplies(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	saved := func(want ...string) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool {
			cfg, err := cl.GetDaemonConfig(t.Context())
			return err == nil && slices.Equal(cfg.QuickReplies, want)
		})
	}

	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-quick-replies-edit", 3*time.Second)
	app.ScrollIntoView("id:composer-quick-replies-edit")
	app.Press("id:composer-quick-replies-edit")
	const list = "id:settings-quick-replies-input"
	app.WaitFor(list, 5*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return app.Enabled(list) })
	if app.Enabled("id:settings-quick-replies-save") {
		t.Error("an unchanged list can be saved")
	}
	app.Clear(list)
	app.Type(list, "Run the tests\n\nRun the tests\nShow me the diff")
	app.Settle()
	app.Screenshot("quick-replies-settings")
	app.Press("id:settings-quick-replies-save")
	saved("Run the tests", "Show me the diff")

	app.Press("id:btn-settings-back")
	app.WaitFor("id:composer-send-options", 5*time.Second)
	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-quick-reply-Show me the diff", 3*time.Second)
	if app.Exists("id:composer-quick-reply-Continue") {
		t.Error("a list of one's own still has the built-in replies")
	}
	app.ScrollIntoView("id:composer-quick-reply-Show me the diff")
	app.Settle()
	app.Screenshot("quick-replies-menu")
	app.Press("id:composer-quick-reply-Show me the diff")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:session-composer-input").Text == "Show me the diff" })

	fixture.OpenSettingsSection(app, "prompts")
	app.WaitFor(list, 5*time.Second)
	app.Clear(list)
	app.Press("id:settings-quick-replies-save")
	saved()
	app.WaitUntil(3*time.Second, func() bool { return len(app.Find(list).Text) > len("Continue") })
}
