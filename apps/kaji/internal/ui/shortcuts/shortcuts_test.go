package shortcuts

import (
	"slices"
	"testing"

	// Links NSGo's test host, so these tests also run on a platform with `go tool nsgo test -target android` or `-target web`, where back is the platform's own.
	_ "github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMain(m *testing.M) {
	nsgotest.Main(m)
}

func shortcutShell(cx *core.Scope) *state.ShellUIState {
	return &state.ShellUIState{
		ShortcutOverrides: core.NewPersisted(cx, "kaji.shortcutOverrides", map[string]string(nil), core.PersistOptions{}),
		CanGoBack:         core.NewSignal(cx, false), CanGoForward: core.NewSignal(cx, false),
		ShortcutsRebind: core.NewSignal(cx, 0), TerminalDock: core.NewSignal(cx, ""), FocusMode: core.NewSignal(cx, false),
	}
}

// startBindings renders Bindings for an app state with the default keys under idiom, recording the actions back runs; every action applies. On a platform (`go tool nsgo test -target`) the platform's idiom stays, so a test for another idiom skips there.
func startBindings(t *testing.T, idiom core.Idiom, compact bool) (*nsgotest.App, *state.AppState, *[]string) {
	t.Helper()
	var app *state.AppState
	var ran []string
	var got core.Idiom
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		got = core.Untracked(cx, func() core.Idiom { return cx.Env().Idiom() })
		app = &state.AppState{
			Shell:               shortcutShell(cx),
			CompactLayout:       core.NewSignal(cx, compact),
			ActiveNav:           core.NewSignal(cx, state.NavWorkspace),
			ActivePane:          core.NewSignal(cx, state.PaneChat),
			SelectedWorkspaceID: core.NewSignal(cx, "ws-1"),
			SelectedSessionID:   core.NewSignal(cx, ""),
			SplitSessionID:      core.NewSignal(cx, ""),
			FocusedChatPane:     core.NewSignal(cx, state.ChatPaneMain),
			SplitPane:           core.NewSignal(cx, state.PaneKind("")),
			ServerInfo:          core.NewSignal(cx, protocol.ServerInfoPayload{}),
			ScriptRuns:          core.NewMemoFunc(cx, func() []protocol.ScriptStatus { return nil }, nil),
		}
		return Bindings(app, func(id string) bool {
			ran = append(ran, id)
			return true
		})
	}, nsgotest.Idiom(idiom))
	if got != idiom {
		t.Skipf("the platform's idiom is %v, not %v", got, idiom)
	}
	return ui, app, &ran
}

func TestHistoryBindingsFollowAvailability(t *testing.T) {
	ui, app, ran := startBindings(t, core.IdiomDesktop, false)
	ui.Key("mod+alt+left")
	app.Shell.CanGoBack.Set(true)
	ui.Settle()
	ui.Key("mod+alt+left")
	app.CompactLayout.Set(true)
	ui.Settle()
	ui.Key("mod+alt+left")
	if !slices.Equal(*ran, []string{"nav.back"}) {
		t.Fatalf("history actions = %v, want one desktop back", *ran)
	}
}

func TestEscapeInterruptsOnlyOnWideDesktop(t *testing.T) {
	ui, _, ran := startBindings(t, core.IdiomDesktop, false)
	ui.Back()
	if !slices.Equal(*ran, []string{"session.interrupt"}) {
		t.Fatalf("desktop back ran %v, want the interrupt", *ran)
	}
}

// backRunsNothing fails the test unless back under idiom runs no action.
func backRunsNothing(t *testing.T, idiom core.Idiom) {
	t.Helper()
	ui, _, ran := startBindings(t, idiom, false)
	ui.Back()
	if len(*ran) != 0 {
		t.Fatalf("idiom %v: back ran %v, want none", idiom, *ran)
	}
}

func TestBackNeverInterruptsOnPhones(t *testing.T) { backRunsNothing(t, core.IdiomPhone) }

