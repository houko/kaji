//go:build !js

package settings

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// ReturnKey turns "Press Enter to send" off in Settings and checks that Return starts a line and mod+enter sends in the composers of a session, a side chat and Home, then turns it on again.
func ReturnKey(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 5*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 10*time.Second)

	toggle := func(detail string) {
		t.Helper()
		app.Press("id:nav-settings")
		app.WaitFor("id:settings-item-general.enter-to-send", 3*time.Second)
		app.Press("id:settings-item-general.enter-to-send >> role:switch")
		app.WaitFor("id:settings-item-general.enter-to-send >> text:/"+detail+"/", 3*time.Second)
		app.Settle()
	}
	// check types into the composer id: with newline set, Return adds a line and mod+enter sends; otherwise Return sends.
	check := func(id, text string, newline bool) {
		t.Helper()
		input := "id:" + id + "-input"
		draft := func() string { return app.Find(input).Text }
		app.WaitFor(input, 5*time.Second)
		app.Clear("id:" + id)
		app.Type("id:"+id, text)
		app.Focus(input)
		app.Key("enter")
		if newline {
			app.Settle()
			if got := draft(); got != text+"\n" {
				t.Fatalf("%s: Return left %q, want a new line after %q", id, got, text)
			}
			app.Key("mod+enter")
		}
		app.WaitUntil(5*time.Second, func() bool { return !app.Exists(input) || strings.TrimSpace(draft()) == "" })
		if app.Exists(input) && strings.TrimSpace(draft()) != "" {
			t.Fatalf("%s: %q was not sent", id, text)
		}
	}
	toggle("starts a new line")
	app.Screenshot("return-key/setting-off")
	app.Press("id:btn-settings-back")
	check("session-composer", "ask off", true)
	app.WaitFor("text:/ask off/ >> nth=0", 5*time.Second)
	app.Press("id:chat-more")
	app.Press("id:chat-more-side-chat")
	app.WaitFor("id:pane-side-chat", 5*time.Second)
	check("side-chat-composer", "aside off", true)
	app.WaitFor("id:side-chat-conversation >> text:/aside off/ >> nth=0", 10*time.Second)
	app.Press("id:nav-home")
	check("home-dispatch", "task off", true)

	toggle("Send messages on Return")
	app.Press("id:btn-settings-back")
	app.Press("id:nav-home")
	check("home-dispatch", "task on", false)
}
