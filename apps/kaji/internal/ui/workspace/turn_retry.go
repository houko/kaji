package workspace

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// turnRetryText says in the app's language when a turn that failed for a passing reason is tried again.
func turnRetryText(cx *core.Scope, r protocol.TurnRetry) string {
	attempt, limit := strconv.Itoa(r.Attempt), strconv.Itoa(r.Max)
	if r.WaitSeconds < 60 {
		return locales.TurnRetrySeconds(cx, strconv.Itoa(r.WaitSeconds), attempt, limit)
	}
	return locales.TurnRetryMinutes(cx, strconv.Itoa(r.WaitSeconds/60), attempt, limit)
}

// turnRetryNotice is the timeline warning of a turn that is tried again, with what the agent reported below it. Such a row never changes once appended.
func turnRetryNotice(cx *core.Scope, r protocol.TurnRetry) core.Node {
	warning := func() core.Color { return theme.StatusWarning(cx.Dark()) }
	children := []core.Node{core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			theme.Icon(lucide.RefreshCw, 13, warning),
			theme.Textf(func() string { return turnRetryText(cx, r) }, 11.5, ui.Regular, warning),
		},
	}}
	if r.Error != "" {
		children = append(children, core.Text{
			ContentFunc: func() string { return r.Error },
			Style:       core.Style{FontSize: 11.5, TextAlign: core.TextAlignCenter},
			StyleFunc:   func() core.Style { return core.Style{Color: ui.ColorsOf(cx).Muted()} },
		})
	}
	return core.View{
		TestID:   "turn-retry-notice",
		Style:    core.Style{AlignItems: core.AlignCenter, Gap: 2, Padding: core.Symmetric(4, 8)},
		Children: children,
	}
}
