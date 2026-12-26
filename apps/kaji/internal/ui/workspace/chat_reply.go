package workspace

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// replyAction is something to do with one message, a button by it and an item in its menu.
type replyAction struct {
	id    string
	icon  func() *core.SVG
	label func(*core.Scope) string
	// shown is nil for an action every conversation has.
	shown func() bool
	run   func()
}

// menuItem is the action in a menu, and button by its message; prefix starts their test IDs.
func (a replyAction) menuItem(cx *core.Scope, prefix string) core.Node {
	return a.whenShown(motion.MenuItem{TestID: prefix + a.id, Icon: a.icon, TextFunc: func() string { return a.label(cx) }, OnSelect: a.run})
}

func (a replyAction) button(cx *core.Scope, prefix string) core.Node {
	return a.whenShown(motion.IconButton{TestID: prefix + a.id, Icon: a.icon, Size: 24, LabelFunc: func() string { return a.label(cx) }, OnPress: a.run})
}

func (a replyAction) whenShown(node core.Node) core.Node {
	if a.shown == nil {
		return node
	}
	return core.Show{When: a.shown, Then: func(*core.Scope) core.Node { return node }}
}

// replyNode is one reply of session sessionID. first shows who speaks and last the actions; a turn's other replies keep their actions in the menu.
func replyNode(cx *core.Scope, app *state.AppState, sessionID func() string, itemFn func() protocol.TimelineRow, first, last func() bool) core.Node {
	row := core.Untracked(cx, itemFn)
	translation := TranslationOf(app, sessionID, itemFn, nil)
	replyText := core.NewMemo(cx, translation.Text)
	selection := core.NewSignalFunc(cx, core.TextSelection{}, nil)
	reviewing := core.NewSignal(cx, false)
	spokenKey := func() string { return state.SpokenKey(sessionID(), itemFn().Item.ID) }
	beingRead := core.NewMemo(cx, func() bool { return app.ReadingAloud.Get() == spokenKey() }).Get
	read := func() { app.ToggleReadAloud(core.Untracked(cx, spokenKey), replyText.GetUntracked()) }
	actions := []replyAction{
		{id: "copy", icon: lucide.Copy, label: locales.SessionCopyMessage, run: func() {
			cx.SetClipboard(replyText.GetUntracked())
			app.NotifyInfo(locales.ChatCopiedResponse(cx))
		}},
		{id: "translate", icon: lucide.Languages, label: translation.Label, shown: translation.Offered, run: func() { translation.Toggle(cx) }},
		{id: "rule", icon: lucide.BookOpen, label: locales.TaskRuleReview, run: func() { reviewing.Set(true) }},
		{id: "read", icon: lucide.Volume2, label: locales.ChatReadAloud, shown: func() bool { return !beingRead() }, run: read},
		{id: "read-stop", icon: lucide.Square, label: locales.ChatReadAloudStop, shown: beingRead, run: read},
		{id: "fork", icon: lucide.GitFork, label: locales.ChatForkFromHere, run: func() {
			if id := core.Untracked(cx, sessionID); id != "" {
				app.ForkSession(id, itemFn().Sequence)
			}
		}},
		// The rewind dialog acts on the session in the main view, so the split's rows leave it out.
		{id: "rewind", icon: lucide.RotateCcw, label: locales.ChatRewindToHere, shown: func() bool { return sessionID() == app.SelectedSessionID.Get() }, run: func() {
			r := itemFn()
			app.RewindTargetRow.Set(&r)
		}},
	}
	menu, buttons := make([]core.Node, 0, len(actions)), make([]core.Node, 0, len(actions))
	for _, a := range actions {
		menu, buttons = append(menu, a.menuItem(cx, "reply-menu-")), append(buttons, a.button(cx, "reply-"))
	}
	firstMemo := core.NewMemo(cx, first).Get
	lastMemo := core.NewMemo(cx, last).Get
	fileLinks := core.NewMemoFunc(cx, func() []string { return ExtractFileLinkTokens(itemFn().Item.Text) }, slices.Equal)
	metrics := core.NewMemo(cx, func() string { return turnMetrics(itemFn().Item) })
	hasDuration := core.NewMemo(cx, func() bool { return itemFn().Item.TurnDurationMs > 0 }).Get
	return core.Group{
		ui.ContextMenu{Children: menu, Trigger: chat.Message{Children: []core.Node{
			core.Show{When: firstMemo, Then: func(cx *core.Scope) core.Node { return replySpeaker(cx, app, sessionID) }},
			core.View{
				Style: core.Style{Position: core.Relative},
				Children: []core.Node{
					reading.Text(cx, app, ui.TextView{
						TestID:          "assistant-message",
						MarkdownFunc:    replyText.Get,
						Options:         textview.Options{Streaming: row.Item.Streaming},
						FadeIn:          140 * time.Millisecond,
						Selectable:      true,
						OnTextSelection: selection.Set,
						OnLinkPress:     func(e textview.LinkPressEvent) { reviewdata.OpenReplyLink(app, e.URL) },
						LinkMenu:        referenceLinkMenu(cx, app, func(url string) chatview.Link { return chatview.ClassifyLink(url, reviewdata.WorkspaceRoot(app)) }),
						RenderImage:     func(cx *core.Scope, img textview.Image) core.Node { return reviewdata.ReplyImage(cx, app, img) },
						OnImagePress:    func(img textview.Image) { reviewdata.OpenReplyImage(app, core.Untracked(cx, sessionID), img) },
						Extensions:      []textview.Extension{reviewdata.RedactedExtension},
						RenderCustom:    reviewdata.RedactedChip,
					}),
					quoteSelectionButton(cx, selection, func(text string) {
						app.AttachResponseQuote(core.Untracked(cx, sessionID), itemFn().Item.ID, text)
					}),
				},
			},
			translation.line(cx),
			// Clickable file-path chips extracted from assistant response (opens directly in Editor!)
			core.Show{
				When: func() bool { return len(fileLinks.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Margin: core.Edges{Top: 6}},
						Children: []core.Node{
							core.Each(fileLinks.Get, func(p string) string { return p },
								func(cx *core.Scope, item func() string, _ func() int) core.Node {
									path := item()
									reference := func() chatview.Link { return chatview.FileReference(path, reviewdata.WorkspaceRoot(app)) }
									return referenceMenu(cx, app, reference, core.View{
										Desktop: app.DragOut(func() string { return reference().Path }),
										Children: []core.Node{motion.Action{
											TestID:  "reply-file-" + path,
											Text:    path,
											Icon:    lucide.FileCode,
											Variant: ui.ButtonOutline,
											Size:    ui.SizeSmall,
											OnPress: func() { app.OpenFileLink(path) },
										}},
									})
								}),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return lastMemo() || metrics.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 8, Margin: core.Edges{Top: 4}},
						Children: []core.Node{
							core.Show{When: lastMemo, Then: func(*core.Scope) core.Node {
								return core.View{TestID: "reply-actions", Style: core.Style{Direction: core.Row, Gap: 4}, Children: buttons}
							}},
							turnFooter(cx, app, itemFn, hasDuration, metrics.Get),
						},
					}
				},
			},
		}}},
		ruleReview(cx, app, sessionID, itemFn, reviewing),
	}
}

