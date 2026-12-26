//go:build !js

package chat

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// TypingGoesToTheComposer types without choosing a field first: on Home the text is the task, beside a conversation the message, and beside Review or in a terminal nothing goes there.
func TypingGoesToTheComposer(t *testing.T) {
	// Typing without a focus goes by the platform, which the tests otherwise leave open.
	app, _ := fixture.StartTestApp(t, 1280, 820, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:session-composer", 5*time.Second)

	typed := func(field string) (string, bool) {
		v := app.Find("id:" + field + "-input")
		return v.Text, v.Focused
	}

	// show opens a pane and leaves nothing with the keyboard: opening one takes it from the composer, the menu it is opened from gives it to its button, and the press on the pane's tab takes it from there.
	show := func(pane string) {
		t.Helper()
		fixture.ShowDocument(app, pane)
		app.WaitFor("id:tab-"+pane, 3*time.Second)
		app.Press("id:tab-" + pane)
	}
	show("editor")
	if _, focused := typed("session-composer"); focused {
		t.Fatal("the composer has the keyboard before anything is typed")
	}
	app.Key("h")
	app.Key("i")
	if got, focused := typed("session-composer"); got != "hi" || !focused {
		t.Fatalf("the message is %q, focused %v; want what was typed", got, focused)
	}

	// Review has letters for keys of its own.
	show("diff")
	app.Key("x")
	if got, focused := typed("session-composer"); got != "hi" || focused {
		t.Fatalf("typing beside Review made the message %q, focused %v", got, focused)
	}

	fixture.ShowDocument(app, "terminal")
	app.WaitFor("id:terminal-active", 10*time.Second)
	app.Press("id:terminal-active")
	app.Key("x")
	if got, focused := typed("session-composer"); got != "hi" || focused {
		t.Fatalf("typing in a terminal made the message %q, focused %v", got, focused)
	}

	app.Press("id:nav-home")
	app.WaitFor("id:home-dispatch-input", 5*time.Second)
	// Home gives its field the keyboard; a press on a button that has it leaves nothing with it.
	app.Focus("id:nav-home")
	app.Press("id:nav-home")
	if _, focused := typed("home-dispatch"); focused {
		t.Fatal("the task field has the keyboard before anything is typed")
	}
	app.Key("g")
	app.Key("o")
	if got, focused := typed("home-dispatch"); got != "go" || !focused {
		t.Fatalf("the task is %q, focused %v; want what was typed", got, focused)
	}
}
