//go:build !js

package chat

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// LargeComposer opens the message box into a page in a session and on Home, writes a message of several lines on it with Return and sends it.
func LargeComposer(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 5*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 10*time.Second)

	lines := []string{"Plan the release of the storefront.", "- Freeze the catalog on Monday", "- Try the checkout with a card that is refused", "- Write to the customers with open orders"}
	// write opens the box id on the page surface and fills it line by line.
	write := func(id, button, surface string) {
		t.Helper()
		input := "id:" + id + "-input"
		tall := func() bool { return app.Find(input).Bounds().Size.Height > 300 }
		app.WaitFor(input, 5*time.Second)
		app.Press("id:" + button)
		app.WaitUntil(3*time.Second, tall)
		for i, line := range lines {
			if i > 0 {
				app.Key("enter")
			}
			app.Type(input, line)
		}
		app.Settle()
		if got := app.Find(input).Text; got != strings.Join(lines, "\n") {
			t.Fatalf("%s holds %q", id, got)
		}
		// Send and the button that makes the box small again stand under the editor.
		if b, page := app.Find("id:"+button).Bounds(), app.Find("id:"+surface).Bounds(); b.Origin.Y+b.Size.Height > page.Origin.Y+page.Size.Height {
			t.Fatalf("%s: the button is at %v, outside of %v", id, b, page)
		}
	}
	small := func(id string) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool {
			input := "id:" + id + "-input"
			return !app.Exists(input) || app.Find(input).Bounds().Size.Height < 300
		})
	}

	write("session-composer", "composer-large", "workspace-surface")
	app.Screenshot("large-composer/session")
	app.Key("escape")
	small("session-composer")
	app.Press("id:composer-large")
	app.Key("mod+enter")
	small("session-composer")
	app.WaitFor("text:/Try the checkout with a card that is refused/ >> nth=0", 10*time.Second)

	app.Press("id:nav-home")
	write("home-dispatch", "home-dispatch-large", "home-surface")
	app.Screenshot("large-composer/home")
}
