package workspace

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// compactionCard is the timeline row of a compaction: a divider naming what happened to the context, with the tokens before and after and how long it took, and the instructions or the failure below it.
func compactionCard(cx *core.Scope, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	detail := func() protocol.CompactionDetail {
		if c := itemFn().Item.Compaction; c != nil {
			return *c
		}
		return protocol.CompactionDetail{Trigger: protocol.CompactionManual}
	}
	failed := func() bool { d := detail(); return d.Error != "" && !itemFn().Item.Streaming }
	tone := func() core.Color {
		if failed() {
			return theme.StatusDanger(cx.Dark())
		}
		return colors.Muted()
	}
	rule := func() core.Node {
		return core.View{
			Style:     core.Style{Height: core.Pt(1), FlexGrow: 1, FlexShrink: core.Shrink(1)},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} },
		}
	}
	note := func() string {
		d := detail()
		if failed() {
			return d.Error
		}
		if d.SessionLost {
			return locales.CompactionSessionLost(cx)
		}
		return d.Instructions
	}
	return core.View{
		TestID: "compaction-card",
		Style:  core.Style{Gap: 4, Padding: core.Symmetric(8, 8)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					rule(),
					theme.Icon(lucide.FoldVertical, 14, tone),
					core.Text{
						TestID:      "compaction-summary",
						ContentFunc: func() string { return CompactionSummary(cx, detail(), itemFn().Item.Streaming) },
						MaxLines:    1,
						Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
						StyleFunc:   func() core.Style { return core.Style{Color: tone()} },
					},
					rule(),
				},
			},
			core.Show{
				When: func() bool { return note() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: note,
						MaxLines:    2,
						Style:       core.Style{FontSize: 11.5, AlignSelf: core.AlignCenter, TextAlign: core.TextAlignCenter},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					}
				},
			},
		},
	}
}

// CompactionSummary is the compaction row's one line, e.g. "Auto-compacted · 118.0k → 9.0k tokens · 4s".
func CompactionSummary(cx *core.Scope, d protocol.CompactionDetail, streaming bool) string {
	switch {
	case d.Trigger == protocol.CompactionHandoff:
		return locales.CompactionHandoff(cx)
	case streaming:
		return locales.CompactionRunning(cx)
	case d.Canceled:
		return locales.CompactionCanceled(cx)
	case d.Error != "":
		return locales.CompactionFailed(cx)
	}
	parts := []string{locales.CompactionDone(cx)}
	switch d.Trigger {
	case protocol.CompactionAuto:
		parts[0] = locales.CompactionAuto(cx)
	case protocol.CompactionOverflow:
		parts[0] = locales.CompactionOverflow(cx)
	}
	switch {
	case d.BeforeTokens > 0 && d.AfterTokens > 0:
		parts = append(parts, locales.CompactionTokens(cx, CompactCount(d.BeforeTokens), CompactCount(d.AfterTokens)))
	case d.AfterTokens > 0:
		parts = append(parts, locales.CompactionTokensLeft(cx, CompactCount(d.AfterTokens)))
	}
	if d.DurationMs >= 1000 {
		parts = append(parts, FormatElapsed(time.Duration(d.DurationMs)*time.Millisecond))
	}
	return strings.Join(parts, " · ")
}
