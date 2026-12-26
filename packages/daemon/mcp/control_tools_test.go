package mcp

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// controlScreen is a fakeScreen whose computer has an editor in front, a mail app and System Settings.
type controlScreen struct {
	*fakeScreen
	released int
}

func (*controlScreen) Apps() []remotedesktop.App {
	return []remotedesktop.App{{PID: 1, Name: "Editor", BundleID: "org.example.editor"}, {PID: 2, Name: "Mail", BundleID: "com.apple.mail"}, {PID: 3, Name: "System Settings", BundleID: "com.apple.systempreferences"}, {PID: 4, Name: "Kaji", BundleID: "dev.yldm.kaji"}}
}

func (c *controlScreen) Controls(app remotedesktop.App, menus bool, match func(*remotedesktop.Control) bool, limit int, _ time.Time) ([]remotedesktop.Control, bool, error) {
	all := []remotedesktop.Control{
		{Role: "toolbar", Name: app.Name + " tools", Bounds: image.Rect(0, 0, 1280, 40), Actions: []string{"show menu"}},
		{Role: "button", Name: "Save", Bounds: image.Rect(100, 10, 140, 30), Depth: 1, Disabled: true, Actions: []string{"press", "show menu"}},
		{Role: "text field", Name: "Title", Value: "Draft \"one\"", Bounds: image.Rect(1280, 0, 3840, 1440), Focused: true, Editable: true, Actions: []string{"confirm"}},
		{Role: "static text", Name: "Far away", Bounds: image.Rect(-900, 0, -800, 10)},
	}
	if menus {
		all = []remotedesktop.Control{{Role: "menu item", Name: "Export", Actions: []string{"press"}}}
	}
	var found []remotedesktop.Control
	for _, one := range all {
		if match(&one) && len(found) < limit {
			one.Ref = &controlRef{c, one.Name}
			found = append(found, one)
		}
	}
	return found, false, nil
}

type controlRef struct {
	c    *controlScreen
	name string
}

func (r *controlRef) Do(action string) error { return r.c.rec(action + " " + r.name) }
func (r *controlRef) SetText(text string) error {
	if r.name != "Title" {
		return remotedesktop.ErrControlGone
	}
	return r.c.rec("text " + text)
}
func (r *controlRef) Release() { r.c.released++ }

func TestComputerControls(t *testing.T) {
	r := newComputerRig(t)
	screen := &controlScreen{fakeScreen: r.screen}
	r.svc = remotedesktop.New(remotedesktop.Options{Backend: screen, SessionsEnabled: r.enabled.Load})
	r.srv.deps.Computer = computerService{r.svc}
	caller, err := r.am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, r.srv, caller.ID)
	call := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		res := callTool(t, cs, name, args)
		return resultText(res), res.IsError
	}
	for name, args := range map[string]map[string]any{"computer_controls": nil, "computer_press": {"control": 1}, "computer_set_text": {"control": 1, "text": "x"}} {
		if text, failed := call(name, args); !failed || !strings.Contains(text, "computer use is disabled") {
			t.Fatalf("%s while off: %q", name, text)
		}
	}
	r.enabled.Store(true)
	if text, failed := call("computer_press", map[string]any{"control": 1}); !failed || !strings.Contains(text, "read them first") {
		t.Fatalf("pressed before reading: %q", text)
	}

	text, failed := call("computer_controls", nil)
	want := `Editor:
1 toolbar "Editor tools" (640, 20)
  2 button "Save" (120, 20) disabled
3 text field "Title" = "Draft \"one\"" (640, 360) on display 2 focused [confirm]
4 static text "Far away"`
	if failed || text != want {
		t.Fatalf("controls:\n%s\nwant\n%s", text, want)
	}
	if ss := r.svc.Sessions(); len(ss) != 1 || ss[0].SessionID != caller.ID {
		t.Fatalf("reading does not show as control: %+v", ss)
	}
	for _, step := range []struct {
		tool string
		args map[string]any
	}{{"computer_press", map[string]any{"control": 2}}, {"computer_press", map[string]any{"control": 2, "action": "Show menu"}}, {"computer_set_text", map[string]any{"control": 3, "text": "Final"}}} {
		if text, failed := call(step.tool, step.args); failed {
			t.Fatal(text)
		}
	}
	if got, want := r.screen.snapshot(), []string{"press Save", "show menu Save", "text Final"}; !slices.Equal(got, want) {
		t.Fatalf("the app got %q, want %q", got, want)
	}
	if _, failed := call("computer_press", map[string]any{"control": 5}); !failed {
		t.Fatal("pressed a control that was not listed")
	}

	// A new reading lets go of the one before, and its numbers count.
	if text, failed := call("computer_controls", map[string]any{"app": "mail", "search": "SAVE"}); failed || text != "Mail:\n  1 button \"Save\" (120, 20) disabled" && text != "Mail:\n1 button \"Save\" (120, 20) disabled" {
		t.Fatalf("search: %q", text)
	}
	if screen.released != 4 {
		t.Fatalf("%d of 4 controls were released", screen.released)
	}
	if text, failed := call("computer_controls", map[string]any{"menus": true}); failed || !strings.Contains(text, `1 menu item "Export"`) {
		t.Fatalf("menus: %q", text)
	}
	for _, app := range []string{"System Settings", "com.apple.systempreferences", "Kaji"} {
		if text, failed := call("computer_controls", map[string]any{"app": app}); !failed || !strings.Contains(text, "off limits") {
			t.Fatalf("%s: %q", app, text)
		}
	}
	if text, failed := call("computer_controls", map[string]any{"app": "Notes"}); !failed || !strings.Contains(text, "Editor, Mail") {
		t.Fatalf("an app that does not run: %q", text)
	}

	r.svc.StopAll("remote control was ended on this computer")
	if text, failed := call("computer_press", map[string]any{"control": 1}); !failed || !strings.Contains(text, "the user ended this session's control") {
		t.Fatalf("after Disconnect: %q", text)
	}
	if screen.released != 6 {
		t.Fatalf("%d of 6 controls were released", screen.released)
	}
}

func TestNoControlToolsWithoutControls(t *testing.T) {
	r := newComputerRig(t)
	caller, err := r.am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := connect(t, r.srv, caller.ID).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "computer_controls" {
			t.Fatal("a computer whose controls cannot be read offers to read them")
		}
	}
}
