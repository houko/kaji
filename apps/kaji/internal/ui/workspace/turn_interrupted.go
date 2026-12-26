package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnInterruptedRow is the quiet line that closes a turn that ended before it was done.
func TurnInterruptedRow(cx *core.Scope, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "turn-interrupted",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8)},
		Children: []core.Node{
			theme.Icon(lucide.CircleStop, 13, colors.Muted),
			core.Text{
				ContentFunc: func() string { return TurnInterruptedText(cx, itemFn().Item, FormatElapsed) },
				Style:       core.Style{FontSize: 11.5, FlexShrink: core.Shrink(1)},
				StyleFunc:   theme.Colored(colors.Muted),
			},
		},
	}
}

// TurnInterruptedText says why a turn ended early, with its time as span writes it. A reason this version does not know reads as the daemon put it.
func TurnInterruptedText(cx *core.Scope, it protocol.TimelineItem, span func(time.Duration) string) string {
	switch it.Interrupted {
	case protocol.TurnInterruptedStopped:
		return locales.TurnStoppedAfter(cx, span(max(time.Duration(it.TurnDurationMs)*time.Millisecond, time.Second)))
	case protocol.TurnInterruptedDaemonExit:
		return locales.TurnCutByExit(cx)
	}
	return it.Text
}
