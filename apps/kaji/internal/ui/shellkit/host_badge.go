package shellkit

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// HostBadge is a small pill with a host's identity color and name, which names it for assistive technology too (Paseo hosts/host-badge.tsx). A host without a color of its own gets one derived from its name.
func HostBadge(cx *core.Scope, testID string, name, color func() string) core.Node {
	identity := func() string {
		if c := color(); c != "" {
			return c
		}
		return theme.DeriveIdentityName(name())
	}
	return core.View{
		TestID:    testID,
		LabelFunc: name,
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(1, 6), CornerRadius: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			return core.Style{Background: theme.IdentityTint(identity(), cx.Dark())}
		},
		Children: []core.Node{
			core.View{
				Style:     core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style { return core.Style{Background: theme.IdentityFill(identity())} },
			},
			core.Text{
				ContentFunc: name,
				MaxLines:    1,
				Style:       core.Style{FontSize: 10.5, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
				StyleFunc: func() core.Style {
					return core.Style{Color: theme.IdentityForeground(identity(), cx.Dark())}
				},
			},
		},
	}
}
