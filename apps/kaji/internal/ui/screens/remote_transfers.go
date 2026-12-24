package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteTransfers are cards for the file transfers under way, in the corner of the picture that right and bottom inset, above the controls on a touch screen.
func remoteTransfers(cx *core.Scope, rd *state.RemoteDesktopState, touch bool, right, bottom core.Points) core.Node {
	bottom += 12
	if touch {
		bottom += 56
	}
	return core.View{
		Style: core.Style{Position: core.Absolute, Right: core.Pt(right + 12), Bottom: core.Pt(bottom), Gap: 8, PointerEvents: core.PointerEventsBoxNone},
		Children: []core.Node{core.Each(rd.Transfers.Get, func(t state.RemoteTransfer) uint32 { return t.ID }, func(cx *core.Scope, t func() state.RemoteTransfer, _ func() int) core.Node {
			return remoteTransferCard(cx, rd, t)
		})},
	}
}

func remoteTransferCard(cx *core.Scope, rd *state.RemoteDesktopState, t func() state.RemoteTransfer) core.Node {
	text := func() core.Color { return remoteTheme(cx).Text }
	dim := func() core.Color { return remoteTheme(cx).Dim }
	icon := func() *core.SVG {
		if t().Incoming {
			return lucide.Download()
		}
		return lucide.Upload()
	}
	return core.View{
		TestID: "remote-transfer",
		StyleFunc: func() core.Style {
			c := remoteTheme(cx)
			return core.Style{Width: core.Pt(280), Gap: 8, Padding: core.Edges{Top: 8, Bottom: 12, Left: 12, Right: 8}, CornerRadius: 12, Background: c.Capsule, BorderWidth: 1, BorderColor: c.CapsuleBorder,
				Shadows: []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 20, Color: c.CapsuleShadow}}}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
				theme.Icon(icon, 16, dim),
				core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), Gap: 1}, Children: []core.Node{
					core.Text{ContentFunc: func() string { return t().Name }, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Medium}, StyleFunc: theme.Colored(text)},
					theme.Textf(func() string {
						return locales.RemoteDesktopTransferProgress(cx, protocol.FormatBytes(uint64(t().Bytes)), protocol.FormatBytes(uint64(t().Total)))
					}, 11.5, ui.Regular, dim),
				}},
				motion.IconButton{TestID: "remote-transfer-cancel", Icon: lucide.X, Size: 26, Tint: dim, LabelFunc: func() string { return locales.RemoteDesktopTransferCancel(cx) }, OnPress: func() {
					if rd.CancelTransfer != nil {
						rd.CancelTransfer(core.Untracked(cx, t).ID)
					}
				}},
			}},
			ui.Progress{
				TestID: "remote-transfer-bar",
				Value: func() float32 {
					if t().Total <= 0 {
						return 0
					}
					return float32(100 * float64(t().Bytes) / float64(t().Total))
				},
				LabelFunc: func() string { return t().Name },
			},
		},
	}
}
