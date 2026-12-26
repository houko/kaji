package sidebar

import (
	"cmp"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// detailsCard is what a row has no room for, on a card beside it while the pointer rests on the row: the whole title and comment, what goes on, the model, the branch and the last words. The selected row has none, as its workspace is on screen.
type detailsCard struct {
	open *core.Signal[bool]
	// busy holds the card back while the row is dragged or its menu is open.
	busy *core.Signal[bool]
	// selected reports whether the row's workspace is the one on screen.
	selected func() bool
	content  func(cx *core.Scope) core.Node
}

func newDetailsCard(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, kind func() state.AttentionKind, summary func() sidebar.WsSessionSummary, selected func() bool) *detailsCard {
	return &detailsCard{open: core.NewSignal(cx, false), busy: core.NewSignal(cx, false), selected: selected, content: func(cx *core.Scope) core.Node {
		return detailsContent(cx, app, item, kind, summary)
	}}
}

// around gives row the card.
func (d *detailsCard) around(testID string, row core.Node) core.Node {
	return ui.HoverCard{
		TestID: testID,
		Open:   func() bool { return d.open.Get() && !d.busy.Get() && !d.selected() },
		OnOpenChange: func(open bool, reason base.Reason) {
			// The keyboard moves through the rows without a card at each.
			if !open || reason == base.ReasonHover {
				d.open.Set(open && !d.busy.GetUntracked())
			}
		},
		Placement: core.PlaceRight,
		Align:     core.AlignStart,
		Style:     core.Style{Width: core.Pt(288)},
		Trigger:   row,
		Children:  []core.Node{core.Func(d.content)},
	}
}

// hold closes the card and keeps it closed while busy.
func (d *detailsCard) hold(busy bool) {
	d.open.Set(false)
	d.busy.Set(busy)
}

func detailsContent(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, kind func() state.AttentionKind, summary func() sidebar.WsSessionSummary) core.Node {
	colors := ui.ColorsOf(cx)
	now := usageview.MinuteClock(cx)
	session := func() protocol.SessionSnapshot {
		if a := app.Session(summary().RowSessionID); a != nil {
			return *a
		}
		return protocol.SessionSnapshot{}
	}
	status := func() string { return detailsStatus(cx, app, item(), summary(), kind(), now.Get()) }
	said := func() string {
		a := session()
		return protocol.PlainMarkdown(cmp.Or(a.LastAssistantText, a.LastUserText))
	}
	line := func(testID string, icon core.Node, text func() string) core.Node {
		return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(14), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{icon}},
					core.Text{TestID: testID, ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 12, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Muted)},
				},
			}
		}}
	}
	return core.View{TestID: "ws-card", Style: core.Style{Gap: 7}, Children: []core.Node{
		core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 4, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium}, StyleFunc: theme.Colored(colors.Text)},
		core.Show{When: func() bool { return item().Comment != "" }, Then: func(*core.Scope) core.Node {
			return core.Text{TestID: "ws-card-comment", ContentFunc: func() string { return item().Comment }, MaxLines: 4, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)}
		}},
		line("ws-card-status", sidebar.StatusGlyph(cx, "ws-card-glyph", kind, colors.Faint), status),
		line("ws-card-model", core.Dynamic(func(*core.Scope) core.Node {
			provider := session().Provider
			return theme.ProviderMark{Provider: provider, Extends: app.ProviderExtends(provider), Size: 13}
		}), func() string {
			if a := session(); a.Provider != "" {
				return app.ModelTitle(a.Provider, a.Model)
			}
			return ""
		}),
		line("ws-card-branch", theme.Icon(lucide.GitBranch, 13, colors.Muted), func() string { return item().Branch }),
		line("ws-card-unmerged", theme.Icon(lucide.GitMerge, 13, colors.Muted), func() string { return unmergedText(cx, item()) }),
		core.Show{When: func() bool { return said() != "" }, Then: func(*core.Scope) core.Node {
			return core.View{
				Style:     core.Style{Borders: core.Edges{Top: 1}, Padding: core.Edges{Top: 8}, Margin: core.Edges{Top: 1}},
				StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}} },
				Children: []core.Node{
					core.Text{TestID: "ws-card-said", ContentFunc: said, MaxLines: 5, Style: core.Style{FontSize: 12, LineHeight: 17}, StyleFunc: theme.Colored(colors.Text)},
				},
			}
		}},
	}}
}

// detailsStatus says what goes on in a workspace and since when.
func detailsStatus(cx *core.Scope, app *state.AppState, w protocol.Workspace, st sidebar.WsSessionSummary, kind state.AttentionKind, now time.Time) string {
	what := cmp.Or(rowActivityFromSummary(cx, st, kind), theme.AttentionLabel(cx, kind))
	aged := false
	when := sidebar.RowStatusTextFromSummary(cx, app, w, st, kind, now, func(d time.Duration) string {
		aged = true
		return shellkit.ShortDuration(d)
	})
	switch {
	case aged && what != "":
		return what + " · " + when
	case when != "":
		// The row's own words name the state already.
		return when
	}
	return what
}
