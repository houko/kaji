package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// replyTranslation is one reply as its reader sees it: what the session wrote, or its translation.
type replyTranslation struct {
	app *state.AppState
	// session and item name the reply, and source is what it says without a translation.
	session, item, source func() string
	writing               func() bool
}

func translationOf(app *state.AppState, sessionID func() string, row func() protocol.TimelineRow, readable func(string) string) replyTranslation {
	return replyTranslation{app: app, session: sessionID, item: func() string { return row().Item.ID }, writing: func() bool { return row().Item.Streaming }, source: func() string {
		if readable != nil {
			return readable(row().Item.Text)
		}
		return row().Item.Text
	}}
}

// translateArrivals translates the reply that ends a turn of conversation c, when Settings asks for that. Only the newest one counts, so opening an old conversation does not translate all of it. readable is what the view makes of a reply's text, nil for nothing.
func translateArrivals(cx *core.Scope, c *sessionConversation, readable func(string) string) {
	cx.Effect(func() {
		if !c.app.TranslateReplies.Get() || !c.app.Translations.Available() || c.Running() {
			return
		}
		row, ok := chatview.ClosingReply(c.Timeline.Get())
		if !ok {
			return
		}
		i18n.Language(cx)
		r := translationOf(c.app, c.sessionID, func() protocol.TimelineRow { return row }, readable)
		cx.Untrack(func() { c.app.Translations.Arrived(r.session(), r.item(), r.source()) })
	})
}

// offered reports whether the reply can be translated: the host does it, and the session has finished writing.
func (r replyTranslation) offered() bool { return r.app.Translations.Available() && !r.writing() }

func (r replyTranslation) text() string {
	if r.app.Translations.Empty() {
		return r.source()
	}
	return r.app.Translations.Text(r.session(), r.item(), r.source())
}

func (r replyTranslation) label(cx *core.Scope) string {
	if r.app.Translations.Empty() {
		return locales.TranslateReply(cx)
	}
	return r.app.Translations.Label(cx, r.session(), r.item(), r.source())
}

func (r replyTranslation) running() bool {
	if r.app.Translations.Empty() {
		return false
	}
	return r.app.Translations.Running(r.session(), r.item(), r.source())
}

func (r replyTranslation) shows() bool {
	if r.app.Translations.Empty() {
		return false
	}
	return r.running() || r.app.Translations.Shown(r.session(), r.item(), r.source())
}

func (r replyTranslation) toggle(cx *core.Scope) {
	r.app.Translations.Toggle(core.Untracked(cx, r.session), core.Untracked(cx, r.item), core.Untracked(cx, r.source))
}

func (r replyTranslation) state(cx *core.Scope) string {
	if r.running() {
		return locales.TranslateRunning(cx)
	}
	return locales.TranslateShown(cx)
}

// line stands under a reply that is being translated or shows its translation, with the way back.
func (r replyTranslation) line(cx *core.Scope) core.Node {
	return core.Show{When: r.shows, Then: func(cx *core.Scope) core.Node {
		muted := ui.ColorsOf(cx).Muted
		return core.View{TestID: "reply-translation", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Margin: core.Edges{Top: 4}}, Children: []core.Node{
			core.Show{When: r.running, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 12, LineWidth: 2, Tint: muted} }, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.Languages, 13, muted) }},
			theme.Textf(func() string { return r.state(cx) }, 12, ui.Regular, muted),
			motion.Action{TestID: "reply-translation-toggle", TextFunc: func() string { return r.label(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { r.toggle(cx) }},
		}}
	}}
}

// phoneLine is line on a phone.
func (r replyTranslation) phoneLine(cx *core.Scope) core.Node {
	return core.Show{When: r.shows, Then: func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		return core.View{TestID: "reply-translation", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phone.Target)}, Children: []core.Node{
			core.Show{When: r.running, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 14, LineWidth: 2, Tint: colors.Muted} }, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.Languages, 15, colors.Muted) }},
			phone.Label(func() string { return r.state(cx) }, phone.TypeMeta, colors.Muted, 1),
			phone.TextAction(cx, "reply-translation-toggle", func() string { return r.label(cx) }, func() { r.toggle(cx) }),
		}}
	}}
}
