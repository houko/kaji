package reviewdata

import (
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RedactedExtension reads the daemon's [REDACTED:NAME] markers in a reply as inline "redacted" nodes.
var RedactedExtension = textview.Extension{Name: "redacted", Pattern: protocol.RedactedMarkerPattern}

// RedactedChip shows a masked secret value as a small lock chip with the secret's name.
func RedactedChip(cx *core.Scope, node textview.Custom) core.Node {
	colors := ui.ColorsOf(cx)
	name := node.Attributes["1"]
	return core.View{
		TestID:    "redacted-chip-" + name,
		LabelFunc: func() string { return locales.SecretsRedacted(cx, name) },
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3, Padding: core.Symmetric(1, 6), CornerRadius: 5, BorderWidth: 1, Transform: core.Transform{TranslateY: 2}},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
		},
		Children: []core.Node{
			theme.Icon(lucide.Lock, 10, colors.Muted),
			core.Text{Content: name, Style: core.Style{FontFamily: ui.Mono, FontSize: 11}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
		},
	}
}
