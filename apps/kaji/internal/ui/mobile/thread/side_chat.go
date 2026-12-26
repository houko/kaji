package thread

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sideChatSheet is a side chat on a phone, over the conversation it is about.
func sideChatSheet(cx *core.Scope, app *state.AppState) core.Node {
	open := func() bool { return app.SplitPane.Get() == state.PaneSideChat && app.SideChatID.Get() != "" }
	conv, draft := chat.NewConversationState(cx), core.NewSignal(cx, "")
	// The side chat stays while the sheet slides out, so its content does not vanish before it.
	shown := core.NewSignal(cx, "")
	cx.Effect(func() {
		if id := app.SideChatID.Get(); id != "" && id != shown.GetUntracked() {
			shown.Set(id)
			draft.Set("")
		}
	})
	side := func() protocol.SessionSnapshot {
		if a := app.Session(shown.Get()); a != nil {
			return *a
		}
		return protocol.SessionSnapshot{}
	}
	rows := core.NewMemoFunc(cx, func() []protocol.TimelineRow {
		if id := shown.Get(); id != "" {
			return app.TimelineSignal(id).Get()
		}
		return nil
	}, nil).Get
	steps := core.NewMemoFunc(cx, func() []chatview.Step { return chatview.Steps(rows()) }, nil).Get
	running := func() bool {
		s := side().Status
		return s == protocol.SessionStatusRunning || s == protocol.SessionStatusInitializing
	}
	main := func() { app.OpenSideChatInMain(shown.GetUntracked()) }
	send := func() {
		text := draft.GetUntracked()
		draft.Set("")
		app.SendSideChatPrompt(shown.GetUntracked(), text, func(text string) {
			if strings.TrimSpace(draft.GetUntracked()) == "" {
				draft.Set(text)
			}
		})
	}
	return phone.Sheet{TestID: "compact-side-chat-sheet", Open: open, OnClose: app.CloseSideChat, Fill: true,
		Title: func() string { return reviewdata.NonEmpty(side().Title, locales.SideChatTitle(cx)) },
		Trailing: core.View{Style: core.Style{Direction: core.Row, FlexShrink: core.NoShrink}, Children: []core.Node{
			core.Show{When: func() bool { return state.SideChatAnswer(rows()) != "" }, Then: func(cx *core.Scope) core.Node {
				return phone.TextAction(cx, "side-chat-add-to-chat", reviewdata.Saying(cx, locales.SideChatAddToChat), func() {
					app.AddSideChatToChat(shown.GetUntracked())
					app.CloseSideChat()
				})
			}},
			phone.IconButton{TestID: "side-chat-open-main", Icon: lucide.Maximize2, Size: 20, Label: reviewdata.Saying(cx, locales.SideChatOpenMain), OnPress: main},
		}},
		Children: []core.Node{
			core.View{Style: phone.Fill, Children: []core.Node{chat.Conversation{TestID: "side-chat-conversation", State: conv, JumpLabel: locales.ChatJumpToLatest(cx), Children: []core.Node{
				core.View{Style: core.Style{Padding: core.Symmetric(8, 0)}, Children: []core.Node{
					core.Show{When: func() bool { return len(rows()) == 0 && !running() }, Then: func(cx *core.Scope) core.Node {
						return phone.Pad(0, phone.Label(reviewdata.Saying(cx, locales.SideChatEmpty), phone.TypeBody, phone.ColorsOf(cx).Muted, 0))
					}},
					core.EachFunc(steps, func(s chatview.Step) string { return s.Key }, reviewui.EqualStep, func(cx *core.Scope, step func() chatview.Step, _ func() int) core.Node {
						if core.Untracked(cx, step).Row().Item.Type != protocol.TimelineUserMessage {
							return reviewui.SubagentStep(cx, app, step)
						}
						return core.View{Style: core.Style{AlignItems: core.AlignEnd, Padding: core.Edges{Top: 10, Bottom: 10, Left: 60, Right: phone.Inset}}, Children: []core.Node{
							phoneBubble(cx, func() string { return step().Row().Item.Text }, func(*core.Scope) core.Node { return core.Group(nil) }),
						}}
					}),
				}},
			}}}},
			core.Show{When: running, Then: func(cx *core.Scope) core.Node {
				colors := phone.ColorsOf(cx)
				return core.View{TestID: "side-chat-running", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9, Padding: core.Edges{Left: phone.Inset, Right: 8}, FlexShrink: core.NoShrink}, Children: []core.Node{
					ui.Spinner{Size: 16, LineWidth: 2, Tint: colors.Muted},
					phone.Label(reviewdata.Saying(cx, locales.SessionStatusRunning), phone.TypeMeta.Merge(phone.Grow), colors.Muted, 1),
					phone.TextAction(cx, "side-chat-stop", reviewdata.Saying(cx, locales.SessionStop), func() { app.StopSideChat(shown.GetUntracked()) }),
				}}
			}},
			// Its questions need the cards of a conversation of its own; what it asks permission for shows in the parent's too.
			core.Show{When: func() bool { return len(side().PendingQuestions) > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "side-chat-awaiting-input", Style: core.Style{Gap: 10, Padding: core.Symmetric(8, phone.Inset), FlexShrink: core.NoShrink}, Children: []core.Node{
					phone.Label(reviewdata.Saying(cx, locales.SideChatAwaitingInput), phone.TypeBody, phone.ColorsOf(cx).Text, 0),
					phone.Button{Kind: phone.Primary, Text: reviewdata.Saying(cx, locales.SideChatOpenMain), OnPress: main},
				}}
			}},
			switchRow(cx, "side-chat-allow-changes", reviewdata.Saying(cx, locales.SideChatAllowChanges), func() bool { return !side().ReadOnly }, func(on bool) { app.AllowSideChatChanges(shown.GetUntracked(), on) }),
			phone.Composer{TestID: "side-chat-composer", SendID: "side-chat-send", Value: draft.Get, OnChange: draft.Set, Placeholder: reviewdata.Saying(cx, locales.SideChatPlaceholder), SendLabel: reviewdata.Saying(cx, locales.SessionSend), Disabled: func() bool { return !phone.Online(app) }, OnSend: send},
		}}
}
