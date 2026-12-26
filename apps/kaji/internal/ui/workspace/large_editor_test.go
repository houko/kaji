//go:build !js && !android

package workspace

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func TestLargeEditor(t *testing.T) {
	const editor, button = "id:box-input", "id:box-large"
	var draft, about *core.Signal[string]
	var stopped int
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		draft, about = core.NewSignal(cx, ""), core.NewSignal(cx, "a")
		focused := core.NewSignal(cx, false)
		ref := &core.Ref{}
		large := NewLargeEditor(cx, draft.Get, about.Get)
		cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() { stopped++ })
		return core.View{Children: []core.Node{
			large.Escape(focused.Get),
			chat.Composer{
				TestID: "box", Ref: ref, Draft: draft.Get, OnDraftChange: large.Typed(draft.Set),
				EditorHeight: large.Height(cx), SubmitBehaviorFunc: large.ReturnKey(cx, s),
				OnSend:  func() { draft.Set("") },
				OnFocus: func() { focused.Set(true) }, OnBlur: func() { focused.Set(false) },
				Trailing: func(cx *core.Scope) core.Node { return large.Button(cx, "box-large", ref) },
			},
		}}
	}, nsgotest.Size(700, 800), nsgotest.Idiom(core.IdiomDesktop))
	app.Settle()
	small := app.Find(editor).Bounds().Size.Height
	is := func(when string, want bool) {
		t.Helper()
		app.Settle()
		h := app.Find(editor).Bounds().Size.Height
		if (h > 400) != want {
			t.Fatalf("%s the editor is %v tall, %v when small; want it large: %v", when, h, small, want)
		}
	}
	is("at first", false)

	app.Press(button)
	is("opened", true)
	if !app.Find(editor).Focused {
		t.Fatal("the opened editor has no caret")
	}
	app.Type(editor, "one")
	app.Key("enter")
	is("after Return", true)
	if got := app.Find(editor).Text; got != "one\n" {
		t.Fatalf("Return left %q", got)
	}
	app.Clear(editor)
	is("with its text deleted", true)

	app.Type(editor, "two")
	app.Key("escape")
	is("after Escape", false)
	if got := app.Find(editor).Text; got != "two" || stopped != 0 {
		t.Fatalf("Escape left %q and reached the keys around the box %d times", got, stopped)
	}
	app.Key("escape")
	if stopped != 1 {
		t.Fatal("the small box keeps Escape from the keys around it")
	}

	app.Press(button)
	app.Post(func() { draft.Set("") })
	is("once the message is sent", false)

	app.Press(button)
	is("opened again", true)
	app.Post(func() { about.Set("b") })
	is("for another session", false)
}
