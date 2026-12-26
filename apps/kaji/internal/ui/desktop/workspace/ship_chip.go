package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionShipping reports whether the session is shipping: the daemon labels it with protocol.LabelShip from the Ship request until the turn the ship prompt started ends (tracked).
func sessionShipping(app *state.AppState, sessionID string) bool {
	ag := app.Session(sessionID)
	return ag != nil && ag.Labels[protocol.LabelShip] != ""
}

// shipChip marks a session that is shipping on a row of its own above a composer.
func shipChip(cx *core.Scope, app *state.AppState, sessionID func() string) core.Node {
	return core.Show{
		When: func() bool { return sessionShipping(app, sessionID()) },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style:    core.Style{Width: core.Pct(100), MaxWidth: app.Chat.MaxWidth(760), Direction: core.Row},
				Children: []core.Node{shipPill(cx)},
			}
		},
	}
}

// shipPill is the pill that marks a shipping session.
func shipPill(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "ship-chip",
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          6,
			Padding:      core.Symmetric(4, 10),
			CornerRadius: 999,
			BorderWidth:  1,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Raised(), BorderColor: colors.Accent()}
		},
		Children: []core.Node{
			theme.Icon(lucide.Rocket, 13, colors.Accent),
			core.Text{
				ContentFunc: func() string { return locales.GitShipping(cx) },
				Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Accent()} },
			},
		},
	}
}
