package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// CurrentRecap is the recap of the selected session, "" while it has none (tracked).
func CurrentRecap(app *state.AppState) string {
	if ag := app.SelectedSession(); ag != nil {
		if r := ag.CurrentRecap(); r != nil {
			return r.Text
		}
	}
	return ""
}

// RecapAsk is what the user wanted from the selected session, as its recap says it, "" when it does not (tracked).
func RecapAsk(cx *core.Scope, app *state.AppState) string {
	if ag := app.SelectedSession(); ag != nil {
		if r := ag.CurrentRecap(); r != nil && r.Ask != "" {
			return locales.SessionRecapAsk(cx, r.Ask)
		}
	}
	return ""
}

// sessionRecap is the line between a session's conversation and its composer that says what the session was for and where it stands, for a user who comes back to it. It goes with the next turn.
func sessionRecap(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	text := func() string { return CurrentRecap(app) }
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
							core.View{
								Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Gap: 2},
								Children: []core.Node{
									core.Show{When: func() bool { return RecapAsk(cx, app) != "" }, Then: func(cx *core.Scope) core.Node {
										return core.Text{
											TestID:      "session-recap-ask",
											ContentFunc: func() string { return RecapAsk(cx, app) },
											Selectable:  core.SelectableOn,
											Style:       core.Style{FontSize: 13, LineHeight: 18},
											StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
										}
									}},
									core.Text{
										TestID:      "session-recap-text",
										ContentFunc: text,
										Selectable:  core.SelectableOn,
										Style:       core.Style{FontSize: 13, LineHeight: 18},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
									},
								},
							},
						},
					},
				},
			}
		},
	}
}