func TestBackNeverInterruptsOnTablets(t *testing.T) { backRunsNothing(t, core.IdiomTablet) }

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
	if !slices.Equal(*ran, []string{"session.interrupt"}) {
		t.Fatalf("widened back ran %v, want the interrupt", *ran)
	}
}

func TestBindingsLeaveScopedActionsToTheirViews(t *testing.T) {
	ui, _, ran := startBindings(t, core.IdiomDesktop, false)
	ui.Key("mod+shift+s")
	ui.Key("mod+k")
	if !slices.Equal(*ran, []string{"command-center.toggle"}) {
		t.Fatalf("window bindings ran %v, want only the command center", *ran)
	}
}

func TestSplitCloseKeyBindsOnlyWhileASplitShows(t *testing.T) {
	ui, app, ran := startBindings(t, core.IdiomDesktop, false)
	// With no split, mod+w is left to the File menu's Close Window.
	ui.Key("mod+w")
	if len(*ran) != 0 {
		t.Fatalf("mod+w without a split ran %v, want none", *ran)
	}
	ui.Post(func() { app.SplitPane.Set(state.PaneDiff) })
	ui.Settle()
	ui.Key("mod+w")
	if !slices.Equal(*ran, []string{"split.close"}) {
		t.Fatalf("mod+w with a split ran %v, want split.close", *ran)
	}
	// A compact window keeps the split but does not show it, so the key goes back to the menu.
	*ran = nil
	ui.Post(func() { app.CompactLayout.Set(true) })
	ui.Settle()
	ui.Key("mod+w")
	if len(*ran) != 0 {
		t.Fatalf("mod+w in a compact window ran %v, want none", *ran)
	}
}

func TestScopedBindingsBindOnlyTheirScope(t *testing.T) {
	var ran []string
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app := &state.AppState{Shell: shortcutShell(cx)}
		return ScopedBindings(app, state.ScopeComposer, func(id string) { ran = append(ran, id) })
	})
	ui.Key("mod+k")
	ui.Key("mod+shift+s")
	if !slices.Equal(ran, []string{"composer.stash"}) {
		t.Fatalf("composer bindings ran %v, want only the stash", ran)
	}
}

func TestFindKeysAreTheAppsOutsideTextInputs(t *testing.T) {
	// mod+e is Use Selection for Find on macOS and mod+g Find Next in some apps, and mod+z is undo: outside text inputs they finish the workspace, run Ship and take the last Done back, while a focused text input keeps them.
	var ran []string
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app := &state.AppState{
			Shell:               shortcutShell(cx),
			CompactLayout:       core.NewSignal(cx, false),
			ActiveNav:           core.NewSignal(cx, state.NavWorkspace),
			ActivePane:          core.NewSignal(cx, state.PaneChat),
			SelectedWorkspaceID: core.NewSignal(cx, "ws-1"),
			SelectedSessionID:   core.NewSignal(cx, ""),
			SplitSessionID:      core.NewSignal(cx, ""),
			FocusedChatPane:     core.NewSignal(cx, state.ChatPaneMain),
			SplitPane:           core.NewSignal(cx, state.PaneKind("")),
			ServerInfo:          core.NewSignal(cx, protocol.ServerInfoPayload{}),
			ScriptRuns:          core.NewMemoFunc(cx, func() []protocol.ScriptStatus { return nil }, nil),
		}
		text := core.NewSignal(cx, "")
		return core.View{Children: []core.Node{
			Bindings(app, func(id string) bool {
				ran = append(ran, id)
				return true
			}),
			nsui.Input{TestID: "field", Value: text.Get, OnChange: text.Set},
		}}
	}, nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	ui.Key("mod+e")
	ui.Key("mod+g")
	ui.Key("mod+z")
	if want := []string{"workspace.done_next", "ship.primary", "workspace.archive.undo"}; !slices.Equal(ran, want) {
		t.Fatalf("outside text inputs the keys ran %v, want %v", ran, want)
	}
	ran = nil
	ui.Focus("id:field")
	ui.Key("mod+e")
	ui.Key("mod+g")
	ui.Key("mod+z")
	if len(ran) != 0 {
		t.Fatalf("in a text input the keys ran %v, want none", ran)
	}
}
