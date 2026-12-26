//go:build !js

package mobile

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileAppIconMenu starts from the menu of the app's icon: a new conversation, one that listens at once, and the session that waits for the user.
func MobileAppIconMenu(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{Locale: "en", Speech: true}), nsgotest.Idiom(core.IdiomPhone), nsgotest.Widgets(true), nsgotest.AppShortcuts())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const title = "Check the build"
	res, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Title: title}, InitialPrompt: "Run shell verification with permission"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	var waits string
	app.WaitUntil(20*time.Second, func() bool {
		menu := app.Shortcuts()
		if len(menu) != 3 || menu[2].Title != title {
			return false
		}
		waits = menu[2].ID
		return true
	})
	if menu := app.Shortcuts(); menu[0].ID != "compose" || menu[1].ID != "dictate" {
		t.Fatalf("the menu starts with %q and %q", menu[0].ID, menu[1].ID)
	}

	app.OpenShortcut("compose")
	app.WaitFor("id:compose-close", 5*time.Second)
	if app.Speech != nil {
		t.Fatal("a new conversation listens without being asked to")
	}
	app.Press("id:compose-close")
	app.WaitForGone("id:compose-close", 5*time.Second)

	app.OpenShortcut("dictate")
	app.WaitFor("id:compose-close", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return app.Speech != nil })
	app.HearSpeech("fix the login page", true)
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:home-dispatch-input").Text == "fix the login page" })
	app.EndSpeech("")
	app.Press("id:compose-close")
	app.WaitForGone("id:compose-close", 5*time.Second)

	app.OpenShortcut(waits)
	app.WaitFor("id:session-composer", 10*time.Second)
}
