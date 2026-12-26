package thread

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// threadSheet is a sheet or a dialog about one message. The message stays while it closes, so its content does not vanish before it.
type threadSheet struct {
	open *core.Signal[bool]
	row  *core.Signal[protocol.TimelineRow]
}

func newThreadSheet(cx *core.Scope) threadSheet {
	return threadSheet{open: core.NewSignal(cx, false), row: core.NewSignalFunc(cx, protocol.TimelineRow{}, nil)}
}

func (s threadSheet) show(row protocol.TimelineRow) { s.row.Set(row); s.open.Set(true) }
func (s threadSheet) close()                        { s.open.Set(false) }

// actions are what a message offers: on a long press, and by name to assistive technology.
func (t *phoneThread) actions(cx *core.Scope, row protocol.TimelineRow) []phone.ActionRow {
	app, item := t.App, row.Item
	id := core.Untracked(cx, t.SessionID)
	action := func(id string, icon phone.Icon, text func(*core.Scope) string, run func()) phone.ActionRow {
		return phone.ActionRow{TestID: id, Icon: icon, Text: func() string { return text(cx) }, OnPress: run}
	}
	// said is the message as it shows: a reply can show its translation.
	said, translation := phoneMessageCopyText(item), workspace.TranslationOf(app, t.SessionID, func() protocol.TimelineRow { return row }, readableReply)
	if item.Type == protocol.TimelineAssistantMessage {
		said = translation.Text()
	}
	rows := []phone.ActionRow{
		action("message-copy", lucide.Copy, locales.ActionCopy, func() {
			cx.SetClipboard(said)
			cx.PlayHaptic(core.HapticLight)
		}),
		action("message-select", lucide.TextCursorInput, locales.PhThreadSelectText, func() { t.selecting.show(row) }),
	}
	if item.Type == protocol.TimelineUserMessage {
		return append(rows, action("message-copy-prompt-link", lucide.Link, locales.ComposerCopyPromptLink, func() {
			cx.SetClipboard(app.MessagePromptLink(id, item.Text))
			app.NotifyInfo(locales.ComposerPromptLinkCopied(cx))
		}))
	}
	if !item.Streaming {
		rows = append(rows, action("message-quote", lucide.TextQuote, locales.ComposerQuote, func() { t.quote(cx, row) }))
	}
	if translation.Offered() {
		rows = append(rows, action("message-translate", lucide.Languages, translation.Label, func() { translation.Toggle(cx) }))
	}
	rows = append(rows,
		action("message-speak", lucide.Volume2, locales.ChatReadAloud, func() { app.SpeakText(said) }),
		action("message-rule", lucide.BookOpen, locales.PhThreadSaveRule, func() { t.ruling.show(row) }),
		action("message-fork", lucide.GitFork, locales.PhThreadForkHere, func() { t.forking.show(row) }),
		action("message-rewind", lucide.RotateCcw, locales.PhThreadRewind, func() { t.rewinding.show(row) }),
	)
	if item.TurnModel != "" || item.TurnDurationMs > 0 || item.TurnUsage != nil {
		rows = append(rows, action("message-details", lucide.Info, locales.PhThreadDetails, func() { t.details.show(row) }))
	}
	for i, link := range workspace.ExtractFileLinkTokens(item.Text) {
		rows = append(rows, phone.ActionRow{TestID: "message-file-" + strconv.Itoa(i), Icon: lucide.FileCode, Text: func() string { return link }, CutStart: true, Push: true, OnPress: func() { app.OpenFileLink(link) }})
	}
	return rows
}

