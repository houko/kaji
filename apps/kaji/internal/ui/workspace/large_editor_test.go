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

// A large box leaves what stands beside its editor in view in a column that is much lower than the window, also when more comes to stand there.
func TestLargeEditorFitsItsColumn(t *testing.T) {
	const height = 460
	var more *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		draft := core.NewSignal(cx, "")
		more = core.NewSignal(cx, false)
		ref := &core.Ref{}
		large := NewLargeEditor(cx, draft.Get, func() string { return "" })
		large.In(func() core.Points { return height })
		return core.View{TestID: "column", Style: core.Style{Height: core.Pt(height)}, Children: []core.Node{
			core.View{TestID: "conversation", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}},
			core.View{OnLayout: large.Dock, Style: core.Style{FlexShrink: core.NoShrink, Padding: core.All(12)}, Children: []core.Node{
				core.Show{When: more.Get, Then: func(*core.Scope) core.Node { return core.View{Style: core.Style{Height: core.Pt(90)}} }},
				chat.Composer{
					TestID: "box", Ref: ref, Draft: draft.Get, OnDraftChange: large.Typed(draft.Set), EditorHeight: large.Height(cx),
					Trailing: func(cx *core.Scope) core.Node { return large.Button(cx, "box-large", ref) },
				},
			}},
		}}
	}, nsgotest.Size(700, 800), nsgotest.Idiom(core.IdiomDesktop))
	fits := func(when string, least core.Points) {
		t.Helper()
		app.Settle()
		column, button := app.Find("id:column").Bounds(), app.Find("id:box-large").Bounds()
		if bottom, end := button.Origin.Y+button.Size.Height, column.Origin.Y+column.Size.Height; bottom > end {
			t.Fatalf("%s the button ends at %v, below the column's end at %v", when, bottom, end)
		}
		if h := app.Find("id:conversation").Bounds().Size.Height; h < columnTop-1 {
			t.Fatalf("%s the conversation keeps %v", when, h)
		}
		if h := app.Find("id:box-input").Bounds().Size.Height; h < least {
			t.Fatalf("%s the editor is %v tall, want at least %v", when, h, least)
		}
	}
	app.Settle()
	app.Press("id:box-large")
	fits("opened", 240)
	app.Post(func() { more.Set(true) })
	fits("with more beside it", 150)
	app.Post(func() { more.Set(false) })
	fits("alone again", 240)
}
