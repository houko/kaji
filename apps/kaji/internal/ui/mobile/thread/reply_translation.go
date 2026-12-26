package thread

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
)

// phoneLine is line on a phone.
func translationLine(r workspace.ReplyTranslation, cx *core.Scope) core.Node {
	return core.Show{When: r.Shows, Then: func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		return core.View{TestID: "reply-translation", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phone.Target)}, Children: []core.Node{
			core.Show{When: r.Running, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 14, LineWidth: 2, Tint: colors.Muted} }, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.Languages, 15, colors.Muted) }},
			phone.Label(func() string { return r.State(cx) }, phone.TypeMeta, colors.Muted, 1),
			phone.TextAction(cx, "reply-translation-toggle", func() string { return r.Label(cx) }, func() { r.Toggle(cx) }),
		}}
	}}
}