// sheets are what the conversation opens over itself.
func (t *phoneThread) sheets(cx *core.Scope) core.Node {
	app := t.App
	cx.Effect(func() {
		if t.rewinding.open.Get() {
			app.Rewind.Load(t.rewinding.row.Get())
		}
	})
	return core.Group{
		phone.Sheet{TestID: "thread-message", Open: t.menu.open.Get, OnClose: t.menu.close, Title: func() string { return locales.PhThreadDetails(cx) }, NoTitle: true, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			var rows []core.Node
			for _, r := range t.actions(cx, t.menu.row.Get()) {
				run := r.OnPress
				r.OnPress = func() { t.menu.close(); run() }
				rows = append(rows, r)
			}
			return phone.Actions(cx, rows...)
		})}},
		t.selectSheet(cx),
		phone.Sheet{TestID: "thread-rewind", Open: t.rewinding.open.Get, OnClose: t.rewinding.close, Title: func() string { return locales.PhThreadRewindAsk(cx) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
			mode := func(name string, icon phone.Icon, text func(*core.Scope) string) core.Node {
				return phone.ActionRow{TestID: "thread-rewind-" + name, Icon: icon, Text: func() string { return text(cx) }, Disabled: func() bool { return name != "conversation" && app.Rewind.FilesStay() }, OnPress: func() {
					t.rewinding.close()
					row := t.rewinding.row.GetUntracked()
					app.RewindSessionWithMode(row.SessionID, row.Sequence, name)
				}}
			}
			return core.Group{
				phone.Actions(cx, mode("conversation", lucide.MessagesSquare, locales.RewindModeConversation), mode("files", lucide.Files, locales.RewindModeFiles), mode("both", lucide.RotateCcw, locales.RewindModeBoth)),
				core.Show{When: func() bool { return app.Rewind.Result.Get() != nil }, Then: func(cx *core.Scope) core.Node { return phone.Pad(0, workspace.RewindFiles(cx, app)) }},
			}
		})}},
		phoneConfirm(cx, "thread-fork", t.forking.open, locales.PhThreadForkAsk, locales.PhThreadForkHere, func() {
			row := t.forking.row.GetUntracked()
			app.ForkSession(row.SessionID, row.Sequence)
		}),
		t.rulingSheet(cx),
		phone.Sheet{TestID: "thread-details", Open: t.details.open.Get, OnClose: t.details.close, Title: func() string { return locales.PhThreadDetails(cx) }, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			it := t.details.row.Get().Item
			var rows []core.Node
			fact := func(id string, label func(*core.Scope) string, value string) {
				rows = append(rows, phone.OrderFact(cx, id, func() string { return label(cx) }, func() string { return value }))
			}
			if it.TurnModel != "" {
				fact("thread-details-model", locales.PhThreadModel, it.TurnModel)
			}
			if it.TurnDurationMs > 0 {
				fact("thread-details-time", locales.PhThreadDuration, phoneSpan(cx, time.Duration(it.TurnDurationMs)*time.Millisecond))
			}
			if u := it.TurnUsage; u != nil {
				if u.InputTokens > 0 || u.OutputTokens > 0 {
					fact("thread-details-tokens", locales.PhThreadTokens, locales.PhThreadTokensOf(cx, workspace.CompactCount(int(u.InputTokens)), workspace.CompactCount(int(u.OutputTokens))))
				}
				if u.TotalCostUSD > 0 {
					fact("thread-details-cost", locales.PhThreadCost, fmt.Sprintf("$%.4f", u.TotalCostUSD))
				}
			}
			return phone.Actions(cx, rows...)
		})}},
		t.stepsSheet(cx),
		t.ownSheet(cx),
		t.besideSheet(cx),
		sideChatSheet(cx, app),
		subagentTranscript(cx, app),
	}
}

func subagentTranscript(cx *core.Scope, app *state.AppState) core.Node {
	if cx.Env().Idiom() == core.IdiomPhone {
		return reviewui.SubagentTranscriptSheet(cx, app)
	}
	return workspace.SubagentTranscriptDialog(cx, app)
}

// selectSheet shows a message as text to select from, which the transcript itself leaves to its long press. A selection of the session's words can be quoted in the next message.
func (t *phoneThread) selectSheet(cx *core.Scope) core.Node {
	app := t.App
	selection := core.NewSignalFunc(cx, core.TextSelection{}, nil)
	selected := func() string { s := selection.Get(); return strings.TrimSpace(cmp.Or(s.Markdown, s.Text)) }
	return phone.Sheet{TestID: "thread-select", Open: t.selecting.open.Get, OnClose: t.selecting.close, Title: func() string { return locales.PhThreadSelectText(cx) }, Children: []core.Node{
		core.View{Style: core.Style{Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Top: 6, Bottom: 14}, Gap: 14}, Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				row := t.selecting.row.Get()
				selection.Set(core.TextSelection{})
				said := func() string { return row.Item.Text }
				if row.Item.Type == protocol.TimelineAssistantMessage {
					said = workspace.TranslationOf(app, t.SessionID, func() protocol.TimelineRow { return row }, readableReply).Text
				}
				return reviewui.PhoneText(cx, app, said, false, true, selection.Set)
			}),
			core.Show{When: func() bool { return t.selecting.row.Get().Item.Type == protocol.TimelineAssistantMessage }, Then: func(cx *core.Scope) core.Node {
				return phone.Button{TestID: "quote-selection", Icon: lucide.TextQuote, Text: func() string { return locales.ComposerQuote(cx) }, Disabled: func() bool { return selected() == "" }, OnPress: func() {
					text := core.Untracked(cx, selected)
					t.selecting.close()
					app.AttachResponseQuote(core.Untracked(cx, t.SessionID), t.selecting.row.GetUntracked().Item.ID, text)
					app.Shell.FocusComposer.Set(true)
				}}
			}},
		}},
	}}
}

// rulesPage is what a session was told at its start: its rules, its instructions and its MCP servers.
func rulesPage(cx *core.Scope, app *state.AppState, id string) core.Node {
	colors := phone.ColorsOf(cx)
	rules := func() []protocol.AppliedRule {
		if a := app.Session(id); a != nil {
			return a.Rules
		}
		return nil
	}
	parts, note := workspace.BriefParts(cx, app, id)
	all := func() []workspace.BriefPart { return slices.Concat(workspace.RuleParts(cx, app, rules()), parts()) }
	return core.View{TestID: "thread-rules", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return locales.TaskRuleBasis(cx) }, phone.Back(cx, app), nil),
		phone.Column("thread-rules-list", phone.Pad(20, core.Each(all, func(p workspace.BriefPart) string { return p.Key }, func(cx *core.Scope, part func() workspace.BriefPart, _ func() int) core.Node {
			return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
				phone.Label(func() string { return part().Title }, phone.TypeMeta, colors.Muted, 2),
				reviewui.PhoneText(cx, app, func() string { return part().Body }, false, true, nil),
			}}
		}), core.Show{When: func() bool { return note() != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(note, phone.TypeMeta, colors.Muted, 0)
		}})),
	}}
}
