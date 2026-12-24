package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// restack is restackTimelineCard on a phone: its head opens the commits, and a mismatch is decided on under the files that differ.
func (t *phoneThread) restack(cx *core.Scope, row func() protocol.TimelineRow) core.Node {
	app, colors := t.app, t.colors
	card := restackCard{cx, app, row}
	confirm := core.NewSignal(cx, false)
	note := func(id string, when func() bool, text func() string, tint func() core.Color) core.Node {
		return core.Show{When: when, Then: func(*core.Scope) core.Node {
			label := phone.Label(text, phone.TypeBody, tint, 0)
			label.TestID = id
			return label
		}}
	}
	commits := func() { app.OpenPane(state.PaneGit) }
	return core.View{TestID: "restack-card", Style: core.Style{Padding: core.Edges{Top: 4, Bottom: 4, Left: 14, Right: 14}}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
		base.Button{TestID: "restack-view-commits", LabelFunc: func() string { return card.title() + ", " + locales.GitRestackViewCommits(cx) }, OnPress: func(core.PressEvent) { commits() },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(6, 0)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
				theme.IconOf(func() *core.SVG {
					if card.mismatch() {
						return lucide.TriangleAlert()
					}
					return lucide.Layers()
				}, 20, func() core.Color {
					if card.mismatch() {
						return colors.Waiting()
					}
					return colors.Up()
				}),
				phone.Label(card.title, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold}).Merge(phone.Grow), colors.Text, 2),
				theme.Icon(lucide.ChevronRight, 18, colors.Faint),
			}},
		core.Show{When: func() bool { return card.mismatch() || card.pushed() }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 10, Padding: core.Edges{Bottom: 10}}, Children: []core.Node{
				note("restack-card-detail", card.mismatch, card.detail, colors.Muted),
				core.Show{When: func() bool { return len(card.restack().Files) > 0 }, Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "restack-files", Style: core.Style{Gap: 6}, Children: []core.Node{core.Each(func() []protocol.RestackFileStat { return card.restack().Files }, func(f protocol.RestackFileStat) string { return f.Path }, func(cx *core.Scope, f func() protocol.RestackFileStat, _ func() int) core.Node {
						return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}, Children: []core.Node{
							phone.Label(func() string { return shortPath(f().Path) }, phone.TypeMonoName.Merge(phone.Grow), colors.Text, 1),
							phoneCounts(cx, "", phone.TypeMonoName, func() int { return f().Additions }, func() int { return f().Deletions }),
						}}
					})}}
				}},
				note("restack-card-pushed", card.pushed, func() string { return locales.GitRestackPushed(cx, card.restack().Branch) }, colors.Muted),
				note("restack-card-outcome", card.settled, card.outcome, colors.Text),
				core.Show{When: func() bool { return card.restack().Status == protocol.RestackMismatch }, Then: func(cx *core.Scope) core.Node {
					off := func() bool { return !phone.Online(app) }
					return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{phone.Halves(cx,
						phone.Button{TestID: "restack-reset", Text: saying(cx, locales.GitRestackReset), Disabled: off, OnPress: func() { confirm.Set(true) }},
						phone.Button{TestID: "restack-keep", Text: saying(cx, locales.GitRestackKeep), Disabled: off, OnPress: func() { card.resolve(protocol.RestackActionKeep) }},
					)}}
				}},
			}}
		}},
		ui.AlertDialog{TestID: "restack-reset-dialog", Open: confirm.Get, OnOpenChange: func(v bool, _ base.Reason) { confirm.Set(v) }, TitleFunc: saying(cx, locales.GitRestackResetTitle), DescriptionFunc: card.resetDescription, Actions: []ui.AlertAction{
			{TestID: "restack-reset-cancel", Role: core.AlertCancel, Variant: ui.ButtonOutline, TextFunc: saying(cx, locales.ActionCancel)},
			{TestID: "restack-reset-confirm", Role: core.AlertDestructive, TextFunc: saying(cx, locales.GitRestackReset), OnPress: func() { card.resolve(protocol.RestackActionReset) }},
		}},
	}}
}
