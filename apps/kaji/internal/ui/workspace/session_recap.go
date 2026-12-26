package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// currentRecap is the recap of the selected session, "" while it has none (tracked).
func currentRecap(app *state.AppState) string {
	if ag := app.SelectedSession(); ag != nil {
		if r := ag.CurrentRecap(); r != nil {
			return r.Text
		}
	}
	return ""
}

// sessionRecap is the line between a session's conversation and its composer that says where the session stands, for a user who comes back to it. It goes with the next turn.
func sessionRecap(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	text := func() string { return currentRecap(app) }
	return core.Show{
		When: func() bool { return text() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Padding: core.Symmetric(4, 16), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter},
				Children: []core.Node{
					core.View{
						TestID:    "session-recap",
						LabelFunc: func() string { return locales.SessionRecap(cx) },
						Style:     core.Style{Width: core.Pct(100), MaxWidth: app.Chat.MaxWidth(760), Direction: core.Row, AlignItems: core.AlignStart, Gap: 8},
						Children: []core.Node{
							core.View{Style: core.Style{Padding: core.Edges{Top: 2}, FlexShrink: core.NoShrink}, Children: []core.Node{theme.Icon(lucide.ClockFading, 14, colors.Muted)}},
							core.Text{
								TestID:      "session-recap-text",
								ContentFunc: text,
								Selectable:  core.SelectableOn,
								Style:       core.Style{FontSize: 13, LineHeight: 18, FlexGrow: 1, FlexShrink: core.Shrink(1)},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					},
				},
			}
		},
	}
}
