package shortcuts

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/internal/state"
)

// startBindings renders Bindings for an app state with the default keys under idiom, recording the actions back runs; every action applies.
func startBindings(t *testing.T, idiom core.Idiom, compact bool) (*nsgotest.App, *state.AppState, *[]string) {
	t.Helper()
	var app *state.AppState
	var ran []string
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = &state.AppState{
			Shell:         &state.ShellUIState{ShortcutOverrides: core.NewPersisted(cx, "kaji.shortcutOverrides", map[string]string(nil), core.PersistOptions{})},
			CompactLayout: core.NewSignal(cx, compact),
		}
		return Bindings(app, func(id string) bool {
			ran = append(ran, id)
			return true
		})
	}, nsgotest.Idiom(idiom))
	return ui, app, &ran
}

func TestEscapeInterruptsOnlyOnWideDesktop(t *testing.T) {
	ui, _, ran := startBindings(t, core.IdiomDesktop, false)
	ui.Back()
	if !slices.Equal(*ran, []string{"agent.interrupt"}) {
		t.Fatalf("desktop back ran %v, want the interrupt", *ran)
	}
}

func TestBackNeverInterruptsOnTouchIdioms(t *testing.T) {
	for _, idiom := range []core.Idiom{core.IdiomPhone, core.IdiomTablet} {
		ui, _, ran := startBindings(t, idiom, false)
		ui.Back()
		if len(*ran) != 0 {
			t.Fatalf("idiom %v: back ran %v, want none", idiom, *ran)
		}
	}
}

func TestBackFollowsTheCompactLayout(t *testing.T) {
	ui, app, ran := startBindings(t, core.IdiomDesktop, true)
	ui.Back()
	if len(*ran) != 0 {
		t.Fatalf("compact back ran %v, want none", *ran)
	}
	// Widening the window binds the interrupt again at once.
	ui.Post(func() { app.CompactLayout.Set(false) })
	ui.Settle()
	ui.Back()
	if !slices.Equal(*ran, []string{"agent.interrupt"}) {
		t.Fatalf("widened back ran %v, want the interrupt", *ran)
	}
}
