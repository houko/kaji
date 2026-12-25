package shortcuts

import (
	"bytes"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// received collects what a terminal sends its program.
type received struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (r *received) has(b []byte) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return bytes.Contains(r.buf.Bytes(), b)
}

// TestGlobalKeysLeaveTheFocusedTerminalItsKeys checks that off Apple platforms, where mod is Control, a focused terminal gets Control+D, Control+J, Control+W and Escape rather than the Review and Terminal toggles, Close split and Stop bound to mod+d, mod+j, mod+w and Escape, even after the global keys were bound again while it had the focus (here as the split opens), and that the global keys work again once it loses the focus.
func TestGlobalKeysLeaveTheFocusedTerminalItsKeys(t *testing.T) {
	prog, conn := net.Pipe()
	var got received
	go func() {
		b := make([]byte, 256)
		for {
			n, err := prog.Read(b)
			got.mu.Lock()
			got.buf.Write(b[:n])
			got.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	term, err := terminal.New(terminal.Options{Conn: conn})
	if err != nil {
		t.Skipf("no terminal here: %v", err)
	}
	t.Cleanup(func() { term.Close(); prog.Close() })

	var app *state.AppState
	var ran []string
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = &state.AppState{
			Shell:               shortcutShell(cx),
			ScriptRuns:          core.NewMemoFunc(cx, func() []protocol.ScriptStatus { return nil }, nil),
			CompactLayout:       core.NewSignal(cx, false),
			ActiveNav:           core.NewSignal(cx, state.NavWorkspace),
			ActivePane:          core.NewSignal(cx, state.PaneChat),
			SelectedWorkspaceID: core.NewSignal(cx, "ws-1"),
			SelectedSessionID:   core.NewSignal(cx, ""),
			SplitSessionID:      core.NewSignal(cx, ""),
			FocusedChatPane:     core.NewSignal(cx, state.ChatPaneMain),
			SplitPane:           core.NewSignal(cx, state.PaneKind("")),
			ServerInfo:          core.NewSignal(cx, protocol.ServerInfoPayload{}),
			FocusedTerminalID:   core.NewSignal(cx, ""),
		}
		return core.View{Style: core.Style{Width: core.Pt(600), Height: core.Pt(400)}, Children: []core.Node{
			Bindings(app, func(id string) bool {
				ran = append(ran, id)
				return true
			}),
			terminal.View{
				TestID:   "term",
				Label:    "Terminal",
				Terminal: term,
				OnFocus:  func() { app.TerminalFocusGained("t1") },
				OnBlur:   func() { app.TerminalFocusLost("t1") },
				Style:    core.Style{FlexGrow: 1},
			},
			core.View{TestID: "elsewhere", Focusable: func() bool { return true }, Style: core.Style{Height: core.Pt(20)}},
		}}
	}, nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop}))

	ui.Focus("label:Terminal")
	ui.WaitUntil(3*time.Second, func() bool { return app.FocusedTerminalID.GetUntracked() == "t1" })
	// Opening the split makes Close split live, which binds the global keys again, newer than the terminal's.
	app.SplitPane.Set(state.PaneDiff)
	ui.Settle()
	for _, k := range []struct {
		key  string
		sent byte
	}{{"ctrl+d", 0x04}, {"ctrl+j", '\n'}, {"ctrl+w", 0x17}, {"escape", 0x1b}} {
		ui.Key(k.key)
		if len(ran) != 0 {
			t.Fatalf("in the focused terminal %s ran %v, want it sent to the program", k.key, ran)
		}
		ui.WaitUntil(3*time.Second, func() bool { return got.has([]byte{k.sent}) })
	}

	// The terminal losing the focus leaves the keys to the app again.
	ui.Focus("id:elsewhere")
	ui.WaitUntil(3*time.Second, func() bool { return app.FocusedTerminalID.GetUntracked() == "" })
	ui.Key("ctrl+d")
	if !slices.Equal(ran, []string{"pane.review.toggle"}) {
		t.Fatalf("outside the terminal ctrl+d ran %v, want the Review toggle", ran)
	}
}