func replySpeaker(cx *core.Scope, app *state.AppState, sessionID func() string) core.Node {
	speaker := func() string {
		if a := app.Session(sessionID()); a != nil {
			return reviewdata.NonEmpty(a.Title, a.Provider)
		}
		return sessionID()
	}
	return core.View{TestID: "reply-speaker", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9, Padding: core.Symmetric(4, 0)}, Children: []core.Node{
		motion.Portrait("ken", 34), theme.Textf(speaker, 14, ui.Semibold, ui.ColorsOf(cx).Accent),
		core.View{Style: core.Style{Height: core.Pt(1), FlexGrow: 1, Background: core.RGBA(0xcca65e, .48)}},
	}}
}

// turnFooter is what the turn changed and what it took, once its final reply carries them.
func turnFooter(cx *core.Scope, app *state.AppState, itemFn func() protocol.TimelineRow, hasDuration func() bool, metrics func() string) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap},
		Children: []core.Node{
			core.Show{
				When: hasDuration,
				Then: func(cx *core.Scope) core.Node {
					return turnDiffChip(cx, app, func() string { return itemFn().Item.TurnID })
				},
			},
			core.Show{
				When: func() bool { return metrics() != "" },
				Then: func(cx *core.Scope) core.Node {
					return ui.Tooltip{
						TestID:   "turn-metrics-tip",
						TextFunc: func() string { return turnMetricsDetail(cx, itemFn().Item) },
						Trigger:  core.Text{TestID: "turn-metrics", ContentFunc: metrics, Style: core.Style{FontSize: 11, FontVariant: core.FontTabularNums}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted)},
					}
				},
			},
		},
	}
}

// turnMetrics sums a turn up as its model, its time and the tokens it read and wrote: "gpt-5 · 30m 05s · 123.0k / 7.9k".
func turnMetrics(it protocol.TimelineItem) string {
	var parts [3]string
	n := 0
	if it.TurnModel != "" {
		parts[n] = it.TurnModel
		n++
	}
	if it.TurnDurationMs > 0 {
		parts[n] = turnTime(it)
		n++
	}
	if u := it.TurnUsage; u != nil && (u.InputTokens > 0 || u.OutputTokens > 0) {
		parts[n] = CompactCount(int(u.InputTokens)) + " / " + CompactCount(int(u.OutputTokens))
		n++
	}
	switch n {
	case 0:
		return ""
	case 1:
		return parts[0]
	case 2:
		return parts[0] + " · " + parts[1]
	default:
		return parts[0] + " · " + parts[1] + " · " + parts[2]
	}
}

// turnTime rounds a turn of less than a second up to one.
func turnTime(it protocol.TimelineItem) string {
	return FormatElapsed(max(time.Duration(it.TurnDurationMs)*time.Millisecond, time.Second))
}

// turnMetricsDetail names turnMetrics' numbers and gives them in full, with the cost.
func turnMetricsDetail(cx *core.Scope, it protocol.TimelineItem) string {
	var lines []string
	if it.TurnDurationMs > 0 {
		lines = append(lines, locales.ChatTurnTook(cx, turnTime(it)))
	}
	if u := it.TurnUsage; u != nil {
		number := func(n int64) string { return i18n.FormatInteger(i18n.Language(cx), float64(n)) }
		if u.InputTokens > 0 || u.OutputTokens > 0 {
			lines = append(lines, locales.ChatTurnTokens(cx, number(int64(u.InputTokens)), number(int64(u.OutputTokens))))
		}
		if u.TotalCostUSD > 0 {
			lines = append(lines, locales.ChatTurnCost(cx, fmt.Sprintf("$%.4f", u.TotalCostUSD)))
		}
	}
	return strings.Join(lines, "\n")
}
