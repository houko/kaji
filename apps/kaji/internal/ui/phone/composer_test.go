//go:build !js

package phone

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// TestComposerSendsTheWordBeingComposed presses Send while the keyboard still composes the last word, as an input method and most phone keyboards do until the next space.
func TestComposerSendsTheWordBeingComposed(t *testing.T) {
	var sent []string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.PhoneTheme(""))
		draft := core.NewSignal(cx, "")
		word := func(s string) func() string { return func() string { return s } }
		return Composer{TestID: "field", SendID: "send", Value: draft.Get, OnChange: draft.Set, Placeholder: word("Message"), SendLabel: word("Send"), OnSend: func() {
			sent = append(sent, draft.GetUntracked())
			draft.Set("")
		}}.Render(cx)
	}, nsgotest.Size(390, 200), nsgotest.Idiom(core.IdiomPhone))
	for _, last := range []string{"login", "logout"} {
		app.Type("id:field", "Check the ")
		app.Compose("id:field", last)
		app.Press("id:send")
		app.Settle()
		if n := len(sent); n == 0 || sent[n-1] != "Check the "+last {
			t.Fatalf("sent %q, want the word being composed with it", sent)
		}
		if field := app.Find("id:field"); field.Text != "" || field.Composing != "" {
			t.Fatalf("the field keeps %q and %q after sending", field.Text, field.Composing)
		}
	}
	app.Type("id:field", "Done")
	app.Press("id:send")
	app.Settle()
	if len(sent) != 3 || sent[2] != "Done" {
		t.Fatalf("sent %q", sent)
	}
}
