package chat

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// ReadAloud has a reply read aloud and stops it, on a computer and on a phone.
func ReadAloud(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("a device would speak out loud")
	}
	t.Run("desktop", func(t *testing.T) {
		app, d := fixture.StartTestApp(t, 1280, 900, nsgotest.Environment(core.Environment{Locale: "en", Speak: true}))
		app.WaitFor("id:welcome-start-demo", 3*time.Second)
		ws := codedConversation(t, fixture.DialTestDaemon(t, d))
		fixture.RevealRow(app, ws)
		app.Press("id:ws-row-" + ws)
		app.WaitFor("id:assistant-message >> id:diagram-expand", 10*time.Second)
		app.Settle()
		app.Hover("id:assistant-message >> text:Oslo")
		app.Press("id:reply-read")
		app.WaitFor("id:reply-read-stop", 3*time.Second)
		if app.Speaking() == nil {
			t.Fatal("nothing is said")
		}
		app.Settle()
		app.Screenshot("read-aloud/desktop")
		app.Press("id:reply-read-stop")
		app.WaitFor("id:reply-read", 3*time.Second)
		if app.Speaking() != nil {
			t.Error("the voice goes on")
		}
	})
	t.Run("phone", func(t *testing.T) {
		app, cl, _ := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
		app.SetEnvironment(core.Environment{Locale: "en", Idiom: core.IdiomPhone, Speak: true})
		ws := codedConversation(t, cl)
		fixture.PressMobileTab(app, "tab-spaces")
		fixture.RevealRow(app, ws)
		app.Press("id:ws-row-" + ws)
		app.WaitFor("id:assistant-message", 10*time.Second)
		app.Settle()
		for _, speaks := range []bool{true, false} {
			app.LongPress("id:assistant-message >> nth=0")
			app.WaitFor("id:message-speak", 3*time.Second)
			app.Settle()
			app.Press("id:message-speak")
			app.WaitForGone("id:message-speak", 3*time.Second)
			if got := app.Speaking() != nil; got != speaks {
				t.Fatalf("after the press it speaks: %v, want %v", got, speaks)
			}
		}
	})
}
