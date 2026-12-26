//go:build !js

package settings

import (
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const roundingReply = "The totals now round half to even, as `math.RoundToEven` does, so a long column of prices no longer drifts upwards.\n\n" +
	"```go\n// total adds the lines of an order in cents.\nfunc total(lines []Line) int64 {\n\tvar sum float64\n\tfor _, l := range lines {\n\t\tsum += float64(l.Quantity) * l.Price * (1 - l.Discount)\n\t}\n\treturn int64(math.RoundToEven(sum * 100))\n}\n```\n\n" +
	"| Order | Lines | Before | After |\n| --- | ---: | ---: | ---: |\n| 1042 | 3 | 18.01 | 18.00 |\n| 1043 | 7 | 42.51 | 42.50 |\n\nThe tests in `order_test.go` cover both orders."

// seedRounding is the home of a daemon with a session whose reply has code in it.
func seedRounding(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "storefront-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.SaveProject(protocol.Project{ID: "proj-shop", Name: "Shop", Path: dir}))
	must(st.SaveWorkspace(protocol.Workspace{ID: "ws-orders", ProjectID: "proj-shop", Title: "Round the totals", Cwd: dir}))
	must(st.SaveSession(protocol.SessionSnapshot{ID: "se-orders", WorkspaceID: "ws-orders", ProjectID: "proj-shop", Cwd: dir, Title: "Round the totals", Provider: "claude", Model: "claude-opus-5-5", Status: protocol.SessionStatusIdle}))
	for _, it := range []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, Text: "The total of a long order is a cent too high. Fix the rounding."},
		{Type: protocol.TimelineAssistantMessage, Text: roundingReply},
	} {
		must(st.AppendTimelineRow("se-orders", 0, it))
	}
	return home
}

// codeFonts are the fonts that CodeFont looks for, best first.
var codeFonts = []string{"Courier New", "Noto Sans Mono", "Noto Sans Mono CJK JP", "DejaVu Sans Mono"}

// CodeFont chooses a font for code and a wider conversation in the settings and finds both in the session.
func CodeFont(t *testing.T) {
	if fixture.Headless() {
		listed := state.SystemFonts
		state.SystemFonts = func() []core.SystemFontFamily {
			return []core.SystemFontFamily{{Name: "Courier New", Monospace: true, Latin: true}, {Name: "Helvetica", Latin: true}, {Name: "Menlo", Monospace: true, Latin: true}}
		}
		t.Cleanup(func() { state.SystemFonts = listed })
	}
	// macOS and Windows come with Courier New; a Linux machine has the first of the others that its packages brought.
	installed := state.MonospacedFonts()
	at := slices.IndexFunc(codeFonts, func(name string) bool { return slices.Contains(installed, name) })
	if at < 0 {
		t.Fatalf("none of %q is among the fonts for code here: %q", codeFonts, installed)
	}
	font := codeFonts[at]
	family := strconv.Quote(font) + ", monospace"
	d, err := server.Start(server.Options{HomeDir: seedRounding(t), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1600, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:ws-row-ws-orders", 15*time.Second)
	app.Post(func() { st.ExplorerOpen.Set(false) })
	session := func(shot string) (reply core.Points, families []string) {
		t.Helper()
		app.Press("id:ws-row-ws-orders")
		app.WaitFor("text:/^The totals now round/", 10*time.Second)
		app.Settle()
		app.Screenshot(shot)
		return app.Find("id:assistant-message").Frame.Size.Width, familiesIn(app.Find("id:assistant-message"))
	}
	width, families := session("code-font/session-before")
	if width > 760 || slices.Contains(families, family) {
		t.Fatalf("the reply is %v wide and shown in %q", width, families)
	}

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, state.SettingsAppearance)
	app.WaitFor("id:settings-code-font", 3*time.Second)
	app.ScrollIntoView("id:settings-chat-width")
	app.Press("id:settings-chat-width")
	app.Press("id:settings-chat-width-1")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.Chat.Width.GetUntracked() == state.ChatWidthWide })
	app.Press("id:settings-code-font")
	app.WaitFor("text:"+font, 5*time.Second)
	app.Settle()
	app.Screenshot("code-font/fonts")
	if app.Exists("text:Helvetica") {
		t.Error("a font that is not monospaced is offered for code")
	}
	app.Press("text:" + font)
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.CodeFont.GetUntracked() == font })
	app.Settle()
	app.Screenshot("code-font/settings")
	app.Press("id:btn-settings-back")

	width, families = session("code-font/session-after")
	if width <= 760 || !slices.Contains(families, family) {
		t.Fatalf("the reply is %v wide and shown in %q", width, families)
	}
}

// familiesIn are the font families of the texts in and below v.
func familiesIn(v *nsgotest.View) []string {
	out := []string{v.TextStyle.Font.Family}
	for _, s := range v.Spans {
		out = append(out, s.Style.Font.Family)
	}
	for _, c := range v.Children {
		out = append(out, familiesIn(c)...)
	}
	return out
}
