package workspace

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPromptStep(t *testing.T) {
	tops := []core.Points{-300, 100, 101, 400}
	for _, c := range []struct {
		top  core.Points
		by   int
		want int
	}{
		{100, -1, 0}, {100, 1, 3}, {-300, -1, -1}, {-400, 1, 0}, {400, 1, 4}, {250, -1, 2}, {250, 1, 3},
	} {
		if got := promptStep(tops, c.top, c.by); got != c.want {
			t.Errorf("from %v by %d: prompt %d, want %d", c.top, c.by, got, c.want)
		}
	}
	if promptStep(nil, 0, -1) != -1 || promptStep(nil, 0, 1) != 0 {
		t.Error("a conversation without prompts has one to go to")
	}
}

func TestPromptKeysGoThroughTheConversation(t *testing.T) {
	const view = "id:conversation"
	var app *state.AppState
	a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		app.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "ws", Status: protocol.SessionStatusIdle}})
		_ = app.Chat.Display.Set(string(chatview.DisplayFull))
		conversation := NewSessionConversation(cx, app, app.SelectedSessionID.Get, chat.NewConversationState(cx))
		conversation.followPromptKeys(cx, state.ChatPaneMain)
		return core.View{Style: core.Style{Height: core.Pt(500)}, Children: []core.Node{
			shortcuts.Bindings(app, func(id string) bool {
				action, _ := state.ShortcutActionByID(id)
				return action.Run != nil && action.Run(app)
			}),
			conversation.Viewport(cx, strings.TrimPrefix(view, "id:"), 600, func(*core.Scope) core.Node { return nil }, func() bool { return false }),
			core.Input{TestID: "composer", AutoFocus: true, Multiline: true, Value: func() string { return "two\nlines" }},
		}}
	}, nsgotest.Size(700, 540), nsgotest.Idiom(core.IdiomDesktop))
	var rows []protocol.TimelineRow
	for seq := int64(1); seq <= 41; seq++ {
		item := protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("Reply %d.", seq)}
		if slices.Contains([]int64{1, 15, 29, 41}, seq) {
			item = protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: fmt.Sprintf("Prompt %d", seq)}
		}
		rows = append(rows, protocol.TimelineRow{SessionID: "a", Sequence: seq, Item: item})
	}
	a.Post(func() {
		app.ActiveNav.Set(state.NavWorkspace)
		app.ActivePane.Set(state.PaneChat)
		app.SelectedWorkspaceID.Set("ws")
		app.SelectedSessionID.Set("a")
		app.TimelineSignal("a").Set(rows)
		app.TimelineView("a").Loaded.Set(true)
	})
	a.Settle()
	atTop := func(when string, seq int) {
		t.Helper()
		a.Settle()
		top := a.Find(view).WindowFrame().Origin.Y
		if y := a.Find(fmt.Sprintf("%s >> text:/^Prompt %d$/", view, seq)).WindowFrame().Origin.Y; y < top || y > top+100 {
			t.Fatalf("%s: prompt %d stands %v below the top", when, seq, y-top)
		}
	}
	atEnd := func(when string) {
		t.Helper()
		a.Settle()
		v := a.Find(view).Children[0]
		if v.Offset.Y+v.Frame.Size.Height < v.Content.Height-2 {
			t.Fatalf("%s: the conversation rests at %v of %v", when, v.Offset.Y, v.Content.Height)
		}
	}
	atEnd("on opening")
	a.Key("mod+alt+up")
	atTop("one back", 29)
	a.Key("mod+alt+up")
	atTop("two back", 15)
	a.Key("mod+alt+down")
	atTop("forward again", 29)
	a.Key("mod+alt+down")
	atEnd("past the last one that can reach the top")
	for range 5 {
		a.Key("mod+alt+up")
		a.Settle()
	}
	atTop("before the first one", 1)
	a.Post(func() { app.ActivePane.Set(state.PaneEditor) })
	a.Settle()
	a.Key("mod+alt+down")
	atTop("with another pane on screen", 1)
}
