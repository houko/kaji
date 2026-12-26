package workspace

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// eventText says in words what e, the event of row, is about, or nothing for one this version does not know. Phones say the same.
func eventText(cx *core.Scope, app *state.AppState, row protocol.TimelineRow, e chatview.Event) string {
	name := e.Source
	// A source without a title is named by its ID, which its session may have a title for by now.
	if a := app.EventSource(row); a != nil && a.Title != "" && (name == "" || name == a.ID) {
		name = a.Title
	}
	switch e.Name {
	case "session_finished":
		return locales.EventSessionFinished(cx, name)
	case "session_errored":
		return locales.EventSessionErrored(cx, name)
	case "session_needs_permission":
		return locales.EventSessionNeedsPermission(cx, name)
	case "session_closed":
		return locales.EventSessionClosed(cx, name)
	case "session_question":
		return locales.EventSessionQuestion(cx, name)
	case "session_reply":
		return locales.EventSessionReply(cx, name)
	case "session_message":
		return locales.EventSessionMessage(cx, name)
	case "plugin_continue":
		return locales.EventPluginContinue(cx, name)
	case "lock_granted":
		return locales.EventLockGranted(cx, name)
	case "lock_lost":
		return locales.EventLockLost(cx, name)
	case "checks_failed":
		return locales.EventChecksFailed(cx, name)
	case "checks_given_up":
		return locales.EventChecksGivenUp(cx, name)
	}
	return ""
}

func eventIcon(name string) func() *core.SVG {
	switch name {
	case "session_finished":
		return lucide.CircleCheck
	case "session_errored":
		return lucide.CircleAlert
	case "session_needs_permission":
		return lucide.ShieldQuestionMark
	case "session_closed":
		return lucide.CircleX
	case "session_question":
		return lucide.CircleQuestionMark
	case "plugin_continue":
		return lucide.Puzzle
	case "lock_granted":
		return lucide.Lock
	case "lock_lost":
		return lucide.LockOpen
	case "checks_failed", "checks_given_up":
		return lucide.CircleAlert
	}
	return lucide.MessageSquareText
}

// eventRow is one line for something the daemon told the session about. Pressing it opens the session it came from, and the arrow the whole message.
func eventRow(cx *core.Scope, app *state.AppState, sessionID func() string, itemFn func() protocol.TimelineRow, conv *chat.ConversationState) core.Node {
	colors := ui.ColorsOf(cx)
	event := func() chatview.Event { e, _ := chatview.EventOf(itemFn()); return e }
	id := core.Untracked(cx, itemFn).Item.ID
	key := func() string {
		return app.ActiveHostID.Get() + "/" + sessionID() + "/r:" + fmt.Sprint(itemFn().Sequence)
	}
	expanded := func() bool { return app.Chat.Disclosure.Get()[key()] && event().Text != "" }
	toggle := func() {
		next := !core.Untracked(cx, expanded)
		setDisclosure(app, core.Untracked(cx, key), next)
		if next {
			pinTurn(app, sessionID(), itemFn().Sequence)
			conv.StopFollowing()
		}
	}
	tint := func() core.Color {
		if name := event().Name; name == "session_errored" || name == "checks_given_up" {
			return theme.StatusDanger(cx.Dark())
		}
		return colors.Muted()
	}
	// The notice that Kaji stopped says how to go on, which a narrow window must not cut off.
	lines := 1
	if core.Untracked(cx, event).Name == "checks_given_up" {
		lines = 3
	}
	return core.View{
		TestID: "event-" + id,
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					motion.Button{
						TestID: "event-source-" + id,
						LabelFunc: func() string {
							text := eventText(cx, app, itemFn(), event())
							if app.EventSource(itemFn()) != nil {
								text += ". " + locales.ShellOpen(cx)
							}
							return text
						},
						OnPress: func(core.PressEvent) {
							if app.EventSource(itemFn()) != nil {
								app.OpenEventSource(sessionID(), itemFn())
							} else if event().Text != "" {
								toggle()
							}
						},
						Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(4, 6), CornerRadius: 6, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
						Children: []core.Node{
							theme.IconOf(func() *core.SVG { return eventIcon(event().Name)() }, 14, tint),
							core.Text{ContentFunc: func() string { return eventText(cx, app, itemFn(), event()) }, MaxLines: lines, Style: core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(func() core.Color {
								if event().Name == "session_errored" {
									return theme.StatusDanger(cx.Dark())
								}
								return colors.Text()
							})},
							core.Show{When: func() bool { return event().Preview != "" }, Then: func(*core.Scope) core.Node {
								return core.Text{TestID: "event-preview", ContentFunc: func() string { return event().Preview }, MaxLines: 1, Style: core.Style{FontSize: 12, FlexShrink: core.Shrink(3), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted)}
							}},
						},
					},
					core.Show{When: func() bool { return strings.TrimSpace(event().Text) != "" }, Then: func(*core.Scope) core.Node {
						return motion.Button{
							TestID:    "event-expand-" + id,
							LabelFunc: func() string { return locales.EventShowMessage(cx) },
							Expanded:  expanded,
							OnPress:   func(core.PressEvent) { toggle() },
							Style:     core.Style{Width: core.Pt(24), Height: core.Pt(24), CornerRadius: 6, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
							StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
							Children: []core.Node{theme.IconOf(func() *core.SVG {
								if expanded() {
									return lucide.ChevronDown()
								}
								return lucide.ChevronRight()
							}, 14, colors.Muted)},
						}
					}},
				},
			},
			motion.Reveal{When: expanded, Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style:     core.Style{Padding: core.All(10), Margin: core.Edges{Top: 4}, CornerRadius: 8},
					StyleFunc: theme.Filled(colors.Inset),
					Children:  []core.Node{selectableToolLog(cx, app, func() string { return event().Text }, nil, conv)},
				}
			}},
		},
	}
}
